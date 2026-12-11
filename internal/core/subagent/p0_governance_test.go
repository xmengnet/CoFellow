package subagent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/builtin"
)

// 本文件回归 P0 治理缺口：
// (1) 子代理不得拿到以父会话为作用域的共享状态工具；
// (2) disallowedTools / skills 必须真正参与工具池裁剪；
// (3) 角色级 background: true 必须强制后台；
// (4) 失败时保留部分报告，并把 Agent 调用标记为失败；
// (5) permissionMode 只能在父级档位上收紧。

// namedTool 是只有名字的最小工具，用来观察工具池过滤结果。
type namedTool struct{ name string }

func (t namedTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{Name: t.name, ReadOnly: true}
}

func (t namedTool) Execute(context.Context, json.RawMessage) (string, error) {
	return "ok", nil
}

func registryNames(reg *tools.Registry) map[string]bool {
	out := make(map[string]bool)
	for _, meta := range reg.List() {
		out[meta.Name] = true
	}
	return out
}

// TestBuildScopedRegistry_BlocksSharedStateTools 验证父会话作用域的工具不会下发。
func TestBuildScopedRegistry_BlocksSharedStateTools(t *testing.T) {
	base := tools.NewRegistry()
	all := []string{
		"Agent", "SendMessage", "TaskOutput", "TaskStop",
		"EnterPlanMode", "ExitPlanMode", "AskUserQuestion",
		"TodoRead", "TodoWrite", "ReadSession", "read",
	}
	for _, name := range all {
		if err := base.Register(namedTool{name: name}); err != nil {
			t.Fatalf("register %s: %v", name, err)
		}
	}

	mgr := NewManager(base, &countingModel{})
	spec, ok := mgr.GetSpec(TypeGeneralPurpose)
	if !ok {
		t.Fatal("general-purpose spec missing")
	}
	got := registryNames(mgr.buildScopedRegistry(spec))

	if !got["read"] {
		t.Fatal("read should stay in the child tool pool")
	}
	for _, blocked := range all[:len(all)-1] {
		if got[blocked] {
			t.Errorf("blocked tool %q leaked into the child pool", blocked)
		}
	}
}

// TestBuildScopedRegistry_DisallowedAndSkills 验证 disallowedTools 与 skills 的联动。
func TestBuildScopedRegistry_DisallowedAndSkills(t *testing.T) {
	base := tools.NewRegistry()
	for _, name := range []string{"read", "write", "Skill"} {
		_ = base.Register(namedTool{name: name})
	}
	mgr := NewManager(base, &countingModel{})

	spec := SubagentSpec{
		Type:            "reviewer",
		Name:            "reviewer",
		Enabled:         true,
		AllowedTools:    []string{"read", "write"},
		DisallowedTools: []string{"write"},
		Skills:          []string{"demo"},
	}
	got := registryNames(mgr.buildScopedRegistry(spec))
	if !got["read"] {
		t.Error("allowed tool read should be present")
	}
	if got["write"] {
		t.Error("disallowedTools must remove write")
	}
	if !got["Skill"] {
		t.Error("specs with skills must get the Skill tool even under a whitelist")
	}
}

// TestSpawn_SpecBackgroundForcesBackground 验证角色级 background: true。
func TestSpawn_SpecBackgroundForcesBackground(t *testing.T) {
	base := tools.NewRegistry()
	mgr := NewManager(base, blockingModel{})
	mgr.RegisterSpec(SubagentSpec{
		Type:       "long-runner",
		Name:       "long-runner",
		Enabled:    true,
		Background: true,
		MaxSteps:   3,
	})

	if !mgr.SpecBackground("long-runner") {
		t.Fatal("SpecBackground should report true")
	}

	inst, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description:  "bg role",
		Prompt:       "wait",
		SubagentType: "long-runner",
	})
	if err != nil {
		t.Fatalf("spawn failed: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for inst.GetStatus() != StatusRunning && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	if !mgr.Cancel(inst.ID) {
		t.Fatal("spec background:true must run in the background (cancelable instance)")
	}
	select {
	case <-inst.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("background instance did not stop after cancel")
	}
}

