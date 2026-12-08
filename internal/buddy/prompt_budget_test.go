package buddy

// prompt_budget_test.go：伙伴常驻上下文的容量预算。
//
// USER.md 允许写到 64KB，而它会原样拼进每一轮的系统提示词。64KB 中文
// 约 21K tokens，乘以每一轮请求，是伙伴会话最大的固定开销之一；而且它是
// 「每轮重发」的，不像任务会话那样用完即弃。
//
// 契约：注入进提示词的画像正文必须有上限，超限时截断并显式告知模型，
// 而不是让一份膨胀的画像静默吃掉预算。

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestBuildPrompt_TruncatesOversizedUserProfile(t *testing.T) {
	// 构造一份远超注入预算的画像（中文，1 字符 3 字节）。
	huge := strings.Repeat("用户偏好纯 Go 实现，拒绝 CGO。", 2000)

	_, ctxText := BuildPrompt(PromptInput{
		DisplayName: "小满",
		UserProfile: huge,
	})

	if got := utf8.RuneCountInString(ctxText); got > userProfilePromptBudgetRunes+200 {
		t.Fatalf("injected profile is not bounded: %d runes (budget %d)", got, userProfilePromptBudgetRunes)
	}
	// 必须明确告知被截断，否则模型会以为画像到此为止。
	if !strings.Contains(ctxText, "truncated") && !strings.Contains(ctxText, "截断") {
		t.Errorf("truncated profile must say so, otherwise the model mistakes it for complete:\n%s", tailOf(ctxText, 300))
	}
}

func TestBuildPrompt_KeepsSmallUserProfileIntact(t *testing.T) {
	small := "用户是资深架构师，偏好简洁回答。"
	_, ctxText := BuildPrompt(PromptInput{DisplayName: "小满", UserProfile: small})
	if !strings.Contains(ctxText, small) {
		t.Fatalf("small profile must pass through unchanged, got:\n%s", ctxText)
	}
	if strings.Contains(ctxText, "truncated") || strings.Contains(ctxText, "截断") {
		t.Error("small profile must not be marked as truncated")
	}
}

// 截断不能切碎 UTF-8（中文一个字 3 字节，按字节切会产生非法编码）。
func TestBuildPrompt_TruncationKeepsValidUTF8(t *testing.T) {
	huge := strings.Repeat("记忆系统的索引与召回设计。", 3000)
	_, ctxText := BuildPrompt(PromptInput{DisplayName: "小满", UserProfile: huge})
	if !utf8.ValidString(ctxText) {
		t.Fatal("truncated prompt contains invalid UTF-8")
	}
}

func tailOf(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return "..." + string(r[len(r)-n:])
}

func TestBuildPrompt_TruncatesOversizedOverlay(t *testing.T) {
	huge := strings.Repeat("补充说明：不要在回答里使用 emoji。", 2000)
	_, ctxText := BuildPrompt(PromptInput{DisplayName: "小满", Overlay: huge})

	if got := utf8.RuneCountInString(ctxText); got > overlayPromptBudgetRunes+200 {
		t.Fatalf("overlay is not bounded: %d runes", got)
	}
	if !strings.Contains(ctxText, "已截断") {
		t.Error("truncated overlay must say so")
	}
	if !utf8.ValidString(ctxText) {
		t.Fatal("truncated overlay contains invalid UTF-8")
	}
}

// SOUL 是身份正本，完整注入：截断会让伙伴在会话中途「忘记自己是谁」。
// 这条断言也是防止未来有人「顺手」给 SOUL 也加预算。
func TestBuildPrompt_SoulIsNeverTruncated(t *testing.T) {
	hugeSoul := "# 我是小满\n\n" + strings.Repeat("我坚持简洁、直接、不奉承。", 3000)
	stable, _ := BuildPrompt(PromptInput{DisplayName: "小满", Soul: hugeSoul})

	if !strings.Contains(stable, hugeSoul) {
		t.Fatal("SOUL is the identity source of truth and must be injected in full")
	}
}
