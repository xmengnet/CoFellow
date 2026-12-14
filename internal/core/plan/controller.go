package plan

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

// Controller 集中管理计划模式流转、方案存储与用户澄清互动
type Controller struct {
	mu               sync.RWMutex
	status           PlanStatus
	planContent      string
	allowedPrompts   []AllowedPrompt
	pendingQuestions []Question
	answers          map[string]string
	answerResolver   func(q Question) string
	// answerCh 是「当前等待中的提问」的答案投递通道；nil 表示没有提问在等待。
	// 由 AskQuestions 注册、SubmitAnswers 投递，保证提问工具真正阻塞到用户作答。
	answerCh chan map[string]string
	// approvalCh 是「当前等待审批的方案」的结果通道；ExitPlanMode 注册、Approve/Reject 投递。
	// 没有审批器时 AwaitApproval 会阻塞到 ctx 取消，不会伪造审批结果。
	approvalCh chan Approval
	// approvalResolver 供 CLI / 自动化使用：同步返回审批结果，不阻塞。
	approvalResolver func(plan string, allowed []AllowedPrompt) Approval
	// askRequestID / approvalRequestID 是当前交互请求的 RequestID
	// （kernel-ui-decoupling-spec.md §10.2）：事件带上它，跨设备答复按 ID 路由，
	// 过期/不匹配的 ID 显式拒绝，绝不投给「当前」的等待者。
	askRequestID      string
	approvalRequestID string
	// grantHandler 在方案批准后接收 allowed_prompts，由 Runtime 转成权限层的会话授权。
	grantHandler func(grants []AllowedPrompt)
	// planDir 是兜底落盘目录（~/.cofellow/plans）；有项目身份时由工具按
	// <project>/.cofellow/plans 覆盖。sessionIDProvider 决定文件名，保证同一
	// 项目的多个会话各写各的文件，不会互相覆盖。
	planDir           string
	sessionIDProvider func() string
	// notify 在待答问题出现/消失时触发 UI 重绘（Agent 协程 → UI 线程由调用方负责）。
	notify func()
	// askGate 串行化同一 Controller 上并发到达的交互式提问，避免后者覆盖前者的 answerCh。
	askGate chan struct{}
	// askAutoContinue 是「提问超时自动继续」开关；由 Registry / Runtime 注入。
	askAutoContinue bool
	// askAutoDelay 是超时窗口；0 表示使用 DefaultAskAutoContinueDelay。
	// 测试可以直接改这个字段缩短等待，不必改产品常量。
	askAutoDelay time.Duration
	// askTimer 是当前等待中提问的自动继续计时器；nil 表示没有计时。
	askTimer *time.Timer
	// askDeadline 是当前提问自动继续的绝对时间；零值表示没有计时。
	askDeadline time.Time
	// askAutoSnoozed 表示本批提问已因开关关闭而永久暂停，重新开启不得复活。
	askAutoSnoozed bool
	// askAutoResolved 表示本批提问是被超时自动收口的（而不是用户作答）。
	askAutoResolved bool
	// askDeclined 表示本批提问被用户主动忽略（原版 ElicitationDialog 的 decline）。
	// 与「作答」和「超时自动继续」是三件不同的事：模型必须知道用户看过但没有回答，
	// 而不是拿到一个空答案或一句「用户已作答」。
	askDeclined bool
	// askAborted 表示本批提问因离开计划模式/会话回收被强制解除等待。
	// 它只影响 settled 事件的 outcome（cancelled），不参与工具层文案判定。
	askAborted bool
}

// DefaultAskAutoContinueDelay 是提问自动继续的等待窗口（与原版一致：5 分钟）。
const DefaultAskAutoContinueDelay = 5 * time.Minute

// leavePlanModeAbortReason 是「退出计划模式 / 会话回收」强制解除审批等待时
// 投递的 Reason。用常量而不是各写一遍字面量：AwaitApproval 要据此把
// settled 事件的 outcome 归为 cancelled（而不是误记成用户驳回 declined）。
const leavePlanModeAbortReason = "plan mode left before approval"

// NewController 创建计划模式控制器
func NewController() *Controller {
	gate := make(chan struct{}, 1)
	gate <- struct{}{}
	return &Controller{
		status:  StatusNone,
		answers: make(map[string]string),
		askGate: gate,
	}
}

