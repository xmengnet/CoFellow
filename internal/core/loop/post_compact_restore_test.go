package loop

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	corecontext "liyp.cc/cofellow/internal/core/context"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// 本文件锁定「压缩后补回最近读过的文件」的契约。
//
// 对齐原版 runtime/helpers/compact-post-reminders.ts。它是 Read 去重的配套：
// 去重说「去看之前那次结果」，补回保证那次结果真的还在请求里。

// restoreTestState 造一个已记录若干文件的读取状态表。
func restoreTestState(t *testing.T, paths ...string) *tools.ReadFileState {
	t.Helper()
	state := tools.NewReadFileState()
	scope := "sess_restore\x00"
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("stat %s: %v", p, err)
		}
		state.Record(scope, p, 1, 2000, info.Size(), info.ModTime().UnixNano())
	}
	return state
}

func writeTempFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return path
}

// TestPostCompactRestore_InlinesRecentFiles 最近读过的文件正文被补回尾部。
func TestPostCompactRestore_InlinesRecentFiles(t *testing.T) {
	path := writeTempFile(t, "a.ts", "export const policy = 1;\nexport const rounds = 2;\n")
	state := restoreTestState(t, path)

	l := NewTurnLoop(tools.NewRegistry(), nil, TurnLoopOptions{})
	ctx := tools.ContextWithReadFileState(
		tools.ContextWithSession(t.Context(), "sess_restore"), state)

	got := l.postCompactRestore(ctx, []types.ModelMessage{
		{Role: types.RoleSystem, Content: types.NewTextContent("summary")},
	})

	if len(got) != 3 {
		t.Fatalf("expected摘要 + 两条补回消息, got %d messages", len(got))
	}
	joined := got[1].Content.Text + got[2].Content.Text
	if !strings.Contains(joined, "export const policy = 1;") {
		t.Fatalf("restored content missing file body: %q", joined)
	}
	// 必须是 cat -n 同构：模型要能直接引用行号，且不会误当成另一份材料。
	if !strings.Contains(joined, "     1\texport const policy = 1;") {
		t.Fatalf("restored content must carry line numbers like the read tool: %q", joined)
	}
	for _, m := range got[1:] {
		if !m.Synthetic {
			t.Fatal("restored notes must be synthetic so hydrate does not render them as user bubbles")
		}
	}
}

// TestPostCompactRestore_SkipsPreservedFiles 保留段里还有正文的文件不重复补。
func TestPostCompactRestore_SkipsPreservedFiles(t *testing.T) {
	path := writeTempFile(t, "b.ts", "already in context\n")
	state := restoreTestState(t, path)

	l := NewTurnLoop(tools.NewRegistry(), nil, TurnLoopOptions{})
	ctx := tools.ContextWithReadFileState(
		tools.ContextWithSession(t.Context(), "sess_restore"), state)

	history := []types.ModelMessage{
		{Role: types.RoleAssistant, ToolCalls: []types.ModelToolCall{{
			ID: "call_keep", Name: "read", Input: []byte(`{"file_path":"` + path + `"}`),
		}}},
		{Role: types.RoleTool, ToolCallID: "call_keep", Content: types.NewTextContent("     1\talready in context")},
	}
	got := l.postCompactRestore(ctx, history)
	if len(got) != len(history) {
		t.Fatalf("file already visible in preserved segment must not be restored again, got %d messages", len(got))
	}
}

