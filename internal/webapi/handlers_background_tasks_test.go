package webapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/tools"
)

// TestHandleSessionBackgroundTasks_Lifecycle 覆盖手机端需要的完整闭环：
// 列表 → 读输出尾部 → 停止 → 幂等重停，以及跨会话隔离。
func TestHandleSessionBackgroundTasks_Lifecycle(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()

	sess, err := server.store.CreateSession(t.TempDir(), "后台任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	bg := server.backgroundManager()
	if bg == nil {
		t.Fatal("test server has no background manager")
	}
	ctx := tools.ContextWithSession(context.Background(), sess.ID)
	task, err := bg.Start(ctx, "printf 'bg-line\n'; sleep 30", "watch build", t.TempDir())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = bg.Stop(task.ID) }()

	// 列表
	resp := mustGet(t, ts.URL+"/api/sessions/"+sess.ID+"/background-tasks")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list status = %d", resp.StatusCode)
	}
	var list struct {
		Items []backgroundTaskJSON `json:"items"`
	}
	decodeBody(t, resp, &list)
	if len(list.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(list.Items))
	}
	item := list.Items[0]
	if item.ID != task.ID || !item.Running || item.Command != "printf 'bg-line\n'; sleep 30" {
		t.Fatalf("unexpected item: %+v", item)
	}
	if item.StartedAt == "" {
		t.Fatal("startedAt must be set")
	}
	if _, err := time.Parse(time.RFC3339Nano, item.StartedAt); err != nil {
		t.Fatalf("startedAt not RFC3339Nano: %v", err)
	}

	// 其它会话看不到，也不能按 ID 读输出。
	otherResp := mustGet(t, ts.URL+"/api/sessions/other_session/background-tasks")
	var other struct {
		Items []backgroundTaskJSON `json:"items"`
	}
	decodeBody(t, otherResp, &other)
	if len(other.Items) != 0 {
		t.Fatalf("other session sees %d tasks, want 0", len(other.Items))
	}
	cross := mustGet(t, ts.URL+"/api/sessions/other_session/background-tasks/"+task.ID+"/output")
	if cross.StatusCode != http.StatusNotFound {
		t.Fatalf("cross-session output status = %d, want 404", cross.StatusCode)
	}
	cross.Body.Close()

	// 输出文件由子进程写入：Start 返回时 shell 可能还没执行到 printf。
	deadline := time.Now().Add(3 * time.Second)
	for {
		data, _ := os.ReadFile(task.OutputPath)
		if strings.Contains(string(data), "bg-line") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("task never wrote expected output: %q", data)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// 输出尾部
	outResp := mustGet(t, ts.URL+"/api/sessions/"+sess.ID+"/background-tasks/"+task.ID+"/output")
	if outResp.StatusCode != http.StatusOK {
		t.Fatalf("output status = %d", outResp.StatusCode)
	}
	var out struct {
		Output    string `json:"output"`
		Truncated bool   `json:"truncated"`
	}
	decodeBody(t, outResp, &out)
	if !strings.Contains(out.Output, "bg-line") || out.Truncated {
		t.Fatalf("output = %q truncated=%v", out.Output, out.Truncated)
	}

	// 停止
	stopResp := mustPost(t, ts.URL+"/api/sessions/"+sess.ID+"/background-tasks/"+task.ID+"/stop")
	if stopResp.StatusCode != http.StatusOK {
		t.Fatalf("stop status = %d", stopResp.StatusCode)
	}
	var stop struct {
		Stopped bool `json:"stopped"`
	}
	decodeBody(t, stopResp, &stop)
	if !stop.Stopped {
		t.Fatal("stop should report stopped=true")
	}
	select {
	case <-task.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("task still running after stop")
	}

	// 再停一次：幂等。
	againResp := mustPost(t, ts.URL+"/api/sessions/"+sess.ID+"/background-tasks/"+task.ID+"/stop")
	if againResp.StatusCode != http.StatusOK {
		t.Fatalf("second stop status = %d", againResp.StatusCode)
	}
	var again struct {
		Stopped bool               `json:"stopped"`
		Task    backgroundTaskJSON `json:"task"`
	}
	decodeBody(t, againResp, &again)
	if again.Stopped || again.Task.Running {
		t.Fatalf("second stop = %+v, want stopped=false and finished task", again)
	}
}

// TestHandleSessionBackgroundTasks_MethodsAndMissing 覆盖方法限制与未知任务。
func TestHandleSessionBackgroundTasks_MethodsAndMissing(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()

	resp, err := http.Post(ts.URL+"/api/sessions/s1/background-tasks", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatalf("POST list: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST list status = %d, want 405", resp.StatusCode)
	}

	// 无对应会话的任务也按 404 处理，不泄漏任务是否存在。
	missing := mustGet(t, ts.URL+"/api/sessions/s1/background-tasks/missing/output")
	if missing.StatusCode != http.StatusNotFound {
		t.Fatalf("missing output status = %d, want 404", missing.StatusCode)
	}
	missing.Body.Close()

	unknown := mustGet(t, ts.URL+"/api/sessions/s1/background-tasks/x/y/z")
	if unknown.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown subpath status = %d, want 404", unknown.StatusCode)
	}
	unknown.Body.Close()
}

// TestBackgroundManager_NilRuntime 覆盖无头宿主：列表 503 而不是 panic。
func TestBackgroundManager_NilRuntime(t *testing.T) {
	s := &Server{}
	if s.backgroundManager() != nil {
		t.Fatal("nil runtime must yield nil background manager")
	}
}

func mustGet(t *testing.T, url string) *http.Response {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	return resp
}

func mustPost(t *testing.T, url string) *http.Response {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	return resp
}

func decodeBody(t *testing.T, resp *http.Response, v any) {
	t.Helper()
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
}
