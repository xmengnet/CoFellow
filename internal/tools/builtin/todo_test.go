package builtin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/tools"
)

// 本文件回归 parity spec P2-1 的待办工具语义：
// 全量覆盖（不是增量补丁）、状态收敛、空列表拒绝、UI 可解析的输入形状。

// TestTodoWriteReplacesEntireList 验证 TodoWrite 是全量覆盖：
// 第二次提交只保留当次列表，不会残留上一轮的项（旧版「增量补丁」最容易出现的错）。
func TestTodoWriteReplacesEntireList(t *testing.T) {
	store := NewTodoStore()
	write := NewTodoWriteTool(store)

	first := `{"todos":[
		{"content":"读代码","status":"completed","priority":"high"},
		{"content":"改实现","status":"in_progress"}
	]}`
	if _, err := write.Execute(context.Background(), json.RawMessage(first)); err != nil {
		t.Fatalf("first write failed: %v", err)
	}

	second := `{"todos":[{"content":"写测试","status":"pending"}]}`
	if _, err := write.Execute(context.Background(), json.RawMessage(second)); err != nil {
		t.Fatalf("second write failed: %v", err)
	}

	items := store.List()
	if len(items) != 1 || items[0].Content != "写测试" {
		t.Fatalf("store = %+v, want only the newest item", items)
	}
}

// TestTodoWriteNormalizesStatusAndDropsEmpty 验证状态收敛与空项丢弃。
func TestTodoWriteNormalizesStatusAndDropsEmpty(t *testing.T) {
	store := NewTodoStore()
	write := NewTodoWriteTool(store)

	raw := `{"todos":[
		{"content":"进行中的任务","status":"in_progress"},
		{"content":"非法状态","status":"done"},
		{"content":"  ","status":"pending"},
        {"content":"已完成","status":"completed"}
	]}`
	if _, err := write.Execute(context.Background(), json.RawMessage(raw)); err != nil {
		t.Fatalf("write failed: %v", err)
	}

	items := store.List()
	if len(items) != 3 {
		t.Fatalf("got %d items, want 3 (empty content must be dropped)", len(items))
	}
	if items[1].Status != TodoPending {
		t.Errorf("unknown status should normalize to pending, got %q", items[1].Status)
	}
	if items[2].Status != TodoCompleted {
		t.Errorf("completed status lost: %+v", items[2])
	}
}

// TestTodoWriteRejectsEmptyList 验证空列表报错：静默接受会让模型误以为列表被清空。
func TestTodoWriteRejectsEmptyList(t *testing.T) {
	write := NewTodoWriteTool(NewTodoStore())
	if _, err := write.Execute(context.Background(), json.RawMessage(`{"todos":[]}`)); err == nil {
		t.Fatal("empty todo list should be rejected")
	}
}

// TestTodoReadReflectsWrites 验证 TodoRead 读到的是最新列表，且输出含进度计数。
func TestTodoReadReflectsWrites(t *testing.T) {
	store := NewTodoStore()
	s := NewTodoWriteTool(store)
	r := NewTodoReadTool(store)

	if out, err := r.Execute(context.Background(), nil); err != nil || !strings.Contains(out, "No todos") {
		t.Fatalf("empty read = %q / %v, want a no-todos hint", out, err)
	}

	raw := `{"todos":[
		{"content":"a","status":"completed"},
		{"content":"b","status":"pending"}
	]}`
	if _, err := s.Execute(context.Background(), json.RawMessage(raw)); err != nil {
		t.Fatalf("write failed: %v", err)
	}

	out, err := r.Execute(context.Background(), nil)
	if err != nil {
		t.Fatalf("read failed: %v", err)
	}
	if !strings.Contains(out, "1 completed") {
		t.Errorf("summary should report completed count, got %q", out)
	}
	if !strings.Contains(out, "[x] a") || !strings.Contains(out, "[ ] b") {
		t.Errorf("summary markers wrong: %q", out)
	}
}

// TestTodoStoreListIsCopy 验证 List 返回副本：调用方改写不能污染存储。
func TestTodoStoreListIsCopy(t *testing.T) {
	store := NewTodoStore()
	store.Set([]TodoItem{{Content: "original", Status: TodoPending}})

	items := store.List()
	items[0].Content = "mutated"

	if again := store.List(); again[0].Content != "original" {
		t.Fatalf("store was mutated through the returned slice: %+v", again)
	}
}

// TestTodoToolsMetadata 验证 UI 卡片与权限层依赖的元数据正确。
func TestTodoToolsMetadata(t *testing.T) {
	write := NewTodoWriteTool(nil)
	read := NewTodoReadTool(nil)

	if !write.Metadata().ReadOnly {
		t.Error("TodoWrite should be read-only (it never touches the filesystem)")
	}
	if !read.Metadata().ReadOnly || !read.Metadata().ConcurrentSafe {
		t.Error("TodoRead should be read-only and concurrent-safe")
	}
	// UI 的 parseTodoInput 依赖这个 schema 形状（{"todos":[...]}），
	// 改参数名会静默让待办卡变成空卡。
	props, _ := write.Metadata().Parameters.(map[string]interface{})
	if _, ok := props["properties"].(map[string]interface{})["todos"]; !ok {
		t.Fatalf("TodoWrite schema lost the todos property: %+v", props)
	}
}

// TestTodoStoreIsolatesSessions: 待办按 sessionID 分桶。原版
// sessionStore.readTodos/updateTodos({sessionID}) 就是会话级语义；
// 进程级单例会让 A 写的待办出现在 B、B 再写覆盖 A。
func TestTodoStoreIsolatesSessions(t *testing.T) {
	store := NewTodoStore()
	write := NewTodoWriteTool(store)
	read := NewTodoReadTool(store)

	ctxA := tools.ContextWithSession(context.Background(), "sess-a")
	ctxB := tools.ContextWithSession(context.Background(), "sess-b")

	if _, err := write.Execute(ctxA, json.RawMessage(`{"todos":[{"content":"A 的任务","status":"in_progress"}]}`)); err != nil {
		t.Fatalf("write A: %v", err)
	}
	outB, err := read.Execute(ctxB, nil)
	if err != nil {
		t.Fatalf("read B: %v", err)
	}
	if strings.Contains(outB, "A 的任务") || !strings.Contains(outB, "No todos") {
		t.Fatalf("session B must not see session A's todos, got: %q", outB)
	}

	if _, err := write.Execute(ctxB, json.RawMessage(`{"todos":[{"content":"B 的任务","status":"pending"}]}`)); err != nil {
		t.Fatalf("write B: %v", err)
	}
	outA, err := read.Execute(ctxA, nil)
	if err != nil {
		t.Fatalf("read A: %v", err)
	}
	if !strings.Contains(outA, "A 的任务") || strings.Contains(outA, "B 的任务") {
		t.Fatalf("session A's todos were overwritten by B: %q", outA)
	}

	store.RemoveSession("sess-a")
	if out, _ := read.Execute(ctxA, nil); !strings.Contains(out, "No todos") {
		t.Fatalf("removed session should read empty, got: %q", out)
	}
}
