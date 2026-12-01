package config

import (
	"strings"
	"unicode"
)

// ReplyLanguageMaxRunes 是回复语言的最大长度。
//
// 与其它设置字段不同，回复语言是自由文本（例如「简体中文」「Português (Brasil)」），
// 不做语言枚举；上限用于防止手改配置写入超长内容后被原样塞进每一轮公告。
const ReplyLanguageMaxRunes = 256

// NormalizeReplyLanguage 收敛回复语言：
//   - 去掉首尾空白；
//   - 把换行/制表符折叠为空格，其它控制字符直接丢弃；
//   - 连续空白折叠为一个空格；
//   - 按 rune 截断到上限。
//
// 规范化结果是唯一的「已保存值」：设置页失焦保存、配置读盘、公告生成
// 三处都走同一函数，避免界面上看到的值与模型收到的值不一致。
func NormalizeReplyLanguage(raw string) string {
	raw = strings.Map(func(r rune) rune {
		switch r {
		case '\n', '\r', '\t':
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, raw)
	raw = strings.Join(strings.Fields(raw), " ")
	runes := []rune(raw)
	if len(runes) > ReplyLanguageMaxRunes {
		raw = string(runes[:ReplyLanguageMaxRunes])
	}
	return strings.TrimSpace(raw)
}
