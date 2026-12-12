package service

import (
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// TestService_EmitTurnEventForwardsToChildSessionHost 锁定「子会话事件要送到
// 本地宿主的子会话快路径」：桌面靠它把子代理增量实时画进已打开的侧栏 tab。
// 之前只进了 hub（Web/手机订阅有），桌面 OnEvent 收不到，导致侧栏停在打开时的
// 那一步、必须重新点胶囊才刷新。
func TestService_EmitTurnEventForwardsToChildSessionHost(t *testing.T) {
	var got []types.TurnEvent
	svc := New(Deps{OnChildSessionEvent: func(ev types.TurnEvent) { got = append(got, ev) }})

	svc.EmitTurnEvent(types.TurnEvent{SessionID: "sess_child", Kind: types.EventText})

	if len(got) != 1 {
		t.Fatalf("OnChildSessionEvent calls = %d, want 1", len(got))
	}
	if got[0].SessionID != "sess_child" {
		t.Fatalf("forwarded session = %q, want sess_child", got[0].SessionID)
	}
}
