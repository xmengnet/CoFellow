package knowledge

import "unicode"

// EstimateTokens 粗略估算文本的 token 数，不依赖具体模型分词器。
// 规则与 Cherry Studio 一致：CJK 字符约 1 token/字，其余可见字符约 4 字符 1 token，
// 空白不计入。它只用于分块的预算换算，不用于计费。
func EstimateTokens(text string) int {
	var cjk, other int
	for _, r := range text {
		switch {
		case unicode.IsSpace(r):
			continue
		case isCJKRune(r):
			cjk++
		default:
			other++
		}
	}
	return cjk + (other+3)/4
}

func isCJKRune(r rune) bool {
	return unicode.Is(unicode.Han, r) ||
		unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) ||
		unicode.Is(unicode.Hangul, r)
}

func isCJKString(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !isCJKRune(r) {
			return false
		}
	}
	return true
}
