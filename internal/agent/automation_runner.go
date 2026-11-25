package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	agentsession "zcode-go/internal/agent/session"
	"zcode-go/internal/automation"
	"zcode-go/internal/core/loop"
	"zcode-go/internal/core/permission"
	"zcode-go/internal/core/types"
	"zcode-go/internal/session"
	"zcode-go/internal/tools"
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

// sessionForAutomation 决定 unattended 执行写进哪个会话（§4.1.1 三级回退）。
//
// 顺序：
//  1. 任务自己的执行会话（a.SessionID）——多次触发复用同一会话，
//     「每天跑一次」的历史才连续；
//  2. 创建它的会话（a.OriginSessionID）——仅当执行会话还不存在时采用；
//  3. 该 workspace 最近活跃会话（排除归档）——用户可能已删掉原会话；
//  4. 新建会话。
//
// 回投到用户会话是产品规则（结果不能出现在陌生的「自动化 · xxx」里），
// 但只发生一次：采用后即记为执行会话，之后继续往同一处追加。
func (r *Runtime) sessionForAutomation(a *automation.Automation) (*session.Session, error) {
	if r.SessStore == nil {
		return nil, fmt.Errorf("session store is not initialized")
	}
	if a.SessionID != "" {
		if sess, err := r.SessStore.LoadSession(a.SessionID); err == nil {
			return sess, nil
		}
	}

	if a.OriginSessionID != "" {
		if sess, err := r.SessStore.LoadSession(a.OriginSessionID); err == nil && !sess.Archived {
			a.SessionID = sess.ID
			r.persistAutomationBinding(a)
			return sess, nil
		}
	}

	if sess := r.mostRecentSessionForWorkspace(); sess != nil {
		a.SessionID = sess.ID
		r.persistAutomationBinding(a)
		return sess, nil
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
	r.persistAutomationBinding(a)
	return sess, nil
}

// mostRecentSessionForWorkspace 返回当前 workspace 最近更新且未归档的会话。
//
// ListSessions 已按 UpdatedAt 倒序，取第一条未归档且工作区匹配的即可。
// 没有可用会话时返回 nil，由调用方新建。
func (r *Runtime) mostRecentSessionForWorkspace() *session.Session {
	list, err := r.SessStore.ListSessions()
	if err != nil {
		return nil
	}
	for _, meta := range list {
		if meta.Archived {
			continue
		}
		// 工作区必须匹配：把结果写进另一个项目的对话是明确的错误。
		if meta.WorkspacePath != "" && r.workspacePath != "" && meta.WorkspacePath != r.workspacePath {
			continue
		}
		if sess, err := r.SessStore.LoadSession(meta.ID); err == nil {
			return sess
		}
	}
	return nil
}

// persistAutomationBinding 把执行会话绑定写回任务定义。
// 写盘失败不阻断执行：绑定只是「下次复用哪个会话」的优化，丢了会重新走回退。
func (r *Runtime) persistAutomationBinding(a *automation.Automation) {
	if r.Scheduler == nil || r.Scheduler.Store() == nil {
		return
	}
	_ = r.Scheduler.Store().Update(a)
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
		Summarizer:    newModelSummarizer(r.ModelClient),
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

	// 会话身份进工具 ctx：定时任务执行期间若再调 CronCreate，
	// 归属仍应指向它所在的会话，而不是丢失成「无归属」。
	// 这同时也让权限层按该会话隔离授权（Request.SessionID）。
	runCtx := tools.ContextWithSession(ctx, sess.ID)

	// 模型读投影（压缩后 = summary + 保留段），transcript 仍是完整历史。
	_, err := detached.ExecuteTurn(runCtx, prompt, session.ProjectActiveContext(sess))

	// 自动化轮次同样消耗 token，必须计入使用统计；否则「总计 Tokens」长期偏低。
	// 状态判定与 seat 的 TurnOutcome.Interrupted 保持一致：loop 把 ctx 取消包成
	// ErrInterrupted（errors.Is(context.Canceled) 仍成立），这里多判一次
	// isInterruptErr，避免超时停止被记成普通 error。
	status := types.TurnUsageCompleted
	if err != nil {
		status = types.TurnUsageError
		if errors.Is(err, context.Canceled) || agentsession.IsInterruptError(err) {
			status = types.TurnUsageCancelled
		}
	}
	if err == nil {
		// 只把本轮新产生的消息追加进 transcript；history 可能已被预算裁剪，
		// 用它整体覆盖会永久丢掉被压缩的原始对话（方案 B）。
		sess.Messages = append(append([]types.ModelMessage(nil), sess.Messages...), detached.TurnAddedMessages()...)
	}
	if r.SessStore != nil {
		_ = r.SessStore.SaveSession(sess)
		detail := detached.LastTurnDetail(status)
		// 定时任务的失败原因同样要落盘：这类任务没有人在旁边看着，
		// 事后只能从记录里查「为什么这次没跑成」。
		agentsession.ApplyTurnError(&detail, err)
		_ = r.SessStore.RecordTurnUsage(sess.ID, detail)
	}
	if err != nil {
		return "", err
	}
	return lastAssistantText(detached.TurnAddedMessages()), nil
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
