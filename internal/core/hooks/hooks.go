package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"liyp.cc/cofellow/pkg/shell"
)

// 支持的生命周期与工具事件常量
const (
	EventSessionStart       = "SessionStart"
	EventUserPromptSubmit   = "UserPromptSubmit"
	EventPreToolUse         = "PreToolUse"
	EventPostToolUse        = "PostToolUse"
	EventPostToolUseFailure = "PostToolUseFailure"
	EventStop               = "Stop"
)

// AllEvents 列出所有受支持的 Hook 事件类型
var AllEvents = []string{
	EventPreToolUse,
	EventPostToolUse,
	EventUserPromptSubmit,
	EventStop,
	EventSessionStart,
	EventPostToolUseFailure,
}

// HookDefinition 单个 Hook 配置规则
type HookDefinition struct {
	ID         string `json:"id,omitempty"`
	Event      string `json:"event"`                // 触发事件类型
	Matcher    string `json:"matcher,omitempty"`    // 工具匹配表达式（正则或工具名，如 bash|write）
	Command    string `json:"command"`              // 执行命令或脚本路径
	TimeoutSec int    `json:"timeoutSec,omitempty"` // 超时秒数，默认 10
	Disabled   bool   `json:"disabled,omitempty"`   // 是否停用
}

// HooksConfig 钩子总配置结构
type HooksConfig struct {
	Hooks map[string][]HookDefinition `json:"hooks"`
}

// HookPayload 传给 Hook 进程 stdin 的 JSON 事件载荷
type HookPayload struct {
	Event      string `json:"event"`
	SessionID  string `json:"sessionId"`
	ToolName   string `json:"toolName,omitempty"`
	ToolInput  string `json:"toolInput,omitempty"`
	ToolOutput string `json:"toolOutput,omitempty"`
	Prompt     string `json:"prompt,omitempty"`
	StopReason string `json:"stopReason,omitempty"`
	CWD        string `json:"cwd"`
}

// HookDecision Hook 进程 stdout 输出的决策结构
type HookDecision struct {
	Decision          string         `json:"decision,omitempty"` // "allow" | "ask" | "deny" | "continue"
	Reason            string         `json:"reason,omitempty"`
	UpdatedInput      map[string]any `json:"updatedInput,omitempty"`
	AdditionalContext string         `json:"additionalContext,omitempty"`
}

// DefaultHooksPath 返回全局用户 hooks.json 路径
func DefaultHooksPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".", ".cofellow", "hooks.json")
	}
	return filepath.Join(home, ".cofellow", "hooks.json")
}

// LoadHooks 从指定路径或默认 ~/.cofellow/hooks.json 读取配置
func LoadHooks(path ...string) (*HooksConfig, error) {
	p := DefaultHooksPath()
	if len(path) > 0 && path[0] != "" {
		p = path[0]
	}

	cfg := &HooksConfig{
		Hooks: make(map[string][]HookDefinition),
	}

	data, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, err
	}

	if err := json.Unmarshal(data, cfg); err != nil {
		return cfg, fmt.Errorf("parse hooks config failed: %w", err)
	}
	if cfg.Hooks == nil {
		cfg.Hooks = make(map[string][]HookDefinition)
	}
	return cfg, nil
}

// SaveHooks 原子写入配置到 ~/.cofellow/hooks.json
func SaveHooks(cfg *HooksConfig, path ...string) error {
	p := DefaultHooksPath()
	if len(path) > 0 && path[0] != "" {
		p = path[0]
	}

	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		return err
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}

	tmp := fmt.Sprintf("%s.tmp.%d", p, time.Now().UnixNano())
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// Runner 管理并执行已配置的 Hooks
type Runner struct {
	mu  sync.RWMutex
	cfg *HooksConfig
}

// NewRunner 创建 Runner
func NewRunner(cfg *HooksConfig) *Runner {
	if cfg == nil {
		cfg = &HooksConfig{Hooks: make(map[string][]HookDefinition)}
	}
	return &Runner{cfg: cfg}
}

// UpdateConfig 热更新 Hooks 配置
func (r *Runner) UpdateConfig(cfg *HooksConfig) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if cfg == nil {
		cfg = &HooksConfig{Hooks: make(map[string][]HookDefinition)}
	}
	r.cfg = cfg
}

