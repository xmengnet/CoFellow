package bash

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"zcode-go/internal/logging"
	"zcode-go/internal/tools"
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

	mu         sync.Mutex
	cmd        *exec.Cmd
	finished   bool
	canceled   bool
	exitCode   int
	waitErr    error
	notified   bool
	finishedAt time.Time

	done chan struct{}
}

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

// NewBackgroundManager 创建后台任务管理器；dir 是所有输出文件的根目录。
func NewBackgroundManager(dir string) *BackgroundManager {
	return &BackgroundManager{dir: dir, tasks: make(map[string]*BackgroundTask)}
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
	id, err := newBackgroundID()
	if err != nil {
		return nil, err
	}

	taskDir := filepath.Join(m.dir, safeTaskSegment(sessionID))
	if err := os.MkdirAll(taskDir, 0o700); err != nil {
		return nil, fmt.Errorf("create background output dir: %w", err)
	}
	outputPath := filepath.Join(taskDir, id+".log")
	f, err := os.OpenFile(outputPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create background output file: %w", err)
	}

	cmd := exec.Command("bash", "-c", command)
	cmd.Dir = workDir
	cmd.Stdout = f
	cmd.Stderr = f
	configureBackgroundProcess(cmd)

	if err := cmd.Start(); err != nil {
		_ = f.Close()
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
		cmd:         cmd,
		done:        make(chan struct{}),
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		killBackgroundProcess(cmd)
		return nil, fmt.Errorf("background execution is shutting down")
	}
	m.tasks[id] = task
	m.mu.Unlock()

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
		if !task.wasCanceled() && task.SessionID != "" {
			m.mu.Lock()
			wake := m.onTaskFinished
			m.mu.Unlock()
			if wake != nil {
				wake(task.SessionID)
			}
		}
	}()
	return task, nil
}

// wasCanceled 报告任务是否被用户取消（wait 结算后读取）。
func (t *BackgroundTask) wasCanceled() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.canceled
}

// wait 在进程退出后结算状态；不等待后代进程，也不依赖调用方 ctx。
func (t *BackgroundTask) wait() {
	err := t.cmd.Wait()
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
	t.mu.Unlock()

	status := "completed"
	if canceled {
		status = "cancelled"
	} else if err != nil {
		status = "failed"
	}
	bgLog.Info("tool.bash.process.exited", "Background command exited", logging.Fields{
		SessionID: t.SessionID,
		Status:    status,
		Duration:  time.Since(t.StartedAt),
		Context: map[string]any{
			"pid":      t.PID,
			"exitCode": code,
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

// Summary 是一条给模型看的短摘要，不含 stdout/stderr 正文。
func (t *BackgroundTask) Summary() string {
	t.mu.Lock()
	finished, canceled, code, err := t.finished, t.canceled, t.exitCode, t.waitErr
	t.mu.Unlock()

	label := t.Description
	if label == "" {
		label = t.Command
	}
	label = truncateRunes(label, 120)
	switch {
	case canceled:
		return fmt.Sprintf("Background command %q was cancelled", label)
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

		status := "completed"
		if task.canceled {
			status = "cancelled"
		} else if task.waitErr != nil || task.exitCode != 0 {
			status = "failed"
		}
		notes = append(notes, fmt.Sprintf(`<task-notification>
<task-id>%s</task-id>
<status>%s</status>
<summary>%s</summary>
<output-file>%s</output-file>
</task-notification>`, task.ID, status, task.Summary(), task.OutputPath))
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
			pending := task.finished && !task.canceled && !task.notified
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
	}
}

func newBackgroundID() (string, error) {
	var buf [4]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate background task id: %w", err)
	}
	return fmt.Sprintf("bg_%d_%s", time.Now().UnixNano(), hex.EncodeToString(buf[:])), nil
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
