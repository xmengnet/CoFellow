package webapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/project"
	"liyp.cc/cofellow/internal/session"
)

// TestWebServer_PrepareRunner_HotSync 验证会话级模型偏好与权限模式通过 PrepareRunner 真正热生效
func TestWebServer_PrepareRunner_HotSync(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	// 1. 创建会话并指定专属模型与权限偏好
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	cfg.Providers = append(cfg.Providers, config.ProviderConfig{
		ID:       "custom-prov",
		Name:     "Custom Provider",
		Protocol: "openai",
		BaseURL:  "http://127.0.0.1:9999",
		Models: []config.ModelSpec{
			{ID: "custom-model", Name: "Custom Model"},
		},
	})
	_ = config.SaveConfig(cfg)

	sess, err := server.store.CreateSession("/tmp/ws", "测试热同步")
	if err != nil {
		t.Fatalf("CreateSession failed: %v", err)
	}
	sess.ProviderID = "custom-prov"
	sess.ModelID = "custom-model"
	sess.ReasoningLevel = "high"
	sess.PermissionMode = "yolo"
	if err := server.store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession failed: %v", err)
	}

	// 2. 模拟 service.Submit，验证 PrepareRunner 的热切换机制
	// 获取该会话的 runner
	runner := server.runtime.NewSessionRunner(sess.ID, sess.WorkspacePath)
	if runner == nil {
		t.Fatal("runner must not be nil")
	}

	// 调用我们刚刚装配在 server 里的逻辑
	// 发起一次 submit 请求，触发 runTurnOnce 中的 PrepareRunner
	body, _ := json.Marshal(map[string]any{
		"text": "Hello runner",
	})
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/sessions/%s/submit", sess.ID), bytes.NewReader(body))
	w := httptest.NewRecorder()
	server.mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("submit failed: code=%d, body=%s", w.Code, w.Body.String())
	}

	// 3. 轮询等待异步任务起跑并触发 PrepareRunner
	deadline := time.Now().Add(2 * time.Second)
	var mode permission.Mode
	var prov, mod string
	for time.Now().Before(deadline) {
		mode = server.runtime.PermissionModeFor(sess.ID)
		prov, mod = runner.ModelIdentity()
		if string(mode) == "yolo" && prov == "custom-prov" && mod == "custom-model" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	if string(mode) != "yolo" {
		t.Fatalf("expected permission mode 'yolo', got %q", string(mode))
	}

	// 4. 验证 runner 的模型身份已被热同步
	if prov != "custom-prov" || mod != "custom-model" {
		t.Fatalf("expected runner model to be custom-prov/custom-model, got %s/%s", prov, mod)
	}
}

