package model

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// Config 大模型 API 连接配置
type Config struct {
	BaseURL     string        `json:"baseUrl"`
	APIKey      string        `json:"apiKey"`
	Model       string        `json:"model"`
	ProviderID  string        `json:"providerId,omitempty"`
	Temperature float32       `json:"temperature,omitempty"`
	MaxTokens   int           `json:"maxTokens,omitempty"`
	Timeout     time.Duration `json:"timeout,omitempty"`
	// Protocol 是接口协议（config.ProtocolOpenAI / ProtocolResponses / ProtocolAnthropic）。
	// Chat Completions 客户端本身不看它，但档位映射的「协议默认」要读它。
	Protocol string `json:"protocol,omitempty"`
	// ReasoningLevel 是用户选择的思考强度档位（low/medium/high），由 NewProvider 传入。
	// ReasoningLevels 是模型目录声明的可用档位，空表示该模型不支持思考档位——
	// 用它当能力开关，避免给不认 reasoning_effort 的兼容端点塞未知字段。
	ReasoningLevel  string   `json:"reasoningLevel,omitempty"`
	ReasoningLevels []string `json:"reasoningLevels,omitempty"`
	// ReasoningMode 是能力形态（none/toggle/levels/budget/always，空=未知）。
	// 它决定 toggle 形态的开关值怎么下发，以及默认用哪种 ReasoningMap。
	ReasoningMode string `json:"reasoningMode,omitempty"`
	// ReasoningMap 是档位的下发形态（见 reasoningmap.go）；空值按协议取默认。
	ReasoningMap string `json:"reasoningMap,omitempty"`
	// ReasoningReplay 是历史 reasoning 的回放范围（none/current-turn/
	// tool-round/all）；空值按模型能力自动判定（见 history_projection.go）。
	ReasoningReplay string `json:"reasoningReplay,omitempty"`
	// SupportsImageOutput 表示模型能在对话响应里产出图片。
	// Chat Completions 据此在请求体里补 modalities；不支持的模型绝不发该字段，
	// 否则部分中转会直接 400。
	SupportsImageOutput bool `json:"supportsImageOutput,omitempty"`

	// CustomHeaders / CustomBody / BuiltinTools 是用户对该模型的请求级覆盖，
	// 来自 config.ModelConfig 的同名字段（语义见 merge.go）。
	CustomHeaders []config.CustomHeader `json:"customHeaders,omitempty"`
	CustomBody    []config.CustomBody   `json:"customBody,omitempty"`
	BuiltinTools  []string              `json:"builtinTools,omitempty"`
	// BuiltinToolDialect 是服务端内置工具的命名方言（official/relay，空=自动）。
	// 请求层据此把规范名翻译成网关实际认的 type 名（见 config.ResolveBuiltinToolWire）。
	BuiltinToolDialect string `json:"builtinToolDialect,omitempty"`
}

// StreamHandler 流式回调处理器。
//
// 父轮正文不再经由本结构体分派：它改走 ctx 里的 types.TurnSink
// （kernel-ui-decoupling-spec.md §3）。这里只剩子代理通道，
// 因为「这段流是子代理的」是 scope 的问题，与「属于哪个会话哪一轮」正交。
type StreamHandler struct {
	// OnScopedReasoning / OnScopedText 接收来自子代理的流（scope = agent ID）。
	//
	// 为什么需要区分：父轮次与子代理共用同一个客户端实例。
	// 子代理执行时若不做区分，它的每个 token 都会被追加到主对话的正文里。
	// 为 nil 表示订阅方不关心子代理输出——此时子代理的增量被丢弃，
	// 而不是退回父轮通道（那正是污染来源）。最终报告仍通过工具输出回到父上下文。
	OnScopedReasoning func(scope, chunk string)
	OnScopedText      func(scope, chunk string)
}

