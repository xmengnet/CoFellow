package webapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestNotableEventsEndpoint_RejectsNonGET 只接受 GET（SSE 是长连接读流）。
func TestNotableEventsEndpoint_RejectsNonGET(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	req := httptest.NewRequest(http.MethodPost, "/api/notable-events", nil)
	rec := httptest.NewRecorder()
	server.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}

// TestNotableEventsEndpoint_OpensEventStream 端点必须返回 SSE 响应头。
//
// 跨会话扇出本身在 internal/agent/service/notable_test.go 覆盖：
// 这里只验证 HTTP 层把订阅正确接成了 text/event-stream。
func TestNotableEventsEndpoint_OpensEventStream(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/api/notable-events")
	if err != nil {
		t.Fatalf("GET notable-events: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("content-type = %q, want text/event-stream", ct)
	}
	if cc := resp.Header.Get("Cache-Control"); !strings.Contains(cc, "no-cache") {
		t.Fatalf("cache-control = %q, want no-cache", cc)
	}
}

// TestNotableEventsEndpoint_NotShadowedBySessionsRoute 路由不能被
// /api/sessions/ 前缀分支吃掉：那会把 "notable-events" 当成会话路径。
//
// 用 POST 而不是 GET：GET 在这个端点是长连接，httptest.NewRecorder 的
// ctx 永不取消，handler 会一直阻塞在 select 里。POST 走同一条路由判定，
// 但会立即返回 405——只要不是 404 就说明路由没有被会话分支抢走。
func TestNotableEventsEndpoint_NotShadowedBySessionsRoute(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	req := httptest.NewRequest(http.MethodPost, "/api/notable-events", nil)
	rec := httptest.NewRecorder()
	server.mux.ServeHTTP(rec, req)

	if rec.Code == http.StatusNotFound {
		t.Fatalf("notable-events route was shadowed: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405 (route resolved to the notable handler)", rec.Code)
	}
}
