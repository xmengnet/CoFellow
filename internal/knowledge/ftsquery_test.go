package knowledge

import (
	"strings"
	"testing"
)

// BuildMatchQuery 是 trigram FTS 的查询编译器。这里锁定三个契约：
//   - 长 CJK 串切成重叠三元组，而不是整句短语；
//   - 1~2 字短词不能进 MATCH，必须作为 LIKE 过滤词返回；
//   - 完全没有可索引词时，调用方应走纯 LIKE 回退。
func TestBuildMatchQuery_CJKClauseBecomesTrigrams(t *testing.T) {
	match, short, fallback := BuildMatchQuery("公司的报销流程是什么")

	if match == "" {
		t.Fatal("expected MATCH query for a long CJK clause, got empty")
	}
	if !strings.Contains(match, `"公司的"`) {
		t.Errorf("expected overlapping trigram \"公司的\" in MATCH query, got %q", match)
	}
	if !strings.Contains(match, " OR ") {
		t.Errorf("expected trigrams to be OR-ed, got %q", match)
	}
	if len(short) != 0 {
		t.Errorf("expected no short terms for a long CJK clause, got %v", short)
	}
	if fallback {
		t.Error("long CJK clause must not use the LIKE fallback")
	}
}

func TestBuildMatchQuery_ShortCJKUsesLikeFallback(t *testing.T) {
	match, short, fallback := BuildMatchQuery("年假")

	if match != "" {
		t.Errorf("2-char CJK query cannot produce a trigram, got MATCH %q", match)
	}
	if !fallback {
		t.Error("query with no indexable term must request the LIKE fallback")
	}
	if len(short) != 1 || short[0] != "年假" {
		t.Errorf("expected short term [年假], got %v", short)
	}
}

func TestBuildMatchQuery_MixedKeepsShortTerms(t *testing.T) {
	match, short, fallback := BuildMatchQuery("如何 proxy timeout")

	if match == "" || !strings.Contains(match, `"proxy"`) || !strings.Contains(match, `"timeout"`) {
		t.Errorf("expected latin words in MATCH query, got %q", match)
	}
	if fallback {
		t.Error("mixed query has indexable words and must not use the LIKE fallback")
	}
	if len(short) != 1 || short[0] != "如何" {
		t.Errorf("expected short term [如何], got %v", short)
	}
}

func TestLikePattern_EscapesWildcards(t *testing.T) {
	got := LikePattern(`50%_off\`)
	want := `%50\%\_off\\%`
	if got != want {
		t.Errorf("LikePattern() = %q, want %q", got, want)
	}
}
