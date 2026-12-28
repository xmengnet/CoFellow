package webapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/memory/store"
	"liyp.cc/cofellow/internal/session"
)

func setupTestServer(t *testing.T) (*Server, func()) {
	t.Helper()

	tmpDir := t.TempDir()
	appHome := filepath.Join(tmpDir, "app_home")
	wsDir := filepath.Join(tmpDir, "workspace")
	_ = os.MkdirAll(appHome, 0755)
	_ = os.MkdirAll(wsDir, 0755)

	config.SetCustomAppHome(appHome)

	ctx, cancel := context.WithCancel(context.Background())
	server, err := NewServer(ctx, ServerConfig{
		Host:          "127.0.0.1",
		Port:          0, // 测试时不绑定固定端口
		WorkspacePath: wsDir,
	})
	if err != nil {
		cancel()
		t.Fatalf("NewServer failed: %v", err)
	}

	cleanup := func() {
		cancel()
		_ = server.Stop(context.Background())
		config.SetCustomAppHome("")
	}

	return server, cleanup
}

func TestWebServer_StaticAndConfigRoutes(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()

	// 1. 验证静态页面根路径
	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("GET / failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected status 200 for /, got %d", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "CoFellow") {
		t.Errorf("expected HTML to contain 'CoFellow', got: %s", string(body)[:min(100, len(body))])
	}

	// 2. 验证配置 API
	respCfg, err := http.Get(ts.URL + "/api/config")
	if err != nil {
		t.Fatalf("GET /api/config failed: %v", err)
	}
	defer respCfg.Body.Close()

	if respCfg.StatusCode != http.StatusOK {
		t.Errorf("expected status 200 for /api/config, got %d", respCfg.StatusCode)
	}
	var cfgData map[string]any
	if err := json.NewDecoder(respCfg.Body).Decode(&cfgData); err != nil {
		t.Fatalf("failed to decode config JSON: %v", err)
	}
	if cfgData["appName"] != config.AppName {
		t.Errorf("expected appName %q, got %v", config.AppName, cfgData["appName"])
	}
}

func TestWebServer_SessionLifecycleAndSSE(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()

	client := &http.Client{Timeout: 5 * time.Second}

	// 1. 创建新会话
	createReqBody := strings.NewReader(`{"title": "Test Web Session"}`)
	createResp, err := client.Post(ts.URL+"/api/sessions", "application/json", createReqBody)
	if err != nil {
		t.Fatalf("POST /api/sessions failed: %v", err)
	}
	defer createResp.Body.Close()

	if createResp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d", createResp.StatusCode)
	}
	var createdSess session.Session
	if err := json.NewDecoder(createResp.Body).Decode(&createdSess); err != nil {
		t.Fatalf("failed to decode created session: %v", err)
	}
	if createdSess.ID == "" {
		t.Fatalf("expected non-empty session ID")
	}

	// 2. 获取会话列表
	listResp, err := client.Get(ts.URL + "/api/sessions")
	if err != nil {
		t.Fatalf("GET /api/sessions failed: %v", err)
	}
	defer listResp.Body.Close()

	var listData struct {
		Sessions []session.SessionMeta `json:"sessions"`
	}
	if err := json.NewDecoder(listResp.Body).Decode(&listData); err != nil {
		t.Fatalf("failed to decode session list: %v", err)
	}
	if len(listData.Sessions) != 1 || listData.Sessions[0].ID != createdSess.ID {
		t.Errorf("unexpected session list: %+v", listData.Sessions)
	}

	// 3. 查询单会话快照
	snapResp, err := client.Get(fmt.Sprintf("%s/api/sessions/%s", ts.URL, createdSess.ID))
	if err != nil {
		t.Fatalf("GET /api/sessions/{id} failed: %v", err)
	}
	defer snapResp.Body.Close()

	if snapResp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 OK for snapshot, got %d", snapResp.StatusCode)
	}

	// 4. 测试 SSE 连接建立与响应头
	sseReq, _ := http.NewRequest("GET", fmt.Sprintf("%s/api/sessions/%s/events", ts.URL, createdSess.ID), nil)
	sseCtx, sseCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer sseCancel()
	sseReq = sseReq.WithContext(sseCtx)

	sseClient := &http.Client{}
	sseResp, err := sseClient.Do(sseReq)
	if err != nil {
		t.Fatalf("SSE request failed: %v", err)
	}
	defer sseResp.Body.Close()

	if sseResp.Header.Get("Content-Type") != "text/event-stream" {
		t.Errorf("expected text/event-stream, got %s", sseResp.Header.Get("Content-Type"))
	}

	// 5. 删除会话
	delReq, _ := http.NewRequest("DELETE", fmt.Sprintf("%s/api/sessions/%s", ts.URL, createdSess.ID), nil)
	delResp, err := client.Do(delReq)
	if err != nil {
		t.Fatalf("DELETE /api/sessions/{id} failed: %v", err)
	}
	defer delResp.Body.Close()

	if delResp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 OK for delete, got %d", delResp.StatusCode)
	}

	// 再次查询应返回 404
	afterDelResp, err := client.Get(fmt.Sprintf("%s/api/sessions/%s", ts.URL, createdSess.ID))
	if err != nil {
		t.Fatalf("GET after delete failed: %v", err)
	}
	defer afterDelResp.Body.Close()
	if afterDelResp.StatusCode != http.StatusNotFound {
		t.Errorf("expected 404 after delete, got %d", afterDelResp.StatusCode)
	}
}

