package loop

// recall_state_test.go：会话级召回去重的行为契约。
//
// 覆盖三条用户可观测的语义：
//  1. 同一文件在整个会话里只注入一次（不重复召回）；
//  2. 没有新命中时系统提示词逐字不变（前缀缓存能命中）；
//  3. 换记忆库（SetMemory）后累积状态清空（不把旧项目记忆带过去）。

import (
	"context"
	"strings"
	"sync"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// sessionRetriever 是支持排除集合的测试检索器：按文件名顺序返回尚未召回的条目。
type sessionRetriever struct {
	mu sync.Mutex
	// all 是「记忆库」里的文件名，按优先级排序。
	all []string
	// asked 记录每次调用实际收到的 exclude 集合（用于断言去重发生在 Selector 之前）。
	asked []map[string]bool
}

func (r *sessionRetriever) Recall(ctx context.Context, query string) (string, []string, error) {
	block, items, err := r.RecallExcluding(ctx, query, nil)
	files := make([]string, 0, len(items))
	for _, item := range items {
		files = append(files, item.Filename)
	}
	return block, files, err
}

func (r *sessionRetriever) RecallExcluding(ctx context.Context, query string, exclude map[string]bool) (string, []types.RecalledMemoryItem, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	copied := make(map[string]bool, len(exclude))
	for k, v := range exclude {
		copied[k] = v
	}
	r.asked = append(r.asked, copied)

	var picked []types.RecalledMemoryItem
	for _, name := range r.all {
		if exclude[name] {
			continue
		}
		picked = append(picked, types.RecalledMemoryItem{Filename: name, Title: strings.TrimSuffix(name, ".md")})
		if len(picked) == 2 {
			break
		}
	}
	if len(picked) == 0 {
		return "", nil, nil
	}
	var sb strings.Builder
	sb.WriteString("<system-reminder>\n")
	sb.WriteString("The following relevant user/project memories were recalled for this query:\n\n")
	for _, item := range picked {
		sb.WriteString("## Memory: " + item.Filename + "\n")
		sb.WriteString("body of " + item.Filename + "\n\n")
	}
	sb.WriteString("</system-reminder>")
	return sb.String(), picked, nil
}

// systemPromptOf 取出本轮请求历史上被装配的系统提示词文本。
func systemPromptOf(history []types.ModelMessage) string {
	if len(history) == 0 || history[0].Role != types.RoleSystem {
		return ""
	}
	return history[0].Content.Text
}

// TestTurnLoop_RecallDeduplicatesAcrossTurns 同一会话内同一记忆只注入一次。
func TestTurnLoop_RecallDeduplicatesAcrossTurns(t *testing.T) {
	retriever := &sessionRetriever{all: []string{"a.md", "b.md", "c.md"}}
	l := NewTurnLoop(tools.NewRegistry(), &mockModelClient{}, TurnLoopOptions{
		MaxSteps:       1,
		SemanticRecall: true,
		Retriever:      retriever,
		SystemPrompt:   "You are CoFellow.",
	})

	// 第一轮：召回 a.md + b.md。召回正文走尾部公告，不进 system（否则破坏前缀）。
	history, err := l.ExecuteTurn(context.Background(), "first question about a and b", nil)
	if err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	firstSys := systemPromptOf(history)
	if strings.Contains(firstSys, "body of a.md") {
		t.Fatalf("recalled body must not be injected into system:\n%s", firstSys)
	}
	if got := historyText(history); !strings.Contains(got, "body of a.md") || !strings.Contains(got, "body of b.md") {
		t.Fatalf("turn 1 should announce recalled a.md and b.md, got:\n%s", got)
	}

	// 第二轮：a/b 已在排除集合里，只应召回 c.md；旧的 a/b 公告仍在历史里。
	history, err = l.ExecuteTurn(context.Background(), "second question about c", history[1:])
	if err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}
	if secondSys := systemPromptOf(history); secondSys != firstSys {
		t.Fatalf("system prompt must stay stable while recalling new memories\n turn1:\n%s\n turn2:\n%s", firstSys, secondSys)
	}
	all := historyText(history)
	if !strings.Contains(all, "body of c.md") {
		t.Fatalf("turn 2 should recall the new memory c.md, got:\n%s", all)
	}
	// 累积语义：第一轮的召回仍在历史里（模型不该丢掉已知信息）。
	if !strings.Contains(all, "body of a.md") || !strings.Contains(all, "body of b.md") {
		t.Fatalf("turn 2 should keep previously recalled a.md/b.md, got:\n%s", all)
	}
	// 去重语义：同一份正文只出现一次。
	if n := strings.Count(all, "body of a.md"); n != 1 {
		t.Fatalf("a.md body appeared %d times, want exactly 1", n)
	}
	// 去重发生在 Selector 之前：第二轮传给检索器的排除集合应含 a/b。
	if len(retriever.asked) != 2 {
		t.Fatalf("expected 2 retriever calls, got %d", len(retriever.asked))
	}
	if !retriever.asked[1]["a.md"] || !retriever.asked[1]["b.md"] {
		t.Fatalf("turn 2 exclude set should contain a.md and b.md, got %v", retriever.asked[1])
	}
}

