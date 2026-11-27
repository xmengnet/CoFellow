package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	agentservice "zcode-go/internal/agent/service"
	agentsession "zcode-go/internal/agent/session"
	"zcode-go/internal/automation"
	"zcode-go/internal/config"
	"zcode-go/internal/core/loop"
	"zcode-go/internal/core/permission"
	"zcode-go/internal/core/types"
	"zcode-go/internal/memory/store"
	"zcode-go/internal/session"
	"zcode-go/internal/tools"
)

// automationTurnDenylist 是定时执行轮禁止暴露的写工具（防递归自改/自删/自建）。
// CronList 只读保留，CronPauseSelf 由 loop 按执行期 ctx 单独控制可见性。
var automationTurnDenylist = []string{"CronCreate", "CronUpdate", "CronDelete"}

// offPeakTurnDenylist 是闲时执行轮额外禁止的派生工具（防后台任务自我放大）。
var offPeakTurnDenylist = []string{
	"CronCreate", "CronUpdate", "CronDelete",
	"OffPeakCreate",
	"SendMessage", "Agent",
}

// executeAutomationRun 是注入 automation.Scheduler 的完整执行器。
//
// 与旧 runAutomationTask 的区别：
//   - 按任务快照的 WorkspacePath 构造工具根与会话，不再用 Runtime 当前目录（A8）；
//   - 首次派发固定 run 级模型选择，重试复用同一选择（A15）；
//   - 执行轮装配工具黑名单，拒绝递归创建与自改（A9）；
//   - 走 service.Service 统一轮次编排与落盘，结果按归属写回可辨识会话（A16/A23）。
func (r *Runtime) executeAutomationRun(ctx context.Context, req automation.RunDispatchRequest) automation.RunDispatchResult {
	a := req.Automation
	if a == nil {
		return automation.RunDispatchResult{Err: fmt.Errorf("automation is nil"), Permanent: true}
	}
	if r.SessStore == nil {
		return automation.RunDispatchResult{Err: fmt.Errorf("session store is not initialized"), Permanent: true}
	}

	ws := automation.NormalizeWorkspacePath(a.WorkspacePath)
	if ws == "" {
		ws = r.workspacePath
	}

	sess, err := r.sessionForAutomation(a, ws)
	if err != nil {
		return automation.RunDispatchResult{Err: err, Permanent: true}
	}
	// 执行前复核：绑定会话若在派发窗口内被归档，不允许继续往里写（归档/派发竞态）。
	if reloaded, err := r.SessStore.LoadSession(sess.ID); err == nil && reloaded != nil && reloaded.Archived {
		return automation.RunDispatchResult{
			Err:       fmt.Errorf("bound session %q is archived", sess.ID),
			Permanent: true,
		}
	} else if err == nil && reloaded != nil {
		sess = reloaded
	}

	selection := req.ModelSelection
	if selection == nil || !selection.IsValid() {
		selection = a.ModelSelection
	}
	modelSel := r.resolveAutomationModel(selection, sess)
	runner, err := r.newAutomationRunner(sess.ID, ws, a.PermissionMode, modelSel, automationTurnDenylist)
	if err != nil {
		return automation.RunDispatchResult{Err: err, Permanent: true}
	}

	output, turnErr := r.executeThroughService(ctx, sess.ID, a.Prompt, agentservice.Submission{
		SessionID:      sess.ID,
		Content:        types.NewTextContent(a.Prompt),
		DisplayText:    a.Prompt,
		Origin:         "automation",
		AutomationID:   a.ID,
		RunnerOverride: runner,
	})
	if turnErr != nil {
		return automation.RunDispatchResult{
			SessionID: sess.ID,
			Err:       turnErr,
			Stopped:   agentsession.IsInterruptError(turnErr) || errors.Is(turnErr, context.Canceled),
			Permanent: !automation.IsRetryableDispatchError(turnErr),
		}
	}
	return automation.RunDispatchResult{SessionID: sess.ID, Output: truncateDetachedOutput(output)}
}

