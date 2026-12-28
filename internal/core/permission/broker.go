package permission

// broker.go：permission.Broker 的内核实现——交互请求表
// （kernel-ui-decoupling-spec.md §10.2）。
//
// 职责：登记审批请求（RequestID + FIFO 顺序）、发 permission.asked 事件、
// 阻塞等 RespondPermission 或 ctx 取消。展示与「拒绝并停止」是 adapter 的事，
// 这里只管路由与等待——任何前端不必再实现 Broker，消费事件 + 调 Respond 即可。
//
// 双通道（设计说明）：事件是远端订阅通道；OnAsked / OnSettled 是嵌入式宿主
// （UI）的本地快路径——直调与测试场景没有 sink，也能出卡与收卡。
// 展示态按 RequestID 键控，双通道幂等。

import (
	"context"
	"encoding/json"
	"sync"

	"liyp.cc/cofellow/internal/core/types"
)

// AskedSnapshot 是一条待审批请求的纯数据快照（OnAsked 回调与 Snapshot 用）。
// 只存值不存 Request：展示期不持有内核可能回收的引用（与 UI 侧原实现同一原则）。
type AskedSnapshot struct {
	RequestID string
	SessionID string
	ToolName  string
	// ToolCallID 是模型本次工具调用的 ID，供协议适配层把审批卡与工具卡绑定。
	ToolCallID string
	Risk       Risk
	Reason     string
	Input      json.RawMessage
}

// brokerEntry 一条等待中的审批。
type brokerEntry struct {
	snap   AskedSnapshot
	answer chan Decision
}

// RequestBroker 是内核侧审批请求表。并发安全：
// 多会话并行时可以同时有多条 Ask 在等待，各自按 RequestID 答复。
type RequestBroker struct {
	mu        sync.Mutex
	entries   map[string]*brokerEntry
	order     []string // FIFO：先来先答（Pending 与 UI 顶卡都依赖它）
	onAsked   func(AskedSnapshot)
	onSettled func(requestID string)
	risk      RiskClassifier
}

// NewRequestBroker 创建空请求表。
func NewRequestBroker() *RequestBroker {
	return &RequestBroker{entries: make(map[string]*brokerEntry)}
}

// SetOnAsked 注册「新请求出现」回调（嵌入式 UI 本地快路径）。
// 回调在 AskPermission 的执行协程上同步调用，不得阻塞。
func (b *RequestBroker) SetOnAsked(fn func(AskedSnapshot)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.onAsked = fn
}

// SetOnSettled 注册「请求结束」回调（答复或 ctx 取消都会触发）。
// UI 据此回收展示态；回调不得阻塞。
func (b *RequestBroker) SetOnSettled(fn func(requestID string)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.onSettled = fn
}

// SetRiskClassifier 注入风险分级（内核 bash AST 分级）。
// 未注入时按 RiskDangerous 处理——与旧 UI 展示默认一致（不确定就问）。
func (b *RequestBroker) SetRiskClassifier(fn RiskClassifier) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.risk = fn
}

