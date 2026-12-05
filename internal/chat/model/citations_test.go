package model

import (
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// TestApplyCitations_InsertsNumberedLinks 基本插入：按首次出现顺序编号，
// 同一 URL 复用同一编号。
func TestApplyCitations_InsertsNumberedLinks(t *testing.T) {
	text := "杭州今天有雨。明天转晴。"
	runes := []rune(text)
	got := ApplyCitations(text, []types.Citation{
		{URL: "https://a.example/1", Start: 0, End: 7},
		{URL: "https://b.example/2", Start: 7, End: len(runes)},
	})
	want := "杭州今天有雨。[1](https://a.example/1)明天转晴。[2](https://b.example/2)"
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

// TestApplyCitations_DedupesExactDuplicates 同 URL 同区间只插一次
// （实测 DeepSeek 会重复返回）。
func TestApplyCitations_DedupesExactDuplicates(t *testing.T) {
	text := "一句话。"
	got := ApplyCitations(text, []types.Citation{
		{URL: "https://a.example/1", Start: 0, End: 3},
		{URL: "https://a.example/1", Start: 0, End: 3},
	})
	if strings.Count(got, "https://a.example/1") != 1 {
		t.Fatalf("重复引用未去重：%q", got)
	}
}

// TestApplyCitations_SkipsCode 代码块与行内代码里的角标不插入。
func TestApplyCitations_SkipsCode(t *testing.T) {
	text := "看这段：\n```go\nfmt.Println(\"hi\")\n```\n以及 `x := 1` 这行。"
	runes := []rune(text)
	// 定位到代码块内部
	fence := strings.Index(text, "fmt.Println")
	pos := len([]rune(text[:fence])) + 3
	got := ApplyCitations(text, []types.Citation{
		{URL: "https://a.example/1", Start: 0, End: pos},
	})
	if strings.Contains(got, "https://a.example/1") {
		t.Fatalf("代码块内不应插入角标：%q", got)
	}

	// 行内代码内部
	inline := strings.Index(text, "x := 1")
	pos2 := len([]rune(text[:inline])) + 2
	got = ApplyCitations(text, []types.Citation{
		{URL: "https://a.example/2", Start: 0, End: pos2},
	})
	if strings.Contains(got, "https://a.example/2") {
		t.Fatalf("行内代码内不应插入角标：%q", got)
	}

	// 代码块之后的正文可以插入
	pos3 := len(runes)
	got = ApplyCitations(text, []types.Citation{
		{URL: "https://a.example/3", Start: 0, End: pos3},
	})
	if !strings.Contains(got, "https://a.example/3") {
		t.Fatalf("代码块之后的正文应插入角标：%q", got)
	}
}

// TestApplyCitations_InvalidOffsetsIgnored 越界与空 URL 直接跳过。
func TestApplyCitations_InvalidOffsetsIgnored(t *testing.T) {
	text := "短句"
	got := ApplyCitations(text, []types.Citation{
		{URL: "", Start: 0, End: 1},
		{URL: "https://a.example/1", Start: 0, End: 999},
		{URL: "https://a.example/2", Start: 2, End: 2},
	})
	if got != text {
		t.Fatalf("非法引用不应改变正文：%q", got)
	}
}

// TestApplyCitations_ChineseCodePoints 中文按码点定位，不能按字节。
func TestApplyCitations_ChineseCodePoints(t *testing.T) {
	text := "第一句。第二句。"
	// 码点 4 处（第一句。之后）
	got := ApplyCitations(text, []types.Citation{
		{URL: "https://a.example/1", Start: 0, End: 4},
	})
	want := "第一句。[1](https://a.example/1)第二句。"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}
