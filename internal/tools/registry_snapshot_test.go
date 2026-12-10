package tools_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/builtin"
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

type dummyTool struct {
	name string
}

func (d dummyTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{Name: d.name}
}

func (d dummyTool) Execute(ctx context.Context, input json.RawMessage) (string, error) {
	return "", nil
}

// 验证多次读取 Registry.List 时工具顺序绝对稳定，按工具名升序排列
func TestRegistryList_DeterministicOrder(t *testing.T) {
	reg := tools.NewRegistry()
	names := []string{"write", "read", "edit", "bash", "diff", "glob", "grep", "web_fetch"}
	for _, n := range names {
		if err := reg.Register(dummyTool{name: n}); err != nil {
			t.Fatalf("register %s: %v", n, err)
		}
	}

	firstList := reg.List()
	if len(firstList) != len(names) {
		t.Fatalf("expected %d tools, got %d", len(names), len(firstList))
	}

	// 验证首次读取是否按升序排列
	for i := 1; i < len(firstList); i++ {
		if firstList[i-1].Name >= firstList[i].Name {
			t.Fatalf("tools not sorted: %s >= %s", firstList[i-1].Name, firstList[i].Name)
		}
	}

	// 多次读取对比，验证顺序一致性
	for attempt := 0; attempt < 50; attempt++ {
		subsequent := reg.List()
		for i := range firstList {
			if subsequent[i].Name != firstList[i].Name {
				t.Fatalf("attempt %d: tool order changed at %d: got %s, want %s",
					attempt, i, subsequent[i].Name, firstList[i].Name)
			}
		}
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

// TestRegistryForProjectHidesOtherProjectsTools: workspace 作用域的 MCP/插件
// 工具只对该项目的会话可见；用户级工具（ScopeProject 为空）对所有项目可见。
func TestRegistryForProjectHidesOtherProjectsTools(t *testing.T) {
	projectA, projectB := t.TempDir(), t.TempDir()

	base := tools.NewRegistry()
	_ = base.Register(tools.ScopedToProject(dummyTool{name: "mcp__a__tool"}, projectA))
	_ = base.Register(tools.ScopedToProject(dummyTool{name: "mcp__b__tool"}, projectB))
	_ = base.Register(dummyTool{name: "user_tool"})

	has := func(reg *tools.Registry, name string) bool {
		_, ok := reg.Get(name)
		return ok
	}

	if snap := base.ForProject(t.TempDir(), projectA); !has(snap, "mcp__a__tool") || has(snap, "mcp__b__tool") || !has(snap, "user_tool") {
		t.Errorf("project A snapshot exposed the wrong tools")
	}
	if snap := base.ForProject(t.TempDir(), projectB); !has(snap, "mcp__b__tool") || has(snap, "mcp__a__tool") {
		t.Errorf("project B snapshot exposed the wrong tools")
	}
	// 没有项目归属（草稿/无会话路径）时不做过滤，保持旧行为。
	if snap := base.For(t.TempDir()); !has(snap, "mcp__a__tool") || !has(snap, "mcp__b__tool") {
		t.Errorf("an unowned snapshot should not hide project tools")
	}
	// 原注册表不受影响：工具仍在里面，只是快照时过滤。
	if !has(base, "mcp__a__tool") || !has(base, "mcp__b__tool") {
		t.Errorf("ForProject must not remove tools from the source registry")
	}
}