// emitReasoning / emitText 按 ctx 的流归属分派。
//
// 判定顺序有两条硬约束：
//  1. 子代理优先。子代理的 ctx 由父轮 ctx 派生（subagent/manager.go 在父 ctx 上
//     叠加 agentID），因此同时带着父轮的 sink；先判 scope 才能保证子代理正文
//     不会重新灌进主对话。
//  2. 父轮必须显式带 sink（fail-closed）。召回选择器、记忆提炼器等内部辅助调用
//     复用同一个 client，它们的 ctx 里没有 sink 就一律丢弃——这正是
//     「召回器返回的 ["a.md","b.md"] 出现在回复开头」的根治方式，
//     也是定时任务正文不再串进当前对话的机制（detached 轮次不装 sink）。
func (h *StreamHandler) emitReasoning(ctx context.Context, chunk string) {
	if h == nil || chunk == "" {
		return
	}
	if scope := types.StreamScope(ctx); scope != "" {
		if h.OnScopedReasoning != nil {
			h.OnScopedReasoning(scope, chunk)
		}
		return
	}
	// 无 sink 时必须静默，且不能 panic（types.EmitTurnEvent 已处理 nil sink，
	// 这里显式判断是为了少一次构造事件的开销）。
	if types.TurnSinkFrom(ctx) == nil {
		return
	}
	types.EmitTurnEvent(ctx, types.EventReasoning, types.DeltaPayload{Text: chunk})
}

func (h *StreamHandler) emitText(ctx context.Context, chunk string) {
	if h == nil || chunk == "" {
		return
	}
	if scope := types.StreamScope(ctx); scope != "" {
		if h.OnScopedText != nil {
			h.OnScopedText(scope, chunk)
		}
		return
	}
	if types.TurnSinkFrom(ctx) == nil {
		return
	}
	types.EmitTurnEvent(ctx, types.EventText, types.DeltaPayload{Text: chunk})
}

// emitProviderTool 把一个服务端工具调用上报到本轮的 sink。
//
// 只在有 sink 的 ctx 里发：召回选择器、记忆提炼等内部调用没有 sink，
// 它们的服务端工具不该画进任何会话。
func emitProviderTool(ctx context.Context, raw *chatServerToolCall, done bool) {
	if raw == nil || raw.ID == "" || types.TurnSinkFrom(ctx) == nil {
		return
	}
	call := chatServerToolCallToModel(*raw)
	types.EmitTurnEvent(ctx, types.EventProviderToolStart, types.ProviderToolPayload{
		ID:     call.ID,
		Name:   call.Name,
		Input:  string(call.Input),
		Output: call.ProviderOutput,
		Done:   done,
	})
}

// Client 统一大模型网络客户端
type Client struct {
	cfg        Config
	httpClient *http.Client
	handler    *StreamHandler
}

// NewClient 创建大模型客户端
func NewClient(cfg Config, handler *StreamHandler) *Client {
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://api.openai.com/v1"
	}
	cfg.BaseURL = strings.TrimSuffix(cfg.BaseURL, "/")

	return &Client{
		cfg:        cfg,
		httpClient: newStreamHTTPClient(cfg.Timeout),
		handler:    handler,
	}
}

// OpenAI API 协议请求与响应内部数据结构
type openAIMessage struct {
	Role string `json:"role"`
	// Content 可能是字符串（纯文本/工具结果）或内容块数组（图片/文件）。
	Content any `json:"content,omitempty"`
	// ReasoningContent 只对 DeepSeek V4 / MiMo 的历史 assistant 回放；
	// 原版同样按供应商能力定向发送，而不是把所有思考文本全局丢弃。
	ReasoningContent *string             `json:"reasoning_content,omitempty"`
	ToolCalls        []openAIToolCallReq `json:"tool_calls,omitempty"`
	ToolCallID       string              `json:"tool_call_id,omitempty"`
}

type openAIContentPart struct {
	Type     string          `json:"type"`
	Text     string          `json:"text,omitempty"`
	ImageURL *openAIImageURL `json:"image_url,omitempty"`
}

type openAIImageURL struct {
	URL    string `json:"url"`
	Detail string `json:"detail,omitempty"`
}

type openAIToolCallReq struct {
	ID       string                `json:"id"`
	Type     string                `json:"type"`
	Function openAIFunctionCallReq `json:"function"`
}

type openAIFunctionCallReq struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type openAIToolDef struct {
	Type string `json:"type"`
	// Function 用指针 + omitempty：服务端内置工具（deepseek_web_search 等）
	// 只有 type，没有 function 包装，写一个空对象会被上游当成坏工具定义。
	Function *openAIFunctionDef `json:"function,omitempty"`
}

