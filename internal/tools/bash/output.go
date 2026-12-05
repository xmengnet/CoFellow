package bash

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"liyp.cc/cofellow/internal/logging"
	"liyp.cc/cofellow/internal/tools"
)

// Bash 输出文件的公共约束。
//
// 前后台命令都把 stdout/stderr 直接写进同一个文件：父进程不持有内存缓冲，
// 因此输出量不受进程内存限制；回读时只取有界头部，完整内容留在文件里。
const (
	// inlineOutputBytes 是最终结果最多回读的头部字节数。
	// 对齐原版 ZCode 的 30000 bytes 头部摘要；更大的文件只回头部与路径。
	inlineOutputBytes = 30 * 1024
	// contextInlineBytes 超过后调度器必然裁剪正文，需要在结果末尾补文件路径。
	contextInlineBytes = tools.ToolOutputCapBytes
	// maxOutputFileBytes 是单个输出文件的软上限（严格大于才终止）。
	maxOutputFileBytes = int64(5 << 30)
	// outputCheckInterval 是文件大小检查周期。
	outputCheckInterval = 5 * time.Second
)

// runForeground 执行一条前台命令：输出直写文件，结束后有界回读。
//
// 超时不再直接杀死进程：可转后台的命令会把正在运行的进程连同输出文件
// 一起移交给 BackgroundManager，立即返回「已在后台继续」；`sleep` 开头
// 的命令、输出已超限或父轮次已取消时仍按原路径终止并返回错误。
func (t *BashTool) runForeground(parentCtx context.Context, cmd *exec.Cmd, timeoutMs int, command, description string) (string, error) {
	id, err := newTaskID("fg")
	if err != nil {
		return "", err
	}
	path, f, err := t.Background.createOutputFile(tools.SessionFromContext(parentCtx), id)
	if err != nil {
		return "", err
	}
	// 运行期间 UI 按工具调用 ID 读这份文件的尾部做实时预览；命令结束
	// （含转后台）后注销，避免面板继续读一个已经结算的文件。
	defer registerForegroundPreview(tools.CallIDFromContext(parentCtx), path)()

	cmd.Stdout = f
	cmd.Stderr = f
	// 前台也放进独立进程组：watchdog 超限或取消时能终止整棵树。
	configureBackgroundProcess(cmd)

	start := time.Now()
	if err := cmd.Start(); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return "", fmt.Errorf("start command: %w", err)
	}
	// 子进程已拿到自己的 fd，父进程这份立刻关闭。
	_ = f.Close()

	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()

	done := make(chan struct{})
	var limitHit atomic.Bool
	go watchOutputFile(path, cmd, done, outputCheckInterval, maxOutputFileBytes, func() {
		limitHit.Store(true)
	})

	timer := time.NewTimer(time.Duration(timeoutMs) * time.Millisecond)
	defer timer.Stop()

	select {
	case waitErr := <-waitCh:
		close(done)
		return settleForeground(path, start, waitErr, limitHit.Load(), false, timeoutMs)

	case <-timer.C:
		// 进程恰好与超时同时退出：能拿到终态就按前台完成结算，不转后台。
		select {
		case waitErr := <-waitCh:
			close(done)
			return settleForeground(path, start, waitErr, limitHit.Load(), false, timeoutMs)
		default:
		}

		// 父轮次已取消、输出已超限，或命令不适合转后台：沿用终止路径。
		if parentCtx.Err() != nil || limitHit.Load() || !timeoutAutoBackgroundEligible(command) {
			killBackgroundProcess(cmd)
			waitErr := <-waitCh
			close(done)
			return settleForeground(path, start, waitErr, limitHit.Load(), parentCtx.Err() == nil, timeoutMs)
		}

		// 决策已定：停掉前台 watchdog，避免它在移交瞬间杀掉进程。
		// 接管失败时下面自己终止进程；接管成功后由 manager 重新起 watchdog。
		close(done)

		task, adoptErr := t.Background.Adopt(parentCtx, AdoptOptions{
			ID:          id,
			Cmd:         cmd,
			OutputPath:  path,
			Command:     command,
			Description: description,
			WorkDir:     cmd.Dir,
			StartedAt:   start,
			Wait:        waitCh,
		})
		if adoptErr != nil {
			// 接管失败必须自己收尾，不能留下无人持有的进程。
			killBackgroundProcess(cmd)
			waitErr := <-waitCh
			return settleForeground(path, start, waitErr, limitHit.Load(), true, timeoutMs)
		}

		bgLog.Info("tool.bash.process.backgrounded", "Foreground command promoted to background", logging.Fields{
			SessionID:  tools.SessionFromContext(parentCtx),
			ToolCallID: tools.CallIDFromContext(parentCtx),
			Status:     "running",
			Context: map[string]any{
				"pid":       task.PID,
				"timeoutMs": timeoutMs,
			},
		})
		return task.BackgroundedMessage(timeoutMs), nil

	case <-parentCtx.Done():
		killBackgroundProcess(cmd)
		waitErr := <-waitCh
		close(done)
		return settleForeground(path, start, waitErr, limitHit.Load(), false, timeoutMs)
	}
}

