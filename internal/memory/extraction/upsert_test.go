package extraction

// upsert_test.go：写时消解（Mem0 的 ADD/UPDATE/NOOP）。
//
// 为什么需要：记忆库一旦只追加不判断，就会单调膨胀。实测本项目 191 条，
// 其中 project 类 136 条，绝大多数是「某年某月某日做了什么」的逐次开发
// 日志 —— 这类条目本该合并进对应的主题记忆，而不是各占一个文件。
//
// 契约：
//   - ADD：库里没有同类事实，新建；
//   - UPDATE：已有同主题条目，合并进去（保留原文件名，不新增条目）；
//   - NOOP：已记录过，什么都不做；
//   - 模型判断失败/输出不合法 → 退回 ADD（宁可多存一条，也不能静默丢事实）。

import (
	"context"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/memory/store"
	"liyp.cc/cofellow/internal/tools"
)

// ---- 动作解析 ----

func TestParseExtractionResult_Add(t *testing.T) {
	got, err := parseExtractionResult(`[
	  {"action":"add","name":"prefers-chinese","title":"用中文","description":"用户使用中文","type":"user","content":"用户使用中文交流。"}
	]`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got.Add) != 1 || got.Add[0].Name != "prefers-chinese" {
		t.Fatalf("add not parsed: %+v", got.Add)
	}
}

func TestParseExtractionResult_Update(t *testing.T) {
	got, err := parseExtractionResult(`[
	  {"action":"update","target":"cofellow-memory-system","title":"记忆系统","description":"合并后的描述","type":"project","content":"合并后的正文"}
	]`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got.Update) != 1 {
		t.Fatalf("update not parsed: %+v", got)
	}
	if got.Update[0].Target != "cofellow-memory-system" {
		t.Fatalf("target missing: %+v", got.Update[0])
	}
}

func TestParseExtractionResult_Noop(t *testing.T) {
	got, err := parseExtractionResult(`[{"action":"noop"}]`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got.Add) != 0 || len(got.Update) != 0 || !got.SawNoop {
		t.Fatalf("noop not recognized: %+v", got)
	}
}

// update 缺少 target 时必须降级成 add，否则会写出一个没有归属的条目。
func TestParseExtractionResult_UpdateWithoutTargetDowngradesToAdd(t *testing.T) {
	got, err := parseExtractionResult(`[
	  {"action":"update","name":"orphan","title":"T","description":"D","type":"project","content":"C"}
	]`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got.Update) != 0 {
		t.Fatalf("update without target must not be treated as update: %+v", got.Update)
	}
	if len(got.Add) != 1 || got.Add[0].Name != "orphan" {
		t.Fatalf("expected downgrade to add, got %+v", got.Add)
	}
}

func TestParseExtractionResult_RejectsGarbage(t *testing.T) {
	if _, err := parseExtractionResult("nothing to save"); err == nil {
		t.Fatal("expected error for non-JSON response")
	}
}

// 未知 action 按 add 处理：宁可多存也不丢事实。
func TestParseExtractionResult_UnknownActionDefaultsToAdd(t *testing.T) {
	got, err := parseExtractionResult(`[
	  {"action":"whatever","name":"x","description":"D","type":"user","content":"C"}
	]`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got.Add) != 1 {
		t.Fatalf("unknown action should default to add, got %+v", got)
	}
}

// ---- 应用动作 ----

func TestApplyExtraction_AddCreatesFile(t *testing.T) {
	st := newTestStore(t)
	apply := newApplier(st)

	n, err := apply.Apply(context.Background(), &extractionResult{
		Add: []*store.MemoryEntry{{Name: "a", Description: "d", Content: "c", Type: store.TypeUser}},
	})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if n.Created != 1 {
		t.Fatalf("want 1 created, got %+v", n)
	}
	if _, err := st.LoadMemory("a.md"); err != nil {
		t.Fatalf("file not created: %v", err)
	}
}

// UPDATE 必须落回同一个文件，不能新增条目 —— 这是「不膨胀」的关键。
func TestApplyExtraction_UpdateMergesIntoExistingFile(t *testing.T) {
	st := newTestStore(t)
	if err := st.SaveMemory(&store.MemoryEntry{
		Name: "cofellow-memory", Title: "记忆系统", Description: "旧描述",
		Type: store.TypeProject, Content: "旧正文",
	}); err != nil {
		t.Fatal(err)
	}
	before := countMemoryFiles(t, st)

	apply := newApplier(st)
	n, err := apply.Apply(context.Background(), &extractionResult{
		Update: []*updateAction{{
			Target: "cofellow-memory",
			Entry: store.MemoryEntry{
				Title: "记忆系统", Description: "合并后的描述",
				Type: store.TypeProject, Content: "旧正文\n\n新增内容",
			},
		}},
	})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if n.Updated != 1 {
		t.Fatalf("want 1 updated, got %+v", n)
	}
	if after := countMemoryFiles(t, st); after != before {
		t.Fatalf("update must not create a new file: %d -> %d", before, after)
	}
	got, err := st.LoadMemory("cofellow-memory.md")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !strings.Contains(got.Content, "新增内容") {
		t.Fatalf("content not merged:\n%s", got.Content)
	}
}

// UPDATE 指向不存在的条目时降级为新增，而不是静默丢弃。
func TestApplyExtraction_UpdateMissingTargetFallsBackToCreate(t *testing.T) {
	st := newTestStore(t)
	apply := newApplier(st)

	n, err := apply.Apply(context.Background(), &extractionResult{
		Update: []*updateAction{{
			Target: "does-not-exist",
			Entry:  store.MemoryEntry{Name: "does-not-exist", Description: "d", Type: store.TypeProject, Content: "c"},
		}},
	})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if n.Created != 1 {
		t.Fatalf("missing target should create, got %+v", n)
	}
}

