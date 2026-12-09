package bash

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"liyp.cc/cofellow/internal/logging"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/pkg/shell"
)

var bgLog = logging.New("tools.bash")

// BackgroundManager 持有本进程内所有后台命令。
//
// 与原版 ZCode 的边界一致：Bash 工具本身不持有子进程生命周期，
// 只把命令交给 manager；manager 负责输出文件、进程组清理与
// 「完成后通知模型」的队列。通知按会话路由，同一工作区的其它会话
// 不会读到这条命令的完成提示。
type BackgroundManager struct {
	dir string

	mu     sync.Mutex
	tasks  map[string]*BackgroundTask
	closed bool

	// onTaskFinished 在一条后台命令退出时回调（Runtime 用它唤醒父会话）。
	// 与子代理 Manager 的 SetBackgroundWake 同一模型：后台 bash 此前只有被动
	// drain（父轮运行中每步取走），父轮结束后完成的通知永远没人取、也没人
	// 唤醒空闲的父会话——用户看到的「后台任务完成后主会话不继续」即此缺口。
	onTaskFinished func(sessionID string)
}

// SetWake 注册「有后台命令退出」回调；nil 表示撤销（Runtime 关闭时）。
func (m *BackgroundManager) SetWake(fn func(sessionID string)) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.onTaskFinished = fn
	m.mu.Unlock()
}

// BackgroundTask 是一条已启动的后台命令。
type BackgroundTask struct {
	ID          string
	Command     string
	Description string
	SessionID   string
	Workspace   string
	OutputPath  string
	StartedAt   time.Time
	PID         int
	// ToolCallID 是发起该命令的模型工具调用 ID（可为空）。
	// 完成通知里带上 <tool-use-id>，客户端才能把失败提示挂回对应的工具卡。
	ToolCallID string
	// Owner 是后台命令的所有者（子智能体 ID）；主会话命令为空。
	// owner 非空时任务受 1 小时上限约束，并在 owner 取消时被清理。
	Owner string

	mu          sync.Mutex
	cmd         *exec.Cmd
	finished    bool
	canceled    bool
	outputLimit bool
	exitCode    int
	waitErr     error
	notified    bool
	finishedAt  time.Time
	// ownerTimer 是 owner scope 的最长运行定时器；终态时停掉。
	ownerTimer *time.Timer

	done chan struct{}
}

// subagentBackgroundMaxRuntime 是子代理派生后台命令的默认最长运行时间。
// 与原版 ZCode 的 subagent_child scope 一致：detached 只脱离前台 deadline
// 与父轮次，不脱离 owner；否则一个卡死的后台命令会永久占着子代理。
// 设为变量是为了测试能把等待缩到毫秒级。
var subagentBackgroundMaxRuntime = time.Hour

// BackgroundTaskSnapshot 是后台任务的只读快照（UI 状态胶囊用）。
// 运行时字段都在 task.mu 下读取，避免 UI 直接触碰进程句柄。
type BackgroundTaskSnapshot struct {
	ID          string
	Command     string
	Description string
	SessionID   string
	OutputPath  string
	StartedAt   time.Time
	FinishedAt  time.Time // 零值表示仍在运行
	Running     bool
	Canceled    bool
	ExitCode    int
}

// Snapshot 列出指定会话的后台任务快照（运行中 + 最近结束的）。
// sessionID 为空时返回全部（无头/测试场景）。
func (m *BackgroundManager) Snapshot(sessionID string) []BackgroundTaskSnapshot {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	tasks := make([]*BackgroundTask, 0, len(m.tasks))
	for _, task := range m.tasks {
		if sessionID == "" || task.SessionID == sessionID {
			tasks = append(tasks, task)
		}
	}
	m.mu.Unlock()

	out := make([]BackgroundTaskSnapshot, 0, len(tasks))
	for _, task := range tasks {
		task.mu.Lock()
		snap := BackgroundTaskSnapshot{
			ID:          task.ID,
			Command:     task.Command,
			Description: task.Description,
			SessionID:   task.SessionID,
			OutputPath:  task.OutputPath,
			StartedAt:   task.StartedAt,
			FinishedAt:  task.finishedAt,
			Running:     !task.finished,
			Canceled:    task.canceled,
			ExitCode:    task.exitCode,
		}
		task.mu.Unlock()
		out = append(out, snap)
	}
	return out
}

