package ui

import (
	"os"
	"path/filepath"
	"testing"

	chatmodel "liyp.cc/cofellow/internal/chat/model"
)

// 正文文件预览卡片：对齐原版 AssistantPreviewCards。
// 目的是让 bash 写到 /tmp 的截图/日志也能在会话里看见，
// 而不是只有主动登记 artifact 的浏览器截图才可见。

// previewCardsFor 只接受真实存在且非空的文件；不存在的路径直接丢弃。
func TestPreviewCardsFor_RequiresExistingFiles(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	dir := t.TempDir()
	existing := filepath.Join(dir, "shot.png")
	if err := os.WriteFile(existing, []byte("not-a-real-png"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	empty := filepath.Join(dir, "empty.png")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatalf("write empty: %v", err)
	}

	m := &ChatMessageItem{
		Done: true,
		Text: "结果在 `" + existing + "`，空的在 `" + empty + "`，不存在的在 `" + filepath.Join(dir, "nope.png") + "`。",
	}
	cards := app.previewCardsFor(m)
	if len(cards) != 1 {
		t.Fatalf("cards = %#v, want 1", cards)
	}
	if cards[0].Path != existing || !cards[0].IsImage {
		t.Fatalf("unexpected card: %#v", cards[0])
	}
}

// 计算一次后缓存：nil 与空切片必须区分，否则每帧都会重跑正则。
func TestPreviewCardsFor_CachesResult(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	m := &ChatMessageItem{Done: true, Text: "没有任何文件引用"}
	if cards := app.previewCardsFor(m); len(cards) != 0 {
		t.Fatalf("expected no cards, got %#v", cards)
	}
	if m.previewCards == nil {
		t.Fatal("empty result must be cached as an empty slice, not nil")
	}
	// 第二次调用直接命中缓存：文本改掉也不会重算。
	m.Text = "`/tmp/x.png`"
	if cards := app.previewCardsFor(m); len(cards) != 0 {
		t.Fatalf("cached result must be reused, got %#v", cards)
	}
}

// md/html 需要属于本轮改动文件；图片不需要。
func TestPreviewCardsFor_MarkdownNeedsFileChange(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	dir := t.TempDir()
	md := filepath.Join(dir, "report.md")
	if err := os.WriteFile(md, []byte("# report"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	m := &ChatMessageItem{Done: true, Text: "报告在 `" + md + "`"}
	if cards := app.previewCardsFor(m); len(cards) != 0 {
		t.Fatalf("markdown without a turn change must be skipped, got %#v", cards)
	}

	m2 := &ChatMessageItem{
		Done:        true,
		Text:        "报告在 `" + md + "`",
		FileChanges: []*TurnFileChange{{Path: md}},
	}
	cards := app.previewCardsFor(m2)
	if len(cards) != 1 || cards[0].Kind != chatmodel.PreviewMarkdown {
		t.Fatalf("markdown with a change should become a card, got %#v", cards)
	}
}

// 未完成的轮次不渲染卡片（流式正文会反复增删，卡片会来回闪）。
func TestRenderPreviewCards_SkipsRunningTurn(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	dir := t.TempDir()
	img := filepath.Join(dir, "a.png")
	if err := os.WriteFile(img, []byte("x"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	running := &ChatMessageItem{Done: false, Text: "`" + img + "`"}
	if cards := app.previewCardsFor(running); len(cards) != 0 {
		t.Fatalf("running turn must not compute cards, got %#v", cards)
	}
}

// 候选上限：正文里贴一屏路径也最多 10 张卡。
func TestPreviewCardsFor_RespectsLimit(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	dir := t.TempDir()
	text := ""
	for i := 0; i < 20; i++ {
		p := filepath.Join(dir, "f"+string(rune('a'+i))+".png")
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
		text += "`" + p + "`\n"
	}
	cards := app.previewCardsFor(&ChatMessageItem{Done: true, Text: text})
	if len(cards) > previewCardLimit {
		t.Fatalf("cards = %d, want <= %d", len(cards), previewCardLimit)
	}
}

// SVG 不再出「相关文件」卡片：它通常作为交互视图的源文件出现，
// 正文里已经有 ::visualize 卡片，再长一张会和交互视图/工具卡图片重复。
func TestPreviewCardsFor_SkipsSVG(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	dir := t.TempDir()
	svg := filepath.Join(dir, "chart.svg")
	if err := os.WriteFile(svg, []byte("<svg></svg>"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	m := &ChatMessageItem{Done: true, Text: "图在 `" + svg + "`"}
	if cards := app.previewCardsFor(m); len(cards) != 0 {
		t.Fatalf("SVG must not produce a preview card: %#v", cards)
	}
}
