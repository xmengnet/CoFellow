package ui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/knowledge"
	"liyp.cc/cofellow/internal/session"
)

// embeddingGateway 模拟网关：只有 ?kind=embedding 才列嵌入模型。
func embeddingGateway(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("kind") == "embedding" {
			_, _ = w.Write([]byte(`{"data":[
				{"id":"mistral/mistral-embed","kind":"embedding"},
				{"id":"new-api/Embedding-3","kind":"embedding"}
			]}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"auto/glm-5.2"}]}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newGatewayApp(t *testing.T, baseURL string) *ChatApp {
	t.Helper()
	home := t.TempDir()
	prev := config.AppHome()
	config.SetCustomAppHome(home)
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{{
		ID: "gw", Name: "GW", Protocol: "openai", BaseURL: baseURL,
		Models: []config.ModelSpec{{ID: "auto/glm-5.2"}},
	}}
	cfg.Selection = config.Selection{ProviderID: "gw", ModelID: "auto/glm-5.2"}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.ReloadSettingsDraft()
	return app
}

// 远端目录按 kind=embedding 合并后，弹窗候选里应出现嵌入模型。
func TestDiscoverEmbeddingModels(t *testing.T) {
	app := newGatewayApp(t, embeddingGateway(t).URL)
	app.OpenKnowledgeEmbeddingModal()
	app.DiscoverEmbeddingModels("gw")

	if got := len(app.KnowledgePage.EmbedCandidates); got != 2 {
		t.Fatalf("candidates = %d, want 2: %+v", got, app.KnowledgePage.EmbedCandidates)
	}
	if app.KnowledgePage.EmbedDiscovering {
		t.Error("discovery should finish in the synchronous test dispatcher")
	}
}

// waitFetchModelsDone 等「获取模型列表」的后台 goroutine 收尾。
// 只看最终结果会变成与 HTTP 往返赛跑，这里以 5s 为上限轮询，超时直接失败。
func waitFetchModelsDone(t *testing.T, app *ChatApp) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		app.mu.Lock()
		busy := app.SettingsDraft.IsFetchingModels
		app.mu.Unlock()
		if !busy {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("fetch models did not finish within 5s")
}

// 设置页「获取列表」不能删掉本地嵌入模型，也不能把对话选择改成嵌入模型。
func TestFetchProviderModelsKeepsEmbeddings(t *testing.T) {
	app := newGatewayApp(t, embeddingGateway(t).URL)
	app.DiscoverEmbeddingModels("gw")

	app.FetchProviderModels("gw")
	// 拉列表是后台 goroutine + HTTP：CI 上它可能在断言之后才回来，
	// 于是测试读到旧草稿、竞态检测器同时报「写与读重叠」。等它收尾再断言。
	waitFetchModelsDone(t, app)

	p := app.SettingsDraft.ProviderByID("gw")
	if p == nil {
		t.Fatal("provider missing")
	}
	emb := 0
	for _, m := range p.Models {
		if m.IsEmbedding() {
			emb++
		}
	}
	if emb != 2 {
		t.Fatalf("embedding models after refetch = %d, want 2: %+v", emb, p.Models)
	}
	if app.SettingsDraft.Selection.ModelID != "auto/glm-5.2" {
		t.Errorf("selection = %q, want auto/glm-5.2", app.SettingsDraft.Selection.ModelID)
	}
}

// 保存手填的嵌入模型后，应登记进供应商目录，设置页模型列表能看到。
func TestSaveKnowledgeEmbeddingRegistersModel(t *testing.T) {
	embSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[1,0,0,0]}]}`))
	}))
	defer embSrv.Close()

	app := newGatewayApp(t, embSrv.URL)
	app.OpenKnowledgeEmbeddingModal()
	app.KnowledgePage.EmbedProviderID = "gw"
	app.KnowledgePage.EmbedModel = "mistral/mistral-embed"
	app.SaveKnowledgeEmbedding()

	if app.KnowledgePage.EmbedError != "" {
		t.Fatalf("save error: %s", app.KnowledgePage.EmbedError)
	}
	saved, err := config.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	p, ok := saved.FindProvider("gw")
	if !ok {
		t.Fatal("provider missing after save")
	}
	m, ok := p.ModelByID("mistral/mistral-embed")
	if !ok || !m.IsEmbedding() {
		t.Fatalf("model not registered as embedding: %+v", m)
	}
	// 设置页草稿应同步到磁盘：模型设置里立刻能看到。
	draft := app.SettingsDraft.ProviderByID("gw")
	if dm, ok := draft.ModelByID("mistral/mistral-embed"); !ok || !dm.IsEmbedding() {
		t.Fatalf("settings draft not refreshed: %+v", draft.Models)
	}
	// 对话选择不能被改成嵌入模型。
	if app.SettingsDraft.Selection.ModelID == "mistral/mistral-embed" {
		t.Error("embedding model must not become the chat selection")
	}
}