// SnapshotByID 返回指定任务的当前快照。
func (m *BackgroundManager) SnapshotByID(id string) (BackgroundTaskSnapshot, bool) {
	if m == nil || id == "" {
		return BackgroundTaskSnapshot{}, false
	}
	m.mu.Lock()
	task := m.tasks[id]
	m.mu.Unlock()
	if task == nil {
		return BackgroundTaskSnapshot{}, false
	}
	task.mu.Lock()
	snap := BackgroundTaskSnapshot{
		ID:          task.ID,
		Command:     task.Command,
		Description: task.Description,
		SessionID:   task.SessionID,
		OutputPath:  task.OutputPath,
		StartedAt:   task.StartedAt,
		FinishedAt:  task.finishedAt,
		Running:     !task.finished,
		Canceled:    task.canceled,
		ExitCode:    task.exitCode,
	}
	task.mu.Unlock()
	return snap, true
}

// ReadOutput 读取一条任务输出文件的末尾至多 limit 字节。
// truncated 表示前面还有内容被省略；任务不存在时返回错误。
func (m *BackgroundManager) ReadOutput(id string, limit int64) (text string, truncated bool, err error) {
	snap, ok := m.SnapshotByID(id)
	if !ok {
		return "", false, fmt.Errorf("background task %q not found", id)
	}
	if snap.OutputPath == "" {
		return "", false, fmt.Errorf("background task %q has no output file", id)
	}
	text, _, truncated, err = ReadOutputTail(snap.OutputPath, limit)
	return text, truncated, err
}

// NewBackgroundManager 创建后台任务管理器；dir 是所有输出文件的根目录。
func NewBackgroundManager(dir string) *BackgroundManager {
	m := &BackgroundManager{dir: dir, tasks: make(map[string]*BackgroundTask)}
	m.cleanupStaleOutputs()
	return m
}

// outputFileRetention 是无人引用的输出文件最长保留时间。
// 任务表只在内存里，进程重启后旧 .log 全部无人引用；没有这条清理，
// 每次前后台执行都会在后台目录里留一份日志，长期运行会持续吃盘。
const outputFileRetention = 7 * 24 * time.Hour

// cleanupStaleOutputs 删除超过保留期、且不被当前任务引用的 .log 文件。
// 清理失败静默忽略：文件可能是别的进程正在写的，不能因此阻断启动。
func (m *BackgroundManager) cleanupStaleOutputs() {
	if m == nil || m.dir == "" {
		return
	}
	cutoff := time.Now().Add(-outputFileRetention)
	_ = filepath.WalkDir(m.dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".log") {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.ModTime().After(cutoff) {
			return nil
		}
		if m.outputInUse(path) {
			return nil
		}
		_ = os.Remove(path)
		return nil
	})
}

// outputInUse 报告文件是否仍被某个任务持有（运行中或等待通知）。
func (m *BackgroundManager) outputInUse(path string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, task := range m.tasks {
		if task.OutputPath == path {
			return true
		}
	}
	return false
}

