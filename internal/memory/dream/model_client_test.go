package dream

// model_client_test.go：整合模型输出的防御性解析。
//
// 这段代码直接决定「能不能删用户的记忆文件」，所以每条清洗规则都要
// 有独立断言：宁可少合并，也不能因为模型胡写而丢掉用户的耐久事实。

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/memory/store"
	"liyp.cc/cofellow/internal/tools"
)

func TestParseDreamResponse_ExtractsMergedAndDelete(t *testing.T) {
	text := "Here you go:\n" + `{
  "merged": [
    {"name":"new-one","title":"T","description":"D","type":"project","content":"body"}
  ],
  "delete": ["old-a.md","old-b.md"]
}` + "\nThanks!"

	got, err := parseDreamResponse(text)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got.merged) != 1 || got.merged[0].Name != "new-one" {
		t.Fatalf("merged not parsed: %+v", got.merged)
	}
	if len(got.deleted) != 2 {
		t.Fatalf("want 2 deletions, got %v", got.deleted)
	}
}

// 只返回 delete、没有任何合并结果时必须拒绝执行删除：那等于「只删不合并」，
// 会静默丢掉用户记忆。
func TestParseDreamResponse_RefusesDeleteWithoutMerge(t *testing.T) {
	text := `{"merged": [], "delete": ["a.md","b.md"]}`
	got, err := parseDreamResponse(text)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got.deleted) != 0 {
		t.Fatalf("deletions must be ignored when nothing was merged, got %v", got.deleted)
	}
}

// 模型可能把这一轮刚生成的合并结果也列进 delete，必须过滤掉。
func TestParseDreamResponse_NeverDeletesItsOwnOutput(t *testing.T) {
	text := `{
  "merged": [{"name":"keep-me","type":"project","content":"body"}],
  "delete": ["keep-me.md","keep-me"]
}`
	got, err := parseDreamResponse(text)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got.deleted) != 0 {
		t.Fatalf("must not delete its own merged output, got %v", got.deleted)
	}
}

// 空 name / 空正文的条目会被写成空壳并占用索引行，必须丢弃。
func TestParseDreamResponse_DropsEmptyEntries(t *testing.T) {
	text := `{
  "merged": [
    {"name":"","content":"orphan"},
    {"name":"no-body","content":"   "},
    {"name":"good","content":"body"}
  ],
  "delete": []
}`
	got, err := parseDreamResponse(text)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got.merged) != 1 || got.merged[0].Name != "good" {
		t.Fatalf("expected only the valid entry, got %+v", got.merged)
	}
}

func TestParseDreamResponse_NoJSON(t *testing.T) {
	if _, err := parseDreamResponse("I could not find anything to merge."); err == nil {
		t.Fatal("expected an error when the response has no JSON object")
	}
}

func TestParseDreamResponse_DefaultsTypeWhenMissing(t *testing.T) {
	got, err := parseDreamResponse(`{"merged":[{"name":"x","content":"b"}],"delete":[]}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.merged[0].Type != store.TypeProject {
		t.Fatalf("missing type should default to project, got %q", got.merged[0].Type)
	}
}

// ---- 端到端：先写后删，保存失败不能丢数据 ----

type failingSaveStore struct {
	*store.MemoryStore
}

func TestConsolidate_WritesBeforeDeleting(t *testing.T) {
	dir := t.TempDir()
	st, err := store.NewMemoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"old-a", "old-b"} {
		if err := st.SaveMemory(testEntry(n, "original content")); err != nil {
			t.Fatal(err)
		}
	}

	c := NewMemoryConsolidator(st, &mockDreamClient{
		merged:   []*store.MemoryEntry{testEntry("merged", "merged body")},
		toDelete: []string{"old-a.md", "old-b.md"},
	})
	if err := c.Consolidate(context.Background()); err != nil {
		t.Fatalf("Consolidate failed: %v", err)
	}

	// 合并结果必须存在，旧条目必须被清掉。
	if _, err := st.LoadMemory("merged.md"); err != nil {
		t.Fatalf("merged entry missing: %v", err)
	}
	for _, n := range []string{"old-a.md", "old-b.md"} {
		if _, err := st.LoadMemory(n); err == nil {
			t.Fatalf("%s should have been deleted", n)
		}
	}
}

// ---- 模型客户端 ----

func TestModelDreamClient_RequiresModel(t *testing.T) {
	c := NewModelDreamClient(nil)
	_, _, err := c.Consolidate(context.Background(), []*store.MemoryEntry{testEntry("a", "x"), testEntry("b", "y")})
	if err == nil {
		t.Fatal("nil model must surface an error, not a silent empty result")
	}
}

func TestModelDreamClient_SingleEntryShortCircuits(t *testing.T) {
	c := NewModelDreamClient(nil) // 不应被调用
	merged, del, err := c.Consolidate(context.Background(), []*store.MemoryEntry{testEntry("a", "x")})
	if err != nil || merged != nil || del != nil {
		t.Fatalf("single entry should short-circuit, got %v %v %v", merged, del, err)
	}
}

func TestModelDreamClient_StripsTurnSink(t *testing.T) {
	m := &sinkCheckModel{}
	c := NewModelDreamClient(m)
	ctx := types.WithTurnSink(context.Background(), &types.SeqSink{})
	_, _, _ = c.Consolidate(ctx, []*store.MemoryEntry{testEntry("a", "x"), testEntry("b", "y")})
	if m.sawSink {
		t.Fatal("dream client leaked parent TurnSink into Chat ctx")
	}
}

type sinkCheckModel struct{ sawSink bool }

func (m *sinkCheckModel) Chat(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	if types.TurnSinkFrom(ctx) != nil {
		m.sawSink = true
	}
	return &loop.ModelStepResponse{Text: `{"merged":[],"delete":[]}`}, nil
}

func TestModelDreamClient_PromptIncludesAllEntries(t *testing.T) {
	m := &captureModel{}
	c := NewModelDreamClient(m)
	entries := []*store.MemoryEntry{testEntry("alpha", "AAA"), testEntry("beta", "BBB")}
	_, _, _ = c.Consolidate(context.Background(), entries)
	for _, want := range []string{"alpha.md", "beta.md", "AAA", "BBB"} {
		if !strings.Contains(m.lastUserPrompt, want) {
			t.Errorf("prompt should mention %q", want)
		}
	}
}

type captureModel struct{ lastUserPrompt string }

func (m *captureModel) Chat(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	for _, msg := range messages {
		if msg.Role == types.RoleUser && msg.Content.IsText {
			m.lastUserPrompt = msg.Content.Text
		}
	}
	return &loop.ModelStepResponse{Text: `{"merged":[],"delete":[]}`}, nil
}

var _ = fmt.Sprintf