// ensureAskGate 惰性初始化交互排队令牌，兼容零值构造的 Controller。
func (c *Controller) ensureAskGate() chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.askGate == nil {
		gate := make(chan struct{}, 1)
		gate <- struct{}{}
		c.askGate = gate
	}
	return c.askGate
}

// SetAnswerResolver 设置问答解析回调 (用于自动化测试或交互终端)
func (c *Controller) SetAnswerResolver(fn func(q Question) string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.answerResolver = fn
}

// SetNotify 注册待答问题变化时的重绘回调（UI 层用它把卡片刷出来）。
func (c *Controller) SetNotify(fn func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.notify = fn
}

// GetStatus 获取当前计划状态
func (c *Controller) GetStatus() PlanStatus {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.status
}

// IsInPlanMode 判断当前是否处于方案制定或待审状态
func (c *Controller) IsInPlanMode() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.status == StatusInPlanMode || c.status == StatusPendingReview
}

// EnterPlanMode 进入计划模式
func (c *Controller) EnterPlanMode() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.status = StatusInPlanMode
	c.planContent = ""
	c.allowedPrompts = nil
	c.pendingQuestions = nil
	return nil
}

// LeavePlanMode 退出计划模式：清空方案、审批状态与待答问题。
//
// 修复背景：执行档位从「计划」切到其它模式、或切换会话时，之前只改了 PermissionMode，
// Controller 仍停在 in_plan_mode，导致会话顶部一直挂着计划横幅、顶栏一直亮着「计划」胶囊。
// 可以从任意状态调用；若有提问正在等待，投递空答案解除阻塞，避免执行协程挂死到轮次结束。
func (c *Controller) LeavePlanMode() {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.status = StatusNone
	c.planContent = ""
	c.allowedPrompts = nil
	c.pendingQuestions = nil
	c.stopAskTimerLocked()
	c.askAutoSnoozed = false
	c.askAutoResolved = false
	if ch := c.answerCh; ch != nil {
		c.answerCh = nil
		// 标记「被强制解除」：等待方据此把 settled 事件的 outcome 记为 cancelled，
		// 与用户主动忽略（declined）区分开。
		c.askAborted = true
		select {
		case ch <- map[string]string{}:
		default:
		}
	}
	// 审批等待同样必须解除：只清 answerCh 时，正卡在 AwaitApproval 的
	// ExitPlanMode 会永远等下去（轮次永不结束、goroutine 泄漏）。
	// 投递一个「未批准」结果让调用方走正常的驳回路径——不要用关闭 channel，
	// 那会让 AwaitApproval 读到零值 Approval（Approved=false，语义正确但
	// 无法区分「用户驳回」与「会话被回收」，这里的 Reason 说明来源）。
	if ch := c.approvalCh; ch != nil {
		c.approvalCh = nil
		select {
		case ch <- Approval{Approved: false, Reason: leavePlanModeAbortReason}:
		default:
		}
	}
}

// ExitPlanMode 提交完成的计划，进入等待用户审批状态
func (c *Controller) ExitPlanMode(plan string, allowedPrompts []AllowedPrompt) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.status != StatusInPlanMode {
		return fmt.Errorf("cannot exit plan mode: not currently in plan mode (status=%s); you can directly execute tools without calling ExitPlanMode", c.status)
	}

	trimmedPlan := strings.TrimSpace(plan)
	if trimmedPlan == "" {
		return fmt.Errorf("plan content cannot be empty")
	}

	c.status = StatusPendingReview
	c.planContent = trimmedPlan
	c.allowedPrompts = allowedPrompts
	// 每次提交方案都重建通道，避免上一次审批结果被下一次复用。
	c.approvalCh = make(chan Approval, 1)
	// 盖新的 RequestID：上一轮的答复（或伪造的旧 ID）必须在本轮失效。
	c.approvalRequestID = types.NewRequestID()
	return nil
}

// ApprovePlan 用户批准当前方案，并唤醒阻塞中的 ExitPlanMode。
func (c *Controller) ApprovePlan() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.approvePlanLocked()
}