type openAIFunctionDef struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Parameters  any    `json:"parameters"`
}

type openAIStreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type openAIChatRequest struct {
	Model    string          `json:"model"`
	Messages []openAIMessage `json:"messages"`
	Tools    []openAIToolDef `json:"tools,omitempty"`
	// Modalities 只在模型声明了输出图片能力时下发（OpenRouter 等）；
	// 普通文本模型绝不能带这个字段，部分兼容端点会直接 400。
	Modalities    []string             `json:"modalities,omitempty"`
	Stream        bool                 `json:"stream"`
	StreamOptions *openAIStreamOptions `json:"stream_options,omitempty"`
	Temperature   *float32             `json:"temperature,omitempty"`
	MaxTokens     *int                 `json:"max_tokens,omitempty"`
	// 思考字段刻意不在此结构里：它由 applyReasoningMap 按模型配置补进请求体 map，
	// 因为同一协议下不同中转要的字段名并不统一（reasoning_effort / thinking /
	// enable_thinking）。写死一个字段会让另外两种方言永远发不出去。
}

// openAIImagePart 是图片增量/最终消息里的一项。
// OpenRouter 的流式与非流式都使用 image_url.url；这里只关心 URL，
// type 字段保留用于排障（部分中转会写 "image_url"）。
type openAIImagePart struct {
	Type     string `json:"type,omitempty"`
	ImageURL struct {
		URL string `json:"url"`
	} `json:"image_url"`
}

// 流式响应 Chunk 定义
type openAIStreamChunk struct {
	// Error 是 OpenAI 兼容端点在 HTTP 200 SSE 里返回的鉴权/参数/配额错误。
	// 旧实现没有这个字段，json.Unmarshal 会把它静默丢弃，随后空 choices 被 continue，
	// 最终返回「空成功」，用户只看到本轮突然结束、看不到任何原因。
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    any    `json:"code"`
	} `json:"error,omitempty"`
	Choices []struct {
		Delta struct {
			Role             string `json:"role"`
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"` // DeepSeek-R1 思考流
			ToolCalls        []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
			// Images 是 OpenRouter 等兼容端点的图片增量块。
			// 形状与最终 message.images 一致：image_url.url 是 data URL。
			Images []openAIImagePart `json:"images"`
			// ServerToolCalls 是 DeepSeek 等端点的服务端工具扩展字段：
			// 完整的调用列表只在带 finish_reason 的最后一个 chunk 里出现。
			ServerToolCalls []chatServerToolCall `json:"server_tool_calls"`
			// Annotations 是正文引用角标（url_citation），同样只在最后一个 chunk 出现。
			Annotations []responsesAnnotation `json:"annotations"`
		} `json:"delta"`
		// ServerToolEvent 是服务端工具的进度事件（call_started / call_completed）。
		ServerToolEvent *struct {
			Type string              `json:"type"`
			Step int                 `json:"step"`
			Call *chatServerToolCall `json:"call"`
		} `json:"server_tool_event"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	// Usage 在最后一个 chunk 出现；开启 include_usage 时该 chunk 的 choices 为空。
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
		// 兼容 DeepSeek / 部分 OpenAI 兼容中转的缓存字段命名。
		// DeepSeek 文档使用 prompt_cache_hit_tokens / prompt_cache_miss_tokens，
		// 不返回 prompt_tokens_details.cached_tokens；只认后者会把真实命中显示成 0。
		PromptCacheHitTokens  int `json:"prompt_cache_hit_tokens"`
		PromptCacheMissTokens int `json:"prompt_cache_miss_tokens"`
		PromptTokensDetails   *struct {
			CachedTokens int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage,omitempty"`
}

// ToolCallAccumulator 聚合流式分片 ToolCall 的聚合器
type toolCallAccumulator struct {
	id        string
	name      string
	arguments strings.Builder
}

