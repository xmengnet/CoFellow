package ui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/knowledge"
)

// newKnowledgeFixtureApp 造一个带真实知识库服务的 ChatApp。
// 用临时目录的独立库文件，绝不碰 ~/.cofellow/knowledge.db。
func newKnowledgeFixtureApp(t *testing.T) (*ChatApp, *knowledge.Service) {
	t.Helper()
	svc, err := knowledge.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatalf("knowledge.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	app := NewChatApp(nil, nil, nil, nil)
	app.Knowledge = svc
	return app, svc
}

// 侧栏入口必须真的切到知识库页，而不是只改一个内部字段。
func TestKnowledgePage_SidebarEntry(t *testing.T) {
	app, _ := newKnowledgeFixtureApp(t)
	app.OpenKnowledgePage()

	if app.ActiveTab != 3 {
		t.Fatalf("ActiveTab = %d, want 3", app.ActiveTab)
	}
	if app.KnowledgePage.SelectedBaseID != "" {
		t.Errorf("open page should show the base list, SelectedBaseID = %q", app.KnowledgePage.SelectedBaseID)
	}
}

// 列表页渲染真实知识库名称；空库显示可执行引导而不是空白。
func TestKnowledgePage_RendersBaseList(t *testing.T) {
	app, svc := newKnowledgeFixtureApp(t)
	ctx := context.Background()
	if _, err := svc.CreateBase(ctx, "员工手册", "差旅与假期"); err != nil {
		t.Fatalf("CreateBase: %v", err)
	}

	app.OpenKnowledgePage()
	tt := ui.NewTester(app.View, 1180, 900)
	tt.Frame()
	joined := strings.Join(tt.Texts(), " ¶ ")

	if !strings.Contains(joined, "员工手册") || !strings.Contains(joined, "差旅与假期") {
		t.Fatalf("知识库列表缺少名称/描述: %s", joined)
	}

	// 另一个实例：空库引导。
	empty, _ := newKnowledgeFixtureApp(t)
	empty.OpenKnowledgePage()
	et := ui.NewTester(empty.View, 1180, 900)
	et.Frame()
	if !strings.Contains(strings.Join(et.Texts(), " ¶ "), "还没有知识库") {
		t.Fatal("空知识库应显示引导文案")
	}
}

// 条目页渲染资料与召回测试面板；检索结果的片段与分数要出现在页面上。
func TestKnowledgePage_DetailShowsItemsAndRecall(t *testing.T) {
	app, svc := newKnowledgeFixtureApp(t)
	ctx := context.Background()
	base, err := svc.CreateBase(ctx, "员工手册", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	if _, err := svc.ImportText(ctx, base.ID, "差旅制度.md",
		"# 差旅制度\n\n住宿费标准为每晚 600 元。"); err != nil {
		t.Fatalf("ImportText: %v", err)
	}

	app.OpenKnowledgeBase(base.ID)
	tt := ui.NewTester(app.View, 1180, 900)
	tt.Frame()
	joined := strings.Join(tt.Texts(), " ¶ ")
	if !strings.Contains(joined, "差旅制度.md") {
		t.Fatalf("条目页缺少资料行: %s", joined)
	}
	if !strings.Contains(joined, "召回测试") {
		t.Fatalf("条目页缺少召回测试面板: %s", joined)
	}

	app.KnowledgePage.DetailTab = 1 // 召回测试页签
	app.KnowledgePage.Query = "住宿费标准"
	app.SearchKnowledge()
	tt.Frame()
	joined = strings.Join(tt.Texts(), " ¶ ")
	if !strings.Contains(joined, "住宿费") {
		t.Fatalf("召回结果缺少命中片段: %s", joined)
	}
	if !strings.Contains(joined, "条命中") {
		t.Fatalf("召回结果缺少命中计数: %s", joined)
	}
}

// 弹窗表单必须真的落到数据库，并在关闭后回到条目页。
func TestKnowledgePage_CreateAndNoteImport(t *testing.T) {
	app, _ := newKnowledgeFixtureApp(t)
	app.OpenKnowledgePage()

	app.KnowledgePage.CreateOpen = true
	app.KnowledgePage.NewName = "项目规范"
	app.KnowledgePage.NewDescription = "团队约定"
	app.CreateKnowledgeBase()

	if app.KnowledgePage.CreateOpen {
		t.Fatal("创建成功后弹窗应关闭")
	}
	if len(app.KnowledgePage.Bases) != 1 || app.KnowledgePage.Bases[0].Name != "项目规范" {
		t.Fatalf("知识库列表未刷新: %+v", app.KnowledgePage.Bases)
	}
	baseID := app.KnowledgePage.SelectedBaseID
	if baseID == "" {
		t.Fatal("创建后应自动打开新知识库")
	}

	app.KnowledgePage.NoteOpen = true
	app.KnowledgePage.NewNoteTitle = "提交规范"
	app.KnowledgePage.NewNoteContent = "# 提交规范\n\n提交信息使用 Conventional Commits。"
	app.ImportKnowledgeNote()

	if len(app.KnowledgePage.Items) != 1 || app.KnowledgePage.Items[0].Title != "提交规范" {
		t.Fatalf("笔记未进入条目列表: %+v", app.KnowledgePage.Items)
	}
	if strings.TrimSpace(app.KnowledgePage.NewNoteTitle) != "" {
		t.Error("导入后表单应清空")
	}
}

// 删除条目后页面快照与数据库都要同步，且不能留下检索结果。
func TestKnowledgePage_DeleteItem(t *testing.T) {
	app, svc := newKnowledgeFixtureApp(t)
	ctx := context.Background()
	base, _ := svc.CreateBase(ctx, "删除测试", "")
	item, err := svc.ImportText(ctx, base.ID, "temp.md", "临时资料：白鹭计划。")
	if err != nil {
		t.Fatalf("ImportText: %v", err)
	}

	app.OpenKnowledgeBase(base.ID)
	if len(app.KnowledgePage.Items) != 1 {
		t.Fatalf("expected 1 item, got %d", len(app.KnowledgePage.Items))
	}
	app.DeleteKnowledgeItem(item.ID)

	if len(app.KnowledgePage.Items) != 0 {
		t.Fatalf("删除后条目快照未刷新: %+v", app.KnowledgePage.Items)
	}
	hits, err := svc.Search(ctx, "白鹭计划", knowledge.SearchOptions{BaseIDs: []string{base.ID}, TopK: 5})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) != 0 {
		t.Fatalf("删除后仍可检索到条目: %+v", hits)
	}
}

// 未注入文件选择器时必须给出提示，而不是静默无响应。
func TestKnowledgePage_PickFilesWithoutHost(t *testing.T) {
	app, svc := newKnowledgeFixtureApp(t)
	base, _ := svc.CreateBase(context.Background(), "导入测试", "")
	app.OpenKnowledgeBase(base.ID)

	app.pickKnowledgeFiles()
	if app.KnowledgePage.Notice == "" || !app.KnowledgePage.NoticeIsError {
		t.Fatalf("expected an inline error, got notice=%q error=%v",
			app.KnowledgePage.Notice, app.KnowledgePage.NoticeIsError)
	}
}

// 导入走宿主选择器 → 读文件 → 建索引 → 刷新快照，全程不经过 Agent。
func TestKnowledgePage_ImportFiles(t *testing.T) {
	disp := &testUIDispatcher{}
	svc, err := knowledge.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatalf("knowledge.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	app := NewChatApp(nil, nil, nil, disp.Post)
	app.Knowledge = svc

	base, _ := svc.CreateBase(context.Background(), "导入测试", "")
	app.OpenKnowledgeBase(base.ID)

	path := filepath.Join(t.TempDir(), "值班制度.md")
	content := "# 值班制度\n\n夜间值班补贴为每晚 200 元。"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	app.OnPickKnowledgeFiles = func() ([]string, error) { return []string{path}, nil }

	app.pickKnowledgeFiles()
	// 导入在后台协程执行；Drain 只执行已入队的闭包，需要等它跑完再排空。
	disp.WaitPending(t)
	if len(app.KnowledgePage.Items) != 1 {
		t.Fatalf("导入后条目快照未刷新: %+v", app.KnowledgePage.Items)
	}
	if app.KnowledgePage.Items[0].Title != "值班制度.md" {
		t.Errorf("item title = %q", app.KnowledgePage.Items[0].Title)
	}
	if app.KnowledgePage.Busy {
		t.Error("同步导入结束后 Busy 应为 false")
	}
}

// 嵌入模型弹窗：打开时读配置，保存走「探测 → 写盘 → 热替换」。
func TestKnowledgePage_EmbeddingModal(t *testing.T) {
	home := t.TempDir()
	prev := config.AppHome()
	config.SetCustomAppHome(home)
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	svc, err := knowledge.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatalf("knowledge.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	app := NewChatApp(nil, nil, nil, nil)
	app.Knowledge = svc
	base, _ := svc.CreateBase(context.Background(), "嵌入", "")
	app.OpenKnowledgeBase(base.ID)

	app.OpenKnowledgeEmbeddingModal()
	if !app.KnowledgePage.EmbedModelOpen {
		t.Fatal("modal should open")
	}
	if len(app.KnowledgePage.EmbedProviders) == 0 {
		t.Fatal("provider list should come from config")
	}

	// 无嵌入模型时页面提示纯检索。
	app.KnowledgePage.EmbedModelOpen = false
	app.ReloadKnowledgeEmbeddingState()
	if app.KnowledgePage.EmbeddingAvailable {
		t.Error("embedding should be unavailable without configuration")
	}

	tt := ui.NewTester(app.View, 1180, 900)
	tt.Frame()
	joined := strings.Join(tt.Texts(), " ¶ ")
	if !strings.Contains(joined, "全文检索") {
		t.Fatalf("detail page should state the BM25-only mode: %s", joined)
	}
}

// 未配置嵌入模型时点重建应给出提示，而不是静默失败。
func TestKnowledgePage_RebuildWithoutEmbedder(t *testing.T) {
	app, svc := newKnowledgeFixtureApp(t)
	base, _ := svc.CreateBase(context.Background(), "无嵌入", "")
	app.OpenKnowledgeBase(base.ID)

	app.RebuildKnowledgeEmbeddings()
	if app.KnowledgePage.Notice == "" || !app.KnowledgePage.NoticeIsError {
		t.Fatalf("expected a notice, got %q error=%v", app.KnowledgePage.Notice, app.KnowledgePage.NoticeIsError)
	}
}

// 保存嵌入模型：探测通过后写盘并替换服务上的嵌入器；探测失败不写盘。
func TestKnowledgePage_SaveEmbedding(t *testing.T) {
	home := t.TempDir()
	prev := config.AppHome()
	config.SetCustomAppHome(home)
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
			{"index": 0, "embedding": []float32{1, 0, 0, 0}},
		}})
	}))
	defer srv.Close()

	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{{
		ID: "test-provider", Name: "Test", Protocol: "openai", BaseURL: srv.URL,
	}}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	svc, err := knowledge.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatalf("knowledge.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	app := NewChatApp(nil, nil, nil, nil)
	app.Knowledge = svc

	app.OpenKnowledgeEmbeddingModal()
	app.KnowledgePage.EmbedProviderID = "test-provider"
	app.KnowledgePage.EmbedModel = "test-embed"
	app.SaveKnowledgeEmbedding()

	if app.KnowledgePage.EmbedError != "" {
		t.Fatalf("save error: %s", app.KnowledgePage.EmbedError)
	}
	if app.KnowledgePage.EmbedModelOpen {
		t.Error("modal should close after a successful save")
	}
	if svc.Embedder() == nil {
		t.Fatal("service embedder should be set")
	}
	saved, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if saved.Knowledge.Model != "test-embed" || saved.Knowledge.ProviderID != "test-provider" {
		t.Errorf("saved knowledge config = %+v", saved.Knowledge)
	}

	// 关闭嵌入：配置清空，服务回到纯 BM25。
	app.clearKnowledgeEmbedding()
	if svc.Embedder() != nil {
		t.Error("embedder should be cleared")
	}
	saved, _ = config.LoadConfig()
	if saved.Knowledge.Model != "" {
		t.Errorf("knowledge config should be empty, got %+v", saved.Knowledge)
	}
}

