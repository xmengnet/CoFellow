package store

// index_content_test.go：MEMORY.md 索引的注入格式化。
//
// 契约（与原版 zcode-cli memory/index-content.ts 对齐）：
//   - 正常索引原样返回，不做任何改动（逐轮稳定是前缀缓存的前提）；
//   - frontmatter 与 HTML 注释不注入（它们对模型无意义）；
//   - 超行数/字节上限时截断，并附可解释的警告，而不是静默截断。

import (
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