// TestWebServer_Submit_WithAttachments 验证 Submit 接口能正确组装多模态图片与文件附件
func TestWebServer_Submit_WithAttachments(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	// 创建测试图片文件：必须是真 PNG，附件路径会先解码再压到模型预算内。
	tmpDir := t.TempDir()
	imgPath := filepath.Join(tmpDir, "test.png")
	pngBytes, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	if err != nil {
		t.Fatalf("decode fixture png: %v", err)
	}
	if err := os.WriteFile(imgPath, pngBytes, 0644); err != nil {
		t.Fatalf("write fixture png: %v", err)
	}

	sess, err := server.store.CreateSession("/tmp/ws", "测试多模态")
	if err != nil {
		t.Fatalf("CreateSession failed: %v", err)
	}

	submitPayload := map[string]any{
		"text": "请分析这张图",
		"attachments": []AttachmentMeta{
			{
				ID:       "att_img_1",
				Name:     "test.png",
				Path:     imgPath,
				MimeType: "image/png",
				URL:      "/api/attachments/att_img_1",
			},
			{
				ID:       "att_doc_2",
				Name:     "spec.txt",
				Path:     "/tmp/spec.txt",
				MimeType: "text/plain",
				URL:      "/api/attachments/att_doc_2",
			},
		},
	}
	body, _ := json.Marshal(submitPayload)
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/sessions/%s/submit", sess.ID), bytes.NewReader(body))
	w := httptest.NewRecorder()
	server.mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("submit with attachments failed: code=%d, body=%s", w.Code, w.Body.String())
	}

	// 轮询等待执行协程将用户消息入库
	var updated *session.Session
	attachDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(attachDeadline) {
		if s, err := server.store.LoadSession(sess.ID); err == nil && len(s.Messages) > 0 {
			updated = s
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if updated == nil || len(updated.Messages) == 0 {
		t.Fatal("expected at least one message in history")
	}

	var userMsg *types.ModelMessage
	for i := len(updated.Messages) - 1; i >= 0; i-- {
		// 日期/指令等 synthetic 公告也占 user role，找真实用户输入时跳过。
		if updated.Messages[i].Role == types.RoleUser && !updated.Messages[i].Synthetic {
			userMsg = &updated.Messages[i]
			break
		}
	}
	if userMsg == nil {
		t.Fatal("expected user message in history")
	}
	if userMsg.Content.IsText {
		t.Fatal("expected structured blocks in Content, got pure text")
	}
	if len(userMsg.Content.Blocks) != 3 { // 1 text + 1 image + 1 file
		t.Fatalf("expected 3 blocks, got %d", len(userMsg.Content.Blocks))
	}

	imgBlock := userMsg.Content.Blocks[1]
	if imgBlock.Type != types.BlockImage || imgBlock.Name != "test.png" || !strings.HasPrefix(imgBlock.DataURL, "data:image/png;base64,") {
		t.Fatalf("unexpected image block: %+v", imgBlock)
	}

	fileBlock := userMsg.Content.Blocks[2]
	if fileBlock.Type != types.BlockFile || fileBlock.Name != "spec.txt" {
		t.Fatalf("unexpected file block: %+v", fileBlock)
	}
}

// TestWebServer_Fork_MessageIndexAlias 验证分叉接口兼容前端的 messageIndex 参数
func TestWebServer_Fork_MessageIndexAlias(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	sess, err := server.store.CreateSession("/tmp/ws", "父会话")
	if err != nil {
		t.Fatalf("CreateSession failed: %v", err)
	}

	// 写入 4 条消息 (index 0, 1, 2, 3)
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("msg0")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("msg1")},
		{Role: types.RoleUser, Content: types.NewTextContent("msg2")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("msg3")},
	}
	_ = server.store.SaveSession(sess)

	// 前端传入 messageIndex: 1，期望只截断保留到 msg1 (2条消息)
	body, _ := json.Marshal(map[string]any{
		"messageIndex": 1,
		"title":        "截断分支",
	})
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/sessions/%s/fork", sess.ID), bytes.NewReader(body))
	w := httptest.NewRecorder()
	server.mux.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("fork failed: code=%d, body=%s", w.Code, w.Body.String())
	}

	var forked session.Session
	if err := json.Unmarshal(w.Body.Bytes(), &forked); err != nil {
		t.Fatalf("unmarshal forked session failed: %v", err)
	}

	if len(forked.Messages) != 2 {
		t.Fatalf("expected 2 messages in forked branch, got %d", len(forked.Messages))
	}
	if forked.Messages[1].Content.PlainText() != "msg1" {
		t.Fatalf("expected last message to be msg1, got %s", forked.Messages[1].Content.PlainText())
	}
}