func TestWebServer_ModelsAndSessionPatch(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	// 1. 测试 GET /api/models
	resp, err := client.Get(ts.URL + "/api/models")
	if err != nil {
		t.Fatalf("GET /api/models failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 OK, got %d", resp.StatusCode)
	}
	var modelsData map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&modelsData); err != nil {
		t.Fatalf("decode models json failed: %v", err)
	}
	if _, ok := modelsData["reasoningLevels"]; !ok {
		t.Errorf("expected reasoningLevels in models response")
	}
	// reasoningLevels 现在只是「已知档位词汇表」，不再是全局硬编码七档。
	// 它必须由各模型的声明汇总而来：配置里没有模型声明档位时应当是空数组。
	knownLevels, _ := modelsData["reasoningLevels"].([]any)
	providers, _ := modelsData["providers"].([]any)
	var declared bool
	for _, raw := range providers {
		p, _ := raw.(map[string]any)
		models, _ := p["models"].([]any)
		for _, rawModel := range models {
			m, _ := rawModel.(map[string]any)
			if lv, _ := m["reasoningLevels"].([]any); len(lv) > 0 {
				declared = true
			}
		}
	}
	if !declared && len(knownLevels) != 0 {
		t.Errorf("没有模型声明档位时 reasoningLevels 应为空，got %v", knownLevels)
	}
	// 每个模型都应带上能力形态，供前端按 toggle/levels 渲染不同控件。
	for _, raw := range providers {
		p, _ := raw.(map[string]any)
		models, _ := p["models"].([]any)
		for _, rawModel := range models {
			m, _ := rawModel.(map[string]any)
			if _, ok := m["reasoningMode"]; !ok {
				// reasoningMode 是 omitempty：没有结论的模型不带该键，这是允许的。
				// 但一旦带 reasoningLevels 就必须有形态，否则前端不知道该画什么。
				if levels, _ := m["reasoningLevels"].([]any); len(levels) > 0 {
					t.Errorf("模型 %v 有档位但缺少 reasoningMode", m["id"])
				}
			}
		}
	}

	// 2. 测试 POST /api/models 切换全局模型
	postModelBody := strings.NewReader(`{"providerId": "anthropic", "modelId": "claude-3-7-sonnet", "reasoningLevel": "high"}`)
	postResp, err := client.Post(ts.URL+"/api/models", "application/json", postModelBody)
	if err != nil {
		t.Fatalf("POST /api/models failed: %v", err)
	}
	defer postResp.Body.Close()
	if postResp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 OK, got %d", postResp.StatusCode)
	}

	// 3. 创建会话并通过 PATCH 更新会话模型与思考强度
	createResp, _ := client.Post(ts.URL+"/api/sessions", "application/json", strings.NewReader(`{"title": "Model Patch Test"}`))
	var sess session.Session
	_ = json.NewDecoder(createResp.Body).Decode(&sess)
	createResp.Body.Close()

	patchReq, _ := http.NewRequest(http.MethodPatch, fmt.Sprintf("%s/api/sessions/%s", ts.URL, sess.ID), strings.NewReader(`{"modelId": "deepseek-reasoner", "reasoningLevel": "medium"}`))
	patchResp, err := client.Do(patchReq)
	if err != nil {
		t.Fatalf("PATCH /api/sessions/{id} failed: %v", err)
	}
	defer patchResp.Body.Close()
	if patchResp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 OK for patch, got %d", patchResp.StatusCode)
	}

	// 4. 测试 POST /api/sessions/{id}/model 专属接口
	sessModelReq, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/api/sessions/%s/model", ts.URL, sess.ID), strings.NewReader(`{"modelId": "gpt-4o", "reasoningLevel": "low"}`))
	sessModelResp, err := client.Do(sessModelReq)
	if err != nil {
		t.Fatalf("POST /api/sessions/{id}/model failed: %v", err)
	}
	defer sessModelResp.Body.Close()
	if sessModelResp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 OK for session model, got %d", sessModelResp.StatusCode)
	}
}