// TestPostCompactRestore_UnchangedStubDoesNotCountAsPreserved
// 被 unchanged 短路的结果只指向一段已被摘要的旧内容，不能算「保留段里有」。
func TestPostCompactRestore_UnchangedStubDoesNotCountAsPreserved(t *testing.T) {
	path := writeTempFile(t, "c.ts", "body after compact\n")
	state := restoreTestState(t, path)

	l := NewTurnLoop(tools.NewRegistry(), nil, TurnLoopOptions{})
	ctx := tools.ContextWithReadFileState(
		tools.ContextWithSession(t.Context(), "sess_restore"), state)

	history := []types.ModelMessage{
		{Role: types.RoleAssistant, ToolCalls: []types.ModelToolCall{{
			ID: "call_stub", Name: "read", Input: []byte(`{"file_path":"` + path + `"}`),
		}}},
		{Role: types.RoleTool, ToolCallID: "call_stub", Content: types.NewTextContent(tools.ReadFileUnchangedStub)},
	}
	got := l.postCompactRestore(ctx, history)
	if len(got) == len(history) {
		t.Fatal("a file whose only trace is the unchanged stub still needs its content restored")
	}
}

// TestPostCompactRestore_CapsFileCount 最多补 5 个（对齐 POST_COMPACT_MAX_FILES）。
func TestPostCompactRestore_CapsFileCount(t *testing.T) {
	var paths []string
	for i := 0; i < postCompactMaxFiles+3; i++ {
		paths = append(paths, writeTempFile(t, fmt.Sprintf("f%d.ts", i), "content\n"))
	}
	state := restoreTestState(t, paths...)

	l := NewTurnLoop(tools.NewRegistry(), nil, TurnLoopOptions{})
	ctx := tools.ContextWithReadFileState(
		tools.ContextWithSession(t.Context(), "sess_restore"), state)

	got := l.postCompactRestore(ctx, nil)
	// 每个文件两条消息（调用说明 + 结果）。
	if want := postCompactMaxFiles * 2; len(got) != want {
		t.Fatalf("restored %d messages, want %d (max %d files)",
			len(got), want, postCompactMaxFiles)
	}
}

// TestPostCompactRestore_OversizeFileGetsReference 超大文件只补引用提示。
func TestPostCompactRestore_OversizeFileGetsReference(t *testing.T) {
	// 单文件上限 5000 token，约 15000 字符。造 20000 字符确保越界。
	big := strings.Repeat("x", 20000)
	path := writeTempFile(t, "big.ts", big)
	state := restoreTestState(t, path)

	l := NewTurnLoop(tools.NewRegistry(), nil, TurnLoopOptions{})
	ctx := tools.ContextWithReadFileState(
		tools.ContextWithSession(t.Context(), "sess_restore"), state)

	got := l.postCompactRestore(ctx, nil)
	if len(got) != 1 {
		t.Fatalf("oversize file should yield a single reference note, got %d messages", len(got))
	}
	if !strings.Contains(got[0].Content.Text, "too large to include") {
		t.Fatalf("reference note missing the too-large explanation: %q", got[0].Content.Text)
	}
	if strings.Contains(got[0].Content.Text, big[:100]) {
		t.Fatal("oversize file body must not be inlined")
	}
}

// TestPostCompactRestore_PrunesStateToRestoredFiles 状态表只保留真正补进来的文件。
func TestPostCompactRestore_PrunesStateToRestoredFiles(t *testing.T) {
	small := writeTempFile(t, "small.ts", "small body\n")
	big := writeTempFile(t, "huge.ts", strings.Repeat("y", 20000))
	state := restoreTestState(t, small, big)

	l := NewTurnLoop(tools.NewRegistry(), nil, TurnLoopOptions{})
	sctx := tools.ContextWithSession(t.Context(), "sess_restore")
	ctx := tools.ContextWithReadFileState(sctx, state)

	l.postCompactRestore(ctx, nil)

	remaining := state.RecentPaths(tools.ReadFileStateScope(ctx))
	if len(remaining) != 1 || remaining[0] != small {
		t.Fatalf("state must keep only the inlined file, got %v", remaining)
	}
}