// ApprovePlanByID 按 RequestID 批准（多端并行的正确入口）。
// ID 过期/不匹配或没有方案在等待时返回 false，绝不投递给别的等待者。
func (c *Controller) ApprovePlanByID(requestID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if requestID == "" || requestID != c.approvalRequestID || c.status != StatusPendingReview {
		return false
	}
	return c.approvePlanLocked() == nil
}

func (c *Controller) approvePlanLocked() error {
	if c.status != StatusPendingReview {
		return fmt.Errorf("no plan is currently pending review")
	}
	c.status = StatusApproved
	c.sendApprovalLocked(Approval{
		Approved: true,
		Grants:   append([]AllowedPrompt(nil), c.allowedPrompts...),
	})
	return nil
}

// RejectPlan 用户驳回当前方案，并唤醒阻塞中的 ExitPlanMode。
// 状态先置为 Rejected，工具侧收到后调用 ReturnToPlanning 回到方案制定态。
func (c *Controller) RejectPlan(reason string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rejectPlanLocked(reason)
}

// RejectPlanByID 按 RequestID 驳回。语义同 ApprovePlanByID。
func (c *Controller) RejectPlanByID(requestID, reason string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if requestID == "" || requestID != c.approvalRequestID || c.status != StatusPendingReview {
		return false
	}
	return c.rejectPlanLocked(reason) == nil
}

func (c *Controller) rejectPlanLocked(reason string) error {
	if c.status != StatusPendingReview {
		return fmt.Errorf("no plan is currently pending review")
	}
	c.status = StatusRejected
	c.sendApprovalLocked(Approval{Approved: false, Reason: reason})
	return nil
}

// DeclinePlan 用户显式忽略方案审批（Esc / 忽略），不提供修改意见。
//
// 与 RejectPlan 的区别：RejectPlan 带反馈，模型应继续修订；DeclinePlan
// 没有反馈，工具侧会让本轮在结果闭合后停止，避免模型凭空猜用户想要什么。
func (c *Controller) DeclinePlan() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.declinePlanLocked()
}

// DeclinePlanByID 按 RequestID 忽略方案审批。语义同 ApprovePlanByID。
func (c *Controller) DeclinePlanByID(requestID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if requestID == "" || requestID != c.approvalRequestID || c.status != StatusPendingReview {
		return false
	}
	return c.declinePlanLocked() == nil
}

func (c *Controller) declinePlanLocked() error {
	if c.status != StatusPendingReview {
		return fmt.Errorf("no plan is currently pending review")
	}
	c.status = StatusRejected
	c.sendApprovalLocked(Approval{Approved: false, Declined: true})
	return nil
}

// sendApprovalLocked 非阻塞投递审批结果。通道容量为 1，且每次提交只等待一次。
func (c *Controller) sendApprovalLocked(a Approval) {
	if c.approvalCh == nil {
		return
	}
	select {
	case c.approvalCh <- a:
	default:
	}
}

