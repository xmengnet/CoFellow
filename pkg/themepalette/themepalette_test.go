package themepalette

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// TestBuiltin_ThemesAreValidSortedAndUnique 钉住内嵌主题能被完整解析、
// 排序稳定且 id 不重复——设置页直接按这个顺序画网格。
func TestBuiltin_ThemesAreValidSortedAndUnique(t *testing.T) {
	themes := Builtin()
	if len(themes) < 4 {
		t.Fatalf("内置主题只有 %d 个，期望至少 4 个 Catppuccin flavor", len(themes))
	}
	seen := map[string]bool{}
	for _, th := range themes {
		if seen[th.ID] {
			t.Fatalf("主题 id 重复：%s", th.ID)
		}
		seen[th.ID] = true
		if _, err := th.Build(); err != nil {
			t.Fatalf("主题 %s 编译失败：%v", th.ID, err)
		}
	}
	// 浅色在前，深色在后。
	seenDark := false
	for _, th := range themes {
		if th.Dark() {
			seenDark = true
			continue
		}
		if seenDark {
			t.Fatalf("排序不稳定：浅色主题 %s 出现在深色主题之后", th.ID)
		}
	}
}

// TestTheme_Build_MapsRolesOntoTokens 是适配 Catppuccin 的核心断言：
// 只给 26 个具名色 + 角色映射，也必须把高频语义 token 全部换成新调色板，
// 而不是残留 Lobe 的默认色。
func TestTheme_Build_MapsRolesOntoTokens(t *testing.T) {
	var mocha *Theme
	for _, th := range Builtin() {
		if th.ID == "catppuccin-mocha" {
			mocha = th
		}
	}
	if mocha == nil {
		t.Fatal("缺少 catppuccin-mocha 内置主题")
	}
	tk, err := mocha.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	if !tk.Dark {
		t.Fatalf("Dark 字段没有跟随 appearance")
	}
	cases := []struct {
		name string
		got  ui.Color
		want string
	}{
		{"BgLayout", tk.BgLayout, "#1e1e2e"},       // base
		{"BgContainer", tk.BgContainer, "#181825"}, // mantle
		{"BgElevated", tk.BgElevated, "#313244"},   // surface0
		{"Text", tk.Text, "#cdd6f4"},               // text
		{"TextSecondary", tk.TextSecondary, "#bac2de"},
		{"TextTertiary", tk.TextTertiary, "#a6adc8"},
		{"Border", tk.Border, "#45475a"}, // surface1
		{"Primary", tk.Primary, "#cba6f7"},
		{"PrimaryForeground", tk.PrimaryForeground, "#11111b"},
		{"Success", tk.Success, "#a6e3a1"},
		{"Warning", tk.Warning, "#f9e2af"},
		{"Error", tk.Error, "#f38ba8"},
		{"Info", tk.Info, "#89b4fa"},
		{"Link", tk.Link, "#89b4fa"},
		{"Blue", tk.Blue, "#89b4fa"},
		{"Purple", tk.Purple, "#cba6f7"},
		{"Cyan", tk.Cyan, "#94e2d5"},
	}
	for _, c := range cases {
		want := ui.Hex(c.want)
		if c.got != want {
			t.Errorf("%s = %s，期望 %s", c.name, describeColor(c.got), c.want)
		}
	}
}

// TestTheme_Build_RebasesNeutralFills 中性填充要保留 Lobe 的透明度阶梯，
// 只换色相：这是「次级表面层次不变、颜色跟随主题」的关键。
func TestTheme_Build_RebasesNeutralFills(t *testing.T) {
	mocha := builtinTheme(t, "catppuccin-mocha")
	tk, err := mocha.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	text := ui.Hex("#cdd6f4")
	for name, got := range map[string]ui.Color{
		"Fill":           tk.Fill,
		"FillSecondary":  tk.FillSecondary,
		"FillTertiary":   tk.FillTertiary,
		"FillQuaternary": tk.FillQuaternary,
	} {
		if got.R != text.R || got.G != text.G || got.B != text.B {
			t.Errorf("%s 没有跟随主题文字色：%s", name, describeColor(got))
		}
		if got.A == 0 || got.A == 255 {
			t.Errorf("%s 应保留半透明阶梯，实际 alpha=%d", name, got.A)
		}
	}
	// 阶梯必须单调递减（Fill 最深 → FillQuaternary 最浅）。
	if !(tk.Fill.A > tk.FillSecondary.A && tk.FillSecondary.A > tk.FillTertiary.A && tk.FillTertiary.A > tk.FillQuaternary.A) {
		t.Errorf("填充透明度阶梯被打乱：%d/%d/%d/%d", tk.Fill.A, tk.FillSecondary.A, tk.FillTertiary.A, tk.FillQuaternary.A)
	}
}

