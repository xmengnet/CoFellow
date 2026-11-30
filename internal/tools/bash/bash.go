package bash

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"time"
	"zcode-go/internal/tools"
)

type BashTool struct {
	WorkDir string
}

// SetWorkspaceRoot 绑定命令执行目录；切换项目/恢复会话时由 Runtime 调用。
func (t *BashTool) SetWorkspaceRoot(root string) { t.WorkDir = root }

// CloneWithRoot 产出绑定指定根的独立副本。
func (t *BashTool) CloneWithRoot(root string) any { return &BashTool{WorkDir: root} }

type BashInput struct {
	Command string `json:"command"`
	Timeout int    `json:"timeout,omitempty"` // 毫秒数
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
				"timeout":     map[string]interface{}{"type": "integer", "description": "执行超时时间 (毫秒)，默认 60000"},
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

	timeoutMs := input.Timeout
	if timeoutMs <= 0 {
		timeoutMs = 60000
	}

	execCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMs)*time.Millisecond)
	defer cancel()

	cmd := exec.CommandContext(execCtx, "bash", "-c", input.Command)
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