// executeOffPeakTask 是注入闲时队列的执行器。
func (r *Runtime) executeOffPeakTask(ctx context.Context, task *automation.OffPeakTask) (string, string, bool, error) {
	if task == nil {
		return "", "", true, fmt.Errorf("off-peak task is nil")
	}
	if r.SessStore == nil {
		return "", "", true, fmt.Errorf("session store is not initialized")
	}
	ws := automation.NormalizeWorkspacePath(task.WorkspacePath)
	if ws == "" {
		ws = r.workspacePath
	}

	// 绑定会话优先（会话内创建的闲时任务回原会话），否则复用上次执行会话，最后新建专属会话。
	sess, err := r.sessionForOffPeak(task, ws)
	if err != nil {
		return "", "", true, err
	}

	modelSel := r.resolveAutomationModel(task.ModelSelection, sess)
	runner, err := r.newAutomationRunner(sess.ID, ws, task.PermissionMode, modelSel, offPeakTurnDenylist)
	if err != nil {
		return sess.ID, "", true, err
	}

	output, turnErr := r.executeThroughService(ctx, sess.ID, task.Prompt, agentservice.Submission{
		SessionID:      sess.ID,
		Content:        types.NewTextContent(task.Prompt),
		DisplayText:    task.Prompt,
		Origin:         "offpeak",
		OffPeakID:      task.ID,
		RunnerOverride: runner,
	})
	if turnErr != nil {
		permanent := !automation.IsRetryableDispatchError(turnErr) && !agentsession.IsInterruptError(turnErr)
		return sess.ID, "", permanent, turnErr
	}
	return sess.ID, truncateDetachedOutput(output), false, nil
}

// sessionForAutomation 决定 unattended 执行写进哪个会话（automation-parity-spec §4.5）。
//
// 优先级固定为：
//  1. 任务当前执行会话（SessionID）且未归档、且工作区与任务一致；
//  2. 创建它的会话（OriginSessionID）且未归档、且工作区与任务一致 → 首次绑定后固化；
//  3. 新建明确命名的执行会话。
//
// 「投到该 workspace 最近活跃会话」这条隐式回退已删除：最近活跃会话是用户
// 可能正在看的其它任务，投进去既无法解释来源，也会让日常对话被后台输出污染。
//
// 为什么必须校验工作区：任务换项目后 Store 会清空 SessionID，但如果旧会话
// 是被别处写回/历史数据带过来的，仍会命中「复用已有会话」这条路径——那样
// 后台轮次的工具根在那里、模型历史却是另一个项目的内容，两边都对不上。
func (r *Runtime) sessionForAutomation(a *automation.Automation, workspacePath string) (*session.Session, error) {
	targetWs := automation.NormalizeWorkspacePath(workspacePath)

	if a.SessionID != "" {
		if sess, ok := r.usableSessionFor(a.SessionID, targetWs); ok {
			return sess, nil
		}
	}

	if a.OriginSessionID != "" {
		if sess, ok := r.usableSessionFor(a.OriginSessionID, targetWs); ok {
			a.SessionID = sess.ID
			r.persistAutomationBinding(a)
			return sess, nil
		}
	}

	title := strings.TrimSpace(a.Title)
	if title == "" {
		title = "自动化任务"
	}
	sess, err := r.SessStore.CreateSessionWithProject(workspacePath, "自动化 · "+title, a.ProjectID, "")
	if err != nil {
		return nil, fmt.Errorf("failed to create automation session: %w", err)
	}
	a.SessionID = sess.ID
	r.persistAutomationBinding(a)
	return sess, nil
}

