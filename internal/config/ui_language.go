package config

import "strings"

// 界面语言（UI language）与另外两个「语言」是独立概念：
//
//   - UILanguage：应用界面文案的显示语言，只影响 UI；
//   - Behavior.ReplyLanguage：Agent 回复语言，作为语言公告发给模型；
//   - Voice.Language：语音识别的语言提示。
//
// 三者互不联动：切界面语言不会改变模型回复语言，也不会改变语音识别语言。
const (
	// UILanguageSystem 表示跟随系统语言（默认）。
	UILanguageSystem = ""
	// UILanguageZhHans 是简体中文。
	UILanguageZhHans = "zh-Hans"
	// UILanguageEn 是英文。
	UILanguageEn = "en"
)

// NormalizeUILanguage 收敛界面语言偏好：
//
//   - 空串、system、auto 都表示跟随系统；
//   - zh / zh-CN / zh-Hans / zh-Hans-CN 等中文变体统一为 zh-Hans；
//   - en / en-US / en-GB 等英文变体统一为 en；
//   - 其它值回落为跟随系统（不认识的标签不写进配置）。
//
// 只做前缀匹配而不引入 x/text：配置层是内核，不应为了两个语言拖进
// 完整的 BCP 47 解析；等语言集合扩大时再换成 i18n.Normalize。
func NormalizeUILanguage(raw string) string {
	tag := strings.ToLower(strings.TrimSpace(raw))
	tag = strings.ReplaceAll(tag, "_", "-")
	switch {
	case tag == "", tag == "system", tag == "auto":
		return UILanguageSystem
	case tag == "zh" || strings.HasPrefix(tag, "zh-"):
		return UILanguageZhHans
	case tag == "en" || strings.HasPrefix(tag, "en-"):
		return UILanguageEn
	default:
		return UILanguageSystem
	}
}

// UILanguageValue 返回已规范化的界面语言；空串表示跟随系统。
func (c *AppConfig) UILanguageValue() string {
	if c == nil {
		return UILanguageSystem
	}
	return NormalizeUILanguage(c.UILanguage)
}
