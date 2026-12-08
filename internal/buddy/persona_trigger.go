package buddy

// persona_trigger.go：把画像蒸馏接到「伙伴主会话轮次结束」。
//
// 为什么必须接上：DistillPersona 本身只是能力，没有触发点就是死代码 ——
// 这正是我们此前批评 dream 包「有实现却从不运行」的同一个问题，所以要在
// 实现的同时就把它接到真实链路上。
//
// 为什么用事件订阅而不是在 Send 里跟着跑：Send 只是把消息投递进队列，
// 轮次是异步执行的，Send 返回时对话还没结束。只有终态事件才代表「这一轮
// 的记忆已经沉淀完」，此时蒸馏才有新事实可吸收。

import (
	"context"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
)

// TurnEventSource 是「订阅所有会话终态事件」的最小抽象。
//
// 用接口而不是直接依赖 agentservice.Service：buddy 包不该为一次订阅把整个
// agent service 的依赖面拉进来，测试里也更好替换。
type TurnEventSource interface {
	// SubscribeTurnEvents 返回事件通道与退订函数；事件只推实时、不重放。
	SubscribeTurnEvents() (<-chan types.TurnEvent, func())
}

// serviceTurnSource 是 agent service 的事件流适配。
//
// 放在 buddy 包内而不是各宿主各写一份：桌面与无头宿主的触发逻辑必须完全
// 一致，复制两遍迟早分叉。
//
// 这里用「函数注入」而不是定义一个返回流的接口：Go 的接口方法签名要求
// 返回类型精确一致，任何包装层（返回 *NotableStream 之类）都无法满足
// 自定义的 stream 接口，写出来的断言会静默失配，导致蒸馏永远不跑。
// 由宿主把订阅动作包成两个函数最省事，也最不容易写错。
type serviceTurnSource struct {
	subscribe func() (<-chan types.TurnEvent, func())
}

// NewServiceTurnSource 用「订阅函数」构造事件源；fn 为 nil 时返回 nil。
func NewServiceTurnSource(subscribe func() (<-chan types.TurnEvent, func())) TurnEventSource {
	if subscribe == nil {
		return nil
	}
	return serviceTurnSource{subscribe: subscribe}
}

func (s serviceTurnSource) SubscribeTurnEvents() (<-chan types.TurnEvent, func()) {
	return s.subscribe()
}

// ModelProvider 提供蒸馏用的模型客户端；nil 表示此刻不可用。
//
// 用函数而不是字段：模型客户端会随配置热重载被替换，构造期固定一份会
// 一直用到过期配置。
type ModelProvider func() loop.ModelClient

// PersonaTrigger 在伙伴主会话每轮结束时尝试蒸馏画像。
//
// 内部走 DistillIfNeeded 的节流：真正的模型调用最多每 24h 一次，所以即使
// 每轮都触发也不会产生额外开销。这里只负责「在正确时点尝试」。
type PersonaTrigger struct {
	svc     *Service
	source  TurnEventSource
	models  ModelProvider
	started bool
	stop    func()
}

// NewPersonaTrigger 创建触发器。models 为 nil 时每次都会跳过。
func NewPersonaTrigger(svc *Service, source TurnEventSource, models ModelProvider) *PersonaTrigger {
	return &PersonaTrigger{svc: svc, source: source, models: models}
}

// Start 开始监听；重复调用无副作用。source 为 nil 时静默不做事。
func (t *PersonaTrigger) Start() {
	if t == nil || t.source == nil || t.started {
		return
	}
	t.started = true

	ch, cancel := t.source.SubscribeTurnEvents()
	t.stop = cancel

	go func() {
		for ev := range ch {
			// 只关心终态：中途的工具事件不代表记忆已沉淀完。
			if ev.Kind != types.EventTurnFinished {
				continue
			}
			t.HandleTurnFinished(ev.SessionID)
		}
	}()
}

// Stop 停止监听。幂等。
func (t *PersonaTrigger) Stop() {
	if t == nil || !t.started {
		return
	}
	if t.stop != nil {
		t.stop()
		t.stop = nil
	}
	t.started = false
}

// HandleTurnFinished 判断该会话是否属于某个伙伴，是则尝试蒸馏。
//
// 会话 → 伙伴用 store 反查，而不是自己维护一张表：权威关系本来就在
// buddy_session_links 里，复制一份迟早不一致。
func (t *PersonaTrigger) HandleTurnFinished(sessionID string) {
	if t == nil || t.svc == nil || sessionID == "" {
		return
	}
	ctx := context.Background()
	buddyID, ok := t.svc.buddyOfSession(ctx, sessionID)
	if !ok {
		return
	}
	if t.models == nil {
		return
	}
	model := t.models()
	if model == nil {
		// 模型未配置时静默跳过：画像蒸馏是尽力而为的维护动作，
		// 不该因为宿主没配模型而刷错误日志。
		return
	}
	_, _ = t.svc.DistillPersonaIfNeeded(ctx, buddyID, model)
}

// buddyOfSession 反查某会话属于哪个伙伴。
//
// 只有 canonical 会话需要画像：delegation 是派出去的任务，它的记忆属于
// 目标任务的项目库，与「用户是谁」无关。
func (s *Service) buddyOfSession(ctx context.Context, sessionID string) (string, bool) {
	if s == nil || s.store == nil || sessionID == "" {
		return "", false
	}
	link, err := s.store.LinkForSession(ctx, sessionID)
	if err != nil || link == nil {
		return "", false
	}
	if link.Role != RoleCanonical {
		return "", false
	}
	return link.BuddyID, true
}