// NOOP 不动任何文件。
func TestApplyExtraction_NoopWritesNothing(t *testing.T) {
	st := newTestStore(t)
	if err := st.SaveMemory(&store.MemoryEntry{Name: "a", Description: "d", Type: store.TypeUser, Content: "c"}); err != nil {
		t.Fatal(err)
	}
	before := countMemoryFiles(t, st)

	apply := newApplier(st)
	n, err := apply.Apply(context.Background(), &extractionResult{SawNoop: true})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if n.Created != 0 || n.Updated != 0 {
		t.Fatalf("noop must write nothing, got %+v", n)
	}
	if after := countMemoryFiles(t, st); after != before {
		t.Fatalf("file count changed: %d -> %d", before, after)
	}
}

// 同一批里 add 与 update 混合时，两者都要生效。
func TestApplyExtraction_MixedAddAndUpdate(t *testing.T) {
	st := newTestStore(t)
	if err := st.SaveMemory(&store.MemoryEntry{Name: "existing", Description: "old", Type: store.TypeProject, Content: "old"}); err != nil {
		t.Fatal(err)
	}

	apply := newApplier(st)
	n, err := apply.Apply(context.Background(), &extractionResult{
		Add:    []*store.MemoryEntry{{Name: "new-one", Description: "n", Type: store.TypeUser, Content: "c"}},
		Update: []*updateAction{{Target: "existing", Entry: store.MemoryEntry{Description: "updated", Type: store.TypeProject, Content: "new body"}}},
	})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if n.Created != 1 || n.Updated != 1 {
		t.Fatalf("want 1 created + 1 updated, got %+v", n)
	}
}

// 索引行数不能因为 update 而增长（这是 190 条的根因）。
func TestApplyExtraction_RepeatedUpdatesKeepIndexStable(t *testing.T) {
	st := newTestStore(t)
	if err := st.SaveMemory(&store.MemoryEntry{Name: "topic", Description: "v0", Type: store.TypeProject, Content: "body"}); err != nil {
		t.Fatal(err)
	}
	apply := newApplier(st)

	for i := 1; i <= 5; i++ {
		if _, err := apply.Apply(context.Background(), &extractionResult{
			Update: []*updateAction{{Target: "topic", Entry: store.MemoryEntry{
				Description: "v" + itoaSmall(i), Type: store.TypeProject, Content: "body " + itoaSmall(i),
			}}},
		}); err != nil {
			t.Fatalf("iteration %d: %v", i, err)
		}
	}
	if got := countMemoryFiles(t, st); got != 1 {
		t.Fatalf("repeated updates must not grow the store, have %d files", got)
	}
}

func itoaSmall(i int) string { return string(rune('0' + i)) }

// ---- 测试辅助 ----

func newTestStore(t *testing.T) *store.MemoryStore {
	t.Helper()
	st, err := store.NewMemoryStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewMemoryStore: %v", err)
	}
	return st
}

func countMemoryFiles(t *testing.T, st *store.MemoryStore) int {
	t.Helper()
	files, err := st.ListFiles()
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	return len(files)
}

// ---- 端到端：提炼器走通动作路径 ----

type scriptedModel struct {
	reply string
	calls int
}

func (m *scriptedModel) Chat(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	m.calls++
	return &loop.ModelStepResponse{Text: m.reply}, nil
}

// 提炼器必须把 update 动作真正落到旧文件上，而不是新增一个条目。
func TestMemoryExtractor_UpdateMergesInsteadOfAppending(t *testing.T) {
	st := newTestStore(t)
	if err := st.SaveMemory(&store.MemoryEntry{
		Name: "memory-system", Title: "记忆系统", Description: "旧摘要",
		Type: store.TypeProject, Content: "初始正文",
	}); err != nil {
		t.Fatal(err)
	}

	model := &scriptedModel{reply: `[
	  {"action":"update","target":"memory-system","title":"记忆系统","description":"更新后的摘要","type":"project","content":"初始正文\n\n新增：索引超限会压缩描述。"},
	  {"action":"noop"}
	]`}
	ex := NewMemoryExtractor(st, NewModelExtractor(model))

	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("我们继续改进记忆系统，索引超限时应该先压缩描述而不是丢条目")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("好的，已实现压缩策略。")},
	}
	if err := ex.Extract(context.Background(), history); err != nil {
		t.Fatalf("Extract: %v", err)
	}

	if model.calls == 0 {
		t.Fatal("model was never called")
	}
	// 关键断言：记忆条数没有增长。
	if got := countMemoryFiles(t, st); got != 1 {
		t.Fatalf("update must not add a file, have %d", got)
	}
	got, err := st.LoadMemory("memory-system.md")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !strings.Contains(got.Content, "索引超限会压缩描述") {
		t.Fatalf("update content not applied:\n%s", got.Content)
	}
}

// 模型回复 noop 时不得改动记忆库。
func TestMemoryExtractor_NoopChangesNothing(t *testing.T) {
	st := newTestStore(t)
	if err := st.SaveMemory(&store.MemoryEntry{Name: "keep", Description: "d", Type: store.TypeUser, Content: "c"}); err != nil {
		t.Fatal(err)
	}
	before := countMemoryFiles(t, st)

	model := &scriptedModel{reply: `[{"action":"noop"}]`}
	ex := NewMemoryExtractor(st, NewModelExtractor(model))
	if err := ex.Extract(context.Background(), []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("这是一段足够长的用户输入，用于触发提炼门槛")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("了解。")},
	}); err != nil {
		t.Fatalf("Extract: %v", err)
	}

	if after := countMemoryFiles(t, st); after != before {
		t.Fatalf("noop changed the store: %d -> %d", before, after)
	}
}
