package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/subagent"
	"liyp.cc/cofellow/internal/tools"
)

// TestWatchSubagents_ReloadsExternalEdit 验证外部新增 agents/*.md 后，
// 监听器自动重载规格表——不需要重启应用或手动刷新设置页。
func TestWatchSubagents_ReloadsExternalEdit(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	store := subagent.NewStore(home, ws)

	mgr := subagent.NewManager(tools.NewRegistry(), nil)
	mgr.SetStore(store)
	rt := &Runtime{SubagentMgr: mgr}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rt.WatchSubagents(ctx, 20*time.Millisecond)

	// 外部工具（编辑器/脚本）写入一个新的子代理定义。
	content := "---\nname: \"hot-reload\"\ndescription: \"热监听测试\"\n---\n你是热加载进来的子代理。\n"
	if err := os.MkdirAll(filepath.Join(home, "agents"), 0o755); err != nil {
		t.Fatalf("mkdir agents: %v", err)
	}
	if err := os.WriteFile(filepath.Join(home, "agents", "hot-reload.md"), []byte(content), 0o644); err != nil {
		t.Fatalf("write agent md: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := mgr.GetSpec("hot-reload"); ok {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("watcher did not reload externally created agent spec")
}
