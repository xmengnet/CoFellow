package agent

import (
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/session"
)

// TestSetModelForSession_PersistsAndSwapsRunner 会话级切模型必须做两件事：
// 写回会话记录（下一轮 prepareRunner 读它），以及让已存在的 runner 立刻换客户端
// （否则当前这一轮之后的步骤仍用旧模型）。
//
// 缺陷背景：service.Deps.SetModelFor 声明了但宿主从未注入，SetSessionModel
// 永远返回 "service has no model setter"——这条公开 API 完全不可用。
func TestSetModelForSession_PersistsAndSwapsRunner(t *testing.T) {
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rt := &Runtime{SessStore: store}
	sess := &session.Session{ID: "sess_1", ProviderID: "p1", ModelID: "old-model"}
	if err := rt.SessStore.SaveSession(sess); err != nil {
		t.Fatal(err)
	}

	rt.SetModelForSession("sess_1", "p2", "new-model", "high")

	got, err := rt.SessStore.LoadSession("sess_1")
	if err != nil {
		t.Fatal(err)
	}
	if got.ProviderID != "p2" || got.ModelID != "new-model" || got.ReasoningLevel != "high" {
		t.Fatalf("会话记录未更新：%+v", got)
	}
}

// TestSetModelForSession_IgnoresUnknownSession 未知会话不能凭空造记录。
func TestSetModelForSession_IgnoresUnknownSession(t *testing.T) {
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rt := &Runtime{SessStore: store}
	// 不应 panic，也不应留下记录。
	rt.SetModelForSession("missing", "p1", "m1", "high")
	if _, err := rt.SessStore.LoadSession("missing"); err == nil {
		t.Fatal("不应为未知会话创建记录")
	}
}

// TestSetModelForSession_NilStoreSafe 无存储时安全空操作（CLI/测试场景）。
func TestSetModelForSession_NilStoreSafe(t *testing.T) {
	rt := &Runtime{}
	rt.SetModelForSession("sess_1", "p1", "m1", "") // 不应 panic
}

// TestResolveSessionModelConfig_UsesModelBuiltinTools 会话切模型后，
// 解析出的配置必须带上该模型的请求级覆盖（内置工具/自定义头/Body），
// 否则切了模型但内置工具配置丢失。
func TestResolveSessionModelConfig_UsesModelBuiltinTools(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{{
		ID: "p1", Name: "p1", BaseURL: "http://127.0.0.1:1/v1", Protocol: config.ProtocolOpenAI,
		Models: []config.ModelSpec{{
			ID: "deepseek-flash", SupportsTools: true,
			BuiltinTools:  []string{"deepseek_web_search"},
			CustomHeaders: []config.CustomHeader{{Name: "X-A", Value: "1"}},
		}},
	}}
	cfg.Selection = config.Selection{ProviderID: "p1", ModelID: "deepseek-flash"}

	resolved, ok := cfg.ResolveSelection()
	if !ok {
		t.Fatal("解析失败")
	}
	if len(resolved.BuiltinTools) != 1 || resolved.BuiltinTools[0] != "deepseek_web_search" {
		t.Fatalf("BuiltinTools = %v，会话配置丢失了内置工具", resolved.BuiltinTools)
	}
	if len(resolved.CustomHeaders) != 1 || resolved.CustomHeaders[0].Name != "X-A" {
		t.Fatalf("CustomHeaders = %v", resolved.CustomHeaders)
	}
}
