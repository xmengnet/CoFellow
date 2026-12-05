package session

// errors.go：轮次错误的可读分类（kernel-ui-decoupling-spec.md §10.1 A 表 #3）。
//
// 原实现长在 internal/ui/chat_errors.go，只服务桌面错误卡片；Bot / CLI / 手机
// 同样需要把底层错误翻译成可读文案，因此下沉为内核公共件。
// 只做展示分类，不改变重试逻辑。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/model"
)

// TurnErrorInfo 是错误展示需要的可读信息。
type TurnErrorInfo struct {
	Title string
	// HTTPStatus 是供应商返回的 HTTP 状态码；0 表示流内错误或非 HTTP 错误。
	HTTPStatus int
	// Summary 是从响应体解析出的可读 message；详情仍完整保留在 Detail。
	Summary   string
	Detail    string
	Retryable bool
}

// ClassifyTurnError 把底层错误翻译成用户能理解的中文提示。
func ClassifyTurnError(err error) TurnErrorInfo {
	if err == nil {
		return TurnErrorInfo{Title: "本轮执行失败", Retryable: true}
	}

	if errors.Is(err, context.Canceled) {
		return TurnErrorInfo{Title: "已停止本轮响应", Detail: "你可以修改问题后重新发送。", Retryable: true}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return TurnErrorInfo{Title: "请求超时", Detail: "等待模型响应超时，请重试或换用更快的模型。", Retryable: true}
	}

	// 上游用失败语义结束了流（finish_reason=error / content_filter / refusal）：
	// 半轮内容仍然保留在历史里，但这一轮没有正常完成，必须让用户看到原因，
	// 而不是只留下一句「已工作 N 分」和半截思考。
	var abortErr *types.StreamAbortError
	if errors.As(err, &abortErr) {
		return TurnErrorInfo{
			Title:   "模型流被上游中断",
			Summary: "上游在生成过程中终止了流，本轮输出不完整。",
			Detail: fmt.Sprintf(
				"finish_reason=%s；已收到的内容保留在本轮历史里，可重试或换用其他模型。",
				abortErr.FinishReason,
			),
			Retryable: true,
		}
	}

	// provider 在 200 流内主动报错（循环保护、内容策略、限流等）：
	// 只有显式可重试的瞬时错误才给重试按钮；业务停止默认不可重试，
	// 避免用户一点重试又把同一段失败上下文发回去。
	var streamErr *model.ProviderStreamError
	if errors.As(err, &streamErr) {
		title := "模型流被上游停止"
		if streamErr.Retryable {
			title = "模型流暂时中断"
		}
		return TurnErrorInfo{
			Title:     title,
			Summary:   compactErrorBody(streamErr.Message),
			Detail:    compactErrorBody(streamErr.Error()),
			Retryable: streamErr.Retryable,
		}
	}

	var apiErr *model.APIError
	if errors.As(err, &apiErr) {
		detail := compactErrorBody(apiErr.Body)
		status := apiErr.StatusCode
		summary := providerErrorMessage(apiErr.Body)
		switch apiErr.StatusCode {
		case 401, 403:
			return TurnErrorInfo{Title: "密钥无效或无权限", HTTPStatus: status, Summary: summary, Detail: detail, Retryable: false}
		case 404:
			return TurnErrorInfo{Title: "模型或接口地址不存在", HTTPStatus: status, Summary: summary, Detail: detail, Retryable: false}
		case 429:
			return TurnErrorInfo{Title: "请求过于频繁", HTTPStatus: status, Summary: summary, Detail: detail, Retryable: true}
		case 408:
			return TurnErrorInfo{Title: "请求超时", HTTPStatus: status, Summary: summary, Detail: detail, Retryable: true}
		}
		if apiErr.StatusCode >= 500 {
			return TurnErrorInfo{Title: "模型服务暂时不可用", HTTPStatus: status, Summary: summary, Detail: detail, Retryable: true}
		}
		lower := strings.ToLower(apiErr.Body)
		if apiErr.StatusCode == 400 && (strings.Contains(lower, "context") || strings.Contains(lower, "token") ||
			strings.Contains(lower, "length") || strings.Contains(lower, "too long")) {
			return TurnErrorInfo{Title: "上下文超出模型限制", HTTPStatus: status, Detail: detail, Retryable: true}
		}
		// 400 等参数错误是确定性失败：原样暴露供应商响应体，重试通常不会变好；
		// 标题带上 HTTP 状态，用户一眼能区分 400/401/429/5xx。
		title := "模型请求失败"
		if status > 0 {
			title = fmt.Sprintf("模型请求失败 · HTTP %d", status)
		} else {
			title = "模型流返回错误"
		}
		return TurnErrorInfo{
			Title:      title,
			HTTPStatus: status,
			Summary:    summary,
			Detail:     detail,
			// 未知的流内错误也 fail-closed：新的流内错误统一走
			// ProviderStreamError 的显式 Retryable，这里不再猜。
			Retryable: false,
		}
	}

	var netErr *model.NetworkError
	if errors.As(err, &netErr) {
		return TurnErrorInfo{Title: "网络连接失败", Detail: compactErrorBody(err.Error()), Retryable: true}
	}

	detail := compactErrorBody(err.Error())
	return TurnErrorInfo{Title: "本轮执行失败", Detail: detail, Retryable: true}
}