// TestPostCompactRestore_NoStateIsNoop 没有读取记录时原样返回。
func TestPostCompactRestore_NoStateIsNoop(t *testing.T) {
	l := NewTurnLoop(tools.NewRegistry(), nil, TurnLoopOptions{})
	history := []types.ModelMessage{{Role: types.RoleSystem, Content: types.NewTextContent("s")}}

	got := l.postCompactRestore(t.Context(), history)
	if len(got) != len(history) {
		t.Fatalf("no read state must be a no-op, got %d messages", len(got))
	}
}

// TestPostCompactRestore_ThenReadsShortCircuit 补回之后，模型重读同一文件
// 会命中「未变更」——两条防线必须接得上。
//
// 必须用 Read 的真实默认视图（offset=1 / limit=2000）断言：若补回记录的是
// limit=0 而 Read 默认 2000，去重永远不命中，补回等于白做。
func TestPostCompactRestore_ThenReadsShortCircuit(t *testing.T) {
	path := writeTempFile(t, "d.ts", "dedupe target\n")
	state := restoreTestState(t, path)

	l := NewTurnLoop(tools.NewRegistry(), nil, TurnLoopOptions{})
	ctx := tools.ContextWithReadFileState(
		tools.ContextWithSession(t.Context(), "sess_restore"), state)

	l.postCompactRestore(ctx, nil)

	scope := tools.ReadFileStateScope(ctx)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !state.Match(scope, path, readRestoreDefaultOffset, readRestoreDefaultLimit,
		info.Size(), info.ModTime().UnixNano()) {
		t.Fatal("restored entry must match the read tool's default view (offset=1, limit=2000)")
	}
}

// TestCompactNow_RestoresFiles 手动 /compact 也必须补回。
//
// 原版三条压缩路径（manual / auto / reactive）共用 compactActiveConversation，
// 补回与去重失效对所有触发方式一视同仁。这里锁住 manual 这一条：
// 漏掉它就会出现「/compact 之后模型重读文件被回未变更，但正文已被摘要吃掉」。
func TestCompactNow_RestoresFiles(t *testing.T) {
	path := writeTempFile(t, "manual.ts", "export const restored = true;\n")
	state := restoreTestState(t, path)

	// 造够长的历史让压缩真的发生（≤4 条时 CompactNow 会直接拒绝）。
	// 每条必须带 ID：压缩边界靠 ID 定位覆盖区间，缺 ID 会被拒绝写入边界。
	var history []types.ModelMessage
	history = append(history, types.ModelMessage{
		ID: "m_sys", Role: types.RoleSystem, Content: types.NewTextContent("sys"),
	})
	for i := 0; i < 3; i++ {
		history = append(history,
			types.ModelMessage{
				ID: fmt.Sprintf("m_q%d", i), Role: types.RoleUser,
				Content: types.NewTextContent(fmt.Sprintf("q%d", i)),
			},
			types.ModelMessage{
				ID: fmt.Sprintf("m_a%d", i), Role: types.RoleAssistant,
				Content: types.NewTextContent(fmt.Sprintf("a%d", i)),
			},
		)
	}

	l := NewTurnLoop(tools.NewRegistry(), nil, TurnLoopOptions{})
	l.UpdateOptions(func(o *TurnLoopOptions) { o.Summarizer = stubSummarizer{} })
	ctx := tools.ContextWithReadFileState(
		tools.ContextWithSession(t.Context(), "sess_restore"), state)
	ctx = tools.ContextWithWorkspace(ctx, t.TempDir())

	projected, boundary, err := l.CompactNow(ctx, history, "")
	if err != nil {
		t.Fatalf("CompactNow: %v", err)
	}
	if boundary == nil {
		t.Fatal("expected a compact boundary")
	}

	var joined string
	for _, m := range projected {
		joined += m.Content.Text
	}
	if !strings.Contains(joined, "export const restored = true;") {
		t.Fatal("manual /compact must restore recently read files, " +
			"otherwise a later re-read is told 'unchanged' while the body is gone")
	}
}

// stubSummarizer 是 CompactNow 测试用的最小摘要器。
type stubSummarizer struct{}

