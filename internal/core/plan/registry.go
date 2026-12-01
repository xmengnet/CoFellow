package plan

import (
	"sync"
)

// Registry 按会话管理 plan.Controller（plans are per-session state）。
//
// 为什么必须按会话隔离：计划模式有两个会话级语义——
//  1. 「当前是否在计划模式」决定只读闸门，两个会话必须各自独立；
//  2. ExitPlanMode 的审批是**阻塞**等待，两个会话各有一份等待中的方案与提问。
//
// 改造前 Controller 是 Runtime 单例：会话 A 进入计划模式，会话 B 的文件写入
// 也会被闸门拦住；A 提交方案等待审批时，B 的提问会覆盖 A 的等待通道
// （pendingQuestions / answerCh / approvalCh 都是单槽）。
// 这在多会话并行后是必然发生的冲突，不是边缘情况。
//
// Registry 只做「身份 → 对象」映射，不做状态判断：每个 Controller 自己管
// 自己的状态机与等待通道，语义不变。
type Registry struct {
	mu          sync.Mutex
	controllers map[string]*Controller
	closed      bool

	// factory 用于构造新 Controller 并注入公共配置（计划目录、通知回调、
	// 会话 ID provider 等）。为 nil 时用 NewController() 的默认值。
	factory func(sessionID string) *Controller
	// notify 是全局重绘回调：所有 Controller 共用（UI 只有一个渲染循环）。
	notify func()
	// grantHandler 在方案批准后接收 allowed_prompts。
	// 第一个参数是会话 ID：授权必须授给**批准方案的那个会话**，
	// 否则并行的两个会话会互相放行对方的工具。
	grantHandler func(sessionID string, grants []AllowedPrompt)
	// askAutoContinue 是「提问超时自动继续」的应用级开关；新 Controller
	// 创建时继承它，已在等待中的 Controller 由 SetAskAutoContinue 统一更新。
	// 零值 false 是刻意的：只装配 Registry 的内核测试不应凭空获得 5 分钟计时器。
	askAutoContinue bool
}

// NewRegistry 创建 registry。factory 可为 nil。
func NewRegistry(factory func(sessionID string) *Controller) *Registry {
	return &Registry{
		controllers: make(map[string]*Controller),
		factory:     factory,
	}
}

// SetFallback 注册「无会话身份」时使用的 Controller（存在 controllers[""] 下）。
//
// 为什么必须有这一步：工具执行期从 ctx 取会话 ID，CLI 与 e2e 测试拿不到身份时
// sessionID 为 ""。若 For("") 临时现建实例，宿主持有的兜底实例与工具实际使用的
// 就是两个不同对象——在宿主实例上 SetAnswerResolver / ApprovePlan 全部失效，
// 工具侧永久阻塞在 AskQuestions / AwaitApproval（e2e 600s 超时、
// CLI 答复报 stale 的根因）。兜底实例的唯一所有者因此必须是 Registry。
//
// 语义等同「预先放入 controllers[""]」：for("") 命中它而不是现建。
func (r *Registry) SetFallback(c *Controller) {
	r.mu.Lock()
	existing := r.controllers[""]
	r.mu.Unlock()

	if c == nil {
		r.mu.Lock()
		delete(r.controllers, "")
		r.mu.Unlock()
		return
	}

	// 公共配置照常注入，否则外部传入的实例会缺 notify / grantHandler / sessionID。
	r.mu.Lock()
	r.applyCommonLocked(c, "")
	r.controllers[""] = c
	r.mu.Unlock()

	// 被替换掉的旧兜底实例若正卡在等待，必须解除，否则执行协程永久挂住。
	if existing != nil && existing != c {
		existing.LeavePlanMode()
	}
}

// SetNotify 给所有（含将来创建的）Controller 设置重绘回调。
//
// UI 只有一个渲染循环，因此重绘回调是全局的；状态是会话级的。
func (r *Registry) SetNotify(fn func()) {
	r.mu.Lock()
	r.notify = fn
	existing := make([]*Controller, 0, len(r.controllers))
	for _, c := range r.controllers {
		existing = append(existing, c)
	}
	r.mu.Unlock()

	for _, c := range existing {
		c.SetNotify(fn)
	}
}

// For 取或建指定会话的 Controller。
func (r *Registry) For(sessionID string) *Controller {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		// 回收后仍返回一个可用的临时实例：调用方（工具执行）不应该因为
		// 应用在退出而 panic，但也不会被持久保活。
		c := r.buildLocked(sessionID)
		return c
	}
	if c, ok := r.controllers[sessionID]; ok {
		return c
	}
	c := r.buildLocked(sessionID)
	r.controllers[sessionID] = c
	return c
}

