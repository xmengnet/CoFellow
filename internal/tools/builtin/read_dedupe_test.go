package builtin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/tools"
)

// 本文件锁定 Read 的「同视图、文件未变」去重契约。
//
// 为什么它重要：上下文压缩会清掉早期 tool_result，模型于是重读同一批文件；
// 若每次重读都吐全文，历史立刻又被顶回阈值以上，再次被压缩，形成死循环
// （2026-12-08 现场：一条 280 步的子智能体反复读同样 4 个文件）。
// 去重短路是这条正反馈的唯一断点。

// readTestCtx 造一个带会话作用域的执行上下文（去重要求作用域非空）。
func readTestCtx(sessionID string) context.Context {
	return tools.ContextWithReadFileState(
		tools.ContextWithSession(context.Background(), sessionID),
		tools.NewReadFileState(),
	)
}

func readOnce(t *testing.T, ctx context.Context, tool *ReadTool, path string) string {
	t.Helper()
	payload, _ := json.Marshal(ReadInput{FilePath: path})
	out, err := tool.Execute(ctx, payload)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return out
}

// TestReadTool_UnchangedFileShortCircuits 同视图 + 文件未变：第二次读取返回固定文案。
func TestReadTool_UnchangedFileShortCircuits(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(path, []byte("line1\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx := readTestCtx("sess_read_dedupe")
	tool := &ReadTool{}

	first := readOnce(t, ctx, tool, path)
	if !strings.Contains(first, "line1") || !strings.Contains(first, "line2") {
		t.Fatalf("first read should return the content, got %q", first)
	}

	second := readOnce(t, ctx, tool, path)
	if second != tools.ReadFileUnchangedStub {
		t.Fatalf("second read should be the unchanged stub, got %q", second)
	}
}

// TestReadTool_FileChangedRearnsContent 文件被外部改写（mtime/size 变化）后必须重读。
func TestReadTool_FileChangedRearnsContent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "b.txt")
	if err := os.WriteFile(path, []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx := readTestCtx("sess_read_changed")
	tool := &ReadTool{}
	readOnce(t, ctx, tool, path)

	// 内容长度与内容都变：size 与 mtime 至少一个必须变。
	if err := os.WriteFile(path, []byte("v2 longer content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := readOnce(t, ctx, tool, path)
	if out == tools.ReadFileUnchangedStub {
		t.Fatal("changed file must not short-circuit")
	}
	if !strings.Contains(out, "v2 longer content") {
		t.Fatalf("expected fresh content, got %q", out)
	}
}

// TestReadTool_DifferentViewIsNotShortCircuited 不同 (offset, limit) 是不同的视图。
func TestReadTool_DifferentViewIsNotShortCircuited(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.txt")
	if err := os.WriteFile(path, []byte("1\n2\n3\n4\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx := readTestCtx("sess_read_view")
	tool := &ReadTool{}

	full, _ := json.Marshal(ReadInput{FilePath: path})
	if out, err := tool.Execute(ctx, full); err != nil || strings.Contains(out, tools.ReadFileUnchangedStub) {
		t.Fatalf("initial full read failed: %q %v", out, err)
	}

	paged, _ := json.Marshal(ReadInput{FilePath: path, Offset: 2, Limit: 2})
	out, err := tool.Execute(ctx, paged)
	if err != nil {
		t.Fatalf("paged read: %v", err)
	}
	if out == tools.ReadFileUnchangedStub {
		t.Fatal("a different offset/limit view must not short-circuit")
	}
	if !strings.Contains(out, "2") || strings.Contains(out, "1\t") {
		t.Fatalf("paged read returned wrong window: %q", out)
	}
}

// TestReadTool_WriteInvalidatesState 本进程写过文件后，下一次读取必须落全文。
func TestReadTool_WriteInvalidatesState(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "d.txt")
	if err := os.WriteFile(path, []byte("before\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx := readTestCtx("sess_read_write")
	readTool := &ReadTool{}
	readOnce(t, ctx, readTool, path)

	writePayload, _ := json.Marshal(WriteInput{FilePath: path, Content: "after\n"})
	if _, err := (&WriteTool{}).Execute(ctx, writePayload); err != nil {
		t.Fatalf("write: %v", err)
	}

	out := readOnce(t, ctx, readTool, path)
	if out == tools.ReadFileUnchangedStub {
		t.Fatal("a file written by this process must be re-read, not short-circuited")
	}
	if !strings.Contains(out, "after") {
		t.Fatalf("expected post-write content, got %q", out)
	}
}

// TestReadTool_NoScopeDisablesDedupe 没有会话作用域时保持旧行为（每次都读）。
func TestReadTool_NoScopeDisablesDedupe(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "e.txt")
	if err := os.WriteFile(path, []byte("payload\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 只注入状态、不注入会话：作用域为空，去重必须关闭。
	ctx := tools.ContextWithReadFileState(context.Background(), tools.NewReadFileState())
	tool := &ReadTool{}
	for i := 0; i < 2; i++ {
		out := readOnce(t, ctx, tool, path)
		if out == tools.ReadFileUnchangedStub {
			t.Fatalf("read #%d short-circuited without a scope", i+1)
		}
	}
}

// TestReadTool_ScopesAreIsolated 不同会话互不借用「我读过」的结论。
func TestReadTool_ScopesAreIsolated(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(path, []byte("shared\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	state := tools.NewReadFileState()
	parentCtx := tools.ContextWithReadFileState(
		tools.ContextWithSession(context.Background(), "sess_parent"), state)
	childCtx := tools.ContextWithReadFileState(
		tools.ContextWithSession(context.Background(), "sess_child"), state)

	tool := &ReadTool{}
	readOnce(t, parentCtx, tool, path)

	out := readOnce(t, childCtx, tool, path)
	if out == tools.ReadFileUnchangedStub {
		t.Fatal("child scope must not inherit the parent's read state")
	}
}

// TestInvalidateReadFileState_ForcesFullRead 压缩改写请求历史后，记录必须作废。
func TestInvalidateReadFileState_ForcesFullRead(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "g.txt")
	if err := os.WriteFile(path, []byte("body\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx := readTestCtx("sess_read_invalidate")
	tool := &ReadTool{}
	readOnce(t, ctx, tool, path)

	// 模拟压缩：历史里的 tool_result 已经不在请求里，不能再说「去看之前那次结果」。
	tools.InvalidateReadFileState(ctx)

	out := readOnce(t, ctx, tool, path)
	if out == tools.ReadFileUnchangedStub {
		t.Fatal("after invalidation the file must be read in full again")
	}
	if !strings.Contains(out, "body") {
		t.Fatalf("expected content after invalidation, got %q", out)
	}
}

// TestReadTool_DefaultViewMatchesRestoreConstants 防漂移契约。
//
// 压缩补回（internal/core/loop/post_compact_restore.go）按 offset=1/limit=2000
// 记录文件视图，目的是让模型「重读整份文件」时命中 unchanged 短路。
// 如果 Read 的默认值改了而补回没跟着改，去重会静默失效——补回的内容照样在
// 上下文里，但模型每重读一次就拿到一遍全文，死循环重新出现。
//
// 常量在 loop 包里（内核不依赖 builtin），所以这里用真实读取行为反推默认视图：
// 「省略 offset/limit」与「显式 offset=1, limit=2000」必须落在同一视图。
func TestReadTool_DefaultViewMatchesRestoreConstants(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "defaults.txt")
	if err := os.WriteFile(path, []byte("alpha\nbeta\ngamma\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx := readTestCtx("sess_default_view")
	tool := &ReadTool{}

	// 1. 省略 offset/limit：落一次真实读取，并记录默认视图。
	if out := readOnce(t, ctx, tool, path); out == tools.ReadFileUnchangedStub {
		t.Fatal("first read should return content")
	}

	// 2. 显式写成 offset=1 / limit=2000：必须命中上一步记录的默认视图，
	//    否则说明 Read 的默认值与补回常量不是同一个视图。
	explicit, _ := json.Marshal(ReadInput{FilePath: path, Offset: 1, Limit: 2000})
	out, err := tool.Execute(ctx, explicit)
	if err != nil {
		t.Fatalf("explicit default view read: %v", err)
	}
	if out != tools.ReadFileUnchangedStub {
		t.Fatal("explicit offset=1,limit=2000 must resolve to the same view as the defaults; " +
			"otherwise the post-compact restore entry will never short-circuit a re-read")
	}
}