// usableSessionFor 判断某个会话能否接收指定工作区的自动化轮次。
//
// 三个条件缺一不可：存在、未归档、工作区一致（会话工作区为空表示旧数据，
// 按「跟随任务」处理，不因此拒绝）。
func (r *Runtime) usableSessionFor(sessionID, targetWs string) (*session.Session, bool) {
	sess, err := r.SessStore.LoadSession(sessionID)
	if err != nil || sess == nil || sess.Archived {
		return nil, false
	}
	if sessWorkspace := automation.NormalizeWorkspacePath(sess.WorkspacePath); sessWorkspace != "" && targetWs != "" && sessWorkspace != targetWs {
		return nil, false
	}
	return sess, true
}

// sessionForOffPeak 决定闲时任务执行写进哪个会话。
//
// 与定时任务一致的归属规则：绑定会话（会话内创建）→ 已有执行会话 → 新建。
// 执行前复核未删除/未归档，绝不改投其它最近活跃会话。
func (r *Runtime) sessionForOffPeak(task *automation.OffPeakTask, workspacePath string) (*session.Session, error) {
	targetWs := automation.NormalizeWorkspacePath(workspacePath)
	if task.SessionID != "" {
		if sess, ok := r.usableSessionFor(task.SessionID, targetWs); ok {
			return sess, nil
		}
	}
	if task.OriginSessionID != "" {
		if sess, ok := r.usableSessionFor(task.OriginSessionID, targetWs); ok {
			return sess, nil
		}
	}
	title := strings.TrimSpace(task.Title)
	if title == "" {
		title = "闲时任务"
	}
	sess, err := r.SessStore.CreateSessionWithProject(workspacePath, "闲时任务 · "+title, task.ProjectID, "")
	if err != nil {
		return nil, fmt.Errorf("failed to create off-peak session: %w", err)
	}
	return sess, nil
}

// persistAutomationBinding 把执行会话绑定写回任务定义。
// 写盘失败不阻断执行：绑定只是「下次复用哪个会话」的优化，丢了会重新走回退。
func (r *Runtime) persistAutomationBinding(a *automation.Automation) {
	if r.Scheduler == nil || r.Scheduler.Store() == nil {
		return
	}
	if stored, ok := r.Scheduler.Store().Get(a.ID); ok {
		stored.SessionID = a.SessionID
		_ = r.Scheduler.Store().Update(stored)
	}
}

// resolveAutomationModel 解析本次 run 生效的模型选择。
//
// 只认「明确保存过」的选择（run 快照 → 任务定义 → 绑定会话），
// 全都缺失时返回 nil 表示「沿用运行时当前客户端」——不能把全局
// Config.Selection 固化成任务选择：全局默认会随用户切模型变化，
// 把它写进 run 会让后台任务与用户当前会话抢同一个模型配额。
func (r *Runtime) resolveAutomationModel(sel *automation.ModelSelection, sess *session.Session) *automation.ModelSelection {
	if sel != nil && sel.IsValid() {
		return sel.Clone()
	}
	if sess != nil && sess.ProviderID != "" && sess.ModelID != "" {
		return &automation.ModelSelection{
			ProviderID:     sess.ProviderID,
			ModelID:        sess.ModelID,
			ReasoningLevel: sess.ReasoningLevel,
		}
	}
	return nil
}

