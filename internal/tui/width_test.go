package tui

import (
	"strings"
	"testing"
)

// TestStringWidth 钉住「显示宽度 ≠ 字符数」这条终端基本事实。
//
// 中文界面错位几乎都是因为用了 len() 而不是显示宽度。
func TestStringWidth(t *testing.T) {
	cases := map[string]int{
		"":                 0,
		"abc":              3,
		"中文":               4, // 每个汉字 2 列
		"a中b":              4,
		"日本語":              6,
		"\x1b[31m红\x1b[0m": 2, // 样式序列不占列
	}
	for in, want := range cases {
		if got := StringWidth(in); got != want {
			t.Errorf("StringWidth(%q)=%d，期望 %d", in, got, want)
		}
	}
}

// TestTruncate 钉住截断规则：不切断宽字符，超宽时用省略号。
func TestTruncate(t *testing.T) {
	if got := Truncate("abcdef", 10); got != "abcdef" {
		t.Errorf("未超宽应原样返回，实际 %q", got)
	}
	if got := Truncate("abcdef", 4); StringWidth(got) > 4 {
		t.Errorf("截断后宽度 %d 超过上限 4：%q", StringWidth(got), got)
	}
	// 一个汉字占 2 列：宽度 2 时放得下一个字，但不能放两个。
	if got := Truncate("中文字", 4); StringWidth(got) > 4 {
		t.Errorf("宽字符截断超限：%q（宽 %d）", got, StringWidth(got))
	}
	if got := Truncate("中文", 0); got != "" {
		t.Errorf("宽度 0 应返回空串，实际 %q", got)
	}
}

// TestPadRight 右侧补空格到指定宽度。
func TestPadRight(t *testing.T) {
	if got := PadRight("ab", 5); got != "ab   " {
		t.Errorf("got %q", got)
	}
	// 中文按显示宽度补：两个汉字已占 4 列。
	if got := PadRight("中文", 6); StringWidth(got) != 6 {
		t.Errorf("补齐后宽度 %d，期望 6", StringWidth(got))
	}
	if got := PadRight("abcdef", 3); got != "abcdef" {
		t.Errorf("已超宽应原样返回，实际 %q", got)
	}
}

// TestWrap 按显示宽度换行。
func TestWrap(t *testing.T) {
	lines := Wrap("abcdefgh", 4)
	if len(lines) != 2 || lines[0] != "abcd" || lines[1] != "efgh" {
		t.Fatalf("got %#v", lines)
	}
	// 中文：每行最多 2 个字（4 列）。
	lines = Wrap("中文字符", 4)
	if len(lines) != 2 || lines[0] != "中文" || lines[1] != "字符" {
		t.Fatalf("中文换行错误：%#v", lines)
	}
	// 未超宽不换行。
	if got := Wrap("abc", 10); len(got) != 1 || got[0] != "abc" {
		t.Fatalf("未超宽不应换行：%#v", got)
	}
}

// TestStripANSI_OnlySGR 只剥 SGR，不动正文里的方括号。
//
// 这条容易被写错：用正则粗暴匹配 `[` 会把用户正文里的数组下标吃掉。
func TestStripANSI_OnlySGR(t *testing.T) {
	cases := map[string]string{
		"\x1b[31m红\x1b[0m":         "红",
		"\x1b[1m\x1b[32m粗绿\x1b[0m": "粗绿",
		"数组 arr[0]":                "数组 arr[0]",
		"须知 [a] 与 [b]":             "须知 [a] 与 [b]",
		"无转义":                      "无转义",
		"\x1b[2m灰\x1b[0m后文":        "灰后文",
	}
	for in, want := range cases {
		if got := StripANSI(in); got != want {
			t.Errorf("StripANSI(%q)=%q，期望 %q", in, got, want)
		}
	}
}

// TestMergeStyle 内层 Reset 不能把外层样式关掉。
//
// 典型场景：给整行套「暗色」，行内的代码块自带 Reset。
// 直接拼接会让 Reset 之后的部分丢掉暗色。
func TestMergeStyle(t *testing.T) {
	inner := Bold + "粗" + Reset + "细"
	got := MergeStyle(Dim, inner)
	// 外层样式应该出现两次：开头一次，内层 Reset 之后补一次。
	if strings.Count(got, Dim) < 2 {
		t.Fatalf("内层 Reset 之后应补回外层样式，实际 %q", got)
	}
	if !strings.HasPrefix(got, Dim) {
		t.Error("应以样式开头")
	}
	if !strings.HasSuffix(got, Reset) {
		t.Error("应以 Reset 结尾")
	}
	// 空样式应原样返回。
	if MergeStyle("", inner) != inner {
		t.Error("空样式不应改动内容")
	}
}

