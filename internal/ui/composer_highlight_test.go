package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// TestComposerTokensFindsMentionsAndSkills 覆盖上色用的全文扫描。
//
// 与 activeComposerToken（单个光标 token）必须边界一致，否则会出现
// 「菜单认得、颜色不认」或「颜色认、实际不生效」的割裂。
func TestComposerTokensFindsMentionsAndSkills(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  []composerSpan
	}{
		{
			name:  "单个文件提及",
			input: "@main.go",
			want:  []composerSpan{{"mention", 0, 8}},
		},
		{
			name:  "行首技能命令",
			input: "/plugin-creator",
			want:  []composerSpan{{"slash", 0, 15}},
		},
		{
			name:  "技能与文件混排",
			input: "/plugin-creator @plan.md",
			want: []composerSpan{
				{"slash", 0, 15},
				{"mention", 16, 24},
			},
		},
		{
			name:  "换行后的提及也算",
			input: "第一行\n@a.go",
			want:  []composerSpan{{"mention", 4, 9}},
		},
		{
			name:  "孤立的 @ 不染色",
			input: "@",
			want:  nil,
		},
		{
			name:  "邮箱不算提及",
			input: "foo@bar.com",
			want:  nil,
		},
		{
			name:  "句子中间的技能名不再上色",
			input: "请确认 /review 的说明",
			want:  nil,
		},
		{
			name:  "前导空格的技能命令",
			input: "  /review",
			want:  []composerSpan{{"slash", 2, 9}},
		},
		{
			name:  "中文标点后的提及",
			input: "看看，@main.go",
			want:  []composerSpan{{"mention", 3, 11}},
		},
		{
			name:  "汉字紧邻的域名形态不染色",
			input: "看看@main.go",
			want:  nil,
		},
		{
			name:  "技能美元前缀",
			input: "$review",
			want:  []composerSpan{{"skill", 0, 7}},
		},
		{
			name:  "技能前导空格",
			input: "  $review",
			want:  []composerSpan{{"skill", 2, 9}},
		},
		{
			name:  "人民币别名也染色",
			input: "¥review",
			want:  []composerSpan{{"skill", 0, 7}},
		},
		{
			name:  "会话引用",
			input: "#sess_1 继续",
			want:  []composerSpan{{"session", 0, 7}},
		},
		{
			name:  "正文中的会话引用",
			input: "看看 #sess_1",
			want:  []composerSpan{{"session", 3, 10}},
		},
		{
			name:  "汉字紧邻会话引用不染色",
			input: "看看#sess",
			want:  nil,
		},
		{
			name:  "词中的斜杠不算命令",
			input: "path/to/x.go",
			want:  nil,
		},
		{
			name:  "普通文字",
			input: "hello world",
			want:  nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := composerTokens(tc.input)
			if len(got) != len(tc.want) {
				t.Fatalf("composerTokens(%q) = %+v, want %+v", tc.input, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("span %d = %+v, want %+v (input %q)", i, got[i], tc.want[i], tc.input)
				}
			}
		})
	}
}

// TestComposerTokensAreRuneIndexed 确认下标是 rune 而不是 byte：
// 中文夹杂 @提及 时按 byte 切会把颜色错位到半个字符上。
func TestComposerTokensAreRuneIndexed(t *testing.T) {
	input := "看看 @文件.go"
	got := composerTokens(input)
	if len(got) != 1 {
		t.Fatalf("spans = %+v, want one", got)
	}
	runes := []rune(input)
	if got[0].Start <= 0 || got[0].End > len(runes) {
		t.Fatalf("span %+v out of rune range %d", got[0], len(runes))
	}
	if marked := string(runes[got[0].Start:got[0].End]); marked != "@文件.go" {
		t.Fatalf("marked %q, want @文件.go", marked)
	}
}

// TestComposerTokensEverySpanIsSliceable 守住越界下限：
// 任何返回的区间都必须能被 runes[Start:End] 安全切出来（曾经在这类
// 下标计算上出过 runes[1:0] 的 panic）。
func TestComposerTokensEverySpanIsSliceable(t *testing.T) {
	inputs := []string{
		"@", "/", "@/x", "@ /", "\n@", " @", "@a @b @c", "/a @b /c",
		"中文 @路径 测试", "@@", "//", "@a\n@b",
	}
	for _, in := range inputs {
		runes := []rune(in)
		for _, s := range composerTokens(in) {
			if s.Start < 0 || s.End > len(runes) || s.Start >= s.End {
				t.Fatalf("bad span %+v for %q (len %d)", s, in, len(runes))
			}
			_ = string(runes[s.Start:s.End])
		}
	}
}

// TestComposerRichSpansMatchHighlightColors 气泡（ui.RichText）与输入框
// （TextRange）必须用同一套 token 与配色：/命令 紫、@文件 蓝、weight 600。
func TestComposerRichSpansMatchHighlightColors(t *testing.T) {
	tk := &theme.Tokens{Blue: ui.RGB(10, 20, 30), Purple: ui.RGB(40, 50, 60)}
	inputs := []string{
		"/review check auth",
		"@main.go 看下这个文件",
		"/plugin-creator @plan.md",
		"请确认 /review 的说明，再看看 @main.go",
		"普通文字没有高亮",
		"",
	}
	for _, input := range inputs {
		rich := composerRichSpans(input, tk)
		var joined string
		var rebuilt []ui.TextRange
		cursor := 0
		for _, sp := range rich {
			joined += sp.Text
			n := len([]rune(sp.Text))
			if sp.Color == tk.Purple || sp.Color == tk.Blue {
				if sp.Weight != 600 {
					t.Fatalf("%q: token %q weight = %d, want 600", input, sp.Text, sp.Weight)
				}
				want := tk.Blue
				if sp.Color == tk.Purple {
					want = tk.Purple
				}
				rebuilt = append(rebuilt, ui.TextRange{Start: cursor, End: cursor + n, Color: want, Weight: 600})
			}
			cursor += n
		}
		if joined != input {
			t.Fatalf("spans of %q join to %q", input, joined)
		}
		want := composerHighlightRanges(input, tk)
		if len(rebuilt) != len(want) {
			t.Fatalf("%q: rich token ranges = %+v, highlight ranges = %+v", input, rebuilt, want)
		}
		for i := range rebuilt {
			if rebuilt[i].Start != want[i].Start || rebuilt[i].End != want[i].End || rebuilt[i].Color != want[i].Color {
				t.Fatalf("%q: rich range %d = %+v, highlight = %+v", input, i, rebuilt[i], want[i])
			}
		}
	}
}