// Chat 实现 loop.ModelClient 接口，发起带 SSE 流式与 ToolCall 聚合的单步推理
func (c *Client) Chat(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	includeUsage := true
	reqBody, err := c.buildRequestBody(ctx, messages, toolDefs, includeUsage)
	if err != nil {
		return nil, fmt.Errorf("failed to build request body: %w", err)
	}

	url := fmt.Sprintf("%s/chat/completions", c.cfg.BaseURL)
	// 看门狗子 ctx 必须在构造请求**之前**派生：go 的正文读取只认构造请求时
	// 绑定的 ctx，读到一半再取消别的 ctx 不会打断阻塞中的 ReadString。
	readCtx, watchdog := newIdleWatchdog(ctx, streamIdleTimeout)
	defer watchdog.Close()
	build := func() (*http.Request, error) {
		httpReq, err := http.NewRequestWithContext(readCtx, http.MethodPost, url, bytes.NewReader(reqBody))
		if err != nil {
			return nil, fmt.Errorf("failed to create http request: %w", err)
		}
		httpReq.Header.Set("Content-Type", "application/json")
		// 显式设 UA：否则 net/http 会发 Go-http-client/1.1（见 config.UserAgent）。
		httpReq.Header.Set("User-Agent", config.UserAgent())
		if c.cfg.APIKey != "" {
			httpReq.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
		}
		// 用户自定义头最后写：显式配置优先级高于内置默认。
		ApplyCustomHeaders(httpReq, c.cfg.CustomHeaders)
		return httpReq, nil
	}

	resp, err := postStream(ctx, c.httpClient, "model", build)
	if err != nil {
		// 部分 OpenAI 兼容端点不认 stream_options：去掉后重发一次，避免用量采集拖垮主流程。
		var apiErr *APIError
		reasoningRepaired := false
		if includeUsage && errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusBadRequest &&
			strings.Contains(strings.ToLower(apiErr.Body), "stream_options") {
			includeUsage = false
			if reqBody, err = c.buildRequestBody(ctx, messages, toolDefs, false); err != nil {
				return nil, fmt.Errorf("failed to build request body: %w", err)
			}
			resp, err = postStream(ctx, c.httpClient, "model", build)
		}
		// provider 明确拒绝历史 reasoning（400）时，剥掉 reasoning 重试一次。
		// 这是协议能力差异，不是供应商适配：任何一家说“不要 reasoning_content /
		// thinking / signature”，都用同一份投影重试。
		if err != nil && isReasoningRejectionError(err) {
			reasoningRepaired = true
			emitRetrying(ctx, "model", types.RetryingPayload{
				Kind:        "reasoning_repair",
				Attempt:     1,
				MaxAttempts: 1,
				Reason:      "reasoning_rejected",
			})
			if reqBody, err = c.buildRequestBody(ctx, stripReasoningForRetry(messages), toolDefs, includeUsage); err != nil {
				return nil, fmt.Errorf("failed to build request body without reasoning: %w", err)
			}
			resp, err = postStream(ctx, c.httpClient, "model", build)
		}
		// 400 原样再试一次：网关/中转常把上游瞬时故障包成不点名字段的 400
		// （如 magpie 的 upstream_error「The request could not be completed.」），
		// 且实测这类错误体无法与确定性参数错区分（temperature 越界返回同一句文案），
		// 所以不按内容过滤，统一重发一次。放在这里而不是 postStream 里，
		// 是为了让 400 先经过上面「需要换请求体」的兜底，改完 body 仍有问题才原样重试。
		if err != nil && !reasoningRepaired && errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusBadRequest &&
			retryableBadRequest(apiErr) {
			resp, err = postStream(ctx, c.httpClient, "model", build)
		}
		// 不再按档位降级重试：思考强度是用户明确选择，静默换成另一档会让人以为
		// 设置生效了却实际没生效。
		if err != nil {
			return nil, err
		}
	}
	defer resp.Body.Close()

	// SSE 流式解析与聚合。
	//
	// 拿到 200 之后才启动空闲计时：响应头阶段由 ResponseHeaderTimeout 兜底，
	// 属于 adapter 的重试范畴，不该算成「流空闲」。
	// TCP 与网关都不会主动通知「流已经死了」——半开连接、中间设备静默丢弃、
	// 上游挂住都会让下面的 ReadString 无限阻塞，而本轮 ctx 往往没有任何超时。
	watchdog.Arm()
	reader := bufio.NewReader(resp.Body)
	var finalReasoning strings.Builder
	var finalText strings.Builder
	var usage types.TokenUsage
	toolMap := make(map[int]*toolCallAccumulator)
	finishReason := ""
	// 图片按 URL 去重：部分端点会在多个 chunk 里重复下发同一张图。
	var finalImages []types.ContentBlock
	imageSeen := make(map[string]bool)
	// 正文引用角标：按 (url,start,end) 去重，与 Responses 侧同一口径。
	var citations []types.Citation
	citationSeen := make(map[string]bool)
	collectCitations := func(annotations []responsesAnnotation) {
		for _, ann := range annotations {
			c, ok := ann.toCitation()
			if !ok {
				continue
			}
			key := fmt.Sprintf("%s|%d|%d", c.URL, c.Start, c.End)
			if citationSeen[key] {
				continue
			}
			citationSeen[key] = true
			citations = append(citations, c)
		}
	}

	// 服务端内置工具调用：字段分散在多个事件里，必须按 id 合并后再转换。
	//
	// 实测（2026-12-05）：call_started 带 action 但没有 sources，
	// call_completed 带 sources/page 但**不带 action 与 kind**。
	// 早到早转换会让第一次搜索丢失 queries（卡片显示空查询），
	// 也会让 open_page 被误判成搜索而不是抓取。
	serverRaw := make(map[string]*chatServerToolCall)
	var serverOrder []string
	collectServerCalls := func(calls []chatServerToolCall) {
		for _, raw := range calls {
			if raw.ID == "" {
				continue
			}
			existing, ok := serverRaw[raw.ID]
			if !ok {
				merged := raw
				serverRaw[raw.ID] = &merged
				serverOrder = append(serverOrder, raw.ID)
				continue
			}
			mergeChatServerToolCall(existing, raw)
		}
	}
	finalServerCalls := func() []types.ModelToolCall {
		out := make([]types.ModelToolCall, 0, len(serverOrder))
		for _, id := range serverOrder {
			out = append(out, chatServerToolCallToModel(*serverRaw[id]))
		}
		return out
	}
	collectImages := func(parts []openAIImagePart) {
		for _, part := range parts {
			url := strings.TrimSpace(part.ImageURL.URL)
			if url == "" || imageSeen[url] {
				continue
			}
			imageSeen[url] = true
			mediaType, _ := splitDataURL(url)
			if mediaType == "" {
				mediaType = "image/png"
			}
			finalImages = append(finalImages, types.ContentBlock{
				Type:      types.BlockImage,
				MediaType: mediaType,
				DataURL:   url,
				Name:      fmt.Sprintf("generated-%d", len(finalImages)+1),
			})
		}
	}

	for {
		line, readErr := reader.ReadString('\n')
		if readErr == nil {
			// 读到任何一行都算「流还活着」，重置空闲计时。
			watchdog.touch()
		}
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			// 异常中止时返回已收到的半轮输出，避免会话丢失已生成的文本
			var partialResp *loop.ModelStepResponse
			if finalText.Len() > 0 || len(toolMap) > 0 || finalReasoning.Len() > 0 || len(finalImages) > 0 {
				partialResp = &loop.ModelStepResponse{
					Reasoning:    finalReasoning.String(),
					Text:         finalText.String(),
					ToolCalls:    append(assembleOpenAIToolCalls(toolMap), finalServerCalls()...),
					Images:       finalImages,
					Citations:    citations,
					FinishReason: finishReason,
				}
				if !usage.IsZero() {
					partialResp.Usage = &usage
				}
			}
			if idleErr := classifyStreamReadError(readErr, watchdog); idleErr != readErr {
				return partialResp, idleErr
			}
			return partialResp, &NetworkError{Provider: "model", Op: "read stream", Err: readErr}
		}

		line = strings.TrimSpace(line)
		if line == "" || !strings.HasPrefix(line, "data:") {
			continue
		}

		dataPayload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if dataPayload == "[DONE]" {
			break
		}

		var chunk openAIStreamChunk
		if err := json.Unmarshal([]byte(dataPayload), &chunk); err != nil {
			continue
		}

		// 200 的 SSE 错误必须立刻终止本步：继续读完只会得到空响应，
		// 上层会把「没有正文」误判成成功。状态码未知时用 0，分类层按响应体给标题。
		if chunk.Error != nil {
			var partialResp *loop.ModelStepResponse
			if finalText.Len() > 0 || len(toolMap) > 0 || finalReasoning.Len() > 0 || len(finalImages) > 0 {
				partialResp = &loop.ModelStepResponse{
					Reasoning:    finalReasoning.String(),
					Text:         finalText.String(),
					ToolCalls:    append(assembleOpenAIToolCalls(toolMap), finalServerCalls()...),
					Images:       finalImages,
					Citations:    citations,
					FinishReason: finishReason,
				}
				if !usage.IsZero() {
					partialResp.Usage = &usage
				}
			}
			// 流内 error event 是 provider 主动停止，不是断流：只有明确的
			// 限流/过载/超时才会被标成可恢复，其余默认 fail-closed。
			return partialResp, newProviderStreamError(
				"model",
				providerCodeString(chunk.Error.Code),
				chunk.Error.Type,
				chunk.Error.Message,
			)
		}

		// usage-only chunk 的 choices 为空，必须在下面的空 choices 判断之前处理。
		if chunk.Usage != nil {
			usage = types.TokenUsage{
				PromptTokens:     chunk.Usage.PromptTokens,
				CompletionTokens: chunk.Usage.CompletionTokens,
				TotalTokens:      chunk.Usage.TotalTokens,
			}
			if chunk.Usage.PromptTokensDetails != nil && chunk.Usage.PromptTokensDetails.CachedTokens > 0 {
				usage.CachedTokens = chunk.Usage.PromptTokensDetails.CachedTokens
			} else if chunk.Usage.PromptCacheHitTokens > 0 {
				usage.CachedTokens = chunk.Usage.PromptCacheHitTokens
			}
			// 部分兼容端点只返回 hit/miss，不返回 prompt_tokens；用两者之和补全输入。
			if usage.PromptTokens == 0 && chunk.Usage.PromptCacheHitTokens+chunk.Usage.PromptCacheMissTokens > 0 {
				usage.PromptTokens = chunk.Usage.PromptCacheHitTokens + chunk.Usage.PromptCacheMissTokens
			}
			usage = usage.Normalize()
		}

		if len(chunk.Choices) == 0 {
			continue
		}

		delta := chunk.Choices[0].Delta
		if chunk.Choices[0].FinishReason != nil {
			finishReason = *chunk.Choices[0].FinishReason
		}

		// 1. 处理思考流 (DeepSeek-R1)
		if delta.ReasoningContent != "" {
			if err := observeReasoningDelta(ctx, delta.ReasoningContent); err != nil {
				return nil, err
			}
			finalReasoning.WriteString(delta.ReasoningContent)
			c.handler.emitReasoning(ctx, delta.ReasoningContent)
		}

		// 2. 处理回复文本正文
		if delta.Content != "" {
			if err := observeTextDelta(ctx, delta.Content); err != nil {
				return nil, err
			}
			finalText.WriteString(delta.Content)
			c.handler.emitText(ctx, delta.Content)
		}

		// 2.1 处理图片增量（OpenRouter 等把生成结果放在 delta.images）。
		if len(delta.Images) > 0 {
			collectImages(delta.Images)
		}

		// 2.1.5 正文引用角标（服务端联网）。
		if len(delta.Annotations) > 0 {
			collectCitations(delta.Annotations)
		}

		// 2.2 服务端内置工具的进度与最终列表。
		//
		// 进度事件必须在这里就上报：实测（2026-12-05）DeepSeek 的
		// call_started / call_completed 全部早于 delta.content，而汇总的
		// server_tool_calls 只在最后一个 chunk 才到。等 Chat 返回再统一上报，
		// 工具卡会全部堆在正文之后（用户看到的就是「调用在回答后面」）。
		if ev := chunk.Choices[0].ServerToolEvent; ev != nil && ev.Call != nil {
			// call_started 与 call_completed 各带一半字段，两者都要合并。
			if ev.Type == "call_started" || ev.Type == "call_completed" {
				collectServerCalls([]chatServerToolCall{*ev.Call})
				emitProviderTool(ctx, serverRaw[ev.Call.ID], ev.Type == "call_completed")
			}
		}
		if len(delta.ServerToolCalls) > 0 {
			collectServerCalls(delta.ServerToolCalls)
		}

		// 3. 处理流式工具切片聚合
		for _, tc := range delta.ToolCalls {
			acc, exists := toolMap[tc.Index]
			if !exists {
				acc = &toolCallAccumulator{}
				toolMap[tc.Index] = acc
			}
			if tc.ID != "" {
				acc.id = tc.ID
			}
			if tc.Function.Name != "" {
				acc.name = tc.Function.Name
			}
			if tc.Function.Arguments != "" {
				if err := observeToolInputDelta(ctx, toolIndexKey(tc.Index), tc.Function.Arguments); err != nil {
					return nil, err
				}
				acc.arguments.WriteString(tc.Function.Arguments)
			}
		}
	}

	finalToolCalls := append(assembleOpenAIToolCalls(toolMap), finalServerCalls()...)
	if err := observeToolCalls(ctx, finalToolCalls); err != nil {
		return nil, err
	}

	respPayload := &loop.ModelStepResponse{
		Reasoning:    finalReasoning.String(),
		Text:         finalText.String(),
		ToolCalls:    finalToolCalls,
		Images:       finalImages,
		Citations:    citations,
		FinishReason: finishReason,
	}
	if !usage.IsZero() {
		respPayload.Usage = &usage
	}
	return respPayload, nil
}

