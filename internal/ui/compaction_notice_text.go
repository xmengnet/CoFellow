package ui

// 本文件只放「压缩提示文案」的纯函数，不依赖 mygo/ui 组件。
// 拆出来是为了能独立测试：UI 渲染层可能被其它在途改动阻塞，
// 但「用户能看到什么字」必须始终可验证。

// compactionNoticeText 生成用户可读的一句话，不暴露内部 token 细节为唯一信息。
func compactionNoticeText(p CompactionNoticeInfo) string {
	switch p.Trigger {
	case "local":
		return "上下文已压缩：较早的对话已折叠，最近内容仍完整保留。"
	case "reactive":
		return "上下文超出模型窗口，已压缩并重试本轮。"
	case "manual":
		return "上下文已手动压缩。"
	case "blocked":
		return "上下文反复超出模型窗口，已停止自动压缩；建议分块读取大文件或新开会话。"
	default:
		if p.PreTokens > 0 {
			return "上下文已自动压缩（约 " + formatTokens(p.PreTokens) + " → " + formatTokens(p.PostTokens) + " token），最近内容仍完整保留。"
		}
		return "上下文已自动压缩，最近内容仍完整保留。"
	}
}

// CompactionNoticeInfo 是提示需要的最小事实，避免 UI 文案层依赖 core 事件结构。
type CompactionNoticeInfo struct {
	Trigger    string
	PreTokens  int
	PostTokens int
}
