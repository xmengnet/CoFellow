package themeutil

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// TestOf_SharesOneCopyPerTheme: 同一主题的多次调用必须返回同一个指针，
// 且数值与 lobe-mygo 的复制版一致（缓存不能改变观感）。
func TestOf_SharesOneCopyPerTheme(t *testing.T) {
	Invalidate()
	var first, second *theme.Tokens
	var matches bool
	ui.NewTester(func(c *ui.Context) {
		first = Of(c)
		second = Of(c)
		want := theme.TokensOf(c)
		matches = first.BgBase == want.BgBase &&
			first.Text == want.Text &&
			first.TextTertiary == want.TextTertiary &&
			first.Dark == want.Dark
	}, 400, 300)
	if first == nil || second == nil {
		t.Fatal("Of must return tokens")
	}
	if first != second {
		t.Fatal("same theme must share one cached *Tokens (this is the whole point)")
	}
	if !matches {
		t.Fatal("cached tokens must equal theme.TokensOf")
	}
}

// TestOf_DistinctEntryPerAppearance: 明暗两种外观不能共用一份令牌。
func TestOf_DistinctEntryPerAppearance(t *testing.T) {
	Invalidate()
	var light, dark *theme.Tokens
	ui.NewTester(func(c *ui.Context) { light = Of(c) }, 400, 300)
	ui.NewTesterWith(func(c *ui.Context) { dark = Of(c) }, 400, 200, ui.TesterOptions{Dark: true})
	if light == nil || dark == nil {
		t.Fatal("Of must return tokens for both appearances")
	}
	if light == dark {
		t.Fatal("light and dark must not share one entry")
	}
	if light.Dark == dark.Dark {
		t.Fatalf("appearance flag should differ: light.Dark=%v dark.Dark=%v", light.Dark, dark.Dark)
	}
}

// TestInvalidate_DropsCachedCopy: 令牌定义热改后，Invalidate 让下一次调用
// 重新复制一份（值相同、指针不同）。
func TestInvalidate_DropsCachedCopy(t *testing.T) {
	Invalidate()
	var before, after *theme.Tokens
	ui.NewTester(func(c *ui.Context) { before = Of(c) }, 400, 300)

	Invalidate()

	ui.NewTester(func(c *ui.Context) { after = Of(c) }, 400, 300)
	if after == nil || before == nil {
		t.Fatal("Of must return tokens")
	}
	if after == before {
		t.Fatal("Invalidate should drop the cached copy")
	}
	if after.BgBase != before.BgBase {
		t.Fatal("invalidated copy must keep the same values")
	}
}
