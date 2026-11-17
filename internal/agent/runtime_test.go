package agent

import (
	"context"
	"os"
	"testing"
)

func TestRuntime_InitializationAndToolsCount(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "cofellow-runtime-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	// 隔离插件存储：默认会指向真实 ~/.zcode/cli/plugins，
	// 测试既不该读取用户已装插件，也不能通过启停写回真实配置。
	t.Setenv("COFELLOW_PLUGIN_DIR", t.TempDir())

	ctx := context.Background()
	rt, err := NewRuntime(ctx, RuntimeConfig{
		WorkspacePath: tmpDir,
	})
	if err != nil {
		t.Fatalf("NewRuntime failed: %v", err)
	}
	defer rt.Close()

	// 验证核心工具至少 18 个
	toolsList := rt.Registry.List()
	if len(toolsList) < 18 {
		t.Fatalf("expected at least 18 tools, got %d", len(toolsList))
	}

	toolNames := make(map[string]bool)
	for _, tl := range toolsList {
		toolNames[tl.Name] = true
	}

	expected := []string{
		"read", "write", "edit",
		"diff", "bash",
		"glob", "grep",
		"Skill",
		"EnterPlanMode", "ExitPlanMode", "AskUserQuestion",
		"Agent", "SendMessage",
		"CronCreate", "CronList", "CronDelete",
		"OffPeakCreate", "OffPeakList",
	}

	for _, exp := range expected {
		if !toolNames[exp] {
			t.Errorf("missing expected tool: %s", exp)
		}
	}

	// 验证会话创建
	sess, err := rt.EnsureDefaultSession(tmpDir)
	if err != nil || sess == nil {
		t.Fatalf("EnsureDefaultSession failed: %v", err)
	}
	if sess.WorkspacePath != tmpDir {
		t.Errorf("expected session workspace %s, got %s", tmpDir, sess.WorkspacePath)
	}
}