// Start 启动一条后台命令，并立即返回任务句柄。
//
// 关键点（对齐原版 04-bash.md「Bash timeout / background lifecycle」）：
//   - 进程不绑定调用方的 ctx：轮次结束/用户打断不能杀掉后台任务；
//   - timeout 只约束前台等待，run_in_background 时被忽略；
//   - 输出文件在 spawn 之前创建，模型立刻可以 Read 到路径。
func (m *BackgroundManager) Start(ctx context.Context, command, description, workDir string) (*BackgroundTask, error) {
	if m == nil {
		return nil, fmt.Errorf("background execution is not available")
	}
	command = strings.TrimSpace(command)
	if command == "" {
		return nil, fmt.Errorf("command cannot be empty")
	}
	if workDir == "" {
		workDir = "."
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, fmt.Errorf("background execution is shutting down")
	}
	m.pruneLocked()
	m.mu.Unlock()

	sessionID := tools.SessionFromContext(ctx)
	workspace := tools.WorkspaceFromContext(ctx)
	if workspace == "" {
		workspace = workDir
	}
	id, err := newTaskID("bg")
	if err != nil {
		return nil, err
	}
	outputPath, f, err := m.createOutputFile(sessionID, id)
	if err != nil {
		return nil, err
	}

	// shell.NewCommand 已标记「无控制台窗口」：Windows 桌面端没有控制台，
	// 后台命令同样不能弹出黑色窗口。
	cmd := shell.NewCommand(command)
	cmd.Dir = workDir
	cmd.Stdout = f
	cmd.Stderr = f
	configureBackgroundProcess(cmd)

	if err := cmd.Start(); err != nil {
		_ = f.Close()
		_ = os.Remove(outputPath)
		return nil, fmt.Errorf("start background command: %w", err)
	}
	// 子进程已拿到自己的 fd，父进程这份可以立刻关闭，避免长跑任务泄漏句柄。
	_ = f.Close()

	task := &BackgroundTask{
		ID:          id,
		Command:     command,
		Description: strings.TrimSpace(description),
		SessionID:   sessionID,
		Workspace:   workspace,
		OutputPath:  outputPath,
		StartedAt:   time.Now(),
		PID:         cmd.Process.Pid,
		ToolCallID:  tools.CallIDFromContext(ctx),
		Owner:       tools.TaskOwnerFromContext(ctx),
		cmd:         cmd,
		done:        make(chan struct{}),
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		killBackgroundProcess(cmd)
		_ = os.Remove(outputPath)
		return nil, fmt.Errorf("background execution is shutting down")
	}
	m.tasks[id] = task
	m.mu.Unlock()

	// 输出文件软上限：超过 5GB 终止整棵进程树，并把终态通知照常送回模型。
	// 前后台共用同一个 watchdog，避免长跑命令把磁盘写满。
	m.watchOutputLimit(task)
	m.scheduleOwnerLimit(task)

	bgLog.Info("tool.bash.process.started", "Background command started", logging.Fields{
		SessionID:  sessionID,
		ToolCallID: tools.CallIDFromContext(ctx),
		Status:     "started",
		Context: map[string]any{
			"pid":             cmd.Process.Pid,
			"runInBackground": true,
		},
	})

	go func() {
		task.wait()
		// 退出后唤醒父会话：被取消的任务不通知（与子代理通知同一口径），
		// 其余情况由 Service 判断会话空闲后起合成轮次取走通知。
		m.notifyFinished(task)
	}()
	return task, nil
}

// AdoptOptions 描述一次「前台进程移交后台」。
type AdoptOptions struct {
	ID          string
	Cmd         *exec.Cmd
	OutputPath  string
	Command     string
	Description string
	WorkDir     string
	StartedAt   time.Time
	Wait        <-chan error
}

// Adopt 接管一个已经在运行的前台进程，登记为后台任务。
//
// 不重开输出文件、不重启进程：只移交所有权。后续终态结算、5GB watchdog、
// 完成通知与空闲唤醒与显式后台任务完全一致。
func (m *BackgroundManager) Adopt(ctx context.Context, opts AdoptOptions) (*BackgroundTask, error) {
	if m == nil || opts.Cmd == nil || opts.Cmd.Process == nil {
		return nil, fmt.Errorf("background execution is not available")
	}
	if opts.Wait == nil {
		return nil, fmt.Errorf("background execution requires a wait channel")
	}
	if strings.TrimSpace(opts.ID) == "" {
		return nil, fmt.Errorf("background task id cannot be empty")
	}
	workspace := tools.WorkspaceFromContext(ctx)
	if workspace == "" {
		workspace = opts.WorkDir
	}

	task := &BackgroundTask{
		ID:          opts.ID,
		Command:     opts.Command,
		Description: strings.TrimSpace(opts.Description),
		SessionID:   tools.SessionFromContext(ctx),
		Workspace:   workspace,
		OutputPath:  opts.OutputPath,
		StartedAt:   opts.StartedAt,
		PID:         opts.Cmd.Process.Pid,
		ToolCallID:  tools.CallIDFromContext(ctx),
		Owner:       tools.TaskOwnerFromContext(ctx),
		cmd:         opts.Cmd,
		done:        make(chan struct{}),
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, fmt.Errorf("background execution is shutting down")
	}
	m.pruneLocked()
	m.tasks[task.ID] = task
	m.mu.Unlock()

	m.watchOutputLimit(task)
	m.scheduleOwnerLimit(task)
	go func() {
		task.settle(<-opts.Wait)
		m.notifyFinished(task)
	}()
	return task, nil
}

