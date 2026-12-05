package webapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/permission"
)

// listEntry 是 /api/sessions 列表项里本测试关心的字段。
type listEntry struct {
	ID                  string `json:"id"`
	Running             bool   `json:"running"`
	AwaitingInteraction bool   `json:"awaitingInteraction"`
	ViewedAt            string `json:"viewedAt"`
}

// createSessionForActivityTest 建一个会话并返回它的 id。
func createSessionForActivityTest(t *testing.T, server *Server) string {
	t.Helper()

	req := httptest.NewRequest(http.MethodPost, "/api/sessions", strings.NewReader(`{"title":"activity"}`))
	rec := httptest.NewRecorder()
	server.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create session status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&created); err != nil || created.ID == "" {
		t.Fatalf("decode created session: %v (%s)", err, rec.Body.String())
	}
	return created.ID
}

// listSessionsForActivityTest 取列表并按 id 取一条。
func listSessionsForActivityTest(t *testing.T, server *Server, id string) listEntry {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, "/api/sessions", nil)
	rec := httptest.NewRecorder()
	server.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Sessions []listEntry `json:"sessions"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	for _, item := range body.Sessions {
		if item.ID == id {
			return item
		}
	}
	t.Fatalf("session %q not in list", id)
	return listEntry{}
}

// TestSessionsList_RunningActivity 列表必须带 running：手机端靠它画「运行中」。
//
// 事实来源是 seat 状态（与桌面侧栏同源），所以这里直接把 seat 置成 running，
// 不需要真的跑一轮。
func TestSessionsList_RunningActivity(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	id := createSessionForActivityTest(t, server)
	if got := listSessionsForActivityTest(t, server, id); got.Running {
		t.Fatal("idle session must not report running")
	}

	seat, err := server.service.Seats().Seat(id)
	if err != nil {
		t.Fatalf("seat: %v", err)
	}
	turnID, err := seat.Submit(agentsession.Submission{SessionID: id})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	defer seat.FinishTurn(turnID)

	if got := listSessionsForActivityTest(t, server, id); !got.Running {
		t.Fatal("running seat must be reported as running in the session list")
	}

	if !seat.FinishTurn(turnID) {
		t.Fatal("finish turn: seat was not running")
	}
	if got := listSessionsForActivityTest(t, server, id); got.Running {
		t.Fatal("finished turn must clear running in the session list")
	}
}

// TestSessionsList_AwaitingInteraction 列表必须带 awaitingInteraction：
// 审批在等待时手机端要能把该任务标成「待确认」。
func TestSessionsList_AwaitingInteraction(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	id := createSessionForActivityTest(t, server)

	answered := make(chan struct{})
	go func() {
		defer close(answered)
		_, _ = server.reqBroker.AskPermission(context.Background(), permission.Request{
			ToolName:  "bash",
			SessionID: id,
		})
	}()

	var requestID string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if pending := server.reqBroker.Pending(); len(pending) == 1 {
			requestID = pending[0].RequestID
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if requestID == "" {
		t.Fatal("approval request never registered")
	}

	if got := listSessionsForActivityTest(t, server, id); !got.AwaitingInteraction {
		t.Fatal("pending approval must be reported as awaitingInteraction")
	}

	server.reqBroker.RespondPermission(requestID, permission.Decision{Kind: permission.Allow})
	select {
	case <-answered:
	case <-time.After(2 * time.Second):
		t.Fatal("approval request never resolved")
	}

	if got := listSessionsForActivityTest(t, server, id); got.AwaitingInteraction {
		t.Fatal("answered approval must clear awaitingInteraction")
	}
}

// TestSessionsList_ViewedAt 列表必须带 viewedAt：手机端据此判断「PC 已看过」，
// 抑制重复推送。事实来源是 service 的进程内查看信号。
func TestSessionsList_ViewedAt(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	id := createSessionForActivityTest(t, server)
	if got := listSessionsForActivityTest(t, server, id); got.ViewedAt != "" {
		t.Fatalf("unviewed session must not report viewedAt, got %q", got.ViewedAt)
	}

	at := time.Now().UTC().Truncate(time.Second)
	server.service.MarkSessionViewed(id, at)

	got := listSessionsForActivityTest(t, server, id)
	if got.ViewedAt == "" {
		t.Fatal("viewed session must report viewedAt")
	}
	parsed, err := time.Parse(time.RFC3339, got.ViewedAt)
	if err != nil {
		t.Fatalf("parse viewedAt %q: %v", got.ViewedAt, err)
	}
	if !parsed.Equal(at) {
		t.Fatalf("viewedAt = %v, want %v", parsed, at)
	}
}
