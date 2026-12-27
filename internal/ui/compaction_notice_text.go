package ui

import (
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/locales"
)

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
	case "micro":
		// 微压缩只清旧工具输出，不是全量摘要；不能复用「已自动压缩」文案。
		return locales.CompactionNoticeMicro()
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

// compactingNoticeText 把压缩生命周期状态翻译成对话流分隔行文案。
//
// started 用「正在压缩」而不是空行：摘要模型调用可能几十秒到几分钟，
// 没有这条提示用户会以为 /compact 没生效。
func compactingNoticeText(p types.ContextCompactingPayload) string {
	switch p.Status {
	case types.ContextCompactingStarted, types.ContextCompactingRetrying:
		return locales.CompactionNoticeCompacting()
	case types.ContextCompactingCompleted:
		return compactionNoticeText(CompactionNoticeInfo{
			Trigger:    p.Trigger,
			PreTokens:  p.PreTokens,
			PostTokens: p.PostTokens,
		})
	case types.ContextCompactingFailed:
		return locales.CompactionNoticeFailed(p.Error)
	case types.ContextCompactingSkipped:
		return locales.CompactionNoticeSkipped()
	case types.ContextCompactingInterrupted:
		return locales.CompactionNoticeInterrupted()
	default:
		return locales.CompactionNoticeCompacting()
	}
}