// AwaitApproval 阻塞等待用户审批方案。
//
// 语义：
//   - 设置了 approvalResolver（CLI/自动化）时同步返回，不阻塞；
//   - 否则等待 ApprovePlan / RejectPlan 或 ctx 取消；
//   - ctx 取消必须解除阻塞并清理等待态，不能把执行协程挂死。
func (c *Controller) AwaitApproval(ctx context.Context) (Approval, error) {
	c.mu.RLock()
	ch := c.approvalCh
	resolver := c.approvalResolver
	grantHandler := c.grantHandler
	content := c.planContent
	allowed := append([]AllowedPrompt(nil), c.allowedPrompts...)
	requestID := c.approvalRequestID
	sessionID := c.currentSessionID()
	c.mu.RUnlock()

	if resolver != nil {
		approval := resolver(content, allowed)
		c.applyApproval(approval)
		c.applyGrants(approval, grantHandler)
		return approval, nil
	}
	if ch == nil {
		return Approval{}, fmt.Errorf("no plan is pending approval")
	}

	// 阻塞等待真正开始：此刻才对订阅者广播「有方案待审批」，
	// resolver（CLI/自动化）同步路径不发事件，避免远端看到一闪而过的假卡片。
	types.EmitTurnEvent(ctx, types.EventPlanApprovalAsked, types.PlanApprovalAskedPayload{
		RequestID:      requestID,
		SessionID:      sessionID,
		Plan:           content,
		AllowedPrompts: allowedPromptPayloads(allowed),
	})

	// 收口事件：批准 / 驳回 / 取消（含 LeavePlanMode 的解除）都在这里统一发出。
	// 只在这条阻塞路径注册——resolver 同步路径没有发 asked，也不该发 settled。
	// 事件与 asked 同一 (sessionId, turnId) 序，远端重放时自然抵消，旧卡片不复活。
	outcome := types.SettleOutcomeCancelled
	defer func() {
		types.EmitTurnEvent(ctx, types.EventPlanApprovalSettled, types.InteractionSettledPayload{
			RequestID: requestID,
			SessionID: sessionID,
			Outcome:   outcome,
		})
	}()

	select {
	case approval := <-ch:
		c.clearApproval()
		c.applyGrants(approval, grantHandler)
		switch {
		case approval.Approved:
			outcome = types.SettleOutcomeAnswered
		case approval.Reason == leavePlanModeAbortReason:
			// 不是用户驳回，而是计划模式被关闭/会话被回收导致的强制解除。
			outcome = types.SettleOutcomeCancelled
		default:
			outcome = types.SettleOutcomeDeclined
		}
		return approval, nil
	case <-ctx.Done():
		// 取消后回到方案制定态：下一轮可以重新提交，不会卡在「无人等待的待审」。
		c.ReturnToPlanning()
		return Approval{}, ctx.Err()
	}
}

// applyGrants 把批准后的 allowed_prompts 交给权限层（由 Runtime 注入）。
func (c *Controller) applyGrants(a Approval, handler func([]AllowedPrompt)) {
	if !a.Approved || handler == nil || len(a.Grants) == 0 {
		return
	}
	handler(a.Grants)
}

// SetGrantHandler 注入批准后的授权回调。
func (c *Controller) SetGrantHandler(fn func(grants []AllowedPrompt)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.grantHandler = fn
}

// applyApproval 把 resolver 给出的结果落到状态机（UI 路径由 Approve/Reject 直接落）。
func (c *Controller) applyApproval(a Approval) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.status == StatusPendingReview {
		if a.Approved {
			c.status = StatusApproved
		} else {
			c.status = StatusRejected
		}
	}
	c.approvalCh = nil
}

// clearApproval 清理等待态；审批结束后卡片不再显示。
func (c *Controller) clearApproval() {
	c.mu.Lock()
	c.approvalCh = nil
	c.mu.Unlock()
}

// ReturnToPlanning 回到方案制定态：驳回或审批取消后允许模型修改方案再提交。
func (c *Controller) ReturnToPlanning() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.status == StatusRejected || c.status == StatusPendingReview {
		c.status = StatusInPlanMode
	}
	c.approvalCh = nil
}

// SetApprovalResolver 设置同步审批回调（CLI / 无头自动化使用）。
func (c *Controller) SetApprovalResolver(fn func(plan string, allowed []AllowedPrompt) Approval) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.approvalResolver = fn
}

// SetPlanDirectory 设置兜底落盘目录（Runtime 指向 ~/.cofellow/plans）。
//
// 它只是兜底：ExitPlanMode 执行时若 ctx 带项目根，会改用
// <project>/.cofellow/plans，让同一项目的多个会话共用目录、随项目清理。
func (c *Controller) SetPlanDirectory(dir string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.planDir = dir
}

// PlanDirectory 返回当前配置的兜底落盘目录。
func (c *Controller) PlanDirectory() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.planDir
}

// SetSessionIDProvider 注入当前会话 ID，用于方案文件命名。
func (c *Controller) SetSessionIDProvider(fn func() string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sessionIDProvider = fn
}

// setSessionID 把会话 ID 固定为 sid。
//
// Registry 用它在构造每个会话的 Controller 时绑定身份：方案落盘要按会话分文件，
// 否则两个会话的方案会互相覆盖。与 SetSessionIDProvider 的区别是这里固定值——
// Controller 一旦属于某会话，身份就不该再变。
func (c *Controller) setSessionID(sid string) {
	if sid == "" {
		return
	}
	c.mu.Lock()
	c.sessionIDProvider = func() string { return sid }
	c.mu.Unlock()
}

