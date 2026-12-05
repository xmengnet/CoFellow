package agent

import (
	"context"
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/internal/config"
)

// TestRuntimeMemoryToggleGatesRecallAndExtraction 验证记忆开关不是 UI 假开关：
//   - 配置显式关闭时，构造运行时不接入召回/提炼器；
//   - 热开启后立即重建；
//   - 关闭状态下切换工作区也不会偷偷恢复；
//   - 重新开启后再次接入。
func TestRuntimeMemoryToggleGatesRecallAndExtraction(t *testing.T) {
	// 隔离插件存储，避免读取或写回真实用户目录。
	t.Setenv("COFELLOW_PLUGIN_DIR", t.TempDir())

	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	disabled := false
	cfg.Memory.Enabled = &disabled
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	ctx := context.Background()
	rt, err := NewRuntime(ctx, RuntimeConfig{WorkspacePath: t.TempDir()})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	defer rt.Close()

	if rt.MemoryEnabled() {
		t.Fatal("runtime should honor memory.enabled=false from config")
	}
	if rt.Retriever != nil || rt.Extractor != nil {
		t.Fatalf("disabled memory must not wire retriever/extractor: %+v / %+v", rt.Retriever, rt.Extractor)
	}

	rt.SetMemoryEnabled(true)
	if !rt.MemoryEnabled() || rt.Retriever == nil || rt.Extractor == nil {
		t.Fatal("enabling memory should rebuild retriever and extractor")
	}
	if rt.Config == nil || !rt.Config.MemoryEnabled() {
		t.Fatal("runtime config should reflect the enabled state")
	}

	rt.SetMemoryEnabled(false)
	if rt.MemoryEnabled() || rt.Retriever != nil || rt.Extractor != nil {
		t.Fatal("disabling memory should unwire retriever and extractor")
	}

	// 关闭状态下换项目只更新 MemStore（浏览/导入仍要读），不能恢复召回。
	otherWorkspace := filepath.Join(t.TempDir(), "other-project")
	if err := rt.SetWorkspace(otherWorkspace); err != nil {
		t.Fatalf("SetWorkspace: %v", err)
	}
	if rt.MemStore == nil {
		t.Fatal("switching workspace should still bind a memory store for browsing")
	}
	if rt.Retriever != nil || rt.Extractor != nil {
		t.Fatal("disabled memory must stay unwired after workspace switch")
	}

	rt.SetMemoryEnabled(true)
	if rt.Retriever == nil || rt.Extractor == nil {
		t.Fatal("re-enabling memory after a workspace switch should wire the new store")
	}

	// 自动语义召回的热开关：配置与循环选项必须同步。
	rt.SetMemorySemanticRecallEnabled(true)
	if rt.Config == nil || !rt.Config.MemorySemanticRecallEnabled() {
		t.Fatal("semantic recall should be reflected in runtime config")
	}
	rt.SetMemorySemanticRecallEnabled(false)
	if rt.Config == nil || rt.Config.MemorySemanticRecallEnabled() {
		t.Fatal("disabling semantic recall should update runtime config")
	}
}
