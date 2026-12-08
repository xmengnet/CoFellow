package webapi

// handlers_context_test.go：手机/远控用 /clear 与 /compact 的 HTTP 契约。

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/types"
)

func createTestSession(t *testing.T, ts *httptest.Server, client *http.Client) string {
	t.Helper()
	resp, err := client.Post(ts.URL+"/api/sessions", "application/json", strings.NewReader(`{"title":"context"}`))
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	defer resp.Body.Close()
	var sess struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&sess); err != nil {
		t.Fatalf("decode session: %v", err)
	}
	if sess.ID == "" {
		t.Fatal("created session has no id")
	}
	return sess.ID
}

func TestWebServer_ClearSessionDropsContextAndKeepsSession(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{}

	id := createTestSession(t, ts, client)

	// 先放两条消息，清空后必须只剩会话壳。
	sess, err := server.store.LoadSession(id)
	if err != nil {
		t.Fatalf("load session: %v", err)
	}
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("q")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("a")},
	}
	types.EnsureMessageIDs(sess.Messages, sess.ID)
	if err := server.store.SaveSession(sess); err != nil {
		t.Fatalf("seed session: %v", err)
	}

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/sessions/"+id+"/clear", bytes.NewReader(nil))
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("clear: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("clear status = %d, want 200", resp.StatusCode)
	}

	loaded, err := server.store.LoadSession(id)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if len(loaded.Messages) != 0 || len(loaded.TurnUsages) != 0 {
		t.Fatalf("context not cleared: messages=%d usages=%d", len(loaded.Messages), len(loaded.TurnUsages))
	}
	if loaded.ID != id || loaded.Title != sess.Title {
		t.Fatalf("session identity changed: %+v", loaded)
	}
}

func TestWebServer_ClearSessionRejectsRunningSession(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{}

	id := createTestSession(t, ts, client)
	seat, err := server.service.Seats().Seat(id)
	if err != nil {
		t.Fatalf("seat: %v", err)
	}
	if _, err := seat.Submit(agentsession.Submission{
		SessionID: id,
		Content:   types.NewTextContent("hold"),
	}); err != nil {
		t.Fatalf("submit hold: %v", err)
	}

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/sessions/"+id+"/clear", bytes.NewReader(nil))
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("clear: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("clear while running status = %d, want 409", resp.StatusCode)
	}
}

func TestWebServer_CompactSessionEmptySession(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{}

	id := createTestSession(t, ts, client)
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/sessions/"+id+"/compact", bytes.NewReader(nil))
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("compact start: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("compact start status = %d, want 202", resp.StatusCode)
	}

	// 空会话的压缩错误由轮询结果带回，POST 本身只负责启动。
	status := waitCompactStatus(t, ts.URL+"/api/sessions/"+id+"/compact", client)
	if !strings.Contains(status, "会话为空") {
		t.Fatalf("compact status = %q, want empty-session error", status)
	}
}

func TestWebServer_CompactSessionRequiresStartedJob(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{}

	id := createTestSession(t, ts, client)
	resp, err := client.Get(ts.URL + "/api/sessions/" + id + "/compact")
	if err != nil {
		t.Fatalf("compact status: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("compact status before start = %d, want 404", resp.StatusCode)
	}
}

func waitCompactStatus(t *testing.T, url string, client *http.Client) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := client.Get(url)
		if err != nil {
			t.Fatalf("poll compact: %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("poll compact status = %d: %s", resp.StatusCode, body)
		}
		var status struct {
			Running bool   `json:"running"`
			Error   string `json:"error"`
		}
		if err := json.Unmarshal(body, &status); err != nil {
			t.Fatalf("decode compact status: %v", err)
		}
		if !status.Running {
			return status.Error
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("compact did not finish in 5s")
	return ""
}

// /compact 的 POST body 带 instructions 时不能报错：空 body、空 JSON、
// 带指令三种形态都必须被接受（手机与 Web 各自的写法不同）。
func TestWebServer_CompactSessionAcceptsInstructionsBody(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{}

	cases := []struct {
		name string
		body string
	}{
		{name: "empty body", body: ""},
		{name: "empty object", body: "{}"},
		{name: "with instructions", body: `{"instructions":"focus on test output"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id := createTestSession(t, ts, client)
			var reader io.Reader = strings.NewReader(tc.body)
			if tc.body == "" {
				reader = nil
			}
			req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/sessions/"+id+"/compact", reader)
			req.Header.Set("Content-Type", "application/json")
			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("compact start: %v", err)
			}
			defer resp.Body.Close()
			// 202 表示任务已登记；空会话的失败由轮询结果带回，
			// 这里只关心 body 解析没有把请求打回 400。
			if resp.StatusCode != http.StatusAccepted {
				body, _ := io.ReadAll(resp.Body)
				t.Fatalf("compact start status = %d, want 202: %s", resp.StatusCode, body)
			}
		})
	}
}