// SavePlanSnapshot 把当前方案写入配置的兜底目录，返回文件路径。
// 未配置目录时返回空路径（调用方不需要失败）。
func (c *Controller) SavePlanSnapshot() (string, error) {
	return c.SavePlanSnapshotTo("")
}

// SavePlanSnapshotTo 把当前方案写入 dir 的已批准文件，返回文件路径。
//
// dir 为空时退回 Controller 配置的兜底目录。调用方（ExitPlanMode）在有项目
// 身份时传入 <project>/.cofellow/plans，让方案随项目归档；文件名仍按会话分，
// 同一项目的并行会话不会互相覆盖。未配置目录时返回空路径（不视为失败）。
//
// 只有审批通过后才调用它：压缩后的 plan_file_reference 回注只认这个文件，
// 因此文件存在即代表「用户批准过的方案」。
func (c *Controller) SavePlanSnapshotTo(dir string) (string, error) {
	return c.savePlanSnapshotTo(dir, false)
}

// SavePendingPlanSnapshotTo 把当前方案写入待审快照 plan-<session>.pending.md。
//
// ExitPlanMode 在阻塞等待审批前先写它，保留「审批被取消/进程退出后方案仍可
// 追溯」的原有语义；审批通过后再写正式文件并删除待审快照。两者必须分开，
// 否则被驳回的方案会被压缩回注误当成已批准方案。
func (c *Controller) SavePendingPlanSnapshotTo(dir string) (string, error) {
	return c.savePlanSnapshotTo(dir, true)
}

func (c *Controller) savePlanSnapshotTo(dir string, pending bool) (string, error) {
	c.mu.RLock()
	if dir == "" {
		dir = c.planDir
	}
	content := c.planContent
	sessionID := ""
	if c.sessionIDProvider != nil {
		sessionID = c.sessionIDProvider()
	}
	c.mu.RUnlock()

	if dir == "" || strings.TrimSpace(content) == "" {
		return "", nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("failed to create plan directory: %w", err)
	}
	ensurePlansGitignore(dir)
	name := SessionPlanFileName(sessionID)
	if pending {
		name = SessionPendingPlanFileName(sessionID)
	}
	if name == "" {
		base := "plan-" + time.Now().Format("20060102-150405")
		if pending {
			base += ".pending"
		}
		name = base + ".md"
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		return "", fmt.Errorf("failed to write plan file: %w", err)
	}
	return path, nil
}

// sanitizePlanName 把会话 ID 收敛为安全的文件名，避免路径穿越。
func sanitizePlanName(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var sb strings.Builder
	for _, r := range raw {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			sb.WriteRune(r)
		default:
			sb.WriteRune('_')
		}
		if sb.Len() >= 80 {
			break
		}
	}
	return strings.Trim(sb.String(), "_")
}

// GetPlan 获取当前方案内容与申请的授权集合
func (c *Controller) GetPlan() (string, []AllowedPrompt, PlanStatus) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.planContent, c.allowedPrompts, c.status
}

// AskOutcome 是一批澄清提问的收口结果。
//
// AutoResolved 为 true 表示用户没有在窗口内作答，Controller 以空答案自动继续；
// Declined 为 true 表示用户主动点了「忽略」（原版 decline）。两者都带空答案，
// 但语义相反：一个是「没来得及」，一个是「不想答」，工具层据此给模型不同文案。
type AskOutcome struct {
	Answers      map[string]string
	AutoResolved bool
	Declined     bool
}

// AskQuestions 发布提问并等待用户作答，返回答案。
//
// 保留两返回值入口给既有调用方；需要区分「用户作答」与「超时自动继续」时
// 用 AskQuestionsOutcome。
func (c *Controller) AskQuestions(ctx context.Context, questions []Question) (map[string]string, error) {
	outcome, err := c.AskQuestionsOutcome(ctx, questions)
	return outcome.Answers, err
}

