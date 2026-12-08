package store

// index_content_test.go：MEMORY.md 索引的注入格式化。
//
// 契约（与原版 zcode-cli memory/index-content.ts 对齐）：
//   - 正常索引原样返回，不做任何改动（逐轮稳定是前缀缓存的前提）；
//   - frontmatter 与 HTML 注释不注入（它们对模型无意义）；
//   - 超行数/字节上限时截断，并附可解释的警告，而不是静默截断。

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFormatMemoryIndexContent_PassesThroughSmallIndex(t *testing.T) {
	raw := "- [纯 Go 无 CGO](prefer-pure-go.md) — 强调必须使用纯 Go 实现\n- [用户技术偏好](user-role.md) — 资深架构师\n"
	got := FormatMemoryIndexContent(raw)
	want := strings.TrimSpace(raw)
	if got != want {
		t.Fatalf("small index should pass through unchanged\n got: %q\nwant: %q", got, want)
	}
}

func TestFormatMemoryIndexContent_StripsFrontmatterAndComments(t *testing.T) {
	raw := "---\nname: index\ntype: index\n---\n\n<!-- 这是给人看的说明 -->\n- [A](a.md) — hook a\n"
	got := FormatMemoryIndexContent(raw)
	if strings.Contains(got, "name: index") {
		t.Errorf("frontmatter leaked into injected index: %q", got)
	}
	if strings.Contains(got, "给人看的说明") {
		t.Errorf("top-level HTML comment leaked into injected index: %q", got)
	}
	if !strings.Contains(got, "- [A](a.md)") {
		t.Errorf("index entry missing: %q", got)
	}
}

func TestFormatMemoryIndexContent_EmptyReturnsEmpty(t *testing.T) {
	for _, raw := range []string{"", "   \n\n ", "---\nname: x\n---\n"} {
		if got := FormatMemoryIndexContent(raw); got != "" {
			t.Errorf("expected empty result for input %q, got %q", raw, got)
		}
	}
}

func TestFormatMemoryIndexContent_TruncatesByLineLimit(t *testing.T) {
	lines := make([]string, 0, MemoryIndexLineLimit+50)
	for i := 0; i < MemoryIndexLineLimit+50; i++ {
		lines = append(lines, "- [Entry](entry.md) — hook line")
	}
	got := FormatMemoryIndexContent(strings.Join(lines, "\n"))

	if !strings.Contains(got, "WARNING: MEMORY.md is") {
		t.Fatalf("truncated index should carry a warning, got:\n%s", got)
	}
	if !strings.Contains(got, "lines were cut off") {
		t.Fatalf("warning should explain how much was cut, got:\n%s", got)
	}
	// 截断后保留的行数不能超过上限（警告块里可能带被截首行的预览，
	// 那段不属于正文，只统计 WARNING 之前的部分）。
	body, _, _ := strings.Cut(got, "\n\n> WARNING")
	if n := strings.Count(body, "- [Entry](entry.md)"); n != MemoryIndexLineLimit {
		t.Fatalf("kept %d entries in body, want exactly %d", n, MemoryIndexLineLimit)
	}
}

func TestFormatMemoryIndexContent_IsStable(t *testing.T) {
	raw := "- [A](a.md) — hook a\n- [B](b.md) — hook b\n"
	first := FormatMemoryIndexContent(raw)
	for i := 0; i < 5; i++ {
		if got := FormatMemoryIndexContent(raw); got != first {
			t.Fatalf("formatting is not deterministic; prompt prefix caching depends on it")
		}
	}
}

func TestMemoryStoreFormattedIndexContent_MissingFileIsEmpty(t *testing.T) {
	st, err := NewMemoryStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewMemoryStore: %v", err)
	}
	got, err := st.FormattedIndexContent()
	if err != nil {
		t.Fatalf("missing MEMORY.md should not be an error: %v", err)
	}
	if got != "" {
		t.Fatalf("missing MEMORY.md should yield empty string, got %q", got)
	}
}

// ---- 超限时的保留策略与可观测状态 ----

