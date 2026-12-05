package webapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/agent/service"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

func TestWebServer_TruncateAndSearch(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	// 建两个会话：一个标题命中，一个正文命中
	sessA, err := server.service.CreateSession(t.Context(), service.CreateSessionRequest{
		WorkspacePath: server.cfg.WorkspacePath,
		Title:         "重构登录弹窗",
		Channel:       "web",
	})
	if err != nil {
		t.Fatalf("CreateSession A: %v", err)
	}
	sessB, err := server.service.CreateSession(t.Context(), service.CreateSessionRequest{
		WorkspacePath: server.cfg.WorkspacePath,
		Title:         "无关标题",
		Channel:       "web",
	})
	if err != nil {
		t.Fatalf("CreateSession B: %v", err)
	}

	// 给 B 播种两条消息（user + assistant），验证正文搜索与截断
	seed, err := server.store.LoadSession(sessB.ID)
	if err != nil {
		t.Fatalf("LoadSession B: %v", err)
	}
	seed.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("请帮我检查 zustand 状态管理")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("已检查完毕，结果如下")},
	}
	if err := server.store.SaveSession(seed); err != nil {
		t.Fatalf("SaveSession B: %v", err)
	}

	// 1) 标题命中
	respA, err := client.Get(ts.URL + "/api/sessions/search?q=" + "登录")
	if err != nil {
		t.Fatalf("search title: %v", err)
	}
	defer respA.Body.Close()
	if respA.StatusCode != http.StatusOK {
		t.Fatalf("search title status = %d", respA.StatusCode)
	}
	var hitsA struct {
		Hits []sessionSearchHit `json:"hits"`
	}
	_ = json.NewDecoder(respA.Body).Decode(&hitsA)
	if len(hitsA.Hits) != 1 || hitsA.Hits[0].ID != sessA.ID || hitsA.Hits[0].MatchedIn != "title" {
		t.Errorf("expected title hit on sessA, got %+v", hitsA.Hits)
	}

	// 2) 正文命中 + 摘要非空
	respB, err := client.Get(ts.URL + "/api/sessions/search?q=zustand")
	if err != nil {
		t.Fatalf("search body: %v", err)
	}
	defer respB.Body.Close()
	var hitsB struct {
		Hits []sessionSearchHit `json:"hits"`
	}
	_ = json.NewDecoder(respB.Body).Decode(&hitsB)
	if len(hitsB.Hits) != 1 || hitsB.Hits[0].ID != sessB.ID || hitsB.Hits[0].MatchedIn != "body" {
		t.Fatalf("expected body hit on sessB, got %+v", hitsB.Hits)
	}
	if !strings.Contains(hitsB.Hits[0].Snippet, "zustand") {
		t.Errorf("snippet should contain query, got %q", hitsB.Hits[0].Snippet)
	}

	// 3) 空查询拒绝
	respEmpty, err := client.Get(ts.URL + "/api/sessions/search?q=")
	if err != nil {
		t.Fatalf("search empty: %v", err)
	}
	defer respEmpty.Body.Close()
	if respEmpty.StatusCode != http.StatusBadRequest {
		t.Errorf("expected 400 for empty q, got %d", respEmpty.StatusCode)
	}

	// 4) 截断到 index=1（保留第 0 条），返回快照
	truncBody := strings.NewReader(`{"index": 1}`)
	truncResp, err := client.Post(fmt.Sprintf("%s/api/sessions/%s/truncate", ts.URL, sessB.ID), "application/json", truncBody)
	if err != nil {
		t.Fatalf("truncate: %v", err)
	}
	defer truncResp.Body.Close()
	if truncResp.StatusCode != http.StatusOK {
		t.Fatalf("truncate status = %d", truncResp.StatusCode)
	}
	var snap service.Snapshot
	if err := json.NewDecoder(truncResp.Body).Decode(&snap); err != nil {
		t.Fatalf("decode truncate snapshot: %v", err)
	}
	if snap.Session == nil || len(snap.Session.Messages) != 1 {
		t.Fatalf("expected 1 message after truncate, got %+v", snap.Session)
	}
	if snap.Session.Messages[0].Content.PlainText() != "请帮我检查 zustand 状态管理" {
		t.Errorf("unexpected remaining message: %q", snap.Session.Messages[0].Content.PlainText())
	}

	// 5) 越界索引拒绝
	badResp, err := client.Post(fmt.Sprintf("%s/api/sessions/%s/truncate", ts.URL, sessB.ID), "application/json", strings.NewReader(`{"index": 99}`))
	if err != nil {
		t.Fatalf("truncate out-of-range: %v", err)
	}
	defer badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Errorf("expected 400 for out-of-range truncate, got %d", badResp.StatusCode)
	}
}