// AskPermission 实现 Broker：登记 → 发事件 → 展示 → 阻塞等待。
//
// 语义与改造前 UI 的实现逐条对齐（那是实测过的基线）：
//   - ctx 取消（用户停止）返回 ctx.Err()，调用方把剩余调用补为失败，不悬空 ToolCall；
//   - 答复与取消都回收请求表并触发 onSettled，绝不留幽灵卡。
func (b *RequestBroker) AskPermission(ctx context.Context, req Request) (Decision, error) {
	snap := AskedSnapshot{
		RequestID:  types.NewRequestID(),
		SessionID:  req.SessionID,
		ToolName:   req.ToolName,
		ToolCallID: req.ToolCallID,
		Risk:       b.classify(req),
		Reason:     req.Meta.Description,
		Input:      append(json.RawMessage(nil), req.Input...),
	}
	entry := &brokerEntry{snap: snap, answer: make(chan Decision, 1)}

	b.mu.Lock()
	if b.entries == nil {
		b.entries = make(map[string]*brokerEntry)
	}
	b.entries[snap.RequestID] = entry
	b.order = append(b.order, snap.RequestID)
	onAsked := b.onAsked
	onSettled := b.onSettled
	b.mu.Unlock()

	// outcome 记录本次等待的结局，供 settled 事件使用（defer 里读）。
	outcome := types.SettleOutcomeCancelled
	defer func() {
		b.remove(snap.RequestID)
		if onSettled != nil {
			onSettled(snap.RequestID)
		}
		// 结算事件必须在所有退出路径上发出：答复、ctx 取消（停止轮次）都走
		// 这个 defer。远端订阅者据此撤卡；顺序上晚于 asked，Seq 继续单调。
		types.EmitTurnEvent(ctx, types.EventPermissionSettled, types.InteractionSettledPayload{
			RequestID: snap.RequestID,
			SessionID: snap.SessionID,
			Outcome:   outcome,
		})
	}()

	// 事件先于展示回调：远端订阅者与本地卡片看到同一事实。
	types.EmitTurnEvent(ctx, types.EventPermissionAsked, types.PermissionAskedPayload{
		RequestID:  snap.RequestID,
		SessionID:  snap.SessionID,
		ToolName:   snap.ToolName,
		ToolCallID: snap.ToolCallID,
		Risk:       riskToken(snap.Risk),
		Reason:     snap.Reason,
		Input:      string(snap.Input),
	})
	if onAsked != nil {
		onAsked(snap)
	}

	select {
	case d := <-entry.answer:
		// 允许 = 作答；拒绝 = 用户明确不批准（declined）。
		if d.Kind == Deny {
			outcome = types.SettleOutcomeDeclined
		} else {
			outcome = types.SettleOutcomeAnswered
		}
		return d, nil
	case <-ctx.Done():
		return Decision{}, ctx.Err()
	}
}

// RespondPermission 按 RequestID 答复。返回 false 表示 ID 未知、过期或已答复——
// 调用方必须把 false 当作过期动作丢弃，**绝不**改投给「当前」的等待者
// （手机/Bot adapter 没有「当前显示」概念，只能按 ID 答）。
func (b *RequestBroker) RespondPermission(requestID string, d Decision) bool {
	b.mu.Lock()
	entry, ok := b.entries[requestID]
	if ok {
		delete(b.entries, requestID)
		b.removeFromOrderLocked(requestID)
	}
	b.mu.Unlock()
	if !ok {
		return false
	}
	// 容量 1 且只消费一次：等待方若已因 ctx 取消退出，这里不阻塞。
	select {
	case entry.answer <- d:
	default:
	}
	return true
}

// Pending 返回仍在等待的请求快照（FIFO 顺序），供 Snapshot 的 pendingInteractions 用。
func (b *RequestBroker) Pending() []AskedSnapshot {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]AskedSnapshot, 0, len(b.order))
	for _, id := range b.order {
		if e, ok := b.entries[id]; ok {
			out = append(out, e.snap)
		}
	}
	return out
}

// classify 计算风险等级；无分类器时保守取 RiskDangerous。
func (b *RequestBroker) classify(req Request) Risk {
	b.mu.Lock()
	fn := b.risk
	b.mu.Unlock()
	if fn != nil {
		return fn(req.ToolName, req.Input)
	}
	return RiskDangerous
}

// riskToken 把 Risk 映射为事件契约里的字符串。
// Risk 是 int 枚举，直接转 string 会得到单 rune——必须显式映射。
func riskToken(r Risk) string {
	switch r {
	case RiskDestructive:
		return "destructive"
	case RiskDangerous:
		return "dangerous"
	default:
		return "normal"
	}
}

// remove 删除一条等待记录。
func (b *RequestBroker) remove(requestID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.entries, requestID)
	b.removeFromOrderLocked(requestID)
}

// removeFromOrderLocked 从 FIFO 顺序里摘掉一条。调用方需持有 b.mu。
func (b *RequestBroker) removeFromOrderLocked(requestID string) {
	for i, id := range b.order {
		if id == requestID {
			b.order = append(b.order[:i], b.order[i+1:]...)
			break
		}
	}
}