func TestWebServer_CapabilitiesAndWorkspace(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	// 在工作区中预置测试文件和子目录
	wsDir := server.cfg.WorkspacePath
	testSubDir := filepath.Join(wsDir, "src")
	_ = os.MkdirAll(testSubDir, 0755)
	testFile := filepath.Join(testSubDir, "hello.txt")
	_ = os.WriteFile(testFile, []byte("Hello CoFellow Web API"), 0644)

	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	// 1. GET /api/skills
	skillsResp, err := client.Get(ts.URL + "/api/skills")
	if err != nil {
		t.Fatalf("GET /api/skills failed: %v", err)
	}
	defer skillsResp.Body.Close()
	if skillsResp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 OK, got %d", skillsResp.StatusCode)
	}

	// 2. GET /api/tools
	toolsResp, err := client.Get(ts.URL + "/api/tools")
	if err != nil {
		t.Fatalf("GET /api/tools failed: %v", err)
	}
	defer toolsResp.Body.Close()
	if toolsResp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 OK, got %d", toolsResp.StatusCode)
	}

	// 3. GET /api/workspace/tree
	treeResp, err := client.Get(ts.URL + "/api/workspace/tree")
	if err != nil {
		t.Fatalf("GET /api/workspace/tree failed: %v", err)
	}
	defer treeResp.Body.Close()
	if treeResp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 OK, got %d", treeResp.StatusCode)
	}
	var treeData map[string]any
	_ = json.NewDecoder(treeResp.Body).Decode(&treeData)
	if treeData["root"] == nil {
		t.Errorf("expected non-nil root in workspace tree")
	}

	// 4. GET /api/workspace/file (正常读取)
	fileResp, err := client.Get(ts.URL + "/api/workspace/file?path=src/hello.txt")
	if err != nil {
		t.Fatalf("GET /api/workspace/file failed: %v", err)
	}
	defer fileResp.Body.Close()
	if fileResp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 OK for file read, got %d", fileResp.StatusCode)
	}
	var fileData struct {
		Content string `json:"content"`
		Name    string `json:"name"`
	}
	_ = json.NewDecoder(fileResp.Body).Decode(&fileData)
	if fileData.Content != "Hello CoFellow Web API" {
		t.Errorf("expected content 'Hello CoFellow Web API', got %q", fileData.Content)
	}

	// 5. GET /api/workspace/file (安全防御：越界拒绝)
	escapeResp, err := client.Get(ts.URL + "/api/workspace/file?path=../../etc/passwd")
	if err != nil {
		t.Fatalf("GET /api/workspace/file escape attempt failed: %v", err)
	}
	defer escapeResp.Body.Close()
	if escapeResp.StatusCode != http.StatusBadRequest {
		t.Errorf("expected 400 Bad Request for path traversal attempt, got %d", escapeResp.StatusCode)
	}
}