func TestWebServer_SkillDetailSettingsAndMCP(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	// 1) 未知技能 404
	missResp, err := client.Get(ts.URL + "/api/skills/definitely-not-a-skill")
	if err != nil {
		t.Fatalf("skill detail: %v", err)
	}
	defer missResp.Body.Close()
	if missResp.StatusCode != http.StatusNotFound {
		t.Errorf("expected 404 for unknown skill, got %d", missResp.StatusCode)
	}

	// 2) 若环境中存在技能，则详情接口应返回 content
	listResp, _ := client.Get(ts.URL + "/api/skills")
	var skillList struct {
		Skills []struct {
			Name string `json:"name"`
		} `json:"skills"`
	}
	_ = json.NewDecoder(listResp.Body).Decode(&skillList)
	listResp.Body.Close()
	if len(skillList.Skills) > 0 {
		name := skillList.Skills[0].Name
		detailResp, err := client.Get(ts.URL + "/api/skills/" + name)
		if err != nil {
			t.Fatalf("skill detail by name: %v", err)
		}
		defer detailResp.Body.Close()
		if detailResp.StatusCode != http.StatusOK {
			t.Errorf("expected 200 for skill %q, got %d", name, detailResp.StatusCode)
		}
		var detail struct {
			Name    string `json:"name"`
			Content string `json:"content"`
		}
		_ = json.NewDecoder(detailResp.Body).Decode(&detail)
		if detail.Name != name {
			t.Errorf("expected name %q, got %q", name, detail.Name)
		}
	}

	// 3) 个性化指令：初始为空 → 保存 → 读回
	getInstr, _ := client.Get(ts.URL + "/api/settings/user-instructions")
	if getInstr.StatusCode != http.StatusOK {
		t.Fatalf("GET user-instructions status = %d", getInstr.StatusCode)
	}
	getInstr.Body.Close()

	putBody := strings.NewReader(`{"content":"- 优先使用纯 Go 实现\n- 不要引入 CGO"}`)
	putReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/settings/user-instructions", putBody)
	putReq.Header.Set("Content-Type", "application/json")
	putResp, err := client.Do(putReq)
	if err != nil {
		t.Fatalf("PUT user-instructions: %v", err)
	}
	defer putResp.Body.Close()
	if putResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT user-instructions status = %d", putResp.StatusCode)
	}

	getInstr2, err := client.Get(ts.URL + "/api/settings/user-instructions")
	if err != nil {
		t.Fatalf("GET user-instructions (2): %v", err)
	}
	defer getInstr2.Body.Close()
	var instrData struct {
		Content  string `json:"content"`
		FilePath string `json:"filePath"`
	}
	_ = json.NewDecoder(getInstr2.Body).Decode(&instrData)
	if !strings.Contains(instrData.Content, "优先使用纯 Go 实现") {
		t.Errorf("user instructions not persisted, got %q", instrData.Content)
	}
	if !strings.HasSuffix(instrData.FilePath, "AGENTS.md") {
		t.Errorf("expected AGENTS.md file path, got %q", instrData.FilePath)
	}

	// 4) 超限内容拒绝（100 KiB 上限 + 1 字节）
	big := strings.NewReader(fmt.Sprintf(`{"content":%q}`, strings.Repeat("x", 100*1024+1)))
	bigReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/settings/user-instructions", big)
	bigReq.Header.Set("Content-Type", "application/json")
	bigResp, err := client.Do(bigReq)
	if err != nil {
		t.Fatalf("PUT oversize: %v", err)
	}
	defer bigResp.Body.Close()
	if bigResp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("expected 413 for oversize instructions, got %d", bigResp.StatusCode)
	}

	// 5) MCP 服务器清单可读
	mcpResp, err := client.Get(ts.URL + "/api/mcp/servers")
	if err != nil {
		t.Fatalf("GET mcp servers: %v", err)
	}
	defer mcpResp.Body.Close()
	if mcpResp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 for mcp servers, got %d", mcpResp.StatusCode)
	}
}