// Get 只取不建；不存在时返回 nil。
func (r *Registry) Get(sessionID string) *Controller {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.controllers[sessionID]
}

// buildLocked 构造并注入公共配置。调用方需持有 r.mu。
func (r *Registry) buildLocked(sessionID string) *Controller {
	var c *Controller
	if r.factory != nil {
		c = r.factory(sessionID)
	}
	if c == nil {
		c = NewController()
	}
	r.applyCommonLocked(c, sessionID)
	return c
}

// applyCommonLocked 给已存在的 Controller 补齐 Registry 侧公共配置。
// 调用方需持有 r.mu。SetFallback 复用它，避免外部传入的实例缺 notify/grantHandler。
func (r *Registry) applyCommonLocked(c *Controller, sessionID string) {
	if c == nil {
		return
	}
	if r.notify != nil {
		c.SetNotify(r.notify)
	}
	if r.grantHandler != nil {
		sid := sessionID
		handler := r.grantHandler
		c.SetGrantHandler(func(grants []AllowedPrompt) { handler(sid, grants) })
	}
	// 自动继续开关是应用级偏好：新建 Controller 必须继承注册时已知的值。
	c.SetAskAutoContinue(r.askAutoContinue)
	// 方案落盘按会话分文件：否则两个会话的方案会互相覆盖。
	// setSessionID 对空串不生效，兜底实例保持「由 provider 决定」的默认语义。
	c.setSessionID(sessionID)
}

// SetAskAutoContinue 统一更新所有 Controller 的「提问自动继续」开关。
//
// 关闭时 Controller 会停止当前提问的计时器并让它们继续等待（原版语义：
// 关闭后当前和之后注册的提问都永久等待）；重新开启只影响之后新注册的提问。
func (r *Registry) SetAskAutoContinue(enabled bool) {
	r.mu.Lock()
	r.askAutoContinue = enabled
	list := make([]*Controller, 0, len(r.controllers))
	for _, c := range r.controllers {
		list = append(list, c)
	}
	r.mu.Unlock()

	for _, c := range list {
		c.SetAskAutoContinue(enabled)
	}
}

// SetGrantHandler 注入方案批准后的授权回调（带会话 ID）。
// 只作用于之后创建的 Controller；应用启动时调用即可。
func (r *Registry) SetGrantHandler(fn func(sessionID string, grants []AllowedPrompt)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.grantHandler = fn
}

// IsAnyInPlanMode 报告是否有任意会话处于计划模式。
//
// 权限层的 planModeProvider 用它做兜底（无会话身份时的历史路径）。
// 有会话身份时应改用 IsInPlanModeFor——按会话判定才正确。
func (r *Registry) IsAnyInPlanMode() bool {
	r.mu.Lock()
	list := make([]*Controller, 0, len(r.controllers))
	for _, c := range r.controllers {
		list = append(list, c)
	}
	r.mu.Unlock()
	for _, c := range list {
		if c.IsInPlanMode() {
			return true
		}
	}
	return false
}

// IsInPlanModeFor 报告指定会话是否处于计划模式。
// sessionID 为空时退化为「任意会话」（与历史行为一致）。
func (r *Registry) IsInPlanModeFor(sessionID string) bool {
	if sessionID == "" {
		return r.IsAnyInPlanMode()
	}
	c := r.Get(sessionID)
	return c != nil && c.IsInPlanMode()
}

// Close 回收指定会话的 Controller，并解除它的阻塞等待。
//
// 必须显式解除：Controller 可能正卡在 AwaitApproval / AskQuestions 上，
// 直接丢弃实例会让执行协程永远等下去（goroutine 泄漏 + 轮次永不结束）。
func (r *Registry) Close(sessionID string) {
	r.mu.Lock()
	c := r.controllers[sessionID]
	delete(r.controllers, sessionID)
	r.mu.Unlock()
	if c != nil {
		c.LeavePlanMode()
	}
}

// CloseAll 回收全部 Controller 并停止创建。
func (r *Registry) CloseAll() {
	r.mu.Lock()
	all := r.controllers
	r.controllers = make(map[string]*Controller)
	r.closed = true
	r.mu.Unlock()
	for _, c := range all {
		c.LeavePlanMode()
	}
}

// SessionIDs 返回当前持有 Controller 的会话（诊断用）。
func (r *Registry) SessionIDs() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	ids := make([]string, 0, len(r.controllers))
	for id := range r.controllers {
		ids = append(ids, id)
	}
	return ids
}