func TestWebServer_ForkSession(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	// 1. 创建原会话
	createResp, _ := client.Post(ts.URL+"/api/sessions", "application/json", strings.NewReader(`{"title": "Original Session"}`))
	var origSess session.Session
	_ = json.NewDecoder(createResp.Body).Decode(&origSess)
	createResp.Body.Close()

	// 2. 分叉会话
	forkReq := strings.NewReader(`{"title": "Forked Branch"}`)
	forkResp, err := client.Post(fmt.Sprintf("%s/api/sessions/%s/fork", ts.URL, origSess.ID), "application/json", forkReq)
	if err != nil {
		t.Fatalf("POST /api/sessions/{id}/fork failed: %v", err)
	}
	defer forkResp.Body.Close()
	if forkResp.StatusCode != http.StatusCreated {
		t.Errorf("expected 201 Created for fork, got %d", forkResp.StatusCode)
	}
	var forkedSess session.Session
	_ = json.NewDecoder(forkResp.Body).Decode(&forkedSess)
	if forkedSess.ID == "" || forkedSess.ID == origSess.ID {
		t.Errorf("expected new distinct session ID for fork, got %s", forkedSess.ID)
	}
	if forkedSess.Title != "Forked Branch" {
		t.Errorf("expected title 'Forked Branch', got %q", forkedSess.Title)
	}
}

// TestWebServer_ForkSessionToWorktree 验证 fork 接口的 worktree 参数：
// 子会话落到新的受管 worktree，项目身份仍是源仓库（对齐原版 forkToWorktree）。
func TestWebServer_ForkSessionToWorktree(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	server, cleanup := setupTestServer(t)
	defer cleanup()

	// 准备一个 git 仓库作为父会话的工作区。
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, out)
		}
	}
	runGit("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".")
	runGit("commit", "-qm", "init")

	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{Timeout: 60 * time.Second}

	// 创建父会话（workspacePath=repo），并写入一条可 fork 的历史。
	body := fmt.Sprintf(`{"title":"Parent","workspacePath":%q}`, repo)
	createResp, err := client.Post(ts.URL+"/api/sessions", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	var parent session.Session
	_ = json.NewDecoder(createResp.Body).Decode(&parent)
	createResp.Body.Close()
	parent.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "问题"}},
		{Role: types.RoleAssistant, Content: types.ModelMessageContent{IsText: true, Text: "回答"}},
	}
	if err := server.store.SaveSession(&parent); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	forkResp, err := client.Post(fmt.Sprintf("%s/api/sessions/%s/fork", ts.URL, parent.ID),
		"application/json", strings.NewReader(`{"worktree":true}`))
	if err != nil {
		t.Fatalf("fork to worktree: %v", err)
	}
	defer forkResp.Body.Close()
	if forkResp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d", forkResp.StatusCode)
	}
	var forked session.Session
	_ = json.NewDecoder(forkResp.Body).Decode(&forked)
	if forked.WorktreeRoot == "" {
		t.Fatalf("WorktreeRoot is empty: %+v", forked)
	}
	if forked.ProjectRoot != repo {
		t.Fatalf("ProjectRoot = %q, want %q", forked.ProjectRoot, repo)
	}
	if forked.WorkspacePath == repo {
		t.Fatalf("WorkspacePath should be the new worktree, got parent cwd %q", forked.WorkspacePath)
	}
	if _, err := os.Stat(forked.WorkspacePath); err != nil {
		t.Fatalf("worktree directory missing: %v", err)
	}
}