// TestTurnLoop_RecallKeepsPromptStableWithoutNewHits 无新命中时系统提示词逐字不变。
//
// 这是修复「每轮前缀缓存失效」的直接断言：提示词不变，缓存才能命中。
func TestTurnLoop_RecallKeepsPromptStableWithoutNewHits(t *testing.T) {
	retriever := &sessionRetriever{all: []string{"only.md"}}
	l := NewTurnLoop(tools.NewRegistry(), &mockModelClient{}, TurnLoopOptions{
		MaxSteps:       1,
		SemanticRecall: true,
		Retriever:      retriever,
		SystemPrompt:   "You are CoFellow.",
	})

	history, err := l.ExecuteTurn(context.Background(), "question one mining memory", nil)
	if err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	first := systemPromptOf(history)
	if !strings.Contains(historyText(history), "body of only.md") {
		t.Fatalf("turn 1 should announce only.md, got:\n%s", historyText(history))
	}

	// 唯一一条记忆已召回：第二轮没有新命中，system 必须与第一轮完全相同。
	history, err = l.ExecuteTurn(context.Background(), "a completely different question", history[1:])
	if err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}
	second := systemPromptOf(history)
	if first != second {
		t.Fatalf("system prompt changed without new memory hits (cache prefix would break)\nturn1:\n%s\nturn2:\n%s", first, second)
	}
	if n := strings.Count(historyText(history), "body of only.md"); n != 1 {
		t.Fatalf("only.md body appeared %d times, want exactly 1", n)
	}
}

// TestTurnLoop_SetMemoryResetsRecallState 换记忆库必须清空累积的召回内容。
func TestTurnLoop_SetMemoryResetsRecallState(t *testing.T) {
	first := &sessionRetriever{all: []string{"from-project-a.md"}}
	l := NewTurnLoop(tools.NewRegistry(), &mockModelClient{}, TurnLoopOptions{
		MaxSteps:       1,
		SemanticRecall: true,
		Retriever:      first,
		SystemPrompt:   "You are CoFellow.",
	})

	history, err := l.ExecuteTurn(context.Background(), "question in project A", nil)
	if err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	if !strings.Contains(historyText(history), "from-project-a.md") {
		t.Fatalf("turn 1 should recall project A memory")
	}

	// 切到项目 B 的记忆库：项目 A 的内容不能继续留在提示词里。
	second := &sessionRetriever{all: []string{"from-project-b.md"}}
	l.SetMemory(second, nil)

	history, err = l.ExecuteTurn(context.Background(), "question in project B", nil)
	if err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}
	if got := historyText(history); strings.Contains(got, "from-project-a.md") {
		t.Fatalf("project A memory leaked into project B prompt:\n%s", got)
	}
	if !strings.Contains(historyText(history), "from-project-b.md") {
		t.Fatalf("turn 2 should recall project B memory:\n%s", historyText(history))
	}
}

