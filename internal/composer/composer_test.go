package composer

import (
	"reflect"
	"testing"
)

func TestTokenAtBoundaries(t *testing.T) {
	tests := []struct {
		name  string
		input string
		caret int
		want  Token
		ok    bool
	}{
		{name: "slash 行首", input: "/", caret: 1, want: Token{KindSlash, "", 0, 1}, ok: true},
		{name: "slash 前导空格", input: "  /rev", caret: 6, want: Token{KindSlash, "rev", 2, 6}, ok: true},
		{name: "slash 句中不触发", input: "hello /rev", caret: 10, ok: false},
		{name: "slash 路径不触发", input: "path/to/x.go", caret: 13, ok: false},
		{name: "slash 二次触发符关闭", input: "/foo@bar", caret: 8, ok: false},
		{name: "mention 空格后", input: "look @main", caret: 10, want: Token{KindMention, "main", 5, 10}, ok: true},
		{name: "mention 路径斜杠", input: "look @pkg/util.go", caret: 17, want: Token{KindMention, "pkg/util.go", 5, 17}, ok: true},
		{name: "mention 中文标点后", input: "看看，@main.go", caret: 11, want: Token{KindMention, "main.go", 3, 11}, ok: true},
		{name: "mention 汉字紧邻无点", input: "看看@main", caret: 7, want: Token{KindMention, "main", 2, 7}, ok: true},
		{name: "mention 汉字紧邻域名不触发", input: "看看@main.go", caret: 10, ok: false},
		{name: "mention 邮箱不触发", input: "foo@bar.com", caret: 11, ok: false},
		{name: "mention 连续触发符不触发", input: "@a@b", caret: 4, ok: false},
		{name: "skill 行首", input: "$review", caret: 7, want: Token{KindSkill, "review", 0, 7}, ok: true},
		{name: "skill 半角人民币别名", input: "¥review", caret: 7, want: Token{KindSkill, "review", 0, 7}, ok: true},
		{name: "skill 全角人民币别名", input: "￥review", caret: 7, want: Token{KindSkill, "review", 0, 7}, ok: true},
		{name: "skill 句中不触发", input: "hello $review", caret: 13, ok: false},
		{name: "session 空白后", input: "see #sess_1", caret: 11, want: Token{KindSession, "sess_1", 4, 11}, ok: true},
		{name: "session 汉字紧邻不触发", input: "看看#sess", caret: 7, ok: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := TokenAt(tc.input, tc.caret)
			if ok != tc.ok {
				t.Fatalf("TokenAt(%q,%d) ok=%v, want %v", tc.input, tc.caret, ok, tc.ok)
			}
			if ok && got != tc.want {
				t.Fatalf("TokenAt(%q,%d)=%+v, want %+v", tc.input, tc.caret, got, tc.want)
			}
		})
	}
}

func TestTailLength(t *testing.T) {
	tests := []struct {
		name       string
		kind       Kind
		query      string
		after      string
		candidates []string
		want       int
	}{
		{name: "空 query 不吞后文", kind: KindSlash, query: "", after: "hello", candidates: []string{"new"}},
		{name: "完整后缀", kind: KindSlash, query: "go", after: "al", candidates: []string{"goal"}, want: 2},
		{name: "后缀不匹配不吞", kind: KindSlash, query: "go", after: "od bye", candidates: []string{"goal"}},
		{name: "候选末尾空格忽略", kind: KindSlash, query: "go", after: "al", candidates: []string{"goal "}, want: 2},
		{name: "路径后缀", kind: KindMention, query: "ma", after: "in.go", candidates: []string{"main.go"}, want: 5},
		{name: "mention 允许路径斜杠", kind: KindMention, query: "pkg", after: "/util.go", candidates: []string{"pkg/util.go"}, want: 8},
		{name: "slash 尾部遇到触发符", kind: KindSlash, query: "mo", after: "del@x", candidates: []string{"model"}, want: 3},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := TailLength(tc.kind, tc.query, tc.after, tc.candidates...); got != tc.want {
				t.Fatalf("TailLength = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestTextScoreOrdering(t *testing.T) {
	prefix, ok := TextScore("settings", "set")
	if !ok {
		t.Fatal("prefix should match")
	}
	substring, ok := TextScore("reset", "set")
	if !ok {
		t.Fatal("substring should match")
	}
	subsequence, ok := TextScore("settings", "stg")
	if !ok {
		t.Fatal("subsequence should match")
	}
	if !(prefix < substring && substring < subsequence) {
		t.Fatalf("order prefix=%d substring=%d subsequence=%d", prefix, substring, subsequence)
	}
	if _, ok := TextScore("设置模型", "型置"); ok {
		t.Fatal("中文 query 不应走子序列")
	}
	if _, ok := TextScore("设置模型", "置模"); !ok {
		t.Fatal("中文 query 应支持连续子串")
	}
}

func TestSpans(t *testing.T) {
	tests := []struct {
		input string
		want  []Span
	}{
		{input: "/review @src/", want: []Span{{KindSlash, 0, 7}, {KindMention, 8, 13}}},
		{input: "$pdf", want: []Span{{KindSkill, 0, 4}}},
		{input: "看 @main.go 和 @src/ 结束", want: []Span{{KindMention, 2, 10}, {KindMention, 13, 18}}},
		{input: "see #sess_1", want: []Span{{KindSession, 4, 11}}},
	}
	for _, tc := range tests {
		if got := Spans(tc.input); !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("Spans(%q) = %+v, want %+v", tc.input, got, tc.want)
		}
	}

	// 邮箱与 Markdown 标题不应该上色；/ 与 $ 出现在句中也不上色。
	for _, input := range []string{"foo@bar.com", "# 标题", "hello /review", "hello $pdf"} {
		if got := Spans(input); len(got) != 0 {
			t.Fatalf("Spans(%q) = %+v, want none", input, got)
		}
	}
}

func TestMentionPaths(t *testing.T) {
	got := MentionPaths("check @main.go, and @src/ plus @main.go")
	want := []string{"main.go", "src/"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("MentionPaths = %v, want %v", got, want)
	}
	if got := MentionPaths("看看@main.go 与 foo@bar.com"); len(got) != 0 {
		t.Fatalf("domain/email mentions = %v, want none", got)
	}
}
