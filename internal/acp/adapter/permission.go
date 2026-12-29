package adapter

import (
	"context"
	"sync"

	"liyp.cc/cofellow/internal/acp"
	"liyp.cc/cofellow/internal/core/permission"
)

// 权限选项 ID。客户端回包时按它区分四种决策。
const (
	optionAllowOnce    = "allow-once"
	optionAllowAlways  = "allow-always"
	optionRejectOnce   = "reject-once"
	optionRejectAlways = "reject-always"
)

// Broker 是 permission.Broker 的 ACP 实现：把内核的审批请求变成
// session/request_permission 反向请求，等客户端回包后翻译成 Decision。
//
// 为什么直接实现 Broker 而不是订阅 permission.asked 事件：
// 事件是「广播事实」，答复要按 RequestID 找回等待者；而 Broker 接口本身就是
// 「阻塞等一个决策」，与 ACP 的请求-响应语义一一对应，少一层状态同步。
type Broker struct {
	conn  *acp.Conn
	agent *Agent

	mu sync.Mutex
	// inflight 记录每个会话在等的权限请求。
	// session/cancel 到达时要把它们全部取消，否则工具会一直卡在等审批。
	inflight map[string][]*permCall
}

// permCall 是一条在等的审批请求。用指针身份做增删，
// 避免函数值不可比较带来的「删错项」。
type permCall struct {
	cancel context.CancelFunc
}

// AskPermission 实现 permission.Broker。
func (b *Broker) AskPermission(ctx context.Context, req permission.Request) (permission.Decision, error) {
	// 子智能体的审批带的是子会话 ID：沿 ParentSessionID 找到所属的 ACP 会话，
	// 否则子代理的所有需审批操作都会被拒。
	st := b.agent.resolveSession(req.SessionID)
	if st == nil {
		// 没有会话归属（无头测试等）：不能静默放行，按拒绝处理。
		return permission.Decision{Kind: permission.Deny, Reason: "未知会话，无法请求审批"}, nil
	}
	if st.isCancelled() {
		return permission.Decision{Kind: permission.Deny, Reason: "本轮已取消"}, nil
	}

	callID := req.ToolCallID
	if callID == "" {
		// 老调用方没带 ToolCallID：用工具名兜底，至少能让客户端把审批卡
		// 挂到某张工具卡上（可能挂错，但不会丢审批）。
		callID = "perm-" + req.ToolName
	}
	// 审批请求由工具 goroutine 直接发，而 tool_call 卡由投影 goroutine
	// 异步发——不保证顺序。客户端先收到 request_permission 再收到
	// tool_call 时，审批卡挂不上工具卡。这里补一次同步建卡（幂等）。
	//
	// 状态用 pending：此刻工具还没执行，正在等用户批准。批准后内核的
	// tool.start 会把它推进到 in_progress。
	if !st.hasCard(callID) {
		card := b.agent.toolCard(st, callID, req.ToolName, string(req.Input), acp.ToolStatusPending)
		st.markCard(callID)
		b.agent.sendUpdate(st, card)
	}
	spec := specFor(req.ToolName)
	in := parseInput(string(req.Input))
	title := spec.title(in)
	kind := spec.kind

	// 审批请求的 toolCall 要能独立描述这次操作：规范要求客户端从
	// kind / locations / content 渲染审批 UI，只给 title 时编辑器只能弹
	// 一个泛化对话框（看不到命令、也看不到将要写入的 diff）。
	toolCall := acp.ToolCallUpdate{
		ToolCallID: callID,
		Title:      &title,
		Kind:       &kind,
		RawInput:   rawOrNil(string(req.Input)),
		Content:    b.agent.previewContent(st, req.ToolName, string(req.Input), true),
	}
	if spec.locs != nil {
		toolCall.Locations = spec.locs(in)
	}

	params := acp.RequestPermissionParams{
		SessionID: st.id,
		ToolCall:  toolCall,
		Options:   permissionOptions(),
	}

	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	call := b.track(st.id, cancel)
	defer b.untrack(st.id, call)

	var resp acp.RequestPermissionResponse
	if rerr := b.conn.CallInto(cctx, "session/request_permission", params, &resp); rerr != nil {
		// 客户端断开、请求被取消、或没实现该方法：一律拒绝。
		// 规范明确要求「无法识别的结果不得当作批准」。
		return permission.Decision{Kind: permission.Deny, Reason: rerr.Message}, nil
	}
	return decisionFromOutcome(resp.Outcome), nil
}

// cancelSession 取消某会话所有在等的审批请求（session/cancel 时调用）。
func (b *Broker) cancelSession(sessionID string) {
	b.mu.Lock()
	calls := b.inflight[sessionID]
	delete(b.inflight, sessionID)
	b.mu.Unlock()
	for _, c := range calls {
		c.cancel()
	}
}

func (b *Broker) track(sessionID string, cancel context.CancelFunc) *permCall {
	call := &permCall{cancel: cancel}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.inflight == nil {
		b.inflight = make(map[string][]*permCall)
	}
	b.inflight[sessionID] = append(b.inflight[sessionID], call)
	return call
}

func (b *Broker) untrack(sessionID string, call *permCall) {
	b.mu.Lock()
	defer b.mu.Unlock()
	list := b.inflight[sessionID]
	for i, c := range list {
		if c == call {
			list = append(list[:i], list[i+1:]...)
			break
		}
	}
	if len(list) == 0 {
		delete(b.inflight, sessionID)
		return
	}
	b.inflight[sessionID] = list
}

// permissionOptions 返回给用户的四个选项。
//
// 顺序即展示顺序：允许在前、拒绝在后，与桌面审批卡一致。
func permissionOptions() []acp.PermissionOption {
	return []acp.PermissionOption{
		{OptionID: optionAllowOnce, Name: "允许一次", Kind: acp.PermAllowOnce},
		{OptionID: optionAllowAlways, Name: "本会话始终允许", Kind: acp.PermAllowAlways},
		{OptionID: optionRejectOnce, Name: "拒绝", Kind: acp.PermRejectOnce},
		{OptionID: optionRejectAlways, Name: "本会话始终拒绝", Kind: acp.PermRejectAlways},
	}
}

// decisionFromOutcome 把客户端的选择翻译成内核决策。
//
// 未知 optionId 一律按拒绝处理：规范要求不得把无法识别的结果当批准。
func decisionFromOutcome(o acp.PermissionOutcome) permission.Decision {
	if o.Outcome != acp.OutcomeSelected {
		return permission.Decision{Kind: permission.Deny, Reason: "用户取消了审批"}
	}
	switch o.OptionID {
	case optionAllowOnce:
		return permission.Decision{Kind: permission.Allow, Scope: permission.ScopeOnce}
	case optionAllowAlways:
		return permission.Decision{Kind: permission.Allow, Scope: permission.ScopeSession}
	case optionRejectOnce:
		return permission.Decision{Kind: permission.Deny, Scope: permission.ScopeOnce, Reason: "用户拒绝"}
	case optionRejectAlways:
		return permission.Decision{Kind: permission.Deny, Scope: permission.ScopeSession, Reason: "用户拒绝（本会话）"}
	default:
		return permission.Decision{Kind: permission.Deny, Reason: "无法识别的审批选项：" + o.OptionID}
	}
}