// AskQuestionsOutcome 发布提问并等待用户作答或超时自动继续。
//
// 语义变更（修复）：旧实现没有 resolver 时会直接返回「第一个选项」，模型拿到的是
// 伪造的回答，UI 上的提问卡只是装饰。现在改为：
//   - 设置了 answerResolver（CLI/自动化）时同步取答案，不阻塞；
//   - 否则把问题挂到 pendingQuestions，阻塞等待 SubmitAnswers、超时或 ctx 取消。
func (c *Controller) AskQuestionsOutcome(ctx context.Context, questions []Question) (AskOutcome, error) {
	if len(questions) == 0 {
		return AskOutcome{}, fmt.Errorf("questions list cannot be empty")
	}

	c.mu.Lock()
	resolver := c.answerResolver
	if resolver != nil {
		results := make(map[string]string, len(questions))
		for _, q := range questions {
			ans := resolver(q)
			c.answers[q.Question] = ans
			results[q.Question] = ans
		}
		c.pendingQuestions = nil
		c.mu.Unlock()
		return AskOutcome{Answers: results}, nil
	}
	c.mu.Unlock()

	// 同一 Controller 上的并发提问必须排队：上一批答复或取消后才能挂出下一批，
	// 否则后发请求会覆盖 pendingQuestions/answerCh，导致先发调用永久挂死。
	gate := c.ensureAskGate()
	select {
	case <-gate:
	case <-ctx.Done():
		return AskOutcome{}, ctx.Err()
	}
	defer func() { gate <- struct{}{} }()
	if err := ctx.Err(); err != nil {
		return AskOutcome{}, err
	}

	c.mu.Lock()
	if resolver := c.answerResolver; resolver != nil {
		results := make(map[string]string, len(questions))
		for _, q := range questions {
			ans := resolver(q)
			c.answers[q.Question] = ans
			results[q.Question] = ans
		}
		c.pendingQuestions = nil
		c.mu.Unlock()
		return AskOutcome{Answers: results}, nil
	}

	answerCh := make(chan map[string]string, 1)
	c.pendingQuestions = questions
	c.answerCh = answerCh
	// 盖新的 RequestID：上一批提问的答复（或伪造的旧 ID）必须在本批失效。
	c.askRequestID = types.NewRequestID()
	requestID := c.askRequestID
	// 每一批新提问都重新获得计时资格：上一批的 snoozed/autoResolved/declined 不得继承。
	c.askAutoSnoozed = false
	c.askAutoResolved = false
	c.askDeclined = false
	c.askAborted = false
	c.stopAskTimerLocked()
	autoAt := time.Time{}
	if c.askAutoContinue {
		delay := c.askAutoDelay
		if delay <= 0 {
			delay = DefaultAskAutoContinueDelay
		}
		autoAt = time.Now().Add(delay)
		c.askDeadline = autoAt
		requestIDForTimer := requestID
		c.askTimer = time.AfterFunc(delay, func() {
			c.autoResolveAsk(requestIDForTimer)
		})
	}
	sessionID := c.currentSessionID()
	notify := c.notify
	payload := types.QuestionAskedPayload{
		RequestID: requestID,
		SessionID: sessionID,
		Questions: questionPayloads(questions),
	}
	if !autoAt.IsZero() {
		payload.AutoResolveAt = autoAt.UnixMilli()
	}
	c.mu.Unlock()

	// 事件先于展示回调：远端订阅者与本地提问卡看到同一事实。
	types.EmitTurnEvent(ctx, types.EventQuestionAsked, payload)

	// 收口事件：作答 / 忽略 / 超时自动继续 / ctx 取消 / 离开计划模式，
	// 五条退出路径都汇到这一个 defer。顺序上晚于 asked，Seq 继续单调；
	// 远端重放整轮时 asked → settled 自然抵消，旧卡片不会复活。
	settleOutcome := types.SettleOutcomeCancelled
	defer func() {
		types.EmitTurnEvent(ctx, types.EventQuestionSettled, types.InteractionSettledPayload{
			RequestID: requestID,
			SessionID: sessionID,
			Outcome:   settleOutcome,
		})
	}()

	// 先让 UI 看到提问卡，再进入阻塞等待。
	if notify != nil {
		notify()
	}

	var results map[string]string
	select {
	case results = <-answerCh:
	case <-ctx.Done():
		c.finishAsk()
		return AskOutcome{}, ctx.Err()
	}

	c.finishAsk()
	if results == nil {
		results = make(map[string]string)
	}
	c.mu.Lock()
	for k, v := range results {
		c.answers[k] = v
	}
	autoResolved := c.askAutoResolved
	declined := c.askDeclined
	aborted := c.askAborted
	notify = c.notify
	c.mu.Unlock()
	// settled 的 outcome 优先级：忽略 > 超时 > 强制解除 > 作答。
	// 三条「非作答」路径互斥（前两者都会清掉 answerCh，aborted 只会发生在它仍在时）。
	if aborted {
		settleOutcome = types.SettleOutcomeCancelled
	} else if declined {
		settleOutcome = types.SettleOutcomeDeclined
	} else if autoResolved {
		settleOutcome = types.SettleOutcomeAuto
	} else {
		settleOutcome = types.SettleOutcomeAnswered
	}
	if notify != nil {
		notify()
	}
	return AskOutcome{Answers: results, AutoResolved: autoResolved, Declined: declined}, nil
}