func TestKnowledgePage_SaveEmbeddingProbeFails(t *testing.T) {
	home := t.TempDir()
	prev := config.AppHome()
	config.SetCustomAppHome(home)
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"message":"model not found"}}`))
	}))
	defer srv.Close()

	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{{ID: "p", Name: "P", Protocol: "openai", BaseURL: srv.URL}}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	svc, _ := knowledge.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	t.Cleanup(func() { _ = svc.Close() })
	app := NewChatApp(nil, nil, nil, nil)
	app.Knowledge = svc

	app.OpenKnowledgeEmbeddingModal()
	app.KnowledgePage.EmbedProviderID = "p"
	app.KnowledgePage.EmbedModel = "bad-model"
	app.SaveKnowledgeEmbedding()

	if app.KnowledgePage.EmbedError == "" {
		t.Fatal("expected a probe error")
	}
	if svc.Embedder() != nil {
		t.Error("embedder must not change when the probe fails")
	}
	saved, _ := config.LoadConfig()
	if saved.Knowledge.Model != "" {
		t.Errorf("failed probe must not persist config, got %+v", saved.Knowledge)
	}
}

// TestE2E_KnowledgeEmbeddingViaUI 走完整 UI 路径配置真实嵌入模型，再导入并检索。
// 默认跳过；用 COFELLOW_EMBED_E2E=1 + 网关地址开启（见 knowledge/e2e_gateway_test.go）。
func TestE2E_KnowledgeEmbeddingViaUI(t *testing.T) {
	if os.Getenv("COFELLOW_EMBED_E2E") == "" {
		t.Skip("set COFELLOW_EMBED_E2E=1 to run against a real embedding endpoint")
	}
	baseURL := os.Getenv("COFELLOW_EMBED_BASE_URL")
	if baseURL == "" {
		baseURL = "http://127.0.0.1:3425/v1"
	}
	model := os.Getenv("COFELLOW_EMBED_MODEL")
	if model == "" {
		model = "mistral/mistral-embed"
	}

	home := t.TempDir()
	prev := config.AppHome()
	config.SetCustomAppHome(home)
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{{
		ID: "gw", Name: "Local Gateway", Protocol: "openai", BaseURL: baseURL,
	}}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	svc, err := knowledge.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatalf("knowledge.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	app := NewChatApp(nil, nil, nil, nil)
	app.Knowledge = svc

	// 1) UI 里配置嵌入模型（内部会先 Probe）。
	app.OpenKnowledgeEmbeddingModal()
	app.KnowledgePage.EmbedProviderID = "gw"
	app.KnowledgePage.EmbedModel = model
	app.SaveKnowledgeEmbedding()
	if app.KnowledgePage.EmbedError != "" {
		t.Fatalf("save embedding: %s", app.KnowledgePage.EmbedError)
	}
	if svc.Embedder() == nil {
		t.Fatal("embedder not applied to service")
	}

	// 2) 建库 + 导入（导入即建向量）。
	base, err := svc.CreateBase(context.Background(), "端到端", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	app.OpenKnowledgeBase(base.ID)
	app.OnPickKnowledgeFiles = func() ([]string, error) {
		path := filepath.Join(t.TempDir(), "handbook.md")
		body := "# 差旅制度\n\n员工出差住宿费标准为每晚 600 元。\n\n# 年假制度\n\n入职满一年享有 5 天年假。"
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatalf("write fixture: %v", err)
		}
		return []string{path}, nil
	}
	app.pickKnowledgeFiles()

	if app.KnowledgePage.EmbeddingState.Indexed == 0 {
		t.Fatalf("expected vectors after import, state = %+v", app.KnowledgePage.EmbeddingState)
	}

	// 3) 召回测试面板检索。
	app.KnowledgePage.Query = "住酒店一晚最多能报多少钱？"
	app.SearchKnowledge()
	if len(app.KnowledgePage.Results) == 0 {
		t.Fatal("expected recall results")
	}
	if src := app.KnowledgePage.Results[0].Source; src != "hybrid" && src != "vector" {
		t.Errorf("top result source = %q, want hybrid/vector", src)
	}

	tt := ui.NewTester(app.View, 1180, 900)
	tt.Frame()
	joined := strings.Join(tt.Texts(), " ¶ ")
	if !strings.Contains(joined, "混合检索") {
		t.Errorf("page should show hybrid mode: %s", joined)
	}
}

// 嵌入模型不能成为对话选择：编辑弹窗保存为 embedding 后选择保持原值。
func TestModelDialog_EmbeddingDoesNotBecomeSelection(t *testing.T) {
	home := t.TempDir()
	prev := config.AppHome()
	config.SetCustomAppHome(home)
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{{
		ID: "gw", Name: "Gateway", Protocol: "openai", BaseURL: "http://localhost:1234/v1",
		Models: []config.ModelSpec{{ID: "glm-4-flash"}},
	}}
	cfg.Selection = config.Selection{ProviderID: "gw", ModelID: "glm-4-flash"}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.ReloadSettingsDraft()
	app.OpenModelDialog("gw", "")
	app.SettingsDraft.ModelDialog.ID = "mistral/mistral-embed"
	app.SettingsDraft.ModelDialog.Embedding = true
	app.CommitModelDialog()

	if got := app.SettingsDraft.Selection.ModelID; got != "glm-4-flash" {
		t.Errorf("selection = %q, an embedding model must not become the chat model", got)
	}
	p := app.SettingsDraft.ProviderByID("gw")
	if m, ok := p.ModelByID("mistral/mistral-embed"); !ok || !m.IsEmbedding() {
		t.Fatalf("embedding model not stored: %+v", m)
	}
}

// 知识库参数编辑：打开时回填当前值，保存后落库并刷新列表。
func TestKnowledgePage_SettingsTab(t *testing.T) {
	app, svc := newKnowledgeFixtureApp(t)
	base, err := svc.CreateBase(context.Background(), "旧名", "旧描述")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	app.OpenKnowledgeBase(base.ID)

	app.OpenKnowledgeSettings()
	if app.KnowledgePage.KnowledgeSettingsForm == nil {
		t.Fatal("settings form should be initialized")
	}
	d := &app.KnowledgePage.SettingsDraft
	if d.Name != "旧名" || d.TopK != "6" || d.Threshold != "0" {
		t.Fatalf("draft not prefilled: %+v", d)
	}

	d.Name = "新名"
	d.TopK = "12"
	d.Threshold = "0.3"
	app.SaveKnowledgeSettings()
	got, err := svc.GetBase(context.Background(), base.ID)
	if err != nil {
		t.Fatalf("GetBase: %v", err)
	}
	if got.Name != "新名" || got.TopK != 12 || got.Threshold != 0.3 {
		t.Fatalf("saved base = %+v", got)
	}
}

// 非法参数留在弹窗内提示，不写盘。
func TestKnowledgePage_SettingsValidation(t *testing.T) {
	app, svc := newKnowledgeFixtureApp(t)
	base, _ := svc.CreateBase(context.Background(), "校验", "")
	app.OpenKnowledgeBase(base.ID)

	app.OpenKnowledgeSettings()
	app.KnowledgePage.SettingsDraft.TopK = "0"
	app.SaveKnowledgeSettings()
	if app.KnowledgePage.SettingsDraft.Error == "" {
		t.Error("expected a validation error")
	}

	app.KnowledgePage.SettingsDraft.TopK = "6"
	app.KnowledgePage.SettingsDraft.ChunkOverlap = "9999"
	app.SaveKnowledgeSettings()
	if app.KnowledgePage.SettingsDraft.Error == "" {
		t.Error("expected an overlap validation error")
	}
	// 校验失败时库不能被写坏。
	got, err := svc.GetBase(context.Background(), base.ID)
	if err != nil {
		t.Fatalf("GetBase: %v", err)
	}
	if got.TopK != 6 || got.ChunkOverlap != 200 {
		t.Errorf("invalid save leaked into the base: %+v", got)
	}
}

// TestFilterKnowledgeItems 本地过滤按标题与路径匹配，空查询不复制。
func TestFilterKnowledgeItems(t *testing.T) {
	items := []knowledge.Item{
		{ID: "1", Title: "差旅制度.md", RelativePath: "docs/travel.md"},
		{ID: "2", Title: "年假制度.md", RelativePath: "docs/leave.md"},
		{ID: "3", Title: "报销流程", RelativePath: "finance/reimburse.md"},
	}
	if got := filterKnowledgeItems(items, ""); len(got) != 3 {
		t.Errorf("empty query = %d items, want 3", len(got))
	}
	if got := filterKnowledgeItems(items, "制度"); len(got) != 2 {
		t.Errorf("title match = %d items, want 2", len(got))
	}
	if got := filterKnowledgeItems(items, "FINANCE"); len(got) != 1 || got[0].ID != "3" {
		t.Errorf("path match (case-insensitive) = %+v, want item 3", got)
	}
	if got := filterKnowledgeItems(items, "不存在"); len(got) != 0 {
		t.Errorf("no match = %d items, want 0", len(got))
	}
}

// TestKnowledgeItemsCountLabel 计数文案区分「全部」与「过滤后」。
func TestKnowledgeItemsCountLabel(t *testing.T) {
	if got := knowledgeItemsCountLabel(5, 5); got != "5 条" {
		t.Errorf("label = %q, want 5 条", got)
	}
	if got := knowledgeItemsCountLabel(5, 2); got != "2 / 5 条" {
		t.Errorf("label = %q, want 2 / 5 条", got)
	}
}

// 库级删除：删除后库从列表消失，并退回列表页。
func TestKnowledgePage_DeleteBase(t *testing.T) {
	app, svc := newKnowledgeFixtureApp(t)
	ctx := context.Background()
	base, err := svc.CreateBase(ctx, "待删库", "整库都会被删掉")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	if _, err := svc.ImportText(ctx, base.ID, "文档", "一些内容"); err != nil {
		t.Fatalf("ImportText: %v", err)
	}

	app.OpenKnowledgeBase(base.ID)
	app.DeleteKnowledgeBase(base.ID)

	if app.KnowledgePage.SelectedBaseID != "" {
		t.Errorf("deleting the opened base should return to the list, SelectedBaseID = %q", app.KnowledgePage.SelectedBaseID)
	}
	if app.KnowledgePage.NoticeIsError {
		t.Errorf("unexpected error notice: %s", app.KnowledgePage.Notice)
	}
	bases, err := svc.ListBases(ctx)
	if err != nil {
		t.Fatalf("ListBases: %v", err)
	}
	if len(bases) != 0 {
		t.Errorf("base should be gone, got %d remaining", len(bases))
	}
}

// 删除库的二次确认框应渲染出标题与库名。
func TestKnowledgePage_DeleteBaseConfirmRenders(t *testing.T) {
	app, svc := newKnowledgeFixtureApp(t)
	base, err := svc.CreateBase(context.Background(), "员工手册", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	app.OpenKnowledgeBase(base.ID)
	app.KnowledgePage.DeleteBaseID = base.ID

	tt := ui.NewTester(app.View, 1180, 900)
	tt.Frame()
	joined := strings.Join(tt.Texts(), " ¶ ")
	if !strings.Contains(joined, "删除知识库") {
		t.Fatalf("confirm dialog title missing: %s", joined)
	}
	if !strings.Contains(joined, "员工手册") {
		t.Fatalf("confirm dialog should name the base: %s", joined)
	}
}

// 详情页动作栏的「删除」必须是带文字的按钮，与相邻「笔记/导入文件」同形，
// 不能退化成孤立图标（曾因此显得不协调）。
func TestKnowledgePage_DetailHeaderDeleteIsTextButton(t *testing.T) {
	app, svc := newKnowledgeFixtureApp(t)
	base, err := svc.CreateBase(context.Background(), "员工手册", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	app.OpenKnowledgeBase(base.ID)

	tt := ui.NewTester(app.View, 1180, 700)
	tt.Frame()
	joined := strings.Join(tt.Texts(), " ¶ ")
	for _, want := range []string{"笔记", "导入文件", "删除"} {
		if !strings.Contains(joined, want) {
			t.Errorf("detail header missing button %q; got: %s", want, joined)
		}
	}
}
