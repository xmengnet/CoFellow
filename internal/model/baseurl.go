package model

import "strings"

// 本文件收敛 Anthropic 原生协议的接口地址拼接。
//
// 背景（2026-11-19 实测）：内置预设的 Anthropic base 是不带版本段的
// `https://api.anthropic.com` 与 `https://api.z.ai/api/anthropic`，而客户端此前
// 直接拼 `{base}/messages`，实际请求打到
//   POST https://api.anthropic.com/messages        → 404
//   POST https://api.z.ai/api/anthropic/messages    → {"code":500,"msg":"404 NOT_FOUND"}
// 正确路径是 `/v1/messages`；只改模型的单测发现不了，因为 httptest 不校验 path。
//
// 规则：
//   - base 已以 `/v1` 结尾 → 原样使用（兼容用户填了完整版本段的写法）；
//   - base 以 `/` 结尾先裁掉，再补 `/v1`；
//   - 其它情况（含自建中转）统一补 `/v1`，与官方 SDK 的 base_url 语义一致。

// anthropicVersionSegment 是 Messages API 的版本段。
const anthropicVersionSegment = "/v1"

// NormalizeAnthropicBaseURL 把 Anthropic 协议基地址收敛成带版本段的形态。
func NormalizeAnthropicBaseURL(base string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		return defaultAnthropicBaseURL
	}
	if strings.HasSuffix(base, anthropicVersionSegment) {
		return base
	}
	return base + anthropicVersionSegment
}

// defaultAnthropicBaseURL 是未配置地址时的官方端点（已含版本段）。
const defaultAnthropicBaseURL = "https://api.anthropic.com/v1"

// AnthropicMessagesURL 返回 Messages 请求的完整地址。
func AnthropicMessagesURL(base string) string {
	return NormalizeAnthropicBaseURL(base) + "/messages"
}

// AnthropicModelsURL 返回模型列表请求的完整地址。
func AnthropicModelsURL(base string) string {
	return NormalizeAnthropicBaseURL(base) + "/models"
}