// TestTheme_Build_KeepsMetricsFromBase 主题只管颜色，圆角与字号沿用基底。
func TestTheme_Build_KeepsMetricsFromBase(t *testing.T) {
	mocha := builtinTheme(t, "catppuccin-mocha")
	tk, err := mocha.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	base := theme.Dark()
	if tk.BorderRadius != base.BorderRadius || tk.FontSize != base.FontSize {
		t.Errorf("尺寸令牌被改动：radius %v/%v font %v/%v",
			tk.BorderRadius, base.BorderRadius, tk.FontSize, base.FontSize)
	}
}

// TestTheme_Build_TokensOverrideWin tokens 是逃生口，必须最后生效。
func TestTheme_Build_TokensOverrideWin(t *testing.T) {
	th := &Theme{
		ID: "t", Name: "T", Appearance: "dark",
		Palette: map[string]string{"bg": "#101010", "fg": "#eeeeee"},
		Roles:   map[string]string{"bgLayout": "bg", "text": "fg"},
		Tokens:  map[string]string{"BgLayout": "#abcdef", "TextLightSolid": "#112233"},
	}
	tk, err := th.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if tk.BgLayout != ui.Hex("#abcdef") {
		t.Errorf("tokens 覆盖没有生效：BgLayout=%s", describeColor(tk.BgLayout))
	}
	if tk.TextLightSolid != ui.Hex("#112233") {
		t.Errorf("tokens 覆盖没有生效：TextLightSolid=%s", describeColor(tk.TextLightSolid))
	}
	if tk.Text.R != 0xee {
		t.Errorf("roles 映射失效：Text=%s", describeColor(tk.Text))
	}
}

// TestParse_RejectsBadThemeFiles 手写主题文件的错误必须报出来，
// 而不是静默忽略拼错的键。
func TestParse_RejectsBadThemeFiles(t *testing.T) {
	cases := []struct{ name, body, wantErr string }{
		{"未知字段", `{"id":"x","name":"X","appearance":"dark","colour":{}}`, "unknown field"},
		{"坏 id", `{"id":"Bad ID","name":"X","appearance":"dark"}`, "不合法"},
		{"缺 name", `{"id":"x","appearance":"dark"}`, "缺少 name"},
		{"坏 appearance", `{"id":"x","name":"X","appearance":"dim"}`, "appearance"},
		{"坏颜色", `{"id":"x","name":"X","appearance":"dark","palette":{"a":"#zzzzzz"}}`, "palette"},
		{"未知角色", `{"id":"x","name":"X","appearance":"dark","roles":{"bg":"#000000"}}`, "未知角色"},
		{"角色引用不存在的色", `{"id":"x","name":"X","appearance":"dark","roles":{"bgLayout":"nope"}}`, "不存在的 palette 色"},
		{"未知 token", `{"id":"x","name":"X","appearance":"dark","tokens":{"NotAToken":"#ffffff"}}`, "未知字段"},
		{"坏 token 颜色", `{"id":"x","name":"X","appearance":"dark","tokens":{"BgLayout":"red"}}`, "tokens"},
	}
	for _, c := range cases {
		_, err := Parse([]byte(c.body))
		if err == nil {
			t.Errorf("%s：期望报错，实际通过", c.name)
			continue
		}
		if !strings.Contains(err.Error(), c.wantErr) {
			t.Errorf("%s：错误信息 %q 不含 %q", c.name, err.Error(), c.wantErr)
		}
	}
}

