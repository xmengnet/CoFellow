package webapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"strings"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// TestHandleSessionSubagents_ListsChildSessions 验证列表接口的形状：
// 客户端靠 childSessionId 打开只读详情页，靠 status 决定显示「运行中/已结束」。
func TestHandleSessionSubagents_ListsChildSessions(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()

	parent, err := server.store.CreateSession(t.TempDir(), "父任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// 直接建两条子会话（跳过真实子智能体执行，只验证接口契约）。
	child, err := server.store.CreateSession(t.TempDir(), "调研子智能体查看方式")
	if err != nil {
		t.Fatalf("CreateSession(child): %v", err)
	}
	child.TaskType = session.SubagentTaskType
	child.ParentSessionID = parent.ID
	child.SubagentID = "agent_1"
	child.SubagentType = "explore"
	child.ParentToolCallID = "call_1"
	child.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("调研一下")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("报告正文")},
	}
	if err := server.store.SaveSession(child); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	resp, err := http.Get(ts.URL + "/api/sessions/" + parent.ID + "/subagents")
	if err != nil {
		t.Fatalf("GET subagents: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	var body struct {
		Items []struct {
			AgentID          string `json:"agentId"`
			ChildSessionID   string `json:"childSessionId"`
			SubagentType     string `json:"subagentType"`
			Title            string `json:"title"`
			Status           string `json:"status"`
			ParentToolCallID string `json:"parentToolCallId"`
			Running          bool   `json:"running"`
		} `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Items) != 1 {
		t.Fatalf("got %d items, want 1: %+v", len(body.Items), body.Items)
	}
	item := body.Items[0]
	if item.ChildSessionID != child.ID {
		t.Errorf("childSessionId = %q, want %q", item.ChildSessionID, child.ID)
	}
	if item.AgentID != "agent_1" || item.SubagentType != "explore" || item.ParentToolCallID != "call_1" {
		t.Errorf("identity fields wrong: %+v", item)
	}
	if item.Status != "completed" || item.Running {
		t.Errorf("status = %q running=%v, want completed/false", item.Status, item.Running)
	}

	// 子会话自身的快照必须标记 readOnly，客户端据此隐藏输入区。
	snapResp, err := http.Get(ts.URL + "/api/sessions/" + child.ID)
	if err != nil {
		t.Fatalf("GET child snapshot: %v", err)
	}
	defer snapResp.Body.Close()
	var snap struct {
		ReadOnly bool `json:"readOnly"`
		Session  *struct {
			Messages []types.ModelMessage `json:"messages"`
		} `json:"session"`
	}
	if err := json.NewDecoder(snapResp.Body).Decode(&snap); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	if !snap.ReadOnly {
		t.Error("subagent session snapshot must be readOnly")
	}
	if snap.Session == nil || len(snap.Session.Messages) != 2 {
		t.Errorf("child transcript not returned: %+v", snap.Session)
	}

	// 主任务列表不能出现子会话。
	listResp, err := http.Get(ts.URL + "/api/sessions")
	if err != nil {
		t.Fatalf("GET sessions: %v", err)
	}
	defer listResp.Body.Close()
	raw, _ := io.ReadAll(listResp.Body)
	if strings.Contains(string(raw), child.ID) {
		t.Errorf("subagent session leaked into main session list: %s", raw)
	}
}

// TestHandleSessionSubagents_EmptyListIsArray 验证空列表编码成 [] 而不是 null。
func TestHandleSessionSubagents_EmptyListIsArray(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()

	parent, err := server.store.CreateSession(t.TempDir(), "没有子智能体的任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	resp, err := http.Get(ts.URL + "/api/sessions/" + parent.ID + "/subagents")
	if err != nil {
		t.Fatalf("GET subagents: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(raw), `"items":[`) {
		t.Errorf("empty list must encode as [], got %s", raw)
	}
}