func (stubSummarizer) Summarize(context.Context, []types.ModelMessage, string) (string, error) {
	return "compacted summary", nil
}

// TestCompactHistory_MicrocompactInvalidatesReadState 微压缩后必须作废去重记录。
//
// 微压缩的白名单里有 read：它会把早期读取输出换成
// "[Old tool result content cleared]"。那些正文已经不在请求里，若还留着
// 去重记录，模型重读同一文件会被告知 "file unchanged"，而它根本看不到那份
// 内容——去重此时在撒谎。
//
// 这条覆盖合并 main 的 microcompact 改动（01d2519）后暴露的缺口：
// 微压缩是新加的第一阶段，去重失效最初只接在摘要压缩与本地裁剪上。
func TestCompactHistory_MicrocompactInvalidatesReadState(t *testing.T) {
	path := writeTempFile(t, "micro.ts", "microcompact target\n")
	state := restoreTestState(t, path)

	enabled := true
	// 预算要现实：阈值 = 0.9*MaxTokens 与 MaxTokens-2000 取小，
	// MaxTokens 太小时阈值会被压成 0，微压缩根本不触发。
	budget := corecontext.BudgetOptions{
		MaxTokens:           10000,
		KeepRecentToolTurns: 1, // 只保留最近 1 组，早期工具输出必被清
		MicrocompactEnabled: &enabled,
	}
	if th := budget.MicrocompactOptions().ThresholdTokens; th <= 0 {
		t.Fatalf("precondition: microcompact threshold must be positive, got %d", th)
	}

	// 造 6 组「assistant 调 read + 工具结果」，总 token 越过阈值。
	longBody := strings.Repeat("payload line\n", 400) // 约 1600 token/组
	var history []types.ModelMessage
	history = append(history, types.ModelMessage{
		ID: "m_sys", Role: types.RoleSystem, Content: types.NewTextContent("sys"),
	})
	for i := 0; i < 6; i++ {
		history = append(history,
			types.ModelMessage{
				ID: fmt.Sprintf("m_a%d", i), Role: types.RoleAssistant,
				ToolCalls: []types.ModelToolCall{{
					ID: fmt.Sprintf("call_%d", i), Name: "read",
					Input: []byte(`{"file_path":"` + path + `"}`),
				}},
			},
			types.ModelMessage{
				ID: fmt.Sprintf("m_t%d", i), Role: types.RoleTool,
				ToolCallID: fmt.Sprintf("call_%d", i),
				Content:    types.NewTextContent(longBody),
			},
		)
	}
	if pre := corecontext.EstimateTokens(history); pre < budget.MicrocompactOptions().ThresholdTokens {
		t.Fatalf("precondition: history must exceed the threshold, got %d", pre)
	}

	l := NewTurnLoop(tools.NewRegistry(), nil, TurnLoopOptions{BudgetOpts: budget})
	ctx := tools.ContextWithReadFileState(
		tools.ContextWithSession(t.Context(), "sess_restore"), state)

	scope := tools.ReadFileStateScope(ctx)
	if len(state.RecentPaths(scope)) == 0 {
		t.Fatal("precondition: read state should hold the file before compaction")
	}

	// 摘要器为 nil：微压缩之后会落到本地裁剪，两条路径都要求作废记录。
	out := l.compactHistory(ctx, "turn_micro", history, TurnLoopOptions{BudgetOpts: budget})

	// 确认微压缩真的动了手：早期工具输出应该被换成清空标记。
	cleared := 0
	for _, m := range out {
		if m.Role == types.RoleTool && strings.Contains(m.Content.Text, "cleared") {
			cleared++
		}
	}
	if cleared == 0 {
		t.Fatalf("precondition: microcompact should have cleared some tool output")
	}

	if len(state.RecentPaths(scope)) != 0 {
		t.Fatalf("microcompact cleared read output, so the dedupe record must be dropped; got %v",
			state.RecentPaths(scope))
	}
}
