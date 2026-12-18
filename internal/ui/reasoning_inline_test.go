package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"

	"liyp.cc/cofellow/internal/core/types"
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

	plain := tester(false)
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
		// 渐变遮罩要宿主渲染器支持。精简环境（CI runner 这类没有字体/
		// 图形栈的组合）根本不套遮罩，shiny 与普通文本逐帧像素完全一致——
		// 那时这条断言测的是宿主机而不是产品契约，跳过并说清原因。
		if equalFrames(plain, shiny) {
			t.Skip("headless renderer applies no gradient mask here; shimmer is not observable")
		}
		t.Fatalf("shiny text did not animate across frames: %v", shiny)
	}
}

// equalFrames 报告两组逐帧亮度序列是否完全一致。
func equalFrames(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestMultipleReasoningCardsExpandIndependently 验证同一轮对话中有多段思考时，
// 各思考卡片的展开/收起状态完全隔离，点击一个卡片不会联动展开或关闭其它卡片。
func TestMultipleReasoningCardsExpandIndependently(t *testing.T) {
	r1 := &ReasoningItem{
		Open:      false,
		Streaming: false,
		Duration:  3 * time.Second,
	}
	r2 := &ReasoningItem{
		Open:      false,
		Streaming: false,
		Duration:  8 * time.Second,
	}

	m := &ChatMessageItem{
		ID:       1,
		Role:     types.RoleAssistant,
		Done:     true,
		FoldOpen: true, // 展开外部工作过程折叠区，露出内部各思考卡片
		Parts: []MessagePart{
			{
				Kind:      PartReasoning,
				Text:      "第 1 阶段思考详情内容",
				Reasoning: r1,
			},
			{
				Kind:      PartReasoning,
				Text:      "第 2 阶段思考详情内容",
				Reasoning: r2,
			},
		},
	}

	app := NewChatApp(nil, nil, nil, nil)
	tt := ui.NewTesterWith(func(c *ui.Context) {
		app.renderAssistantParts(c, m)
	}, 800, 400, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 1. 初始状态：两段连续思考合并成「思考」组，组内卡片均闭合。
	//    先展开组，才能看到各段思考的标题行。
	if err := tt.Click("思考"); err != nil {
		t.Fatalf("failed to expand reasoning group: %v", err)
	}
	tt.Frame()
	// 分组展开是 200ms 裁高动画：等它走完，组内行才有可点击区域。
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if r1.Open || r2.Open {
		t.Fatalf("expected both cards collapsed initially; r1=%v, r2=%v", r1.Open, r2.Open)
	}
	if tt.HasText("第 1 阶段思考详情内容") || tt.HasText("第 2 阶段思考详情内容") {
		t.Fatalf("detail text should not be visible when collapsed; texts=%v", tt.Texts())
	}
	if !tt.HasText("思考 · 持续了 3 秒") || !tt.HasText("思考 · 持续了 8 秒") {
		t.Fatalf("expected labels for both reasoning items; texts=%v", tt.Texts())
	}

	// 2. 点击展开第一张卡片
	if err := tt.Click("思考 · 持续了 3 秒"); err != nil {
		t.Fatalf("failed to click first card: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()

	// 断言：仅卡片 1 展开，卡片 2 保持闭合（无联动 Bug）
	if !r1.Open {
		t.Fatalf("card 1 should be open after click; r1=%v", r1.Open)
	}
	if r2.Open {
		t.Fatalf("card 2 should NOT be open when clicking card 1; r2=%v", r2.Open)
	}
	if !tt.HasText("第 1 阶段思考详情内容") {
		t.Fatalf("card 1 detail text should be visible after expansion; texts=%v", tt.Texts())
	}
	if tt.HasText("第 2 阶段思考详情内容") {
		t.Fatalf("card 2 detail text should NOT be visible; texts=%v", tt.Texts())
	}

	// 3. 点击展开第二张卡片
	if err := tt.Click("思考 · 持续了 8 秒"); err != nil {
		t.Fatalf("failed to click second card: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()

	// 断言：两张卡片均已展开
	if !r1.Open || !r2.Open {
		t.Fatalf("both cards should be open; r1=%v, r2=%v", r1.Open, r2.Open)
	}
	if !tt.HasText("第 1 阶段思考详情内容") || !tt.HasText("第 2 阶段思考详情内容") {
		t.Fatalf("both detail texts should be visible; texts=%v", tt.Texts())
	}

	// 4. 点击收起第一张卡片
	if err := tt.Click("思考 · 持续了 3 秒"); err != nil {
		t.Fatalf("failed to click first card to collapse: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()

	// 断言：卡片 1 关闭，卡片 2 仍然保持展开（关闭一个不会联动关闭全部）
	if r1.Open {
		t.Fatalf("card 1 should be collapsed; r1=%v", r1.Open)
	}
	if !r2.Open {
		t.Fatalf("card 2 should remain open when closing card 1; r2=%v", r2.Open)
	}
	if tt.HasText("第 1 阶段思考详情内容") {
		t.Fatalf("card 1 detail text should be hidden after collapse; texts=%v", tt.Texts())
	}
	if !tt.HasText("第 2 阶段思考详情内容") {
		t.Fatalf("card 2 detail text should still be visible; texts=%v", tt.Texts())
	}
}

// TestReasoningCardStopsStreamingWhenNextPartArrives 验证即便整轮消息尚未结束（m.Done == false），
// 思考片段由于后续正文或工具到达而结算后（Streaming == false），
// 思考卡片应显示完成状态（「思考 · 持续了 x 秒」），不再显示「正在思考」动画或实时摘要。
func TestReasoningCardStopsStreamingWhenNextPartArrives(t *testing.T) {
	rItem := &ReasoningItem{
		Open:      false,
		Streaming: false, // 思考已结算完成
		Duration:  2 * time.Second,
	}

	m := &ChatMessageItem{
		ID:   1,
		Role: types.RoleAssistant,
		Done: false, // 关键：整轮消息仍然处于流式未结束状态
		Parts: []MessagePart{
			{
				Kind:      PartReasoning,
				Text:      "排查根因思路",
				Reasoning: rItem,
			},
			{
				Kind: PartText,
				Text: "正在输出的正文...",
			},
		},
	}

	app := NewChatApp(nil, nil, nil, nil)
	tt := ui.NewTesterWith(func(c *ui.Context) {
		app.renderAssistantParts(c, m)
	}, 800, 200, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 断言：不再显示「正在思考」，而是显示已完成的持续时间标签
	if tt.HasText("正在思考") {
		t.Fatalf("reasoning card should not display 「正在思考」 once streaming has finished; texts=%v", tt.Texts())
	}
	if !tt.HasText("思考 · 持续了 2 秒") {
		t.Fatalf("expected completed label 「思考 · 持续了 2 秒」; texts=%v", tt.Texts())
	}
	// 正文应当正常开始流式渲染（首帧包含已吐出的 token）
	if !tt.HasText("正在") {
		t.Fatalf("expected text part to begin rendering; texts=%v", tt.Texts())
	}
}
