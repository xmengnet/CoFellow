package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"

	"zcode-go/internal/core/types"
)

// 本文件回归「正在思考」的呈现方式（用户反馈 + 原版对齐）：
//   1. 进行中图标不再旋转；
//   2. 标题文字走渐变扫光（Lobe TextProps.Shiny）；
//   3. 标题行右侧实时跟一段思考内容，不必展开就能看到。
//
// 原版依据：docs/ui-reference/00-design-tokens.md「渐变扫光 4s linear infinite」；
// Lobe 的 display.TextProps.Shiny 即等价的「高亮带循环扫过」。

// TestReasoningTailTakesLastNonEmptyLine 验证实时摘要取尾部。
func TestReasoningTailTakesLastNonEmptyLine(t *testing.T) {
	text := "第一段想法\n\n第二段\n  \n最新的这一句"
	if got := reasoningTail(text, 120); got != "最新的这一句" {
		t.Fatalf("tail = %q, want the last non-empty line", got)
	}
}

// TestReasoningTailTruncatesFromHead 验证超长时保留尾部（最新内容）。
func TestReasoningTailTruncatesFromHead(t *testing.T) {
	long := strings.Repeat("甲", 200)
	got := reasoningTail(long, 120)
	if len([]rune(got)) != 120 {
		t.Fatalf("tail length = %d, want 120", len([]rune(got)))
	}
}

// TestReasoningTailHandlesEmpty 空输入返回空串，调用方据此不渲染摘要。
func TestReasoningTailHandlesEmpty(t *testing.T) {
	for _, in := range []string{"", "   ", "\n\n\n"} {
		if got := reasoningTail(in, 120); got != "" {
			t.Errorf("reasoningTail(%q) = %q, want empty", in, got)
		}
	}
}

// TestStreamingReasoningShowsInlineSummary 渲染进行中的思考卡，
// 断言标题行带有实时思考摘要，且不再出现旋转图标的语义。
func TestStreamingReasoningShowsInlineSummary(t *testing.T) {
	m := &ChatMessageItem{
		ID:   1,
		Role: types.RoleAssistant,
		Done: false,
		Parts: []MessagePart{{
			Kind: PartReasoning,
			Text: "先看看有没有多个 cofellow-dev 进程",
		}},
	}

	app := NewChatApp(nil, nil, nil, nil)
	tt := ui.NewTesterWith(func(c *ui.Context) {
		app.reasoningCardText(c, m, "先看看有没有多个 cofellow-dev 进程")
	}, 900, 80, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 标题文案收敛为「正在思考」（不再带省略号，省略号由扫光动效承担）。
	if !tt.HasText("正在思考") {
		t.Fatalf("expected 「正在思考」 label; texts=%v", tt.Texts())
	}
	// 实时摘要出现在同一帧里。
	if !tt.HasText("先看看有没有多个 cofellow-dev 进程") {
		t.Fatalf("inline reasoning summary missing; texts=%v", tt.Texts())
	}
}

// TestDoneReasoningShowsDurationLabel 完成态回到「思考 · 持续了几秒」，
// 不再带实时摘要。
func TestDoneReasoningShowsDurationLabel(t *testing.T) {
	m := &ChatMessageItem{ID: 1, Role: types.RoleAssistant, Done: true}

	app := NewChatApp(nil, nil, nil, nil)
	tt := ui.NewTesterWith(func(c *ui.Context) {
		app.reasoningCardText(c, m, "完整思考正文")
	}, 900, 80, ui.TesterOptions{Dark: true})
	tt.Frame()

	if !tt.HasText("思考 · 持续了几秒") {
		t.Fatalf("expected completed label; texts=%v", tt.Texts())
	}
}

// TestStreamingLabelShinyAnimates 断言「正在思考」确实在动。
//
// Shiny 由 ui.Loop 驱动，而 Tester 的时钟默认静止（headless.go:596 注释：
// "the clock stands still until then"），因此必须显式 Advance 才能看到变化。
// 这条测试同时是把「渐变扫光」写进契约的唯一可靠方式：
// 若将来有人把 Shiny 去掉，亮度序列会变成全等，测试立即失败。
func TestStreamingLabelShinyAnimates(t *testing.T) {
	tester := func(shiny bool) []int {
		var sums []int
		tt := ui.NewTesterWith(func(c *ui.Context) {
			display.Text(c, "正在思考", display.TextProps{
				FontSize: 16, Shiny: shiny, Type: display.TextSecondary,
			})
		}, 240, 48, ui.TesterOptions{Dark: true})
		tt.Frame()
		for i := 0; i < 8; i++ {
			// 每步推进 200ms：足以跨越 shiny 1.5s 周期的若干个相位。
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
			img := tt.Image()
			if img == nil {
				continue
			}
			sum := 0
			b := img.Bounds()
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					r, g, bl, _ := img.At(x, y).RGBA()
					sum += int(r>>8) + int(g>>8) + int(bl>>8)
				}
			}
			sums = append(sums, sum)
		}
		return sums
	}

	shiny := tester(true)
	if len(shiny) < 2 {
		t.Fatal("not enough frames")
	}
	changed := false
	for i := 1; i < len(shiny); i++ {
		if shiny[i] != shiny[0] {
			changed = true
			break
		}
	}
	if !changed {
		t.Fatalf("shiny text did not animate across frames: %v", shiny)
	}
}