// 导入必须把重活留在后台协程：UI 线程只做状态写回。
func TestImportKnowledgeFilesRunsOffUIThread(t *testing.T) {
	disp := &testUIDispatcher{}
	app := newGatewayApp(t, embeddingGateway(t).URL)
	app.Dispatcher = disp.Post
	app.asyncDispatcher = true

	svc, err := knowledge.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatalf("knowledge.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	app.Knowledge = svc
	base, err := svc.CreateBase(context.Background(), "导入", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	app.OpenKnowledgeBase(base.ID)

	path := filepath.Join(t.TempDir(), "doc.md")
	if err := os.WriteFile(path, []byte("# 标题\n\n正文内容"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	app.ImportKnowledgeFiles([]string{path})

	// 导入在后台协程执行，完成时才投递回 UI 线程；这里等它收敛。
	disp.WaitPending(t)
	if app.KnowledgePage.Busy {
		t.Error("Busy should be false after the dispatched completion runs")
	}
	if len(app.KnowledgePage.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(app.KnowledgePage.Items))
	}
	if app.KnowledgePage.Busy {
		t.Error("Busy should be cleared after import")
	}
}

// 输入框「+ → 知识库」勾选：写入会话、常驻胶囊、并驱动工具作用域。
func TestKnowledgeEnableScope(t *testing.T) {
	svc, err := knowledge.Open(filepath.Join(t.TempDir(), "k.db"))
	if err != nil {
		t.Fatalf("knowledge.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	base, _ := svc.CreateBase(context.Background(), "手册", "")

	app := NewChatApp(nil, nil, nil, nil)
	app.Knowledge = svc
	app.NewTask()

	app.ToggleKnowledgeBaseEnabled(base.ID)
	if len(app.KnowledgePage.EnabledBaseIDs) != 1 {
		t.Fatalf("enabled = %v", app.KnowledgePage.EnabledBaseIDs)
	}
	app.RefreshKnowledgeEnabledNames()
	if len(app.KnowledgePage.EnabledNames) != 1 || app.KnowledgePage.EnabledNames[0] != "手册" {
		t.Fatalf("names = %v", app.KnowledgePage.EnabledNames)
	}

	// 新任务沿用（与 Cherry Studio 的助手级绑定一致）。
	app.NewTask()
	if len(app.KnowledgePage.EnabledBaseIDs) != 1 {
		t.Fatalf("new task should inherit enabled bases, got %v", app.KnowledgePage.EnabledBaseIDs)
	}

	// 再次点击取消。
	app.ToggleKnowledgeBaseEnabled(base.ID)
	if len(app.KnowledgePage.EnabledBaseIDs) != 0 {
		t.Fatalf("toggle off left %v", app.KnowledgePage.EnabledBaseIDs)
	}
}

// 会话级作用域：写进 Session 后重启/切会话仍然生效。
func TestKnowledgeScopePersistsInSession(t *testing.T) {
	home := t.TempDir()
	prev := config.AppHome()
	config.SetCustomAppHome(home)
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	store, err := session.NewSessionStore(filepath.Join(home, "sessions"))
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	sess, err := store.CreateSession(".", "scope test")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.KnowledgeBaseIDs = []string{"kb_a", "kb_b"}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if len(loaded.KnowledgeBaseIDs) != 2 || loaded.KnowledgeBaseIDs[0] != "kb_a" {
		t.Fatalf("KnowledgeBaseIDs = %v", loaded.KnowledgeBaseIDs)
	}
}

// 导入走内核任务队列：返回时任务进行中，完成后条目落库。
func TestImportKnowledgeFiles_UsesJobQueue(t *testing.T) {
	disp := &testUIDispatcher{}
	svc, err := knowledge.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatalf("knowledge.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	app := NewChatApp(nil, nil, nil, disp.Post)
	app.asyncDispatcher = true
	app.Knowledge = svc
	base, _ := svc.CreateBase(context.Background(), "任务", "")
	app.OpenKnowledgeBase(base.ID)

	path := filepath.Join(t.TempDir(), "a.md")
	if err := os.WriteFile(path, []byte("# A\n\n内容：白鹭。"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.ImportKnowledgeFiles([]string{path})
	if app.KnowledgePage.ActiveJobID == "" {
		t.Fatal("import should start a job")
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if job, ok := svc.Job(app.KnowledgePage.ActiveJobID); ok && !job.Running {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	disp.WaitPending(t)
	items, _ := svc.ListItems(context.Background(), base.ID)
	if len(items) != 1 {
		t.Fatalf("items = %d", len(items))
	}
}

// 输入框「+ → 知识库」必须能真正展开并勾选（回归：子菜单点不开）。
func TestPlusMenuKnowledgeExpands(t *testing.T) {
	disp := &testUIDispatcher{}
	svc, err := knowledge.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatalf("knowledge.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	base, _ := svc.CreateBase(context.Background(), "金三WMS", "")

	app := NewChatApp(nil, nil, nil, disp.Post)
	app.asyncDispatcher = true
	app.Knowledge = svc
	app.NewTask()
	app.PlusMenuOpen = true

	tt := ui.NewTesterWith(disp.View(app.View), 1180, 800, ui.TesterOptions{Dark: false})
	tt.Frame()
	if err := tt.Click("切换知识库分组"); err != nil {
		t.Fatalf("click 知识库: %v", err)
	}
	tt.Frame()
	if !app.KnowledgePage.KnowledgeMenuOpen {
		t.Fatal("knowledge section should expand after click")
	}
	joined := strings.Join(tt.Texts(), " | ")
	if !strings.Contains(joined, "金三WMS") {
		t.Fatalf("base list not rendered after expanding: %s", joined)
	}
	if err := tt.Click("启用知识库 金三WMS"); err != nil {
		t.Fatalf("click base: %v", err)
	}
	tt.Frame()
	if len(app.KnowledgePage.EnabledBaseIDs) != 1 || app.KnowledgePage.EnabledBaseIDs[0] != base.ID {
		t.Fatalf("enabled = %v", app.KnowledgePage.EnabledBaseIDs)
	}
}

// 常驻胶囊整块可点：跳转到该知识库详情页。
func TestKnowledgeChipOpensBase(t *testing.T) {
	disp := &testUIDispatcher{}
	svc, err := knowledge.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatalf("knowledge.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	base, _ := svc.CreateBase(context.Background(), "金三WMS", "")

	app := NewChatApp(nil, nil, nil, disp.Post)
	app.asyncDispatcher = true
	app.Knowledge = svc
	app.NewTask()
	app.ToggleKnowledgeBaseEnabled(base.ID)
	app.RefreshKnowledgeEnabledNames()

	tt := ui.NewTesterWith(disp.View(app.View), 1180, 800, ui.TesterOptions{Dark: false})
	tt.Frame()
	if err := tt.Click("打开知识库 金三WMS"); err != nil {
		t.Fatalf("click chip: %v", err)
	}
	tt.Frame()
	if app.KnowledgePage.SelectedBaseID != base.ID {
		t.Fatalf("chip did not open base, selected = %q", app.KnowledgePage.SelectedBaseID)
	}
}
