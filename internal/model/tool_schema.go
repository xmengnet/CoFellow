package model

import (
	"liyp.cc/cofellow/internal/tools"
)

// toolParameters 返回工具定义里的 JSON Schema，缺失时补成空 object schema。
//
// 为什么必须补（2026-11-28 用户报「opendesign 模型稳定 400，其它模型正常」）：
// 若干无参工具（CronList / EnterPlanMode / OffPeakList）的 Metadata 没写 Parameters，
// 于是 `json:"parameters"` 序列化出 `"parameters": null`。Chat Completions 与
// Responses 的 function 对象都要求 parameters 是合法 JSON Schema，null 会让上游
// 校验直接拒绝**整个请求**——哪怕本次对话根本没用到那个工具，模型也一步都跑不动。
// Anthropic 客户端此前已单独做了同样的兜底，所以同一批工具在 Claude 上不出问题，
// 掩盖了这个缺口。三处统一走本函数，避免再各写一份。
//
// 空对象工具写成 {"type":"object","properties":{}} 而不是 {"type":"object"}：
// 部分中转（含 magpie 后面的 opendesign）会读 properties 决定是否传参，
// 省略它等于把行为交给各家默认值，不如显式声明「无参数」。
func toolParameters(td tools.ToolMetadata) any {
	if td.Parameters != nil {
		return td.Parameters
	}
	return map[string]any{"type": "object", "properties": map[string]any{}}
}