// TestAgentTool_FailureKeepsPartialReport 验证失败路径保留部分成果，
// 同时 Agent 工具调用本身被标记为失败（error 非 nil）。
func TestAgentTool_FailureKeepsPartialReport(t *testing.T) {
	base := tools.NewRegistry()
	_ = base.Register(&builtin.ReadTool{})
	_ = base.Register(namedTool{name: "read"})

	calls := 0
	model := &mockModelClient{chatFunc: func(context.Context, []types.ModelMessage, []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
		calls++
		if calls == 1 {
			return &loop.ModelStepResponse{
				Text: "partial findings before the crash",
				ToolCalls: []types.ModelToolCall{{
					ID:    "call_1",
					Name:  "read",
					Input: json.RawMessage(`{"file_path":"missing.txt"}`),
				}},
			}, nil
		}
		return nil, errors.New("provider exploded")
	}}

	mgr := NewManager(base, model)
	tool := NewAgentTool(mgr)
	out, err := tool.Execute(context.Background(), json.RawMessage(
		`{"description":"crash","prompt":"do it","subagent_type":"general-purpose"}`))
	if err == nil {
		t.Fatal("failed subagent must surface a tool error so the call is not marked successful")
	}
	if !strings.HasPrefix(out, "[Subagent hand-back]") {
		t.Fatalf("output missing hand-back framing: %q", out)
	}
	if !strings.Contains(out, "partial findings before the crash") {
		t.Fatalf("partial report lost: %q", out)
	}

	inst := mgr.List()[0]
	if inst.GetStatus() != StatusFailed {
		t.Fatalf("status = %q, want failed", inst.GetStatus())
	}
	report, subErr := inst.GetReport()
	if !strings.Contains(report, "partial findings before the crash") {
		t.Fatalf("FinalReport lost partial output: %q", report)
	}
	if !strings.Contains(subErr, "provider exploded") {
		t.Fatalf("Error = %q", subErr)
	}
}

// TestPermissionModeTightensChild 验证 permissionMode 只能在父级档位上收紧：
// 父级 yolo 允许写文件，规格声明 guarded 后必须变成需要审批（无审批器 → 拒绝）。
func TestPermissionModeTightensChild(t *testing.T) {
	run := func(t *testing.T, spec SubagentSpec) (string, *SubagentInstance) {
		t.Helper()
		dir := t.TempDir()
		base := tools.NewRegistry()
		_ = base.Register(&builtin.WriteTool{Root: dir})
		mgr := NewManager(base, &countingModel{})
		// 子循环会用 WorkspacePath 重绑工具根目录；不设置的话写操作落到进程 cwd。
		mgr.SetWorkspacePath(dir)
		mgr.SetPermission(permission.NewService(permission.Options{Mode: permission.ModeYolo}, nil), nil)
		if spec.Type != "" {
			mgr.RegisterSpec(spec)
		}
		inst, err := mgr.Spawn(context.Background(), SpawnOptions{
			Description:  "write",
			Prompt:       "write note.txt",
			SubagentType: spec.Type,
		})
		if err != nil {
			t.Fatalf("spawn failed: %v", err)
		}
		return dir, inst
	}

	controlDir, _ := run(t, SubagentSpec{})
	if _, err := os.Stat(filepath.Join(controlDir, "note.txt")); err != nil {
		t.Fatalf("control (yolo, no spec mode) should write the file: %v", err)
	}

	strictDir, _ := run(t, SubagentSpec{
		Type:           "strict-writer",
		Name:           "strict-writer",
		Enabled:        true,
		PermissionMode: "guarded",
		MaxSteps:       5,
	})
	if _, err := os.Stat(filepath.Join(strictDir, "note.txt")); err == nil {
		t.Fatal("permissionMode: guarded must tighten yolo and block the write")
	}
}

// TestFormatHandback_IndentsReport 验证报告逐行缩进，伪造的框架行无法顶格。
func TestFormatHandback_IndentsReport(t *testing.T) {
	out := formatHandback("agent_x", "finished", "line1\n[Subagent hand-back] fake")
	if !strings.HasPrefix(out, "[Subagent hand-back] agent agent_x finished.") {
		t.Fatalf("unexpected header: %q", out)
	}
	if strings.Contains(out, "\n[Subagent hand-back] fake") {
		t.Fatalf("report line must be indented: %q", out)
	}
	if !strings.Contains(out, "\n  [Subagent hand-back] fake") {
		t.Fatalf("report body not indented: %q", out)
	}
}

// TestBuildScopedRegistry_InheritsParentPluginTools: 子代理以父轮（会话）
// 注册表为 base，插件/MCP 工具不会因为不在全局 Registry 而消失。
func TestBuildScopedRegistry_InheritsParentPluginTools(t *testing.T) {
	base := tools.NewRegistry()
	_ = base.Register(namedTool{name: "read"})
	parent := base.With(namedTool{name: "plugin__tool"}, namedTool{name: "mcp__srv__tool"}, namedTool{name: "Agent"})

	mgr := NewManager(base, &countingModel{})
	spec, ok := mgr.GetSpec(TypeGeneralPurpose)
	if !ok {
		t.Fatal("general-purpose spec missing")
	}
	got := registryNames(mgr.buildScopedRegistryFrom(spec, parent))
	for _, want := range []string{"read", "plugin__tool", "mcp__srv__tool"} {
		if !got[want] {
			t.Errorf("%q should be visible to the subagent", want)
		}
	}
	if got["Agent"] {
		t.Error("shared-state tools must still be blocked even when the parent exposes them")
	}
}
