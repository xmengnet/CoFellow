package recall

// prefilter_test.go：两步式召回的第一阶段（本地预筛）。
//
// 契约：
//   - 候选不超过上限时原样返回，不做多余排序；
//   - 本地有命中时压到 maxPrefilterCandidates，且命中的条目排在前面；
//   - 本地零命中时回退全量 —— 预筛只能缩小范围，不能替模型做否决。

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

func makeManifest(n int, prefix string) []store.MemoryManifestItem {
	out := make([]store.MemoryManifestItem, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, store.MemoryManifestItem{
			Filename:    fmt.Sprintf("%s-%03d.md", prefix, i),
			Name:        fmt.Sprintf("%s-%03d", prefix, i),
			Description: "与查询无关的条目",
			Type:        store.TypeReference,
		})
	}
	return out
}

func TestPrefilter_PassesThroughSmallManifest(t *testing.T) {
	manifest := makeManifest(maxPrefilterCandidates, "small")
	sel := NewModelSelector(nil)
	got := sel.prefilter("任意查询", manifest)
	if len(got) != len(manifest) {
		t.Fatalf("small manifest must pass through: got %d, want %d", len(got), len(manifest))
	}
}

func TestPrefilter_TruncatesWhenLocalMatchExists(t *testing.T) {
	manifest := makeManifest(200, "noise")
	// 追加一条真正相关的条目。
	target := store.MemoryManifestItem{
		Filename:    "memory-system-design.md",
		Name:        "memory-system-design",
		Description: "记忆系统的索引与召回设计",
		Type:        store.TypeProject,
	}
	manifest = append(manifest, target)

	sel := NewModelSelector(nil)
	got := sel.prefilter("我们讨论一下记忆系统的索引设计", manifest)

	if len(got) > maxPrefilterCandidates {
		t.Fatalf("prefilter must cap at %d, got %d", maxPrefilterCandidates, len(got))
	}
	if len(got) == 0 {
		t.Fatal("prefilter dropped everything despite a local match")
	}
	if got[0].Filename != target.Filename {
		t.Fatalf("most relevant entry should rank first, got %q", got[0].Filename)
	}
}

// 中文查询必须能在本地命中：旧 tokenizer 把整句当一个 token，这里会直接失败。
func TestPrefilter_MatchesChineseQuery(t *testing.T) {
	manifest := []store.MemoryManifestItem{
		{Filename: "memory-index.md", Name: "memory-index", Description: "记忆索引的截断与保留策略", Type: store.TypeProject},
		{Filename: "db-choice.md", Name: "db-choice", Description: "数据库选型与连接池", Type: store.TypeProject},
	}
	sel := NewModelSelector(nil)
	ranked := sel.fallback.Rank("记忆索引超限了怎么处理", manifest)
	if len(ranked) == 0 {
		t.Fatal("Chinese query produced no local match; CJK tokenization is broken")
	}
	if ranked[0].Filename != "memory-index.md" {
		t.Fatalf("expected memory-index.md first, got %q", ranked[0].Filename)
	}
}

// 本地零命中时不能返回空集：同义改写的场景只能靠模型。
func TestPrefilter_FallsBackToFullManifestWhenNoMatch(t *testing.T) {
	manifest := makeManifest(200, "noise")
	sel := NewModelSelector(nil)
	got := sel.prefilter("zzz-nonexistent-qqq", manifest)
	if len(got) != len(manifest) {
		t.Fatalf("no local match must fall back to full manifest: got %d, want %d", len(got), len(manifest))
	}
}

func TestModelSelector_UsesPrefilteredCandidates(t *testing.T) {
	manifest := makeManifest(100, "noise")
	manifest = append(manifest, store.MemoryManifestItem{
		Filename: "target.md", Name: "target", Description: "记忆检索目标条目", Type: store.TypeUser,
	})

	// 模型只回复池内条目；若没有预筛，它也能看到全量清单（这里用回显断言池子大小）。
	capture := &capturingModel{reply: `["target.md"]`}
	sel := NewModelSelector(capture)

	res, err := sel.Select(context.Background(), "记忆检索", manifest)
	if err != nil {
		t.Fatalf("Select failed: %v", err)
	}
	if len(res) != 1 || res[0] != "target.md" {
		t.Fatalf("expected [target.md], got %v", res)
	}
	if capture.manifestEntries > maxPrefilterCandidates {
		t.Fatalf("model saw %d entries, want <= %d", capture.manifestEntries, maxPrefilterCandidates)
	}
	if capture.manifestEntries == 0 {
		t.Fatal("model was never called")
	}
}

func TestModelSelector_NoCandidatesSkipsModelCall(t *testing.T) {
	capture := &capturingModel{reply: `[]`}
	sel := NewModelSelector(capture)
	// 空 manifest：不应调用模型。
	res, err := sel.Select(context.Background(), "anything", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res) != 0 {
		t.Fatalf("expected no results, got %v", res)
	}
	if capture.called {
		t.Fatal("model must not be called when there are no candidates")
	}
}

func TestTokenize_CJKBigrams(t *testing.T) {
	// 连续 CJK 只产出二元组：单字词元会命中任何中文描述，稀释打分。
	got := tokenize("记忆系统")
	want := []string{"记忆", "忆系", "系统"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("unexpected CJK tokenization\n got: %v\nwant: %v", got, want)
	}

	// 孤立单字仍需保留，否则单字查询无法命中。
	if got := tokenize("记"); len(got) != 1 || got[0] != "记" {
		t.Fatalf("isolated CJK char should tokenize to itself, got %v", got)
	}

	// 中英混排：拉丁词按整词切并小写。
	got = tokenize("MySQL 索引")
	want = []string{"mysql", "索引"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("mixed CJK/Latin tokenization wrong\n got: %v\nwant: %v", got, want)
	}
}

// capturingModel 记录模型实际看到的候选数量，用于断言预筛确实生效。
type capturingModel struct {
	reply           string
	called          bool
	manifestEntries int
}

func (m *capturingModel) Chat(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	m.called = true
	for _, msg := range messages {
		if msg.Content.IsText && strings.Contains(msg.Content.Text, "Manifest:") {
			// manifest 是 JSON 数组，按文件名出现次数统计条目数。
			m.manifestEntries = strings.Count(msg.Content.Text, `"filename"`)
		}
	}
	return &loop.ModelStepResponse{Text: m.reply}, nil
}