// Run 执行对应事件匹配的所有活跃 Hooks
func (r *Runner) Run(ctx context.Context, event string, payload HookPayload) (*HookDecision, error) {
	r.mu.RLock()
	hooks := r.cfg.Hooks[event]
	r.mu.RUnlock()

	if len(hooks) == 0 {
		return nil, nil
	}

	payload.Event = event
	var mergedDecision *HookDecision

	for _, h := range hooks {
		if h.Disabled || strings.TrimSpace(h.Command) == "" {
			continue
		}

		// 匹配工具名 (如果配置了 Matcher)
		if payload.ToolName != "" && strings.TrimSpace(h.Matcher) != "" {
			if !matchesTool(payload.ToolName, h.Matcher) {
				continue
			}
		}

		dec, err := r.executeHook(ctx, h, payload)
		if err != nil {
			// spec 7.2: PreToolUse 错误按 deny 处理；其他事件记录 warning 并 fail-open
			if event == EventPreToolUse {
				return &HookDecision{
					Decision: "deny",
					Reason:   fmt.Sprintf("hook %q failed: %v", h.Command, err),
				}, nil
			}
			continue
		}

		if dec != nil {
			if mergedDecision == nil {
				mergedDecision = dec
			} else {
				// 优先收紧策略：任意一个 deny 即 deny
				if dec.Decision == "deny" {
					mergedDecision.Decision = "deny"
					mergedDecision.Reason = dec.Reason
				}
				if dec.AdditionalContext != "" {
					mergedDecision.AdditionalContext += "\n" + dec.AdditionalContext
				}
				if dec.UpdatedInput != nil {
					mergedDecision.UpdatedInput = dec.UpdatedInput
				}
			}
			if mergedDecision.Decision == "deny" && event == EventPreToolUse {
				return mergedDecision, nil
			}
		}
	}

	return mergedDecision, nil
}

func (r *Runner) executeHook(ctx context.Context, h HookDefinition, payload HookPayload) (*HookDecision, error) {
	timeout := 10 * time.Second
	if h.TimeoutSec > 0 {
		timeout = time.Duration(h.TimeoutSec) * time.Second
	}

	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmdStr := os.ExpandEnv(h.Command)
	// Hook 脚本按 sh 语义编写（POSIX）。Windows 上没有 sh，只有 Git Bash 能跑；
	// 未安装时明确报错，而不是让 exec 抛 "executable file not found"——
	// 后者会被当成 Hook 崩了，用户不知道该装什么。
	shSpec, ok := shell.ResolvePOSIX()
	if !ok {
		return nil, errors.New("hooks need a POSIX shell; install Git Bash for Windows " +
			"(https://git-scm.com/download/win) to run command hooks")
	}
	// shSpec.CmdContext 已标记「无控制台窗口」：桌面端（Windows 上
	// -H=windowsgui）没有控制台，否则每个生命周期钩子都会闪一个黑窗。
	cmd := shSpec.CmdContext(execCtx, cmdStr)
	if payload.CWD != "" {
		cmd.Dir = payload.CWD
	}

	// 注入环境变量。
	// Windows 上先清洗宿主环境：从 Git Bash / WSL 启动时会带着
	// SHELL=/usr/bin/bash 与 /c/... 形式的 PATH，Hook 子进程会找不到 sh 与工具。
	cmd.Env = append(shell.SanitizeEnv(os.Environ()),
		"ZCODE_TOOL_NAME="+payload.ToolName,
		"ZCODE_SESSION_ID="+payload.SessionID,
		"ZCODE_CWD="+payload.CWD,
		"ZCODE_EVENT="+payload.Event,
	)

	inputBytes, _ := json.Marshal(payload)
	cmd.Stdin = bytes.NewReader(inputBytes)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err != nil {
		// 如果命令输出了有效 JSON decision，优先以 JSON 为准
		var dec HookDecision
		if jsonErr := json.Unmarshal(stdout.Bytes(), &dec); jsonErr == nil && dec.Decision != "" {
			return &dec, nil
		}
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}

	outTrimmed := bytes.TrimSpace(stdout.Bytes())
	if len(outTrimmed) == 0 {
		return nil, nil
	}

	var dec HookDecision
	if err := json.Unmarshal(outTrimmed, &dec); err == nil {
		return &dec, nil
	}
	return nil, nil
}

func matchesTool(toolName, matcher string) bool {
	matcher = strings.TrimSpace(matcher)
	if matcher == "" || matcher == "*" {
		return true
	}
	// 支持正则或 | 分隔
	re, err := regexp.Compile("^(?:" + matcher + ")$")
	if err != nil {
		return toolName == matcher
	}
	return re.MatchString(toolName)
}