func assembleOpenAIToolCalls(toolMap map[int]*toolCallAccumulator) []types.ModelToolCall {
	indices := make([]int, 0, len(toolMap))
	for idx := range toolMap {
		indices = append(indices, idx)
	}
	sort.Ints(indices)

	var finalToolCalls []types.ModelToolCall
	for _, idx := range indices {
		acc := toolMap[idx]
		rawInput := json.RawMessage(acc.arguments.String())
		if len(rawInput) == 0 {
			rawInput = json.RawMessage("{}")
		}
		finalToolCalls = append(finalToolCalls, types.ModelToolCall{
			ID:    acc.id,
			Name:  acc.name,
			Input: rawInput,
		})
	}
	return finalToolCalls
}

func (c *Client) buildRequestBody(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata, includeUsage bool) ([]byte, error) {
	cfg := c.cfg
	// 请求投影：失败轮/空推理/跨轮/跨模型的历史 reasoning 在这里被剥掉。
	// 放在协议转换之前，所有调用方（主轮、摘要、记忆提炼）共享同一套规则。
	messages = projectHistoryMessages(messages, cfg)
	// 媒体预算：token 压缩管不住 base64 体积，超预算的历史图片降级成占位符。
	messages, err := projectMediaBudget(messages, DefaultRequestMediaBudgetBytes)
	if err != nil {
		return nil, err
	}
	// 服务端内置工具由上游执行，客户端没有对应 function 定义：
	// 把调用或结果回放成 tool_calls / tool 消息会被上游拒绝。
	providerExecuted := providerExecutedCallIDs(messages)
	var openAIMsgs []openAIMessage
	for _, m := range messages {
		oMsg := openAIMessage{
			Role: string(m.Role),
		}

		if m.Role == types.RoleTool {
			if providerExecuted[m.ToolCallID] {
				continue
			}
			oMsg.ToolCallID = m.ToolCallID
			oMsg.Content = m.Content.Text
		} else {
			oMsg.Content = openAIMessageContent(m.Content)
		}
		// 启用服务端联网时补一段能力说明（与 Responses 同一份文案）。
		if m.Role == types.RoleSystem {
			if hint := ServerSearchInstruction(cfg.BuiltinTools); hint != "" {
				text := strings.TrimSpace(m.Content.Text)
				if text == "" {
					oMsg.Content = hint
				} else {
					oMsg.Content = text + "\n\n" + hint
				}
			}
		}

		if len(m.ToolCalls) > 0 {
			for _, tc := range m.ToolCalls {
				if isProviderExecutedCall(tc) {
					continue
				}
				oMsg.ToolCalls = append(oMsg.ToolCalls, openAIToolCallReq{
					ID:   tc.ID,
					Type: "function",
					Function: openAIFunctionCallReq{
						Name:      tc.Name,
						Arguments: string(tc.Input),
					},
				})
			}
		}
		if reasoning, ok := replayReasoning(cfg, m); ok {
			oMsg.ReasoningContent = &reasoning
		}
		openAIMsgs = append(openAIMsgs, oMsg)
	}

	// 启用了服务端联网时摘掉本地搜索工具：两者并存会重复检索、双份计费。
	toolDefs, _ = FilterLocalSearchTools(toolDefs, c.cfg.BuiltinTools)

	var openAITools []openAIToolDef
	for _, t := range toolDefs {
		openAITools = append(openAITools, openAIToolDef{
			Type: "function",
			Function: &openAIFunctionDef{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  toolParameters(t),
			},
		})
	}
	// 用户勾选的服务端内置工具：只有 type。
	// 名字按方言解析：官方端点用规范名，中转用短别名（见 config.ResolveBuiltinToolWire）。
	for _, spec := range builtinToolSpecs(c.cfg.BuiltinTools, c.cfg.BuiltinToolDialect, c.cfg.BaseURL) {
		openAITools = append(openAITools, openAIToolDef{Type: spec.Type})
	}

	req := openAIChatRequest{
		Model:    c.cfg.Model,
		Messages: openAIMsgs,
		Stream:   true,
	}
	if includeUsage {
		req.StreamOptions = &openAIStreamOptions{IncludeUsage: true}
	}
	if len(openAITools) > 0 {
		req.Tools = openAITools
	}
	// OpenRouter 等端点要求显式声明输出模态才会真正返回图片；
	// 能力来自模型目录/远端 /models 的 modalities.output，不靠猜。
	if c.cfg.SupportsImageOutput {
		req.Modalities = []string{"image", "text"}
	}
	if c.cfg.Temperature > 0 {
		req.Temperature = &c.cfg.Temperature
	}
	// preflight 输出上限：loop 按「窗口 − 估算占用 − 1000」收缩后经 ctx 传入。
	// 只允许收紧、不允许放大：配置值仍是上限，覆盖值更小才生效。
	maxTokens := c.cfg.MaxTokens
	if override, ok := types.MaxOutputTokensFromContext(ctx); ok && (maxTokens <= 0 || override < maxTokens) {
		maxTokens = override
	}
	if maxTokens > 0 {
		req.MaxTokens = &maxTokens
	}

	raw, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	// 思考字段走映射层再补进请求体：Chat Completions 默认只发 reasoning_effort，
	// 但部分中转改用 thinking / enable_thinking，映射层负责按模型配置切换。
	// 用「先序列化再解码成 map」而不是把 req 改成 map：主结构保持强类型，
	// 只有可选字段这一小块走动态路径，改动面最小。
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	applyReasoningMap(body, cfg)
	return finalizeBody(body, cfg, config.ProtocolOpenAI)
}

// openAIMessageContent 把统一内容块翻译成 OpenAI 的 content 字段。
// 纯文本保持字符串，兼容所有端点；只有真的带图片/文件时才使用数组。
func openAIMessageContent(c types.ModelMessageContent) any {
	if !c.HasBlocks() {
		return c.Text
	}

	parts := make([]openAIContentPart, 0, len(c.Blocks))
	for _, b := range c.Blocks {
		switch b.Type {
		case types.BlockText:
			if b.Text != "" {
				parts = append(parts, openAIContentPart{Type: "text", Text: b.Text})
			}
		case types.BlockImage:
			url := strings.TrimSpace(b.DataURL)
			if url == "" {
				url = strings.TrimSpace(b.URI)
			}
			if url != "" {
				parts = append(parts, openAIContentPart{
					Type:     "image_url",
					ImageURL: &openAIImageURL{URL: url, Detail: b.Detail},
				})
			}
		case types.BlockFile:
			parts = append(parts, openAIContentPart{Type: "text", Text: renderAttachedFile(b)})
		}
	}
	if len(parts) == 0 {
		return c.Text
	}
	return parts
}