// TestWebServer_WorkspaceAndGit_ProjectIsolation 验证文件树、文件读取和 Git 状态支持多项目动态工作区推导
func TestWebServer_WorkspaceAndGit_ProjectIsolation(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	// 1. 创建另一个独立的物理项目工作区目录
	tmpProjDir := t.TempDir()
	readmePath := filepath.Join(tmpProjDir, "README.md")
	_ = os.WriteFile(readmePath, []byte("# Project B Workspace"), 0644)

	// 初始化为独立的 git 仓库
	_ = exec.Command("git", "-C", tmpProjDir, "init").Run()
	_ = exec.Command("git", "-C", tmpProjDir, "config", "user.email", "test@test.com").Run()
	_ = exec.Command("git", "-C", tmpProjDir, "config", "user.name", "Test").Run()
	_ = exec.Command("git", "-C", tmpProjDir, "add", ".").Run()
	_ = exec.Command("git", "-C", tmpProjDir, "commit", "-m", "init").Run()

	// 2. 在系统中注册该项目
	proj := &project.ProjectItem{
		Name: "Project B",
		Path: tmpProjDir,
	}
	if err := server.projects.CreateProject(proj); err != nil {
		t.Fatalf("CreateProject failed: %v", err)
	}

	// 3. 验证通过 ?projectId=... 能够读取该项目的工作区文件树（兼容 depth 参数）
	treeReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/workspace/tree?projectId=%s&depth=2", proj.ID), nil)
	treeW := httptest.NewRecorder()
	server.mux.ServeHTTP(treeW, treeReq)

	if treeW.Code != http.StatusOK {
		t.Fatalf("workspace tree for project B failed: code=%d, body=%s", treeW.Code, treeW.Body.String())
	}
	var treeRes map[string]any
	_ = json.Unmarshal(treeW.Body.Bytes(), &treeRes)
	if treeRes["workspacePath"] != tmpProjDir {
		t.Fatalf("expected workspacePath %s, got %v", tmpProjDir, treeRes["workspacePath"])
	}

	// 4. 验证通过 ?projectId=... 能够读取该项目下的文件
	fileReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/workspace/file?projectId=%s&path=README.md", proj.ID), nil)
	fileW := httptest.NewRecorder()
	server.mux.ServeHTTP(fileW, fileReq)

	if fileW.Code != http.StatusOK {
		t.Fatalf("workspace file for project B failed: code=%d, body=%s", fileW.Code, fileW.Body.String())
	}
	var fileRes map[string]any
	_ = json.Unmarshal(fileW.Body.Bytes(), &fileRes)
	if fileRes["content"] != "# Project B Workspace" {
		t.Fatalf("unexpected content: %v", fileRes["content"])
	}

	// 5. 验证通过 ?projectId=... 查询该项目的 Git 状态
	gitReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/git/status?projectId=%s", proj.ID), nil)
	gitW := httptest.NewRecorder()
	server.mux.ServeHTTP(gitW, gitReq)

	if gitW.Code != http.StatusOK {
		t.Fatalf("git status for project B failed: code=%d, body=%s", gitW.Code, gitW.Body.String())
	}
	var gitRes GitStatusResponse
	_ = json.Unmarshal(gitW.Body.Bytes(), &gitRes)
	if !gitRes.IsRepo || !gitRes.Clean {
		t.Fatalf("expected clean git repo for project B, got: %+v", gitRes)
	}
	if gitRes.WorkspacePath != tmpProjDir {
		t.Fatalf("expected git WorkspacePath to be %s, got %s", tmpProjDir, gitRes.WorkspacePath)
	}
}

// TestWebServer_CreateSession_WithPreferences 验证新建会话时直接透传模型偏好
func TestWebServer_CreateSession_WithPreferences(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	planTrue := true
	createPayload := map[string]any{
		"title":          "专属模型对话",
		"providerId":     "anthropic",
		"modelId":        "claude-3-7-sonnet",
		"reasoningLevel": "high",
		"permissionMode": "yolo",
		"planEnabled":    planTrue,
	}
	body, _ := json.Marshal(createPayload)
	req := httptest.NewRequest(http.MethodPost, "/api/sessions", bytes.NewReader(body))
	w := httptest.NewRecorder()
	server.mux.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("create session failed: code=%d, body=%s", w.Code, w.Body.String())
	}

	var sess session.Session
	_ = json.Unmarshal(w.Body.Bytes(), &sess)

	if sess.ProviderID != "anthropic" || sess.ModelID != "claude-3-7-sonnet" || sess.ReasoningLevel != "high" || sess.PermissionMode != "yolo" {
		t.Fatalf("session preferences not saved on creation: %+v", sess)
	}
	if sess.PlanEnabled == nil || *sess.PlanEnabled != true {
		t.Fatalf("planEnabled not saved on creation: %+v", sess.PlanEnabled)
	}
}