// autoResolveAsk 在计时器到点时收口当前提问。
//
// 只处理自己发起的那一批（RequestID 匹配）：用户已答复、离开计划模式或开了
// 新一批提问时，旧计时器必须是无操作。开关在等待期间被关闭时不清空提问，
// 而是把本批标记为永久暂停（原版 snoozed 语义），重新开启也不会复活。
func (c *Controller) autoResolveAsk(requestID string) {
	c.mu.Lock()
	if requestID == "" || requestID != c.askRequestID || c.answerCh == nil {
		c.mu.Unlock()
		return
	}
	c.askTimer = nil
	if !c.askAutoContinue || c.askAutoSnoozed {
		c.askDeadline = time.Time{}
		notify := c.notify
		c.mu.Unlock()
		if notify != nil {
			notify()
		}
		return
	}
	c.askAutoResolved = true
	c.askDeadline = time.Time{}
	notify := c.notify
	// 复用正常收口路径：清空 pendingQuestions/answerCh 并向等待者投递空答案。
	c.submitAnswersLocked(map[string]string{})
	c.mu.Unlock()
	if notify != nil {
		notify()
	}
}

// finishAsk 清理当前等待态并请求一次重绘（让卡片消失、输入框恢复）。
func (c *Controller) finishAsk() {
	c.mu.Lock()
	c.pendingQuestions = nil
	c.answerCh = nil
	c.stopAskTimerLocked()
	notify := c.notify
	c.mu.Unlock()
	if notify != nil {
		notify()
	}
}

// stopAskTimerLocked 停止自动继续计时器并清空 deadline。调用方需持有 c.mu。
//
// 不重置 askAutoResolved：AskQuestionsOutcome 在 finishAsk 之后还要读它。
func (c *Controller) stopAskTimerLocked() {
	if c.askTimer != nil {
		c.askTimer.Stop()
		c.askTimer = nil
	}
	c.askDeadline = time.Time{}
}

// SetAskAutoContinue 更新自动继续开关。
//
// 关闭时停止所有等待中提问的计时器并标记 snoozed：它们继续等待用户作答，
// 且之后重新开启也不会恢复计时（原版：关闭期间注册/已存在的提问永久等待）。
// 重新开启只影响之后新注册的提问。
func (c *Controller) SetAskAutoContinue(enabled bool) {
	c.mu.Lock()
	c.askAutoContinue = enabled
	if !enabled && c.answerCh != nil {
		c.stopAskTimerLocked()
		c.askAutoSnoozed = true
	}
	notify := c.notify
	c.mu.Unlock()
	if !enabled && notify != nil {
		notify()
	}
}

// PendingAskAutoResolveAt 返回当前提问的自动继续时刻；没有等待中的提问或
// 未开启计时时返回零值与 false。UI 用它显示「N 分钟内未作答将自动继续」。
func (c *Controller) PendingAskAutoResolveAt() (time.Time, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.answerCh == nil || c.askDeadline.IsZero() {
		return time.Time{}, false
	}
	return c.askDeadline, true
}

// GetPendingQuestions 获取当前待回答的问题列表
func (c *Controller) GetPendingQuestions() []Question {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return append([]Question(nil), c.pendingQuestions...)
}