// TestParseKeys 覆盖按键解析。
func TestParseKeys(t *testing.T) {
	cases := []struct {
		name string
		in   []byte
		want []Key
	}{
		{"普通字符", []byte("a"), []Key{{Runes: []rune{'a'}}}},
		{"中文", []byte("中"), []Key{{Runes: []rune{'中'}}}},
		{"回车", []byte{'\r'}, []Key{{Name: "enter"}}},
		{"CtrlC", []byte{0x03}, []Key{{Name: "c", Ctrl: true}}},
		{"CtrlD", []byte{0x04}, []Key{{Name: "d", Ctrl: true}}},
		{"退格", []byte{0x7f}, []Key{{Name: "backspace"}}},
		{"方向键", []byte("\x1b[A"), []Key{{Name: "up"}}},
		{"上方向", []byte("\x1b[B"), []Key{{Name: "down"}}},
		{"Home", []byte("\x1b[H"), []Key{{Name: "home"}}},
		{"多键混合", []byte("a\x1b[Bb"), []Key{{Runes: []rune{'a'}}, {Name: "down"}, {Runes: []rune{'b'}}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ParseKeys(c.in)
			if len(got) != len(c.want) {
				t.Fatalf("解析出 %d 个键，期望 %d：%+v", len(got), len(c.want), got)
			}
			for i := range got {
				if got[i].Name != c.want[i].Name || got[i].Ctrl != c.want[i].Ctrl {
					t.Errorf("第 %d 个键 = %+v，期望 %+v", i, got[i], c.want[i])
				}
				if len(c.want[i].Runes) > 0 {
					if len(got[i].Runes) != len(c.want[i].Runes) || got[i].Runes[0] != c.want[i].Runes[0] {
						t.Errorf("第 %d 个键的字符 = %q，期望 %q", i, got[i].Runes, c.want[i].Runes)
					}
				}
			}
		})
	}
}

// TestWrap_BreaksAtSpace 西文在空格处断开，不把单词劈成两半。
func TestWrap_BreaksAtSpace(t *testing.T) {
	lines := Wrap("hello world foo bar", 12)
	for _, l := range lines {
		if StringWidth(l) > 12 {
			t.Fatalf("行超宽：%q", l)
		}
	}
	// 第一行应是 "hello world"（11 列），而不是 "hello world " 或 "hello worl"。
	if lines[0] != "hello world" {
		t.Fatalf("未在空格处断开：%q", lines)
	}
}

// TestWrap_DoesNotSplitANSI 样式序列不能被拆到两行里。
//
// 拆开后终端会把后半截当普通字符打印（`\x1b[2m` → `\x1b[2` + `m`），
// 屏幕上凭空多出一个 m。
func TestWrap_DoesNotSplitANSI(t *testing.T) {
	styled := Dim + "abcdefghij" + Reset
	lines := Wrap(styled, 4)
	for _, l := range lines {
		if strings.Contains(l, "\x1b[") && !strings.Contains(l, "m") {
			t.Fatalf("ANSI 序列被拆开：%q", l)
		}
	}
	// 每行都应是合法序列：ESC 之后必须能找到终止字节。
	for _, l := range lines {
		for i := 0; i < len(l); i++ {
			if l[i] == 0x1b {
				if ansiSeqLen(l[i:]) <= 1 {
					t.Fatalf("残缺的 ANSI 序列：%q", l)
				}
			}
		}
	}
}

// TestWrap_CJKHardBreak 中文没有空格，按列硬断且不切半个字。
func TestWrap_CJKHardBreak(t *testing.T) {
	lines := Wrap("你好世界你好世界", 5)
	for _, l := range lines {
		if StringWidth(l) > 5 {
			t.Fatalf("行超宽：%q", l)
		}
	}
	// 5 列只能放 2 个汉字（4 列），第 3 个会溢出。
	if lines[0] != "你好" {
		t.Fatalf("中文断行不对：%q", lines)
	}
}