// TestRecallState_CharBudgetStopsRecall 达到字符预算后不再召回。
func TestRecallState_CharBudgetStopsRecall(t *testing.T) {
	var st recallState
	st.add("x", []types.RecalledMemoryItem{{Filename: "big.md"}})
	// 直接顶满预算，验证 exhausted 的边界判断。
	st.chars = MemoryRecallSessionCharLimit
	if !st.exhausted() {
		t.Fatal("state should be exhausted at the character limit")
	}
	st.chars = MemoryRecallSessionCharLimit - 1
	if st.exhausted() {
		t.Fatal("state should not be exhausted below the character limit")
	}
}

// TestRecallState_FilterNewDropsAlreadyRecalled 兼容路径也要去重。
func TestRecallState_FilterNewDropsAlreadyRecalled(t *testing.T) {
	var st recallState
	st.add("<block>", []types.RecalledMemoryItem{{Filename: "a.md"}})

	got := st.filterNew([]types.RecalledMemoryItem{
		{Filename: "a.md"},
		{Filename: "b.md"},
		{Filename: "b.md"}, // 同一批里重复
	})
	if len(got) != 1 || got[0].Filename != "b.md" {
		t.Fatalf("filterNew should keep only the new unique filename, got %+v", got)
	}
}

// indexRetriever 在 sessionRetriever 基础上实现 MemoryIndexProvider。
type indexRetriever struct {
	sessionRetriever
	index   string
	indexed int
}

func (r *indexRetriever) MemoryIndex() string {
	r.indexed++
	return r.index
}

// TestTurnLoop_InjectsMemoryIndexOnceAndKeepsItStable 索引注入一次并保持稳定。
func TestTurnLoop_InjectsMemoryIndexOnceAndKeepsItStable(t *testing.T) {
	retriever := &indexRetriever{
		sessionRetriever: sessionRetriever{all: []string{"a.md"}},
		index:            "- [A](a.md) — hook a",
	}
	l := NewTurnLoop(tools.NewRegistry(), &mockModelClient{}, TurnLoopOptions{
		MaxSteps:     1,
		Retriever:    retriever,
		SystemPrompt: "You are CoFellow.",
	})

	history, err := l.ExecuteTurn(context.Background(), "question one about the index", nil)
	if err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	first := systemPromptOf(history)
	if !strings.Contains(first, "- [A](a.md) — hook a") {
		t.Fatalf("memory index should be injected into system prompt, got:\n%s", first)
	}
	// 未实现版本接口的检索器无法判断索引是否变化，只能每轮读一次做差异探测。
	// 这里断言的契约是「system 只注入一次并保持稳定」，不是读盘次数。
	if retriever.indexed < 1 {
		t.Fatalf("index should be read at least once, read %d times", retriever.indexed)
	}

	history, err = l.ExecuteTurn(context.Background(), "question two", nil)
	if err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}
	second := systemPromptOf(history)
	if first != second {
		t.Fatalf("system prompt must stay stable across turns\n turn1:\n%s\n turn2:\n%s", first, second)
	}
	if notes := memoryDeltaNotes(history); len(notes) != 0 {
		t.Fatalf("unchanged index must not produce a delta note, got %v", notes)
	}
}

// revisionIndexRetriever 在 indexRetriever 基础上暴露索引版本号。
type revisionIndexRetriever struct {
	indexRetriever
	revision int64
}

func (r *revisionIndexRetriever) MemoryIndexRevision() int64 { return r.revision }