// TestWebServer_MoveSessionBetweenProjects 覆盖侧栏分组规范 §4.2「移动走 PATCH」：
// 会话的项目归属是唯一事实（Session.ProjectID），移入/移出/目标不存在三种路径都必须明确。
func TestWebServer_MoveSessionBetweenProjects(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	// 1) 建项目与未归类会话
	projResp, err := client.Post(ts.URL+"/api/projects", "application/json",
		strings.NewReader(`{"name":"分组测试项目","path":"/tmp/group-test"}`))
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	defer projResp.Body.Close()
	var proj struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(projResp.Body).Decode(&proj)
	if proj.ID == "" {
		t.Fatal("expected project id")
	}

	// 1.1) 尝试在不存在的项目中新建会话 → 400（防拼错产生孤儿分组）
	badCreateResp, err := client.Post(ts.URL+"/api/sessions", "application/json",
		strings.NewReader(`{"title":"非法项目任务","projectId":"proj_nonexistent_123"}`))
	if err != nil {
		t.Fatalf("create session with bad project: %v", err)
	}
	defer badCreateResp.Body.Close()
	if badCreateResp.StatusCode != http.StatusBadRequest {
		t.Errorf("expected 400 when creating session under unknown project, got %d", badCreateResp.StatusCode)
	}

	sessResp, err := client.Post(ts.URL+"/api/sessions", "application/json",
		strings.NewReader(`{"title":"未归类任务"}`))
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	defer sessResp.Body.Close()
	var sess struct {
		ID        string `json:"id"`
		ProjectID string `json:"projectId"`
	}
	_ = json.NewDecoder(sessResp.Body).Decode(&sess)
	if sess.ProjectID != "" {
		t.Fatalf("new session should start unclassified, got %q", sess.ProjectID)
	}

	patch := func(body string) *http.Response {
		req, _ := http.NewRequest(http.MethodPatch, fmt.Sprintf("%s/api/sessions/%s", ts.URL, sess.ID), strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("PATCH session: %v", err)
		}
		return resp
	}

	// 2) 移入项目
	moveIn := patch(fmt.Sprintf(`{"projectId":%q}`, proj.ID))
	defer moveIn.Body.Close()
	if moveIn.StatusCode != http.StatusOK {
		t.Fatalf("move into project status = %d", moveIn.StatusCode)
	}
	var snap service.Snapshot
	_ = json.NewDecoder(moveIn.Body).Decode(&snap)
	if snap.Session == nil || snap.Session.ProjectID != proj.ID {
		t.Fatalf("expected projectId %q after move, got %+v", proj.ID, snap.Session)
	}

	// 3) 目标项目不存在 → 400，且不落盘成孤儿
	bad := patch(`{"projectId":"proj_not_exists"}`)
	defer bad.Body.Close()
	if bad.StatusCode != http.StatusBadRequest {
		t.Errorf("expected 400 for unknown project, got %d", bad.StatusCode)
	}

	// 4) 移回「任务」组（空串），允许
	moveOut := patch(`{"projectId":""}`)
	defer moveOut.Body.Close()
	if moveOut.StatusCode != http.StatusOK {
		t.Fatalf("move out status = %d", moveOut.StatusCode)
	}
	var snapOut service.Snapshot
	_ = json.NewDecoder(moveOut.Body).Decode(&snapOut)
	if snapOut.Session == nil || snapOut.Session.ProjectID != "" {
		t.Errorf("expected unclassified after move out, got %+v", snapOut.Session)
	}

	// 5) 列表接口应立刻反映归属（single source of truth）
	listResp, err := client.Get(ts.URL + "/api/sessions?projectId=" + proj.ID)
	if err != nil {
		t.Fatalf("list sessions: %v", err)
	}
	defer listResp.Body.Close()
	var listData struct {
		Sessions []session.SessionMeta `json:"sessions"`
	}
	_ = json.NewDecoder(listResp.Body).Decode(&listData)
	if len(listData.Sessions) != 0 {
		t.Errorf("expected 0 sessions under project after move out, got %d", len(listData.Sessions))
	}
}

// TestWebServer_PatchSessionUnread 手机端打开会话后要能把未读清掉。
func TestWebServer_PatchSessionUnread(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	resp, err := client.Post(ts.URL+"/api/sessions", "application/json", strings.NewReader(`{"title":"未读测试"}`))
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	defer resp.Body.Close()
	var sess struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&sess)
	if sess.ID == "" {
		t.Fatal("expected session id")
	}

	patch := func(body string) service.Snapshot {
		req, _ := http.NewRequest(http.MethodPatch, fmt.Sprintf("%s/api/sessions/%s", ts.URL, sess.ID), strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("PATCH session: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("PATCH status = %d, want 200", resp.StatusCode)
		}
		var snap service.Snapshot
		_ = json.NewDecoder(resp.Body).Decode(&snap)
		return snap
	}

	if snap := patch(`{"unread":true}`); snap.Session == nil || !snap.Session.Unread {
		t.Fatalf("expected unread=true, got %+v", snap.Session)
	}
	if snap := patch(`{"unread":false}`); snap.Session == nil || snap.Session.Unread {
		t.Fatalf("expected unread=false, got %+v", snap.Session)
	}
}