func TestWebServer_GitAndSystemRoutes(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	// 1. GET /api/health
	healthResp, err := client.Get(ts.URL + "/api/health")
	if err != nil {
		t.Fatalf("GET /api/health failed: %v", err)
	}
	defer healthResp.Body.Close()
	if healthResp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 OK for health, got %d", healthResp.StatusCode)
	}

	// 2. GET /api/system
	sysResp, err := client.Get(ts.URL + "/api/system")
	if err != nil {
		t.Fatalf("GET /api/system failed: %v", err)
	}
	defer sysResp.Body.Close()
	if sysResp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 OK for system, got %d", sysResp.StatusCode)
	}
	var sysData map[string]any
	_ = json.NewDecoder(sysResp.Body).Decode(&sysData)
	if sysData["appName"] != config.AppName {
		t.Errorf("expected appName %s, got %v", config.AppName, sysData["appName"])
	}

	// 3. GET /api/git/status (临时目录非 git 仓库时安全返回 isRepo: false)
	gitResp, err := client.Get(ts.URL + "/api/git/status")
	if err != nil {
		t.Fatalf("GET /api/git/status failed: %v", err)
	}
	defer gitResp.Body.Close()
	if gitResp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 OK for git status, got %d", gitResp.StatusCode)
	}
	var gitStatus GitStatusResponse
	_ = json.NewDecoder(gitResp.Body).Decode(&gitStatus)
	if gitStatus.IsRepo {
		t.Errorf("expected isRepo=false for empty temp dir")
	}

	// 4. GET /api/git/diff
	diffResp, err := client.Get(ts.URL + "/api/git/diff")
	if err != nil {
		t.Fatalf("GET /api/git/diff failed: %v", err)
	}
	defer diffResp.Body.Close()
	// 在非 git 仓库上 diff 预期返回 500 或空
}

