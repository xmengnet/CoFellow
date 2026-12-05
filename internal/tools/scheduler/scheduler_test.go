package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/builtin"
)

// mockSlowReadOnlyTool 模拟耗时 40ms 的只读工具
type mockSlowReadOnlyTool struct {
	name string
}

func (m *mockSlowReadOnlyTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           m.name,
		ReadOnly:       true,
		ConcurrentSafe: true,
	}
}

func (m *mockSlowReadOnlyTool) Execute(ctx context.Context, input json.RawMessage) (string, error) {
	time.Sleep(40 * time.Millisecond)
	return fmt.Sprintf("result of %s", m.name), nil
}

func TestScheduler_ConcurrentReadOnlyBatches(t *testing.T) {
	reg := tools.NewRegistry()
	_ = reg.Register(&mockSlowReadOnlyTool{name: "read_a"})
	_ = reg.Register(&mockSlowReadOnlyTool{name: "read_b"})
	_ = reg.Register(&mockSlowReadOnlyTool{name: "read_c"})

	sched := NewScheduler(reg, nil)
	ctx := context.Background()

	calls := []types.ModelToolCall{
		{ID: "c1", Name: "read_a"},
		{ID: "c2", Name: "read_b"},
		{ID: "c3", Name: "read_c"},
	}

	start := time.Now()
	results, err := sched.ExecuteCalls(ctx, calls)
	elapsed := time.Since(start)

	if err != nil {
		t.Fatalf("ExecuteCalls failed: %v", err)
	}
	if len(results) != 3 {
		t.Fatalf("expected 3 results, got %d", len(results))
	}

	// 3 个 40ms 的任务如果串行需 120ms，并发执行应在 80ms 以内
	if elapsed > 90*time.Millisecond {
		t.Fatalf("expected concurrent execution, but took %v (>90ms)", elapsed)
	}

	// 保持原顺序
	if results[0].ToolCallID != "c1" || results[1].ToolCallID != "c2" || results[2].ToolCallID != "c3" {
		t.Fatalf("results order violated: %+v", results)
	}
}

func TestScheduler_PreReadViolationOnEdit(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "sched-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	testFile := filepath.Join(tmpDir, "source.go")
	_ = os.WriteFile(testFile, []byte("package main\nvar x = 1\n"), 0644)

	reg := tools.NewRegistry()
	_ = reg.Register(&builtin.ReadTool{})
	_ = reg.Register(&builtin.EditTool{})

	tracker := NewSessionFileTracker()
	sched := NewScheduler(reg, tracker)
	ctx := context.Background()

	// 1. 未 read 过该文件，直接尝试 edit
	editCallUnread := types.ModelToolCall{
		ID:    "call_edit_01",
		Name:  "edit",
		Input: json.RawMessage(fmt.Sprintf(`{"file_path":%q,"old_string":"var x = 1","new_string":"var x = 2"}`, testFile)),
	}

	res1, err := sched.ExecuteCalls(ctx, []types.ModelToolCall{editCallUnread})
	if err != nil {
		t.Fatalf("scheduler execution failed: %v", err)
	}
	if len(res1) != 1 || res1[0].Error == nil {
		t.Fatalf("expected pre-read violation error on edit unread file, got: %+v", res1[0])
	}
	if !strings.Contains(res1[0].Output, "pre-read violation") {
		t.Fatalf("error message mismatch: %s", res1[0].Output)
	}

	// 2. 先执行 read 工具
	readCall := types.ModelToolCall{
		ID:    "call_read_01",
		Name:  "read",
		Input: json.RawMessage(fmt.Sprintf(`{"file_path":%q}`, testFile)),
	}
	resRead, err := sched.ExecuteCalls(ctx, []types.ModelToolCall{readCall})
	if err != nil || resRead[0].Error != nil {
		t.Fatalf("read call failed: %+v", resRead)
	}
	if !tracker.HasRead(testFile) {
		t.Fatalf("tracker failed to record read file")
	}

	// 3. 读过之后再次执行 edit，此时必须放行且执行成功
	resEdit, err := sched.ExecuteCalls(ctx, []types.ModelToolCall{editCallUnread})
	if err != nil || resEdit[0].Error != nil {
		t.Fatalf("edit after read failed: %+v", resEdit)
	}
	if !strings.Contains(resEdit[0].Output, "Successfully edited") {
		t.Fatalf("unexpected edit output: %s", resEdit[0].Output)
	}
}

// mockArtifactTool 在 Execute 里登记一个产物，验证调度器把产物带进 ExecutionResult。
type mockArtifactTool struct {
	name  string
	label string
}

func (m *mockArtifactTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{Name: m.name, ReadOnly: true, ConcurrentSafe: true}
}

func (m *mockArtifactTool) Execute(ctx context.Context, input json.RawMessage) (string, error) {
	sink := tools.ArtifactSinkFromContext(ctx)
	if sink == nil {
		return "", fmt.Errorf("artifact sink missing from context")
	}
	sink.Add(types.ToolArtifact{Kind: "image", Path: "/tmp/" + m.name + ".png", Label: m.label})
	return "ok", nil
}

func TestScheduler_CollectsArtifactsPerCall(t *testing.T) {
	reg := tools.NewRegistry()
	_ = reg.Register(&mockArtifactTool{name: "shot_a", label: "first"})
	_ = reg.Register(&mockArtifactTool{name: "shot_b", label: "second"})

	sched := NewScheduler(reg, nil)
	results, err := sched.ExecuteCalls(context.Background(), []types.ModelToolCall{
		{ID: "c1", Name: "shot_a"},
		{ID: "c2", Name: "shot_b"},
	})
	if err != nil {
		t.Fatalf("ExecuteCalls: %v", err)
	}
	for i, want := range []string{"first", "second"} {
		if len(results[i].Artifacts) != 1 {
			t.Fatalf("result %d artifacts = %+v, want 1", i, results[i].Artifacts)
		}
		got := results[i].Artifacts[0]
		if got.Label != want || got.ID == "" {
			t.Fatalf("result %d artifact = %+v", i, got)
		}
	}
	if results[0].Artifacts[0].Path == results[1].Artifacts[0].Path {
		t.Fatal("each call must keep its own artifact sink")
	}
}
