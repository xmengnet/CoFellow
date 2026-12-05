package model

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/config"
)

// 协议探测：判断一个 Base URL 到底支持哪种接口协议。
//
// 为什么需要它：同一个中转地址在不同协议下的端点、字段名、鉴权头都不同，
// 而 BaseURL 本身不带任何协议信息（`https://xxx/v1` 三种协议都能挂）。用户
// 从别处抄来一个地址时只能靠「试一次聊天」来定位，失败信息又常常只有一句 400。
//
// 探测方式是发最小生成请求（max_output_tokens=1）逐个试，取第一个非 4xx
// 「路径不存在」的响应：
//   - 2xx：命中；
//   - 400/422 等参数类错误：也说明端点存在（路径对了，只是请求体不被接受）；
//   - 404 / 405 / 501：端点不存在，换下一个；
//   - 401/403：端点存在但鉴权失败，也要报「端点存在」——否则用户会以为协议选错。
//
// 顺序是 Chat Completions → Responses → Anthropic：大多数中转都兼容 Chat，
// 先试它命中率最高，代价最小（Responses 与 Anthropic 各发一次请求）。

// ProbeResult 是一次协议探测的结果。
type ProbeResult struct {
	// Protocol 命中的协议（config.ProtocolOpenAI 等）；全部失败时为空。
	Protocol string
	// Detail 每个协议的失败摘要（key 是协议名），用于向用户解释为什么没命中。
	Detail map[string]string
}

// probeTimeout 是单个协议的探测超时：探测是交互动作，用户盯着按钮等，
// 不能像正式请求那样给几十秒。五个协议加起来最坏也只有 15 秒。
const probeTimeout = 5 * time.Second

// ProbeProtocol 依次探测三个协议，返回第一个可用的。
//
// 不做并发：三个请求串行最多 15 秒，并发会让「哪个先回」取决于网络抖动，
// 命中顺序变得不确定；串行也避免对用户的中转发起三倍瞬时并发。
func ProbeProtocol(ctx context.Context, baseURL, apiKey, modelID string) ProbeResult {
	result := ProbeResult{Detail: map[string]string{}}
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		result.Detail["all"] = "接口地址为空"
		return result
	}

	for _, protocol := range []string{
		config.ProtocolOpenAI,
		config.ProtocolResponses,
		config.ProtocolAnthropic,
	} {
		ok, detail := probeOne(ctx, base, apiKey, modelID, protocol)
		if ok {
			result.Protocol = protocol
			return result
		}
		result.Detail[protocol] = detail
	}
	return result
}

// probeOne 探测单个协议。
func probeOne(ctx context.Context, base, apiKey, modelID, protocol string) (bool, string) {
	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	url, body, headers := probeRequest(base, apiKey, modelID, protocol)
	if body == nil {
		return false, "无法构造探测请求"
	}

	req, err := http.NewRequestWithContext(probeCtx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return false, err.Error()
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("User-Agent", config.UserAgent())

	client := &http.Client{Timeout: probeTimeout}
	resp, err := client.Do(req)
	if err != nil {
		if probeCtx.Err() != nil {
			return false, "探测超时"
		}
		return false, err.Error()
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	snippet := brief(string(raw))

	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return true, ""
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed ||
		resp.StatusCode == http.StatusNotImplemented:
		// 端点不存在：这才是「协议不对」的确定信号。
		return false, fmt.Sprintf("HTTP %d（端点不存在）", resp.StatusCode)
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		// 端点存在、Key 不对。报「命中」会让用户以为协议对但连接可用；
		// 这里既不能算协议命中（请求没成功），也不能算协议不对——
		// 折中为「不确定」，并把原因写清楚，让用户自己决定填 Key 还是换协议。
		return false, fmt.Sprintf("HTTP %d（端点存在但鉴权失败，请检查 API 密钥）", resp.StatusCode)
	case resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnprocessableEntity:
		// 400/422：路径对了，只是探测用的请求体不被接受（例如模型名不存在）。
		// 这是「协议支持但参数不对」，按命中处理。
		return true, ""
	}
	return false, fmt.Sprintf("HTTP %d: %s", resp.StatusCode, snippet)
}

// probeRequest 构造某个协议的最小探测请求。
func probeRequest(base, apiKey, modelID, protocol string) (string, []byte, map[string]string) {
	model := strings.TrimSpace(modelID)
	headers := map[string]string{
		"Content-Type": "application/json",
		"Accept":       "application/json",
	}

	switch protocol {
	case config.ProtocolAnthropic:
		url := AnthropicMessagesURL(base)
		headers["anthropic-version"] = "2023-06-01"
		if apiKey != "" {
			headers["x-api-key"] = apiKey
		}
		if model == "" {
			model = "claude-3-5-sonnet-20241022"
		}
		payload := map[string]any{
			"model":      model,
			"max_tokens": 1,
			"messages":   []map[string]any{{"role": "user", "content": "hi"}},
		}
		raw, _ := json.Marshal(payload)
		return url, raw, headers

	case config.ProtocolResponses:
		url := base + "/responses"
		if apiKey != "" {
			headers["Authorization"] = "Bearer " + apiKey
		}
		payload := map[string]any{
			"model":             model,
			"input":             "hi",
			"max_output_tokens": 16,
			"store":             false,
		}
		raw, _ := json.Marshal(payload)
		return url, raw, headers

	default: // Chat Completions
		url := base + "/chat/completions"
		if apiKey != "" {
			headers["Authorization"] = "Bearer " + apiKey
		}
		payload := map[string]any{
			"model":      model,
			"messages":   []map[string]any{{"role": "user", "content": "hi"}},
			"max_tokens": 1,
		}
		raw, _ := json.Marshal(payload)
		return url, raw, headers
	}
}

// ProbeSummary 把探测结果压成一句给用户看的话。
func (r ProbeResult) ProbeSummary() string {
	if r.Protocol != "" {
		return "检测到该地址支持 " + config.ProtocolLabel(r.Protocol)
	}
	var parts []string
	for _, protocol := range []string{
		config.ProtocolOpenAI, config.ProtocolResponses, config.ProtocolAnthropic,
	} {
		if detail := strings.TrimSpace(r.Detail[protocol]); detail != "" {
			parts = append(parts, config.ProtocolLabel(protocol)+"："+detail)
		}
	}
	if len(parts) == 0 {
		return "三种协议均未通过"
	}
	return "三种协议均未通过 · " + strings.Join(parts, "；")
}