// TestTurnLoop_MemoryIndexStaysFrozenAndAnnouncesDelta 索引变化不改写 system。
//
// 这是缓存契约的核心：MEMORY.md 在会话中途被 Extraction 重写时，system 提示词
// 必须逐字不变（否则整段前缀缓存失效），变化只能作为尾部提醒追加到历史。
func TestTurnLoop_MemoryIndexStaysFrozenAndAnnouncesDelta(t *testing.T) {
	retriever := &revisionIndexRetriever{
		indexRetriever: indexRetriever{
			sessionRetriever: sessionRetriever{all: []string{"a.md"}},
			index:            "- [A](a.md) — hook a",
		},
		revision: 1,
	}
	l := NewTurnLoop(tools.NewRegistry(), &mockModelClient{}, TurnLoopOptions{
		MaxSteps:     1,
		Retriever:    retriever,
		SystemPrompt: "You are CoFellow.",
	})

	history, err := l.ExecuteTurn(context.Background(), "first question", nil)
	if err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	firstSys := systemPromptOf(history)
	if retriever.indexed != 1 {
		t.Fatalf("index should be read once, got %d", retriever.indexed)
	}
	if notes := memoryDeltaNotes(history); len(notes) != 0 {
		t.Fatalf("first turn must not announce a delta, got %v", notes)
	}

	// Extraction 改写 MEMORY.md：下一轮 system 必须原样保留旧索引。
	retriever.index = "- [A](a.md) — hook a\n- [B](b.md) — hook b"
	retriever.revision = 2
	history, err = l.ExecuteTurn(context.Background(), "second question", history[1:])
	if err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}
	if secondSys := systemPromptOf(history); secondSys != firstSys {
		t.Fatalf("system prompt must stay frozen after index change\n turn1:\n%s\n turn2:\n%s", firstSys, secondSys)
	}
	notes := memoryDeltaNotes(history)
	if len(notes) != 1 || !strings.Contains(notes[0], "- [B](b.md) — hook b") {
		t.Fatalf("new index entry should be announced at the tail, got %v", notes)
	}

	// 版本未变：不重复公告，也不再读盘。
	history, err = l.ExecuteTurn(context.Background(), "third question", history[1:])
	if err != nil {
		t.Fatalf("turn 3 failed: %v", err)
	}
	if got := memoryDeltaNotes(history); len(got) != 1 {
		t.Fatalf("delta must be announced only once, got %v", got)
	}
	if retriever.indexed != 2 {
		t.Fatalf("index should be read twice (freeze + one delta), got %d", retriever.indexed)
	}
}

// memoryDeltaNotes 返回历史里由记忆索引变化产生的尾部提醒。
func memoryDeltaNotes(history []types.ModelMessage) []string {
	var notes []string
	for _, m := range history {
		if m.Role == types.RoleUser && m.Synthetic && strings.Contains(m.Content.Text, "MEMORY.md changed") {
			notes = append(notes, m.Content.Text)
		}
	}
	return notes
}

// nonSyntheticMessages 过滤掉宿主注入的 synthetic 公告，便于按原结构断言。
func nonSyntheticMessages(history []types.ModelMessage) []types.ModelMessage {
	out := make([]types.ModelMessage, 0, len(history))
	for _, m := range history {
		if m.Role == types.RoleUser && m.Synthetic {
			continue
		}
		out = append(out, m)
	}
	return out
}

// historyText 把整段历史拼成文本，用于断言尾部公告里的内容。
func historyText(history []types.ModelMessage) string {
	var sb strings.Builder
	for _, m := range history {
		sb.WriteString(m.Content.PlainText())
		sb.WriteString("\n")
	}
	return sb.String()
}

