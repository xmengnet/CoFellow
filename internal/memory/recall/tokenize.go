package recall

import (
	"strings"
	"unicode"
)

// tokenize 把查询切成用于本地打分的词元。
//
// CJK 必须按「滑窗二元组」切，不能按空白切：中文句子没有空格，
// 整句会变成一个 token，任何单点匹配都失效（实测 "我们讨论一下记忆系统的
// 实现细节" 会原样成为一个 token）。二元组虽然会带来少量噪声，但召回
// 是「宁可多选、后由模型精排」的场景，召回率优先于精确率。
//
// 单字 CJK 不产出词元：常用字（的、使、用）几乎命中任何中文描述，
// 会让本地打分退化成「全量命中」，预筛就失去意义。只有整段就一个字时
// 才保留该单字。
func tokenize(s string) []string {
	var words []string
	var latin strings.Builder // 累积连续的拉丁字母/数字
	runes := []rune(s)

	flushLatin := func() {
		if latin.Len() > 0 {
			words = append(words, latin.String())
			latin.Reset()
		}
	}

	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case isCJK(r):
			flushLatin()
			if i+1 < len(runes) && isCJK(runes[i+1]) {
				words = append(words, string(runes[i:i+2]))
			} else if i == 0 || !isCJK(runes[i-1]) {
				// 连续 CJK 段的最后一个字：段长 >1 时已被上一个二元组覆盖，
				// 只有孤立单字（段长 1）才需要单独产出。
				words = append(words, string(r))
			}
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_':
			latin.WriteRune(unicode.ToLower(r))
		default:
			flushLatin()
		}
	}
	flushLatin()
	return words
}

// isCJK 报告是否是中日韩表意文字或假名。
//
// 不把 CJK 标点算进来：它们出现频率极高，作为词元只会稀释打分。
func isCJK(r rune) bool {
	switch {
	case r >= 0x4E00 && r <= 0x9FFF: // CJK 统一表意文字
		return true
	case r >= 0x3400 && r <= 0x4DBF: // 扩展 A
		return true
	case r >= 0xF900 && r <= 0xFAFF: // 兼容表意文字
		return true
	case r >= 0x3040 && r <= 0x30FF: // 日文平假名/片假名
		return true
	case r >= 0xAC00 && r <= 0xD7AF: // 谚文
		return true
	}
	return false
}
