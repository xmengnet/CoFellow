package webapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/project"
)

// 项目写成功必须回调 OnProjectsChanged：桌面侧栏是启动时读一次的内存快照，
// 手机经 webapi 直写 SQLite 项目表后不回调，桌面就看不到新项目（直到重启）。
// 这段测试锁住「每个写成功分支都通知，失败分支不通知」。
func TestHandleProjects_NotifiesOnWrites(t *testing.T) {
	tmp := newProjectTestServer(t)

	cases := []struct {
		name   string
		method string
		path   string
		body   string
		// wantNotified 表示这次请求是否应当触发回调。
		wantNotified bool
		// wantStatus 期望 HTTP 状态。
		wantStatus int
	}{
		{
			name:         "新建成功回调",
			method:       http.MethodPost,
			path:         "/api/projects",
			body:         `{"name":"手机建的","path":"/tmp/phone-proj"}`,
			wantNotified: true,
			wantStatus:   http.StatusCreated,
		},
		{
			name:         "新建失败（非法 body）不回调",
			method:       http.MethodPost,
			path:         "/api/projects",
			body:         `{not json`,
			wantNotified: false,
			wantStatus:   http.StatusBadRequest,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			tmp.server.onProjectsChanged = func() { calls++ }

			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			tmp.server.mux.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("状态码 %d，期望 %d，body=%s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if (calls > 0) != tc.wantNotified {
				t.Fatalf("回调次数 %d，期望是否回调=%v", calls, tc.wantNotified)
			}
		})
	}
}

// 改名/置顶（PATCH）与删除（DELETE）同样要回调。
func TestHandleProjectByID_NotifiesOnWrite(t *testing.T) {
	tmp := newProjectTestServer(t)

	// 先建一个项目拿到 ID（CreateProject 才有真实 ID）。
	created := &project.ProjectItem{Name: "demo", Path: "/tmp/demo-proj"}
	if err := tmp.server.projects.CreateProject(created); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	id := created.ID
	if id == "" {
		t.Fatal("CreateProject 应回填 ID")
	}

	// PATCH 改名
	calls := 0
	tmp.server.onProjectsChanged = func() { calls++ }
	rec := httptest.NewRecorder()
	tmp.server.mux.ServeHTTP(rec, httptest.NewRequest(
		http.MethodPatch, "/api/projects/"+id, strings.NewReader(`{"name":"改名后"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH 状态码 %d，body=%s", rec.Code, rec.Body.String())
	}
	if calls != 1 {
		t.Fatalf("PATCH 回调次数 %d，期望 1", calls)
	}

	// DELETE 删除
	calls = 0
	rec = httptest.NewRecorder()
	tmp.server.mux.ServeHTTP(rec, httptest.NewRequest(
		http.MethodDelete, "/api/projects/"+id, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE 状态码 %d，body=%s", rec.Code, rec.Body.String())
	}
	if calls != 1 {
		t.Fatalf("DELETE 回调次数 %d，期望 1", calls)
	}

	// 确认真的删掉了：GET 应 404。
	rec = httptest.NewRecorder()
	tmp.server.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/projects/"+id, nil))
	if rec.Code != http.StatusNotFound {
		var body map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		t.Fatalf("删除后 GET 状态码 %d，期望 404", rec.Code)
	}
}

type projectTestServer struct {
	server *Server
}

func newProjectTestServer(t *testing.T) projectTestServer {
	t.Helper()
	server, cleanup := setupTestServer(t)
	t.Cleanup(cleanup)
	return projectTestServer{server: server}
}