// TestMemoryIndexDelta 覆盖增量的三种形态：新增、同文件名改写、删除。
func TestMemoryIndexDelta(t *testing.T) {
	if got := memoryIndexDelta("- [A](a.md) — hook a", "- [A](a.md) — hook a"); got != "" {
		t.Fatalf("unchanged index must produce no delta, got %q", got)
	}

	got := memoryIndexDelta(
		"- [A](a.md) — hook a",
		"- [A](a.md) — hook a\n- [B](b.md) — hook b",
	)
	if !strings.Contains(got, "- [B](b.md) — hook b") {
		t.Fatalf("added entry missing: %q", got)
	}
	if strings.Contains(got, "Removed") {
		t.Fatalf("added entry must not be reported as removed: %q", got)
	}

	// 同一文件描述被改写：只算更新，不算删除。
	got = memoryIndexDelta(
		"- [A](a.md) — old hook",
		"- [A](a.md) — new hook",
	)
	if !strings.Contains(got, "- [A](a.md) — new hook") || strings.Contains(got, "Removed") {
		t.Fatalf("rewritten entry should be an update, got %q", got)
	}

	got = memoryIndexDelta("- [A](a.md) — hook a", "")
	if !strings.Contains(got, "Removed entries: a.md") {
		t.Fatalf("removed file missing: %q", got)
	}

	// 整体重写超过上限时退回「重读索引」提示，避免把提醒本身变成噪声。
	var huge []string
	for i := 0; i < maxMemoryIndexDeltaLines+1; i++ {
		huge = append(huge, "- [X](x.md) — hook")
	}
	got = memoryIndexDelta("", strings.Join(huge, "\n"))
	if !strings.Contains(got, "Read the memory index file") {
		t.Fatalf("oversized delta should fall back to a re-read hint, got %q", got)
	}
}

// TestTurnLoop_SemanticRecallDisabledByDefault 默认不跑召回，只注入索引。
//
// 这是与原版 default-index 分支对齐的核心契约：没有显式打开 SemanticRecall
// 时，selector/正文都不应出现，但 MEMORY.md 索引仍应让模型看见。
func TestTurnLoop_SemanticRecallDisabledByDefault(t *testing.T) {
	retriever := &indexRetriever{
		sessionRetriever: sessionRetriever{all: []string{"a.md"}},
		index:            "- [A](a.md) — hook a",
	}
	l := NewTurnLoop(tools.NewRegistry(), &mockModelClient{}, TurnLoopOptions{
		MaxSteps:     1,
		Retriever:    retriever,
		SystemPrompt: "You are CoFellow.",
	})

	history, err := l.ExecuteTurn(context.Background(), "a real question about memory", nil)
	if err != nil {
		t.Fatalf("ExecuteTurn failed: %v", err)
	}
	if len(retriever.asked) != 0 {
		t.Fatalf("recall must not run when SemanticRecall is off, asked=%v", retriever.asked)
	}
	sys := systemPromptOf(history)
	if strings.Contains(sys, "body of a.md") {
		t.Fatalf("recalled body must not be injected when SemanticRecall is off:\n%s", sys)
	}
	if !strings.Contains(sys, "- [A](a.md) — hook a") {
		t.Fatalf("memory index must still be injected:\n%s", sys)
	}
}

// TestTurnLoop_MemoryRootAddsSystemPromptSection 有记忆库路径时注入完整 Memory 说明。
func TestTurnLoop_MemoryRootAddsSystemPromptSection(t *testing.T) {
	l := NewTurnLoop(tools.NewRegistry(), &mockModelClient{}, TurnLoopOptions{
		MaxSteps:     1,
		MemoryRoot:   "/home/user/.cofellow/memories/projects/x/memory",
		SystemPrompt: "You are CoFellow.",
	})

	history, err := l.ExecuteTurn(context.Background(), "hello", nil)
	if err != nil {
		t.Fatalf("ExecuteTurn failed: %v", err)
	}
	sys := systemPromptOf(history)
	for _, want := range []string{
		"# Memory",
		"persistent file-based memory",
		"## MEMORY.md",
	} {
		if !strings.Contains(sys, want) {
			t.Fatalf("system prompt missing %q:\n%s", want, sys)
		}
	}
	// 日期不再进 system（跨天会让整段前缀失效），改由尾部公告宣告。
	if strings.Contains(sys, "- Current Date: ") {
		t.Fatalf("current date must not be part of the system prompt:\n%s", sys)
	}
	if !strings.Contains(historyText(history), "The current date is ") {
		t.Fatalf("date should be announced at the tail, got:\n%s", historyText(history))
	}
}
