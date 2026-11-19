package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"zcode-go/internal/automation"
	"zcode-go/internal/core/loop"
	"zcode-go/internal/core/permission"
	"zcode-go/internal/core/types"
	"zcode-go/internal/session"
)

// runAutomationTask 是注入 automation.Scheduler 的 TaskRunner。
// 每次执行使用独立的 TurnLoop，避免与 UI 轮次抢 turnMu；会话按 Automation.SessionID 复用。
func (r *Runtime) runAutomationTask(ctx context.Context, a *automation.Automation) (string, error) {
	if a == nil {
		return "", fmt.Errorf("automation is nil")
	}
	sess, err := r.sessionForAutomation(a)
	if err != nil {
		return "", err
	}
	output, err := r.executeDetachedTurn(ctx, sess, a.Prompt, a.PermissionMode)
	if err != nil {
		return "", err
	}
	return truncateDetachedOutput(output), nil
}

// sessionForAutomation 复用任务自己的会话；首次执行时创建并回写 SessionID。
func (r *Runtime) sessionForAutomation(a *automation.Automation) (*session.Session, error) {
	if r.SessStore == nil {
		return nil, fmt.Errorf("session store is not initialized")
	}
	if a.SessionID != "" {
		if sess, err := r.SessStore.LoadSession(a.SessionID); err == nil {
			return sess, nil
		}
	}

	title := strings.TrimSpace(a.Title)
	if title == "" {
		title = "自动化任务"
	}
	sess, err := r.SessStore.CreateSessionWithProject(r.workspacePath, "自动化 · "+title, "", "")
	if err != nil {
		return nil, fmt.Errorf("failed to create automation session: %w", err)
	}
	a.SessionID = sess.ID
	if r.Scheduler != nil && r.Scheduler.Store() != nil {
		_ = r.Scheduler.Store().Update(a)
	}
	return sess, nil
}

// RunNextOffPeak 消费队首闲时任务。UI/CLI 在系统空闲或用户点击「运行下一个」时调用。
// 任务使用独立会话执行，结果写回 OffPeakTask 并落盘。
func (r *Runtime) RunNextOffPeak(ctx context.Context) (*automation.OffPeakTask, error) {
	if r.OffPeakQueue == nil {
		return nil, fmt.Errorf("offpeak queue is not initialized")
	}
	return r.OffPeakQueue.RunNext(ctx, func(ctx context.Context, prompt string) (string, error) {
		if r.SessStore == nil {
			return "", fmt.Errorf("session store is not initialized")
		}
		sess, err := r.SessStore.CreateSessionWithProject(r.workspacePath, "闲时任务", "", "")
		if err != nil {
			return "", err
		}
		return r.executeDetachedTurn(ctx, sess, prompt, "")
	})
}

// executeDetachedTurn 在独立 TurnLoop 中执行一轮并持久化会话。
func (r *Runtime) executeDetachedTurn(ctx context.Context, sess *session.Session, prompt, mode string) (string, error) {
	if r.Registry == nil || r.ModelClient == nil {
		return "", fmt.Errorf("runtime is not initialized")
	}
	detached := loop.NewTurnLoop(r.Registry, r.ModelClient, loop.TurnLoopOptions{
		MaxSteps:      maxStepsOf(r.Config),
		BudgetOpts:    deriveBudgetOptions(r.Config),
		Retriever:     r.Retriever,
		Extractor:     r.Extractor,
		WorkspacePath: r.workspacePath,
		SkillsPrompt:  r.skillPrompt(),
		// 定时/闲时任务同样是用户发起的 Agent 轮次，必须带上个性化指令；
		// 以前在 detached 循环里漏传 SystemPrompt，这类任务完全不遵循用户偏好。
		SystemPrompt: r.currentSystemPrompt(),
		Permission:   r.detachedPermission(mode),
	})
	if r.Config != nil {
		detached.SetModelInfo(r.Config.Selection.ProviderID, r.Config.Selection.ModelID)
	}

	history, err := detached.ExecuteTurn(ctx, prompt, sess.Messages)

	// 自动化轮次同样消耗 token，必须计入使用统计；否则「总计 Tokens」长期偏低。
	status := types.TurnUsageCompleted
	if err != nil {
		status = types.TurnUsageError
		if errors.Is(err, context.Canceled) {
			status = types.TurnUsageCancelled
		}
	}
	if err == nil {
		sess.Messages = history
	}
	if r.SessStore != nil {
		_ = r.SessStore.SaveSession(sess)
		_ = r.SessStore.RecordTurnUsage(sess.ID, detached.LastTurnDetail(status))
	}
	if err != nil {
		return "", err
	}
	return lastAssistantText(history), nil
}

// detachedPermission 为 unattended 执行构造独立权限服务。
// 没有 Broker 时 Ask 会被 loop 降级为 Deny，因此自动化任务应显式使用 yolo 才能跑危险命令。
func (r *Runtime) detachedPermission(mode string) permission.Checker {
	opts := permission.Options{Mode: permission.ParseMode(mode)}
	if r.Config != nil {
		cfg := r.Config.Permission
		opts.Allow = toPermissionRules(cfg.Allow)
		opts.Ask = toPermissionRules(cfg.Ask)
		opts.Deny = toPermissionRules(cfg.Deny)
		opts.DisallowedTools = cfg.DisallowedTools
		if strings.TrimSpace(mode) == "" {
			opts.Mode = permission.ParseMode(cfg.Mode)
		}
	}
	return permission.NewService(opts, toolRiskLevel)
}

func (r *Runtime) skillPrompt() string {
	if r.SkillReg == nil {
		return ""
	}
	return r.SkillReg.FormatSkillsPrompt()
}

func lastAssistantText(history []types.ModelMessage) string {
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Role == types.RoleAssistant && strings.TrimSpace(history[i].Content.Text) != "" {
			return history[i].Content.Text
		}
	}
	return ""
}

func truncateDetachedOutput(s string) string {
	const maxBytes = 64 * 1024
	if len(s) <= maxBytes {
		return s
	}
	return s[:maxBytes] + "\n\n[... output truncated ...]"
}