// SetPendingQuestions 设置当前待回答的问题列表
func (c *Controller) SetPendingQuestions(questions []Question) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pendingQuestions = questions
}

// SubmitAnswers 提交用户回答：若正有提问在等待，唤醒并返回答案。
func (c *Controller) SubmitAnswers(answers map[string]string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.submitAnswersLocked(answers)
}

// SubmitAnswersByID 按 RequestID 提交回答（多端并行的正确入口）。
// ID 过期/不匹配、或没有提问在等待时返回 false，绝不投给别的等待者。
func (c *Controller) SubmitAnswersByID(requestID string, answers map[string]string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if requestID == "" || requestID != c.askRequestID || c.answerCh == nil {
		return false
	}
	c.submitAnswersLocked(answers)
	return true
}

// DeclineAnswersByID 按 RequestID 忽略整批提问（原版 ElicitationDialog 的 decline）。
//
// 语义与「提交空答案」不同：空答案意味着用户作答了但什么都没选，会被当成有效答复；
// 忽略明确表示用户看过这些问题、选择不回答。Controller 记录 askDeclined 后按空答案
// 收口，工具层据 Declined 给模型另一条文案。ID 过期/不匹配时返回 false。
func (c *Controller) DeclineAnswersByID(requestID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if requestID == "" || requestID != c.askRequestID || c.answerCh == nil {
		return false
	}
	c.askDeclined = true
	c.submitAnswersLocked(map[string]string{})
	return true
}

// submitAnswersLocked 落答案并唤醒等待者。调用方需持有 c.mu。
func (c *Controller) submitAnswersLocked(answers map[string]string) {
	for k, v := range answers {
		c.answers[k] = v
	}

	c.stopAskTimerLocked()
	ch := c.answerCh
	c.pendingQuestions = nil
	c.answerCh = nil
	if ch == nil {
		// 没有等待中的提问：答案已记录，供 GetAnswers 读取。
		return
	}
	// 通道容量为 1，且 AskQuestions 只等待一次，这里不会阻塞。
	select {
	case ch <- answers:
	default:
	}
}

// currentSessionID 返回绑定的会话身份（可能为空）。调用方需持有 c.mu。
func (c *Controller) currentSessionID() string {
	if c.sessionIDProvider == nil {
		return ""
	}
	return c.sessionIDProvider()
}

// currentAskRequestID 返回当前/最近一批提问的 RequestID（没有则为空）。
// Snapshot 的 pendingInteractions 与跨端答复路由都读它。
func (c *Controller) CurrentAskRequestID() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.askRequestID
}

// currentApprovalRequestID 返回当前/最近一次方案审批的 RequestID（没有则为空）。
func (c *Controller) CurrentApprovalRequestID() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.approvalRequestID
}

// questionPayloads 把提问镜像成事件契约结构（core/types 不依赖 core/plan）。
func questionPayloads(questions []Question) []types.QuestionPayload {
	out := make([]types.QuestionPayload, 0, len(questions))
	for _, q := range questions {
		p := types.QuestionPayload{
			Header:      q.Header,
			Question:    q.Question,
			MultiSelect: q.MultiSelect,
		}
		for _, o := range q.Options {
			p.Options = append(p.Options, types.QuestionOptionPayload{
				Label:       o.Label,
				Description: o.Description,
			})
		}
		out = append(out, p)
	}
	return out
}

// allowedPromptPayloads 把授权申请镜像成事件契约结构。
func allowedPromptPayloads(allowed []AllowedPrompt) []types.AllowedPromptPayload {
	if len(allowed) == 0 {
		return nil
	}
	out := make([]types.AllowedPromptPayload, 0, len(allowed))
	for _, a := range allowed {
		out = append(out, types.AllowedPromptPayload{Tool: a.Tool, Prompt: a.Prompt})
	}
	return out
}

// GetAnswers 获取所有已收集的回答
func (c *Controller) GetAnswers() map[string]string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make(map[string]string, len(c.answers))
	for k, v := range c.answers {
		out[k] = v
	}
	return out
}

// ClearPendingQuestions 清理待回答问题
func (c *Controller) ClearPendingQuestions() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pendingQuestions = nil
}