// settleForeground 读取输出并分类终态。
func settleForeground(path string, start time.Time, waitErr error, limitHit, timedOut bool, timeoutMs int) (string, error) {
	output, readErr := readForegroundOutput(path, limitHit)
	if readErr != nil {
		output += fmt.Sprintf("\n[读取输出文件失败: %v；完整输出见 %s]", readErr, path)
	}
	// 非零退出却没有任何输出：磁盘写满会让 write 失败而进程照常退出，
	// 此时空输出会误导模型以为命令「什么都没打印」。exit 137 是被杀，
	// 空输出符合预期，不做干扰性诊断。
	if readErr == nil && strings.TrimSpace(output) == "" {
		if code, ok := foregroundExitCode(waitErr); ok && code != 0 && code != 137 {
			output = outputLossDiagnostic(filepath.Dir(path))
		}
	}
	if limitHit {
		return output, fmt.Errorf("Command killed: output file exceeded 5GB")
	}
	if timedOut {
		return output, fmt.Errorf("command timed out after %dms", timeoutMs)
	}
	if waitErr != nil {
		return output, fmt.Errorf("command failed with error: %w (duration: %v)", waitErr, time.Since(start))
	}
	return output, nil
}

// foregroundExitCode 取出进程退出码；非进程退出（启动失败、被信号以外的
// 等待错误）返回 false。
func foregroundExitCode(waitErr error) (int, bool) {
	var exitErr *exec.ExitError
	if errors.As(waitErr, &exitErr) {
		return exitErr.ExitCode(), true
	}
	return 0, false
}

// timeoutAutoBackgroundEligible 报告超时后是否允许把命令转后台。
//
// 与原版 ZCode 对齐：首个原始 token 为 sleep 的命令不转后台——这条命令
// 本身就在等待，转后台只会让轮次空等一个不会产生结果的任务。
func timeoutAutoBackgroundEligible(command string) bool {
	fields := strings.Fields(command)
	return len(fields) > 0 && fields[0] != "sleep"
}

