package types

import "fmt"

// StreamAbortError 表示上游用失败语义结束了本步生成：HTTP 状态与连接都正常，
// 但模型没有正常收尾（典型是网关超过上游生成时限后补一个 finish_reason=error，
// 或者内容被供应商的安全策略过滤）。
//
// 这类响应通常已经带半轮思考/正文，历史上被当作成功轮次收尾，界面上只留下
// 「已工作 7 分 54 秒」和半截内容、没有任何错误卡片，用户看起来像卡死。
//
// 放在 core/types 而不是 loop 或 model：内核（loop）只依赖协议类型，
// agent/session 的错误分类也要识别它，两边不能互相 import。
type StreamAbortError struct {
	// ProviderID 是给出该 end reason 的供应商/网关。
	ProviderID string
	// FinishReason 是上游给出的结束原因原文（error / content_filter / refusal…）。
	FinishReason string
}

func (e *StreamAbortError) Error() string {
	return fmt.Sprintf("model stream aborted by upstream (finish_reason=%s)", e.FinishReason)
}
