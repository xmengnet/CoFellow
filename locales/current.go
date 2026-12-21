package locales

import "github.com/egoist/mygo/i18n"

// Current 返回应用当前显示的语言标签；空串表示源语言（zh-Hans）。
//
// 用于把「语言」纳入按帧缓存的派生数据（例如侧栏时间分组标题）：
// 语言切换后这些缓存必须失效，否则标题会停在旧语言。
func Current() string { return i18n.Locale() }