// newAutomationRunner 构造 unattended 轮次的隔离执行器。
//
// 四个隔离点：
//   - 工具根绑定任务自己的工作区（不是 Runtime 当前目录）；
//   - 记忆按任务所属会话的项目根绑定（不是 Runtime 当前激活项目）；
//   - 模型客户端按 run 固化的选择构造，重试不重新解释；
//   - 工具面按执行轮类型过滤，且执行器再兜底一次拒绝（防 provider 绕过）。
func (r *Runtime) newAutomationRunner(
	sessionID, workspacePath, permMode string,
	sel *automation.ModelSelection,
	denylist []string,
) (agentsession.TurnRunner, error) {
	if r.Registry == nil {
		return nil, fmt.Errorf("runtime registry is not initialized")
	}
	client := r.ModelClient
	providerID, modelID := "", ""
	toolImages := false
	if r.Config != nil {
		providerID, modelID = r.Config.Selection.ProviderID, r.Config.Selection.ModelID
		toolImages = r.Config.Model.SupportsVision
	}
	if sel != nil && sel.IsValid() {
		cfg, err := configForSelection(sel)
		if err != nil {
			return nil, err
		}
		client = r.NewModelClient(cfg)
		providerID, modelID = sel.ProviderID, sel.ModelID
		toolImages = cfg.SupportsVision
	}
	if client == nil {
		return nil, fmt.Errorf("model client is not initialized")
	}

	// 后台轮次的记忆也必须按任务自己的项目根绑定：定时任务常常在用户
	// 已经切到别的项目之后才触发，沿用全局 retriever 会召回错项目的记忆。
	projectRoot := r.projectRootForSession(sessionID, workspacePath)
	retriever, _ := r.memoryClientsFor(projectRoot)
	memoryDir := ""
	if r.memoryEnabled {
		memoryDir = config.ProjectMemoryDir(store.ComputeProjectHash(projectRoot))
	}
	projectInstructions, projectInstructionsPath := config.LoadProjectInstructions(workspacePath)

	opts := loop.TurnLoopOptions{
		MaxSteps:                maxStepsOf(r.Config),
		BudgetOpts:              deriveBudgetOptions(r.Config),
		Summarizer:              newModelSummarizer(client),
		Retriever:               retriever,
		Extractor:               nil, // 后台轮次不做记忆提炼，避免抢占用户轮次配额
		SemanticRecall:          r.Config.MemorySemanticRecallEnabled(),
		MemoryRoot:              memoryDir,
		ProjectInstructions:     projectInstructions,
		ProjectInstructionsPath: projectInstructionsPath,
		WorkspacePath:           workspacePath,
		SkillsPrompt:            r.skillPrompt(),
		SystemPrompt:            r.currentSystemPrompt(),
		ToolImages:              toolImages,
		// 后台轮次同样跟随全局工具加载策略：定时任务的上下文也要付 schema 成本。
		ToolLoading: toolLoadingMode(r.Config),
		Permission:  r.detachedPermission(permMode),
		// 后台轮次没有交互审批器：Ask 一律降级为 Deny（fail-closed），
		// 所以权限档位由创建期快照决定，模型无法在运行时提权。
		PermissionBroker: nil,
		DisallowedTools:  denylist,
		ErrorClassifier:  classifyTurnErrorForLoop,
		Hooks:            r.HooksRunner,
		BackgroundTasks:  r.Background,
		OnTurnStart:      r.RefreshMCPToolsAsync,
	}
	// 伙伴的定时/闲时轮次也要用伙伴身份与工具面：否则调度器一触发，
	// 同一个 canonical 会话就换回普通任务提示词。denylist 仍由 TurnLoop
	// 在每轮执行时生效（CronCreate 等防递归工具照旧不可见）。
	registry := r.Registry
	if overlay, ok := r.sessionOverlay(sessionID); ok {
		registry = applySessionOverlay(overlay, &opts, registry)
	}
	tl := loop.NewTurnLoop(registry, client, opts)
	tl.SetModelInfo(providerID, modelID)
	if sel != nil && sel.ReasoningLevel != "" {
		tl.SetModelReasoningLevel(sel.ReasoningLevel)
	}
	return tl, nil
}