// scheduleOwnerLimit 为子代理派生的后台命令启动 1 小时上限。
// 主会话命令 Owner 为空，不受此限制。
func (m *BackgroundManager) scheduleOwnerLimit(task *BackgroundTask) {
	if task.Owner == "" {
		return
	}
	timer := time.AfterFunc(subagentBackgroundMaxRuntime, func() {
		// Stop 对已结束任务返回错误；定时器与进程退出竞争时静默忽略。
		_ = m.Stop(task.ID)
	})
	task.mu.Lock()
	if task.finished {
		task.mu.Unlock()
		timer.Stop()
		return
	}
	task.ownerTimer = timer
	task.mu.Unlock()
}

// StopOwner 终止某个 owner（子智能体）派生的全部运行中后台命令，
// 返回实际终止的数量。owner 为空时不做任何事。
func (m *BackgroundManager) StopOwner(owner string) int {
	if m == nil || owner == "" {
		return 0
	}
	m.mu.Lock()
	ids := make([]string, 0, len(m.tasks))
	for id, task := range m.tasks {
		task.mu.Lock()
		match := !task.finished && task.Owner == owner
		task.mu.Unlock()
		if match {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()

	stopped := 0
	for _, id := range ids {
		if err := m.Stop(id); err == nil {
			stopped++
		}
	}
	return stopped
}

// watchOutputLimit 为一条任务启动输出文件大小 watchdog。
func (m *BackgroundManager) watchOutputLimit(task *BackgroundTask) {
	go watchOutputFile(task.OutputPath, task.cmd, task.done, outputCheckInterval, maxOutputFileBytes, func() {
		task.mu.Lock()
		if !task.finished {
			task.outputLimit = true
		}
		task.mu.Unlock()
	})
}

// notifyFinished 在任务结束后唤醒父会话。
//
// 被用户停止的任务同样要唤醒：终态通知以 killed 回投，父模型据此知道
// 「这条命令被叫停了」并接着对话。原版取舍一致——取消是终态，不是静默丢弃。
// 唯一例外是管理器已关闭（应用退出）：那时既不该再起轮次，进程也正在收尾。
func (m *BackgroundManager) notifyFinished(task *BackgroundTask) {
	if task == nil || task.SessionID == "" {
		return
	}
	m.mu.Lock()
	closed := m.closed
	wake := m.onTaskFinished
	m.mu.Unlock()
	if closed || wake == nil {
		return
	}
	wake(task.SessionID)
}

// wait 在进程退出后结算状态；不等待后代进程，也不依赖调用方 ctx。
func (t *BackgroundTask) wait() {
	t.settle(t.cmd.Wait())
}

// settle 使用已经拿到的 Wait 结果完成结算。前台超时转后台时，
// Wait 由前台协程持有，这里只消费结果，不能再次调用 cmd.Wait。
func (t *BackgroundTask) settle(err error) {
	code := -1
	if t.cmd.ProcessState != nil {
		code = t.cmd.ProcessState.ExitCode()
	}
	t.mu.Lock()
	t.finished = true
	t.finishedAt = time.Now()
	t.exitCode = code
	t.waitErr = err
	canceled := t.canceled
	outputLimit := t.outputLimit
	ownerTimer := t.ownerTimer
	t.ownerTimer = nil
	t.mu.Unlock()
	if ownerTimer != nil {
		ownerTimer.Stop()
	}

	status := "completed"
	if canceled {
		// 与原版一致：被停止是一种终态，日志与通知都用 killed 这一档。
		status = "killed"
	} else if err != nil {
		status = "failed"
	}
	bgLog.Info("tool.bash.process.exited", "Background command exited", logging.Fields{
		SessionID: t.SessionID,
		Status:    status,
		Duration:  time.Since(t.StartedAt),
		Context: map[string]any{
			"pid":         t.PID,
			"exitCode":    code,
			"outputLimit": outputLimit,
		},
	})
	close(t.done)
}

// Done 返回一个在进程退出时关闭的通道（测试与清理使用）。
func (t *BackgroundTask) Done() <-chan struct{} { return t.done }

// StartupMessage 是模型看到的即时结果：任务仍在后台、输出文件可读、完成会通知。
func (t *BackgroundTask) StartupMessage() string {
	return fmt.Sprintf(
		"Command running in background (ID: %s).\nOutput is being written to %s; use Read to inspect it while the command runs. You will be notified when it completes.",
		t.ID, t.OutputPath,
	)
}

// BackgroundedMessage 是前台超时转后台后模型看到的即时结果。
func (t *BackgroundTask) BackgroundedMessage(timeoutMs int) string {
	return fmt.Sprintf(
		"Command exceeded its %dms foreground timeout and is now running in background (ID: %s).\nOutput is being written to %s; use Read to inspect it while the command runs. You will be notified when it completes.",
		timeoutMs, t.ID, t.OutputPath,
	)
}

// Summary 是一条给模型看的短摘要，不含 stdout/stderr 正文。
func (t *BackgroundTask) Summary() string {
	t.mu.Lock()
	finished, canceled, outputLimit, code, err := t.finished, t.canceled, t.outputLimit, t.exitCode, t.waitErr
	t.mu.Unlock()

	label := t.Description
	if label == "" {
		label = t.Command
	}
	label = truncateRunes(label, 120)
	switch {
	case canceled:
		// 措辞对齐原版 buildBackgroundTaskSummary：停止统一为 "was stopped"。
		return fmt.Sprintf("Background command %q was stopped", label)
	case outputLimit:
		return fmt.Sprintf("Background command %q failed: output file exceeded 5GB", label)
	case !finished:
		return fmt.Sprintf("Background command %q is still running", label)
	case code == 0 && err == nil:
		return fmt.Sprintf("Background command %q completed with exit code 0", label)
	case code >= 0:
		return fmt.Sprintf("Background command %q failed with exit code %d", label, code)
	default:
		return fmt.Sprintf("Background command %q failed", label)
	}
}

// DrainBackgroundNotifications 取走并格式化指定会话的后台任务终态通知。
//
// sessionID 为空（无头调用/测试）时退化为按工作区匹配，避免把别的
// 工作区任务的完成提示灌进当前请求。
func (m *BackgroundManager) DrainBackgroundNotifications(sessionID, workspace string) []string {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	candidates := make([]*BackgroundTask, 0, len(m.tasks))
	for _, task := range m.tasks {
		if sessionID != "" {
			if task.SessionID == sessionID {
				candidates = append(candidates, task)
			}
			continue
		}
		if task.SessionID == "" && samePath(task.Workspace, workspace) {
			candidates = append(candidates, task)
		}
	}
	m.mu.Unlock()

	var notes []string
	for _, task := range candidates {
		task.mu.Lock()
		if !task.finished || task.notified {
			task.mu.Unlock()
			continue
		}
		task.notified = true
		task.mu.Unlock()

		// 与原版一致：用户中止也走 killed 这一档，并回投 "was stopped" 摘要，
		// 让父会话知道「任务是被停止的」而不是「跑完了」。
		status := "completed"
		if task.canceled {
			status = "killed"
		} else if task.waitErr != nil || task.exitCode != 0 {
			status = "failed"
		}
		// tool-use-id 可省略：让客户端把完成/失败提示挂回发起它的工具卡。
		toolUse := ""
		if task.ToolCallID != "" {
			toolUse = fmt.Sprintf("\n<tool-use-id>%s</tool-use-id>", task.ToolCallID)
		}
		notes = append(notes, fmt.Sprintf(`<task-notification>
<task-id>%s</task-id>%s
<status>%s</status>
<summary>%s</summary>
<output-file>%s</output-file>
</task-notification>`, task.ID, toolUse, status, task.Summary(), task.OutputPath))
	}
	return notes
}

// HasPendingBackgroundNotifications 报告指定会话是否有未投递的完成通知。
// 实现 loop.BackgroundTaskNotifier 的唤醒查询侧；Service 空闲唤醒据此
// 判断「后台 bash 跑完了但没人取」时要不要起合成轮次。
func (m *BackgroundManager) HasPendingBackgroundNotifications(sessionID string) bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, task := range m.tasks {
		if task.SessionID == sessionID {
			task.mu.Lock()
			// 被停止同样是终态，也必须唤醒父会话（原版行为）。
			pending := task.finished && !task.notified
			task.mu.Unlock()
			if pending {
				return true
			}
		}
	}
	return false
}

// Stop 取消一条后台命令；进程组会被整体终止。
func (m *BackgroundManager) Stop(id string) error {
	if m == nil {
		return fmt.Errorf("background execution is not available")
	}
	m.mu.Lock()
	task := m.tasks[id]
	m.mu.Unlock()
	if task == nil {
		return fmt.Errorf("background task %q not found", id)
	}
	task.mu.Lock()
	if task.finished {
		task.mu.Unlock()
		return fmt.Errorf("background task %q has already finished", id)
	}
	task.canceled = true
	cmd := task.cmd
	task.mu.Unlock()
	killBackgroundProcess(cmd)
	return nil
}

// Close 取消所有仍在运行的后台命令，并等待它们收尾。
//
// 只等待有限时间：清理路径不能因为一个忽略 SIGKILL 的进程卡死退出流程。
func (m *BackgroundManager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.closed = true
	tasks := make([]*BackgroundTask, 0, len(m.tasks))
	for _, task := range m.tasks {
		tasks = append(tasks, task)
	}
	m.mu.Unlock()

	for _, task := range tasks {
		task.mu.Lock()
		running := !task.finished
		cmd := task.cmd
		if running {
			task.canceled = true
		}
		task.mu.Unlock()
		if !running {
			continue
		}
		killBackgroundProcess(cmd)
		select {
		case <-task.done:
		case <-time.After(2 * time.Second):
		}
	}
}

func (m *BackgroundManager) pruneLocked() {
	const maxTasks = 100
	if len(m.tasks) < maxTasks {
		return
	}
	var oldest *BackgroundTask
	for _, task := range m.tasks {
		task.mu.Lock()
		finished, notified := task.finished, task.notified
		task.mu.Unlock()
		if !finished || !notified {
			continue
		}
		if oldest == nil || task.StartedAt.Before(oldest.StartedAt) {
			oldest = task
		}
	}
	if oldest != nil {
		delete(m.tasks, oldest.ID)
		// 任务记录被淘汰后文件就再也不会被引用：随记录一起删除，
		// 否则 100 条之后的每次执行都在盘上留一份永久日志。
		if oldest.OutputPath != "" {
			_ = os.Remove(oldest.OutputPath)
		}
	}
}

// createOutputFile 在会话目录下创建一份新的输出文件。
// 前后台命令共用同一布局：<root>/<session>/<id>.log，便于按会话清理与排查。
func (m *BackgroundManager) createOutputFile(sessionID, id string) (string, *os.File, error) {
	taskDir := filepath.Join(m.dir, safeTaskSegment(sessionID))
	if err := os.MkdirAll(taskDir, 0o700); err != nil {
		return "", nil, fmt.Errorf("create background output dir: %w", err)
	}
	path := filepath.Join(taskDir, id+".log")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND|outputNoFollowFlag, 0o600)
	if err != nil {
		return "", nil, fmt.Errorf("create background output file: %w", err)
	}
	return path, f, nil
}

// newTaskID 生成前后台共用的任务/输出文件 ID。
func newTaskID(prefix string) (string, error) {
	var buf [4]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate %s task id: %w", prefix, err)
	}
	return fmt.Sprintf("%s_%d_%s", prefix, time.Now().UnixNano(), hex.EncodeToString(buf[:])), nil
}

func safeTaskSegment(sessionID string) string {
	safe := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			return r
		default:
			return '_'
		}
	}, sessionID)
	if safe == "" || safe == "." || safe == ".." {
		return "default"
	}
	return safe
}

func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return string(runes[:max]) + "…"
}

func samePath(a, b string) bool {
	if a == b {
		return true
	}
	aa, errA := filepath.Abs(a)
	bb, errB := filepath.Abs(b)
	return errA == nil && errB == nil && aa == bb
}
