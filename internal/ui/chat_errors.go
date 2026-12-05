package ui

import "liyp.cc/cofellow/internal/agent/session"

// 错误分类已下沉内核（kernel-ui-decoupling-spec.md §10.1 A 表 #3）：
// agent/session.ClassifyTurnError 是唯一实现，Bot / CLI / 手机共用同一套文案。
// 本文件只保留委托入口，让 UI 调用点与既有测试不变。

// turnErrorInfo 是错误卡片需要的可读信息。
type turnErrorInfo = session.TurnErrorInfo

// classifyTurnError 委托内核分类。
func classifyTurnError(err error) turnErrorInfo {
	return session.ClassifyTurnError(err)
}
