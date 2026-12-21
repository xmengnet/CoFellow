package ui

import "liyp.cc/cofellow/locales"

// 本文件只放「压缩提示文案」的纯函数，不依赖 mygo/ui 组件。
// 拆出来是为了能独立测试：UI 渲染层可能被其它在途改动阻塞，
// 但「用户能看到什么字」必须始终可验证。

// compactionNoticeText 生成用户可读的一句话，不暴露内部 token 细节为唯一信息。
func compactionNoticeText(p CompactionNoticeInfo) string {
	switch p.Trigger {
	case "local":
		return locales.CompactionNoticeLocal()
	case "reactive":
		return locales.CompactionNoticeReactive()
	case "manual":
		return locales.CompactionNoticeManual()
	case "blocked":
		return locales.CompactionNoticeBlocked()
	default:
		if p.PreTokens > 0 {
			return locales.CompactionNoticeAutoWithTokens(formatTokens(p.PreTokens), formatTokens(p.PostTokens))
		}
		return locales.CompactionNoticeAuto()
	}
}

// CompactionNoticeInfo 是提示需要的最小事实，避免 UI 文案层依赖 core 事件结构。
type CompactionNoticeInfo struct {
	Trigger    string
	PreTokens  int
	PostTokens int
}