// TestParseColor_Formats 主题文件里可能出现的颜色写法都要能解析。
func TestParseColor_Formats(t *testing.T) {
	cases := map[string]ui.Color{
		"#abc":            ui.RGB(0xaa, 0xbb, 0xcc),
		"#112233":         ui.RGB(0x11, 0x22, 0x33),
		"#11223388":       ui.Color{R: 0x11, G: 0x22, B: 0x33, A: 0x88},
		"rgb(1, 2, 3)":    ui.RGB(1, 2, 3),
		"rgba(1,2,3,0.5)": ui.RGBA(1, 2, 3, 0.5),
		"transparent":     ui.Transparent,
		"  #1E1E2E  ":     ui.RGB(0x1e, 0x1e, 0x2e),
	}
	for in, want := range cases {
		got, err := parseColor(in)
		if err != nil {
			t.Errorf("parseColor(%q): %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("parseColor(%q) = %s，期望 %s", in, describeColor(got), describeColor(want))
		}
	}
	for _, bad := range []string{"", "#12", "rgb(1,2)", "rgba(1,2,3,2)", "hsl(0,0%,0%)"} {
		if _, err := parseColor(bad); err == nil {
			t.Errorf("parseColor(%q) 期望报错", bad)
		}
	}
}

// TestLoadDir_KeepsGoodFilesWhenOneIsBroken 目录里有一个坏文件时，
// 其余主题必须照常加载，错误单独上报。
func TestLoadDir_KeepsGoodFilesWhenOneIsBroken(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("good.json", `{"id":"good","name":"好主题","appearance":"dark","palette":{"bg":"#101010"},"roles":{"bgLayout":"bg"}}`)
	write("broken.json", `{"id":"broken","name":"坏主题","appearance":"dark","palette":{"bg":"oops"}}`)
	write("notes.txt", "忽略非 JSON")

	got := LoadDir(dir)
	if len(got.Themes) != 1 || got.Themes[0].ID != "good" {
		t.Fatalf("期望只加载 good，实际 %d 个", len(got.Themes))
	}
	if _, ok := got.Errors["broken.json"]; !ok {
		t.Fatalf("坏文件没有上报错误：%v", got.Errors)
	}

	missing := LoadDir(dir + "/not-exist")
	if len(missing.Themes) != 0 || len(missing.Errors) != 0 {
		t.Fatalf("目录不存在时应返回空结果，实际 %+v", missing)
	}
}

func builtinTheme(t *testing.T, id string) *Theme {
	t.Helper()
	for _, th := range Builtin() {
		if th.ID == id {
			return th
		}
	}
	t.Fatalf("找不到内置主题 %s", id)
	return nil
}

func describeColor(c ui.Color) string {
	const hexDigits = "0123456789abcdef"
	b := []byte{'#'}
	for _, v := range []uint8{c.R, c.G, c.B} {
		b = append(b, hexDigits[v>>4], hexDigits[v&0x0f])
	}
	if c.A != 255 {
		b = append(b, hexDigits[c.A>>4], hexDigits[c.A&0x0f])
	}
	return string(b)
}

// TestBuiltin_TextContrastMeetsGuidelines 所有内置主题的正文与次要文字
// 都要在各自背景上达到可读对比度：正文 ≥ 4.5（WCAG AA），次要/提示文字 ≥ 3。
//
// 这条断言是给「抄上游色板」定的底线：上游的注释色往往只适合代码块
// （例如 Nord 的 nord3 在 nord0 上只有 1.7），直接拿来当界面文字会看不清，
// 必须在校准阶段换槽或改用推导值。
func TestBuiltin_TextContrastMeetsGuidelines(t *testing.T) {
	for _, th := range Builtin() {
		tk, err := th.Build()
		if err != nil {
			t.Fatalf("%s: %v", th.ID, err)
		}
		body := contrastRatio(tk.Text, tk.BgLayout)
		if body < 4.5 {
			t.Errorf("%s: 正文对比度 %.2f < 4.5（WCAG AA）", th.ID, body)
		}
		muted := contrastRatio(tk.TextSecondary, tk.BgLayout)
		if muted < 3 {
			t.Errorf("%s: 次要文字对比度 %.2f < 3", th.ID, muted)
		}
		hint := contrastRatio(tk.TextTertiary, tk.BgLayout)
		if hint < 3 {
			t.Errorf("%s: 提示文字对比度 %.2f < 3（上游注释色太暗时要改用推导值）", th.ID, hint)
		}
	}
}

// contrastRatio 按 WCAG 2.1 计算两色的对比度（1~21）。
func contrastRatio(a, b ui.Color) float64 {
	la, lb := relativeLuminance(a), relativeLuminance(b)
	hi, lo := la, lb
	if hi < lo {
		hi, lo = lo, hi
	}
	return (hi + 0.05) / (lo + 0.05)
}

func relativeLuminance(c ui.Color) float64 {
	channel := func(v uint8) float64 {
		x := float64(v) / 255
		if x <= 0.03928 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*channel(c.R) + 0.7152*channel(c.G) + 0.0722*channel(c.B)
}