// ApplyTurnError 把一轮的错误写进用量记录，供落盘与水合还原错误卡片。
//
// 为什么放在 session 层：EventClassifier 只服务 turn.finished 事件（远端 adapter
// 看得到），而重开会话的历史读的是 TurnUsageRecord。两处必须用同一套分类，
// 否则远端显示「密钥无效」、本地重开显示「本轮执行失败」。
// err 为 nil 时不改记录（成功轮次没有退出原因）。
func ApplyTurnError(rec *types.TurnUsageRecord, err error) {
	if rec == nil || err == nil {
		return
	}
	info := ClassifyTurnError(err)
	rec.ErrorTitle = info.Title
	rec.ErrorSummary = info.Summary
	rec.ErrorDetail = info.Detail
	rec.Retryable = info.Retryable
	// 分类拿不到 Detail（例如纯 context.Canceled）时退回原始错误文本，
	// 否则错误卡会只剩标题，用户看不到任何可复制的细节。
	if rec.ErrorDetail == "" {
		rec.ErrorDetail = compactErrorBody(err.Error())
	}
}

// compactErrorBody 压缩错误详情：去掉多余空白并截断，避免撑爆错误卡片。
func compactErrorBody(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Join(strings.Fields(s), " ")
	// 400 的根因经常在较长的 JSON 错误体里（例如字段名、模型名、账户状态）。
	// 600 字符会把后半段关键信息截掉，放宽到 8000 仍远小于响应读取上限 64KB。
	const limit = 8000
	runes := []rune(s)
	if len(runes) > limit {
		return string(runes[:limit]) + "…"
	}
	return s
}

// providerErrorMessage 从常见供应商错误体里提取可读 message。
//
// 只用于卡片顶部摘要；原始响应体仍然完整展示在 Detail / 复制文本里，
// 解析失败不会丢根因，避免为了“友好文案”吞掉真实响应。
func providerErrorMessage(body string) string {
	rawBody := strings.TrimSpace(body)
	var payload map[string]json.RawMessage
	if err := json.Unmarshal([]byte(rawBody), &payload); err != nil {
		return ""
	}

	// OpenAI 兼容端点常见 `{"error":{"message":"...","code":"..."}}`。
	var nested struct {
		Message string `json:"message"`
	}
	if raw := payload["error"]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &nested); err == nil {
			if trimmed := strings.TrimSpace(nested.Message); trimmed != "" {
				return compactErrorBody(trimmed)
			}
		}
		// `{"error":"rate limited"}` 这类纯字符串错误体。
		var plain string
		if err := json.Unmarshal(raw, &plain); err == nil {
			if trimmed := strings.TrimSpace(plain); trimmed != "" {
				return compactErrorBody(trimmed)
			}
		}
	}
	var top struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal([]byte(rawBody), &top); err == nil {
		if trimmed := strings.TrimSpace(top.Message); trimmed != "" {
			return compactErrorBody(trimmed)
		}
	}
	return ""
}