// executeThroughService 通过 Service 执行一轮并返回最终助手文本。
//
// 为什么必须经过 Service 而不是直接调 TurnLoop：
//   - seat 保证同一会话同一时刻只有一轮，后台轮次不会与用户对话并发写历史；
//   - 落盘、用量、中断标记与错误分类只在这里发生一次；
//   - 前端订阅同一事件流即可看到后台任务的流式输出（A16/A23）。
func (r *Runtime) executeThroughService(ctx context.Context, sessionID, prompt string, sub agentservice.Submission) (string, error) {
	_ = prompt
	if r.turnService == nil {
		// 没有服务层（CLI 早期路径/测试）时退回直接执行，仍然用隔离 runner。
		if sub.RunnerOverride == nil {
			return "", fmt.Errorf("turn service is not initialized")
		}
		runCtx := tools.ContextWithSession(ctx, sessionID)
		if sub.AutomationID != "" {
			runCtx = tools.ContextWithAutomationID(runCtx, sub.AutomationID)
		}
		if sub.OffPeakID != "" {
			runCtx = tools.ContextWithOffPeakID(runCtx, sub.OffPeakID)
		}
		history, err := sub.RunnerOverride.ExecuteTurnWithContent(runCtx, sub.Content, nil)
		if err != nil {
			return lastAssistantText(history), err
		}
		return lastAssistantText(sub.RunnerOverride.TurnAddedMessages()), nil
	}

	done, err := r.turnService.ExecuteCancellable(ctx, sub)
	if err != nil {
		return "", err
	}
	// 取本轮新增消息里的最后一条助手正文（HistoryAfter 含中断标记，不能只看尾条）。
	return lastAssistantText(done.HistoryAfter), nil
}

// detachedPermission 为 unattended 执行构造独立权限服务。
// 没有 Broker 时 Ask 会被 loop 降级为 Deny，因此需要写文件/执行命令的自动化
// 必须在创建期就固化 yolo（由用户在 UI 选择），不能由模型运行时指定。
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

// RunNextOffPeak 手动消费队首闲时任务（UI/CLI/Web 的「运行下一个」入口）。
func (r *Runtime) RunNextOffPeak(ctx context.Context) (*automation.OffPeakTask, error) {
	if r.OffPeakQueue == nil {
		return nil, fmt.Errorf("offpeak queue is not initialized")
	}
	return r.OffPeakQueue.RunNextTask(ctx, func(ctx context.Context, task *automation.OffPeakTask) (string, string, error) {
		sessID, out, _, err := r.executeOffPeakTask(ctx, task)
		return sessID, out, err
	})
}

// SessionForAutomationForTest 暴露绑定决策给测试（生产代码不调用）。
func (r *Runtime) SessionForAutomationForTest(a *automation.Automation, ws string) (*session.Session, error) {
	return r.sessionForAutomation(a, ws)
}

// configForSelection 把固化的模型选择解析成可用的模型连接配置。
//
// 失败是永久错误：任务保存的 provider/model 已从目录中消失或凭据被删，
// 重试多少次都不会变好，必须让用户去编辑任务重新选模型（对齐原版
// 「模型选择不可用时明确拒绝，不静默跟随默认」）。
func configForSelection(sel *automation.ModelSelection) (config.ModelConfig, error) {
	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		return config.ModelConfig{}, fmt.Errorf("load config for automation model selection: %w", err)
	}
	cfg.Selection = config.Selection{
		ProviderID:     sel.ProviderID,
		ModelID:        sel.ModelID,
		ReasoningLevel: sel.ReasoningLevel,
	}
	resolved, ok := cfg.ResolveSelection()
	if !ok {
		return config.ModelConfig{}, fmt.Errorf(
			"automation model selection %s/%s is no longer available; edit the task and pick a model again",
			sel.ProviderID, sel.ModelID)
	}
	return resolved, nil
}

func truncateDetachedOutput(s string) string {
	const maxBytes = 64 * 1024
	if len(s) <= maxBytes {
		return s
	}
	return s[:maxBytes] + "\n\n[... output truncated ...]"
}

// lastAssistantText 取历史中最后一条非空助手正文。
func lastAssistantText(history []types.ModelMessage) string {
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Role == types.RoleAssistant && strings.TrimSpace(history[i].Content.Text) != "" {
			return history[i].Content.Text
		}
	}
	return ""
}