// readForegroundOutput 回读前台命令的输出。
//
// 返回策略：
//   - <= 8KB：完整返回并删除文件（正文已经全部在结果里，避免堆积）；
//   - 8KB~30KB：完整返回并附文件路径（调度器会裁剪正文，路径必须在结果末尾）；
//   - >30KB：返回头尾各一段与完整路径，中间标注省略量，文件保留；
//   - discardFile=true（输出超限被杀）：返回头尾并删除超限文件。
func readForegroundOutput(path string, discardFile bool) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	size := info.Size()

	if size <= inlineOutputBytes {
		data, err := io.ReadAll(f)
		if err != nil {
			return "", err
		}
		if discardFile {
			_ = os.Remove(path)
			return string(data) + outputLimitNote(size), nil
		}
		if size <= contextInlineBytes {
			// 完整正文已经进入结果：删除冗余文件，避免每次命令都留一份日志。
			_ = os.Remove(path)
			return string(data), nil
		}
		return string(data) + outputFileNote(size, path), nil
	}

	// 头尾都保留：头说明结果从哪开始，尾通常是报错与最终结论。
	headBudget := inlineOutputBytes * 6 / 10
	tailBudget := inlineOutputBytes - headBudget
	head := make([]byte, headBudget)
	n, readErr := f.ReadAt(head, 0)
	if readErr != nil && readErr != io.EOF {
		return "", readErr
	}
	head = trimPartialRune(head[:n])

	tail := make([]byte, tailBudget)
	tailStart := size - int64(tailBudget)
	m, readErr := f.ReadAt(tail, tailStart)
	if readErr != nil && readErr != io.EOF {
		return "", readErr
	}
	tail = trimLeadingPartialRune(tail[:m])

	omitted := size - int64(len(head)) - int64(len(tail))
	if omitted < 0 {
		omitted = 0
	}
	body := string(head) +
		fmt.Sprintf("\n\n… [中间约 %d 字节未显示] …\n\n", omitted) +
		string(tail)

	if discardFile {
		_ = os.Remove(path)
		return body + outputLimitNote(size), nil
	}
	return body + outputFileNote(size, path), nil
}

// ReadOutputTail 读取输出文件末尾至多 limit 字节，供后台任务查看面板使用。
//
// 只读尾部而不是整个文件：后台命令的输出可能有几 GB，界面每次刷新
// 都全量读取会既慢又占内存。返回值 size 是文件总大小，
// truncated 表示前部内容被省略（面板据此显示「只显示最近部分」）。
func ReadOutputTail(path string, limit int64) (text string, size int64, truncated bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, false, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return "", 0, false, err
	}
	size = info.Size()
	if size <= limit {
		data, err := io.ReadAll(f)
		if err != nil {
			return "", size, false, err
		}
		return string(data), size, false, nil
	}

	buf := make([]byte, limit)
	n, err := f.ReadAt(buf, size-limit)
	if err != nil && err != io.EOF {
		return "", size, false, err
	}
	return string(trimLeadingPartialRune(buf[:n])), size, true, nil
}

// outputFileNote 是「正文被截断、完整内容在文件里」的尾部说明。
// 放在结果最后，调度器保留尾部时不会把它裁掉。
func outputFileNote(size int64, path string) string {
	return fmt.Sprintf(
		"\n\n… [输出共 %d 字节，已超出上下文上限；完整输出见 %s] …\n",
		size, path,
	)
}

// outputLimitNote 是输出超过 5GB 被终止时的尾部说明。
// 此时文件会被删除，不能再让模型去读一个不存在的路径。
func outputLimitNote(size int64) string {
	return fmt.Sprintf(
		"\n\n… [输出共 %d 字节，超过 5GB 上限，进程已终止；输出文件已删除] …\n",
		size,
	)
}

// trimPartialRune 去掉头部按字节切分后残留的半个 UTF-8 字符。
func trimPartialRune(b []byte) []byte {
	for i := 0; i < utf8.UTFMax && len(b) > 0 && !utf8.Valid(b); i++ {
		b = b[:len(b)-1]
	}
	return b
}

// trimLeadingPartialRune 去掉尾部窗口从字符中间开始时残留的半个 UTF-8 字符。
func trimLeadingPartialRune(b []byte) []byte {
	for i := 0; i < utf8.UTFMax && len(b) > 0; i++ {
		if utf8.RuneStart(b[0]) && utf8.Valid(b) {
			return b
		}
		b = b[1:]
	}
	return b
}

// watchOutputFile 每 interval 检查一次输出文件大小；严格超过 limit 时
// 回调 onLimit 并终止整棵进程树。
//
// done 关闭表示命令已经结束，watchdog 不再动作。检查失败（文件被删除、
// 权限问题）不伪判超限，直接等下一个周期。
func watchOutputFile(path string, cmd *exec.Cmd, done <-chan struct{}, interval time.Duration, limit int64, onLimit func()) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			info, err := os.Stat(path)
			if err != nil {
				continue
			}
			if info.Size() > limit {
				onLimit()
				killBackgroundProcess(cmd)
				return
			}
		}
	}
}
