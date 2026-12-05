package bash

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"time"

	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/pkg/shell"
)

type BashTool struct {
	WorkDir string
	// Background 是所有 BashTool 副本共享的后台任务管理器。
	// nil 表示宿主没有装配后台执行能力（无头测试/旧调用路径），
	// 此时 run_in_background 会显式失败而不是悄悄退回前台。
	Background *BackgroundManager
}

// SetWorkspaceRoot 绑定命令执行目录；切换项目/恢复会话时由 Runtime 调用。
func (t *BashTool) SetWorkspaceRoot(root string) { t.WorkDir = root }

// CloneWithRoot 产出绑定指定根的独立副本。
// 后台管理器必须共享：同一个进程里的会话要能按会话 ID 取走自己的通知。
func (t *BashTool) CloneWithRoot(root string) any {
	return &BashTool{WorkDir: root, Background: t.Background}
}

type BashInput struct {
	Command string `json:"command"`
	Timeout int    `json:"timeout,omitempty"` // 毫秒数
	// RunInBackground 为 true 时立即返回任务 ID 与输出文件路径，
	// 进程脱离当前轮次继续运行，退出后向下一次模型请求注入一条短通知。
	RunInBackground bool `json:"run_in_background,omitempty"`
	// Description 是给用户看的一句话说明（原版 ZCode 新增字段）。
	// 它不参与执行，只用于工具卡摘要；模型没给时 UI 回退显示命令本身。
	Description string `json:"description,omitempty"`
}

// bashDescriptionFieldPrompt 与原版 ZCode 的 Bash description 参数说明对齐：
// 主动语态、5–10 个词、不要复述命令/flags/路径，因为用户通常只看到这句话。
const bashDescriptionFieldPrompt = "Clear, concise description of what this command does in active voice (5-10 words). " +
	"Never use words like \"complex\" or \"risk\". Do not echo the command's text, its flags, or file paths - " +
	"the user reads this description, often without seeing the command. " +
	"Examples: \"Show working tree status\", \"Install package dependencies\", " +
	"\"Find and delete all .tmp files recursively\"."

func (t *BashTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           "bash",
		Category:       "终端执行",
		DisplayTitle:   "bash",
		Icon:           "terminal",
		Description:    "在当前工作区环境中执行 Bash/Shell 命令，返回标准输出与错误信息。",
		ReadOnly:       false,
		Destructive:    false,
		ConcurrentSafe: false,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"command":     map[string]interface{}{"type": "string", "description": "要执行的 shell 命令行"},
				"description": map[string]interface{}{"type": "string", "description": bashDescriptionFieldPrompt},
				"timeout": map[string]interface{}{
					"type": "integer",
					// 文案里的上限与 Bash 实际策略保持一致（前台等待预算；后台提交后失效）。
					"description": "Foreground wait budget in milliseconds, default 120000, max 600000 for a foreground command. " +
						"Ignored once the command is committed to the background.",
				},
				"run_in_background": map[string]interface{}{
					"type": "boolean",
					"description": "Runs the command in the background: returns a task ID and an output file path immediately, " +
						"and you are notified when it exits. Use Read on the output file to inspect progress. " +
						"The timeout field is ignored for background commands.",
				},
			},
			"required": []string{"command"},
		},
	}
}

func (t *BashTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var input BashInput
	if err := json.Unmarshal(rawInput, &input); err != nil {
		return "", fmt.Errorf("invalid bash input: %w", err)
	}
	if input.Command == "" {
		return "", fmt.Errorf("command cannot be empty")
	}

	safety, reason := AnalyzeCommandSafety(input.Command)
	if safety == SafetyStrictDeny {
		return "", fmt.Errorf("command execution rejected: %s", reason)
	}

	// 后台命令不占用前台 timeout：进程启动成功后立即返回，退出时由
	// BackgroundManager 把短通知注入该会话的下一次模型请求。
	if input.RunInBackground {
		task, err := t.Background.Start(ctx, input.Command, input.Description, t.WorkDir)
		if err != nil {
			return "", err
		}
		return task.StartupMessage(), nil
	}

	// 前台等待固定时长的长 sleep 会占住整个 turn：等条件用后台 until 循环，
	// 等已启动的命令用 run_in_background。后台命令不受此限制。
	if t.Background != nil {
		if err := checkForegroundSleep(input.Command); err != nil {
			return "", err
		}
	}

	timeoutMs := clampForegroundTimeout(input.Timeout)

	execCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMs)*time.Millisecond)
	defer cancel()

	// 前台输出也落盘：stdout/stderr 直接写文件，父进程不持有完整输出，
	// 命令结束后只回读有界头部，完整内容永远可以通过文件路径取回。
	// 这条路径自己管理 timeout：到点后可把仍在运行的进程移交给后台，
	// 因此不能使用会自动杀进程的 exec.CommandContext。
	// 宿主未注入 BackgroundManager 时退回内存缓冲（测试/无头路径），保持旧行为。
	if t.Background != nil {
		// shell.NewCommand 已给子进程标记「无控制台窗口」，
		// 否则 Windows 上每次命令都会闪一个黑窗。
		cmd := shell.NewCommand(input.Command)
		if t.WorkDir != "" {
			cmd.Dir = t.WorkDir
		}
		return t.runForeground(ctx, cmd, timeoutMs, input.Command, input.Description)
	}

	cmd := shell.NewCommandContext(execCtx, input.Command)
	if t.WorkDir != "" {
		cmd.Dir = t.WorkDir
	}

	var stdoutBuf, stderrBuf bytes.Buffer
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf

	start := time.Now()
	err := cmd.Run()
	duration := time.Since(start)

	output := stdoutBuf.String()
	if stderrBuf.Len() > 0 {
		if output != "" {
			output += "\n"
		}
		output += "[STDERR]\n" + stderrBuf.String()
	}

	if err != nil {
		if execCtx.Err() == context.DeadlineExceeded {
			return output, fmt.Errorf("command timed out after %dms", timeoutMs)
		}
		return output, fmt.Errorf("command failed with error: %w (duration: %v)", err, duration)
	}

	return output, nil
}