func TestWebServer_Attachments(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	// 1. 上传一个模拟文件
	body := &strings.Builder{}
	writer := multipartNewHelper("test_image.png", "fake png image content", body)

	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/attachments", strings.NewReader(body.String()))
	if err != nil {
		t.Fatalf("create multipart request failed: %v", err)
	}
	req.Header.Set("Content-Type", writer)

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST /api/attachments failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 Created for attachment upload, got %d", resp.StatusCode)
	}

	var uploadRes struct {
		Attachments []AttachmentMeta `json:"attachments"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&uploadRes); err != nil {
		t.Fatalf("decode upload json failed: %v", err)
	}
	if len(uploadRes.Attachments) != 1 {
		t.Fatalf("expected 1 attachment, got %d", len(uploadRes.Attachments))
	}
	att := uploadRes.Attachments[0]
	if att.Name != "test_image.png" {
		t.Errorf("expected attachment name 'test_image.png', got %s", att.Name)
	}

	// 2. 读取下载刚刚上传的文件
	getResp, err := client.Get(ts.URL + att.URL)
	if err != nil {
		t.Fatalf("GET attachment URL failed: %v", err)
	}
	defer getResp.Body.Close()
	if getResp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 OK for attachment download, got %d", getResp.StatusCode)
	}
	data, _ := io.ReadAll(getResp.Body)
	if string(data) != "fake png image content" {
		t.Errorf("expected content 'fake png image content', got %q", string(data))
	}
}

func TestWebServer_ProjectsLifecycleAndSessionBinding(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	// 1. GET /api/projects 初始为空
	listResp, err := client.Get(ts.URL + "/api/projects")
	if err != nil {
		t.Fatalf("GET /api/projects failed: %v", err)
	}
	defer listResp.Body.Close()
	if listResp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 OK, got %d", listResp.StatusCode)
	}

	// 2. POST /api/projects 创建新项目
	projReq := strings.NewReader(`{
		"name": "CoFellow Web Project",
		"path": "/tmp/test-proj-workspace",
		"pinned": true,
		"execution": {
			"modelId": "claude-3-7-sonnet",
			"reasoningLevel": "high"
		}
	}`)
	createResp, err := client.Post(ts.URL+"/api/projects", "application/json", projReq)
	if err != nil {
		t.Fatalf("POST /api/projects failed: %v", err)
	}
	defer createResp.Body.Close()
	if createResp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 Created for project, got %d", createResp.StatusCode)
	}
	var createdProj struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Path string `json:"path"`
	}
	_ = json.NewDecoder(createResp.Body).Decode(&createdProj)
	if createdProj.ID == "" {
		t.Fatalf("expected non-empty project ID")
	}

	// 3. POST /api/sessions 绑定该 projectId 创建会话并自动继承项目模型偏好
	sessReq := strings.NewReader(fmt.Sprintf(`{"title": "Project Session 1", "projectId": "%s"}`, createdProj.ID))
	createSessResp, err := client.Post(ts.URL+"/api/sessions", "application/json", sessReq)
	if err != nil {
		t.Fatalf("POST /api/sessions with projectId failed: %v", err)
	}
	defer createSessResp.Body.Close()
	var createdSess session.Session
	_ = json.NewDecoder(createSessResp.Body).Decode(&createdSess)
	if createdSess.ProjectID != createdProj.ID {
		t.Errorf("expected session.ProjectID=%q, got %q", createdProj.ID, createdSess.ProjectID)
	}
	if createdSess.ModelID != "claude-3-7-sonnet" {
		t.Errorf("expected inherited modelId 'claude-3-7-sonnet', got %q", createdSess.ModelID)
	}

	// 4. GET /api/sessions?projectId=xxx 过滤该项目下的会话
	filteredResp, err := client.Get(fmt.Sprintf("%s/api/sessions?projectId=%s", ts.URL, createdProj.ID))
	if err != nil {
		t.Fatalf("GET /api/sessions?projectId=... failed: %v", err)
	}
	defer filteredResp.Body.Close()
	var filteredData struct {
		Sessions []session.SessionMeta `json:"sessions"`
	}
	_ = json.NewDecoder(filteredResp.Body).Decode(&filteredData)
	if len(filteredData.Sessions) != 1 || filteredData.Sessions[0].ID != createdSess.ID {
		t.Errorf("expected 1 session matching project, got %d", len(filteredData.Sessions))
	}

	// 5. PATCH /api/projects/{id} 更新项目
	patchReq := strings.NewReader(`{"name": "Renamed Web Project"}`)
	req, _ := http.NewRequest(http.MethodPatch, fmt.Sprintf("%s/api/projects/%s", ts.URL, createdProj.ID), patchReq)
	patchResp, err := client.Do(req)
	if err != nil {
		t.Fatalf("PATCH /api/projects/{id} failed: %v", err)
	}
	defer patchResp.Body.Close()
	if patchResp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 OK for patch project, got %d", patchResp.StatusCode)
	}

	// 6. DELETE /api/projects/{id} 删除项目
	delReq, _ := http.NewRequest(http.MethodDelete, fmt.Sprintf("%s/api/projects/%s", ts.URL, createdProj.ID), nil)
	delResp, err := client.Do(delReq)
	if err != nil {
		t.Fatalf("DELETE /api/projects/{id} failed: %v", err)
	}
	defer delResp.Body.Close()
	if delResp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 OK for delete project, got %d", delResp.StatusCode)
	}
}

func TestWebServer_UsageAutomationsAndMemory(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	// 1. GET /api/usage 测试使用量聚合统计
	usageResp, err := client.Get(ts.URL + "/api/usage?range=7d")
	if err != nil {
		t.Fatalf("GET /api/usage failed: %v", err)
	}
	defer usageResp.Body.Close()
	if usageResp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 OK for usage, got %d", usageResp.StatusCode)
	}
	var usageSnapshot struct {
		Range   string `json:"range"`
		Summary struct {
			TotalTokens int `json:"totalTokens"`
		} `json:"summary"`
	}
	if err := json.NewDecoder(usageResp.Body).Decode(&usageSnapshot); err != nil {
		t.Fatalf("decode usage snapshot failed: %v", err)
	}
	if usageSnapshot.Range != "7d" {
		t.Errorf("expected range '7d', got %s", usageSnapshot.Range)
	}

	// 2. 自动化计划任务生命周期 (GET, POST, TOGGLE, DELETE)
	autoListResp, err := client.Get(ts.URL + "/api/automations")
	if err != nil {
		t.Fatalf("GET /api/automations failed: %v", err)
	}
	defer autoListResp.Body.Close()
	if autoListResp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 OK for automations list, got %d", autoListResp.StatusCode)
	}

	createAutoReq := strings.NewReader(`{
		"title": "Hourly Code Lint",
		"prompt": "Run pnpm lint and fix minor warnings",
		"interval_minutes": 60,
		"recurring": true
	}`)
	createAutoResp, err := client.Post(ts.URL+"/api/automations", "application/json", createAutoReq)
	if err != nil {
		t.Fatalf("POST /api/automations failed: %v", err)
	}
	defer createAutoResp.Body.Close()
	if createAutoResp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 Created for automation, got %d", createAutoResp.StatusCode)
	}
	var createdAuto struct {
		ID     string `json:"id"`
		Title  string `json:"title"`
		Status string `json:"status"`
	}
	_ = json.NewDecoder(createAutoResp.Body).Decode(&createdAuto)
	if createdAuto.ID == "" {
		t.Fatalf("expected non-empty automation ID")
	}

	// 切换暂停状态
	toggleResp, err := client.Post(fmt.Sprintf("%s/api/automations/%s/toggle", ts.URL, createdAuto.ID), "application/json", nil)
	if err != nil {
		t.Fatalf("POST /api/automations/{id}/toggle failed: %v", err)
	}
	defer toggleResp.Body.Close()
	if toggleResp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 OK for toggle automation, got %d", toggleResp.StatusCode)
	}

	// 删除任务
	delAutoReq, _ := http.NewRequest(http.MethodDelete, fmt.Sprintf("%s/api/automations/%s", ts.URL, createdAuto.ID), nil)
	delAutoResp, err := client.Do(delAutoReq)
	if err != nil {
		t.Fatalf("DELETE /api/automations/{id} failed: %v", err)
	}
	defer delAutoResp.Body.Close()
	if delAutoResp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 OK for delete automation, got %d", delAutoResp.StatusCode)
	}

	// 3. 记忆知识检索与管理测试 (GET, SEARCH, DETAIL, DELETE)
	// 往测试 runtime 的 MemStore 保存一条测试记忆
	if server.runtime != nil && server.runtime.MemStore != nil {
		_ = server.runtime.MemStore.SaveMemory(&store.MemoryEntry{
			Name:        "prefer-pure-go",
			Title:       "优先使用纯 Go 零 CGO 实现",
			Description: "对于核心后台模块，优先使用无第三方 C 依赖的标准实现",
			Type:        store.TypeFeedback,
			Content:     "## 规则细节\n必须保持交叉编译友好。",
		})
	}

	memListResp, err := client.Get(ts.URL + "/api/memory")
	if err != nil {
		t.Fatalf("GET /api/memory failed: %v", err)
	}
	defer memListResp.Body.Close()
	if memListResp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 OK for memory list, got %d", memListResp.StatusCode)
	}
	var memListData struct {
		Memories []store.MemoryFileInfo `json:"memories"`
		Count    int                    `json:"count"`
	}
	_ = json.NewDecoder(memListResp.Body).Decode(&memListData)
	if memListData.Count == 0 {
		t.Errorf("expected at least 1 memory entry, got %d", memListData.Count)
	}

	// 搜索检索
	searchResp, err := client.Get(ts.URL + "/api/memory?query=pure-go")
	if err != nil {
		t.Fatalf("GET /api/memory?query=... failed: %v", err)
	}
	defer searchResp.Body.Close()
	var searchData struct {
		Memories []store.MemoryFileInfo `json:"memories"`
	}
	_ = json.NewDecoder(searchResp.Body).Decode(&searchData)
	if len(searchData.Memories) == 0 {
		t.Errorf("expected search match for 'pure-go', got 0")
	}

	// 读取单条详情
	detailResp, err := client.Get(ts.URL + "/api/memory/prefer-pure-go")
	if err != nil {
		t.Fatalf("GET /api/memory/{name} failed: %v", err)
	}
	defer detailResp.Body.Close()
	if detailResp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 OK for memory detail, got %d", detailResp.StatusCode)
	}
}

func multipartNewHelper(filename, content string, b *strings.Builder) string {
	boundary := "----WebKitFormBoundary7MA4YWxkTrZu0gW"
	b.WriteString("--" + boundary + "\r\n")
	b.WriteString("Content-Disposition: form-data; name=\"file\"; filename=\"" + filename + "\"\r\n")
	b.WriteString("Content-Type: image/png\r\n\r\n")
	b.WriteString(content + "\r\n")
	b.WriteString("--" + boundary + "--\r\n")
	return "multipart/form-data; boundary=" + boundary
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
