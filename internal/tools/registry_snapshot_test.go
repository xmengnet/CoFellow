package tools_test

import (
	"os"
	"path/filepath"
	"testing"

	"zcode-go/internal/tools"
	"zcode-go/internal/tools/builtin"
)

// 多会话并行且分属不同工作区时，工具根必须按快照隔离
// （kernel-ui-decoupling-spec.md §5 方案 A）。
func TestRegistryForIsolatesWorkspaceRoots(t *testing.T) {
	dirA, dirB := t.TempDir(), t.TempDir()

	base := tools.NewRegistry()
	if err := base.Register(&builtin.ReadTool{Root: "/base"}); err != nil {
		t.Fatalf("register: %v", err)
	}

	snapA := base.For(dirA)
	snapB := base.For(dirB)

	// 两个快照的工具实例必须不同——否则它们共享可写根。
	toolA, _ := snapA.Get("read")
	toolB, _ := snapB.Get("read")
	if toolA == toolB {
		t.Fatal("snapshot must not share the same tool instance")
	}

	// 写入验证：同一相对路径在两个快照下必须落到各自的根。
	if err := os.WriteFile(filepath.Join(dirA, "a.txt"), []byte("A"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirB, "a.txt"), []byte("B"), 0o600); err != nil {
		t.Fatal(err)
	}

	gotA, err := toolA.Execute(t.Context(), []byte(`{"file_path":"a.txt"}`))
	if err != nil {
		t.Fatalf("A read failed: %v", err)
	}
	gotB, err := toolB.Execute(t.Context(), []byte(`{"file_path":"a.txt"}`))
	if err != nil {
		t.Fatalf("B read failed: %v", err)
	}
	if !containsStr(gotA, "A") || containsStr(gotA, "B") {
		t.Fatalf("snapshot A read the wrong file: %q", gotA)
	}
	if !containsStr(gotB, "B") || containsStr(gotB, "A") {
		t.Fatalf("snapshot B read the wrong file: %q", gotB)
	}

	// 原注册表不能被快照污染。
	orig, _ := base.Get("read")
	if rt, ok := orig.(*builtin.ReadTool); ok && rt.Root != "/base" {
		t.Fatalf("base registry tool root was mutated: %q", rt.Root)
	}
}

func containsStr(haystack, needle string) bool {
	return len(needle) > 0 && len(haystack) >= len(needle) && indexOf(haystack, needle) >= 0
}

func indexOf(h, n string) int {
	for i := 0; i+len(n) <= len(h); i++ {
		if h[i:i+len(n)] == n {
			return i
		}
	}
	return -1
}