func TestMemoryStore_IndexStatus(t *testing.T) {
	dir := t.TempDir()
	st, err := NewMemoryStore(dir)
	if err != nil {
		t.Fatalf("NewMemoryStore: %v", err)
	}

	// 1. 没有索引文件时不报错，状态为零值。
	status, err := st.IndexStatus()
	if err != nil {
		t.Fatalf("missing MEMORY.md must not be an error: %v", err)
	}
	if status.OverLimit || status.Lines != 0 {
		t.Fatalf("expected zero status, got %+v", status)
	}

	// 2. 小索引不超限。
	if err := st.SaveMemory(&MemoryEntry{Name: "a", Description: "hook", Content: "body"}); err != nil {
		t.Fatalf("SaveMemory: %v", err)
	}
	status, err = st.IndexStatus()
	if err != nil {
		t.Fatalf("IndexStatus: %v", err)
	}
	if status.OverLimit {
		t.Fatalf("small index should not be over limit: %+v", status)
	}
	if status.Lines != 1 {
		t.Fatalf("want 1 line, got %d", status.Lines)
	}

	// 3. 超过行数上限时标记 OverLimit，并报出被省略的条目数。
	lines := make([]string, 0, MemoryIndexLineLimit+10)
	for i := 0; i < MemoryIndexLineLimit+10; i++ {
		lines = append(lines, "- [E](e.md) — hook")
	}
	if err := os.WriteFile(filepath.Join(dir, "MEMORY.md"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("write index: %v", err)
	}
	status, err = st.IndexStatus()
	if err != nil {
		t.Fatalf("IndexStatus: %v", err)
	}
	if !status.OverLimit {
		t.Fatalf("expected OverLimit for %d lines (limit %d)", status.Lines, MemoryIndexLineLimit)
	}
	if status.OmittedLines != 10 {
		t.Fatalf("want 10 omitted lines, got %d", status.OmittedLines)
	}
}

// 超限时先压缩描述、保住全部指针；只有压缩后仍装不下才丢指针。
// 直接丢弃会让模型完全不知道那条记忆存在，是更严重的信息损失。
func TestFormatMemoryIndexContent_CompactsBeforeDropping(t *testing.T) {
	manifest := []MemoryManifestItem{
		{Filename: "ref-a.md", Name: "ref-a", Type: TypeReference},
		{Filename: "user-a.md", Name: "user-a", Type: TypeUser},
	}
	// 真实场景：行数没超上限、字符数超了（实测 184 行 / 46898 字节）。
	// 这种情况压缩描述就能全部保住，不需要丢指针。
	lines := make([]string, 0, 184)
	longDesc := strings.Repeat("这是一段很长的描述内容", 12)
	for i := 0; i < 182; i++ {
		lines = append(lines, fmt.Sprintf("- [filler-%d](filler-%d.md) — %s", i, i, longDesc))
	}
	lines = append(lines,
		"- [ref-a](ref-a.md) — "+longDesc,
		"- [user-a](user-a.md) — "+longDesc,
	)

	got := FormatMemoryIndexContentWithManifest(strings.Join(lines, "\n"), manifest)
	if len(got) > MemoryIndexCharLimit+4096 {
		t.Fatalf("output far exceeds char limit: %d bytes", len(got))
	}
	// 压缩后所有指针都应保住，包括排在最后的两条。
	for _, want := range []string{"(user-a.md)", "(ref-a.md)"} {
		if !strings.Contains(got, want) {
			t.Errorf("pointer %s should survive compaction", want)
		}
	}
	// 描述被截短，带省略号。
	if !strings.Contains(got, "…") {
		t.Error("expected compacted descriptions to carry an ellipsis")
	}
	// 不再报「被截断」而是压缩后的完整索引：不应出现 lines were cut off。
	if strings.Contains(got, "lines were cut off") {
		t.Errorf("compaction should avoid dropping lines entirely, got:\n%s", got)
	}
}

// 压缩仍装不下（行数远超上限）时才丢指针，且 reference 先丢。
func TestFormatMemoryIndexContent_DropsReferenceFirstWhenCompactionInsufficient(t *testing.T) {
	manifest := []MemoryManifestItem{
		{Filename: "ref-a.md", Name: "ref-a", Type: TypeReference},
		{Filename: "user-a.md", Name: "user-a", Type: TypeUser},
	}
	lines := make([]string, 0, MemoryIndexLineLimit*2)
	for i := 0; i < MemoryIndexLineLimit*2; i++ {
		lines = append(lines, fmt.Sprintf("- [f](f-%d.md) — x", i))
	}
	lines = append(lines,
		"- [ref-a](ref-a.md) — ref",
		"- [user-a](user-a.md) — user",
	)

	got := FormatMemoryIndexContentWithManifest(strings.Join(lines, "\n"), manifest)
	body, _, _ := strings.Cut(got, "\n\n> WARNING")
	if !strings.Contains(body, "(user-a.md)") {
		t.Errorf("user entry must survive, body tail:\n%s", tail(body, 300))
	}
	if !strings.Contains(got, "lines were cut off") {
		t.Errorf("expected a truncation warning once compaction is insufficient, got:\n%s", tail(got, 400))
	}
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "..." + s[len(s)-n:]
}

func TestPrioritizeIndexLines_NoopWhenNotOverLimit(t *testing.T) {
	raw := "- [B](b.md) — b\n- [A](a.md) — a"
	manifest := []MemoryManifestItem{
		{Filename: "a.md", Name: "a", Type: TypeReference},
		{Filename: "b.md", Name: "b", Type: TypeUser},
	}
	if got := prioritizeIndexLines(raw, manifest); got != raw {
		t.Fatalf("under-limit index must not be reordered\n got: %q\nwant: %q", got, raw)
	}
}

// 真实场景回归：184 条记忆、描述偏长时，压缩后必须保住全部指针。
// 旧实现在这个规模下会静默丢掉 29 条（15%），模型因此完全不知道它们存在。
func TestFormatMemoryIndexContent_KeepsAllPointersAtRealisticScale(t *testing.T) {
	const n = 184
	longDesc := strings.Repeat("目标与关键决策记录，包含背景、为什么与如何应用", 3)
	lines := make([]string, 0, n)
	manifest := make([]MemoryManifestItem, 0, n)
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("memory-entry-number-%03d", i)
		lines = append(lines, fmt.Sprintf("- [%s](%s.md) — %s", name, name, longDesc))
		manifest = append(manifest, MemoryManifestItem{Filename: name + ".md", Name: name, Type: TypeProject})
	}

	got := FormatMemoryIndexContentWithManifest(strings.Join(lines, "\n"), manifest)
	if len(got) > MemoryIndexCharLimit {
		t.Fatalf("compacted index must fit within %d bytes, got %d", MemoryIndexCharLimit, len(got))
	}
	for _, m := range manifest {
		if !strings.Contains(got, "]("+m.Filename+")") {
			t.Fatalf("pointer for %s was dropped; every memory must stay discoverable", m.Filename)
		}
	}
	if strings.Contains(got, "lines were cut off") {
		t.Error("compaction should have made truncation unnecessary at this scale")
	}
	// 描述被压缩时必须注明，否则模型会把截短的描述当作完整摘要。
	if !strings.Contains(got, "NOTES: MEMORY.md") {
		t.Error("compacted index must tell the model that descriptions were shortened")
	}
}
