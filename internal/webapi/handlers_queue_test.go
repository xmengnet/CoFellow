package webapi

// handlers_queue_test.go：远端队列接口的最小契约。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebServer_QueueEmptyAndValidation(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{}

	id := createTestSession(t, ts, client)

	resp, err := client.Get(ts.URL + "/api/sessions/" + id + "/queue")
	if err != nil {
		t.Fatalf("get queue: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("queue status = %d", resp.StatusCode)
	}
	var payload struct {
		Items  []map[string]any `json:"items"`
		Paused bool             `json:"paused"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatalf("decode queue: %v", err)
	}
	if payload.Items == nil || len(payload.Items) != 0 {
		t.Fatalf("empty queue items = %+v, want []", payload.Items)
	}

	// 缺 ref 是 400，不能默默删掉别的队列项。
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/sessions/"+id+"/queue/remove", strings.NewReader(`{}`))
	bad, err := client.Do(req)
	if err != nil {
		t.Fatalf("remove: %v", err)
	}
	bad.Body.Close()
	if bad.StatusCode != http.StatusBadRequest {
		t.Fatalf("remove without ref status = %d, want 400", bad.StatusCode)
	}

	// 没有 seat 的会话不能恢复队列。
	resume, err := client.Post(ts.URL+"/api/sessions/"+id+"/queue/resume", "application/json", nil)
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	resume.Body.Close()
	if resume.StatusCode != http.StatusConflict {
		t.Fatalf("resume status = %d, want 409", resume.StatusCode)
	}
}

func TestWebServer_InterruptWithoutRunningTurn(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{}

	id := createTestSession(t, ts, client)
	resp, err := client.Post(ts.URL+"/api/sessions/"+id+"/interrupt", "application/json", nil)
	if err != nil {
		t.Fatalf("interrupt: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("interrupt status = %d, want 400", resp.StatusCode)
	}
}
