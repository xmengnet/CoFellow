package service

import (
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

// TestMarkSessionViewed_RecordsAndBroadcasts 桌面查看某会话时：
// ViewedAt 能读到该时刻，且跨会话关注流收到一条 session.viewed。
func TestMarkSessionViewed_RecordsAndBroadcasts(t *testing.T) {
	svc := New(Deps{})
	sub := svc.SubscribeNotable()
	defer sub.Close()

	at := time.Now()
	svc.MarkSessionViewed("sess_a", at)

	if got := svc.ViewedAt([]string{"sess_a"})["sess_a"]; !got.Equal(at) {
		t.Fatalf("ViewedAt = %v, want %v", got, at)
	}

	select {
	case ev := <-sub.C():
		if ev.Kind != types.EventSessionViewed || ev.SessionID != "sess_a" {
			t.Fatalf("unexpected event: %+v", ev)
		}
		if !ev.At.Equal(at) {
			t.Fatalf("event At = %v, want %v", ev.At, at)
		}
	case <-time.After(time.Second):
		t.Fatal("notable stream did not receive session.viewed")
	}
}

// TestMarkSessionViewed_ThrottlesBroadcast 同一会话在节流窗口内重复查看只广播一次，
// 但 ViewedAt 每次都更新到最新时刻（列表接口要最新值）。
func TestMarkSessionViewed_ThrottlesBroadcast(t *testing.T) {
	svc := New(Deps{})
	sub := svc.SubscribeNotable()
	defer sub.Close()

	base := time.Now()
	svc.MarkSessionViewed("sess_a", base)
	// 窗口内第二次：不广播，但 ViewedAt 前进。
	svc.MarkSessionViewed("sess_a", base.Add(time.Second))

	if got := svc.ViewedAt([]string{"sess_a"})["sess_a"]; !got.Equal(base.Add(time.Second)) {
		t.Fatalf("ViewedAt = %v, want latest", got)
	}

	// 第一条广播必须收到。
	select {
	case ev := <-sub.C():
		if ev.Kind != types.EventSessionViewed {
			t.Fatalf("unexpected event: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("first session.viewed not broadcast")
	}
	// 窗口内的第二次不应再广播。
	select {
	case ev := <-sub.C():
		t.Fatalf("throttled session.viewed leaked: %+v", ev)
	case <-time.After(50 * time.Millisecond):
	}
}

// TestMarkSessionViewed_DoesNotEnterSessionRing session.viewed 只走关注流，
// 不进会话事件环：它的 Seq 恒为 0，混进重放缓冲会污染 (turnId, seq) 语义。
func TestMarkSessionViewed_DoesNotEnterSessionRing(t *testing.T) {
	svc := New(Deps{})
	svc.MarkSessionViewed("sess_a", time.Now())

	// 会话级订阅从 fromSeq=0 重放：不应看到 session.viewed。
	sub := svc.Subscribe("sess_a", 0)
	defer sub.Close()
	select {
	case ev := <-sub.C():
		if ev.Kind == types.EventSessionViewed {
			t.Fatalf("session.viewed leaked into session ring: %+v", ev)
		}
	case <-time.After(50 * time.Millisecond):
	}
}

// TestViewedAt_OnlyReturnsKnownSessions 未查看过的会话不出现在结果里。
func TestViewedAt_OnlyReturnsKnownSessions(t *testing.T) {
	svc := New(Deps{})
	svc.MarkSessionViewed("sess_a", time.Now())

	got := svc.ViewedAt([]string{"sess_a", "sess_b"})
	if _, ok := got["sess_b"]; ok {
		t.Fatal("unknown session must not be reported")
	}
	if _, ok := got["sess_a"]; !ok {
		t.Fatal("viewed session missing")
	}
}
