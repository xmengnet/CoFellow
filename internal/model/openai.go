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

	"zcode-go/internal/config"
	"zcode-go/internal/core/loop"
	"zcode-go/internal/core/types"
	"zcode-go/internal/tools"
)

// Config 大模型 API 连接配置
type Config struct {
	BaseURL     string        `json:"baseUrl"`
	APIKey      string        `json:"apiKey"`
	Model       string        `json:"model"`
	Temperature float32       `json:"temperature,omitempty"`
	MaxTokens   int           `json:"maxTokens,omitempty"`
	Timeout     time.Duration `json:"timeout,omitempty"`
	// ReasoningLevel 是用户选择的思考强度档位（low/medium/high），由 NewProvider 传入。
	// ReasoningLevels 是模型目录声明的可用档位，空表示该模型不支持思考档位——
	// 用它当能力开关，避免给不认 reasoning_effort 的兼容端点塞未知字段。
	ReasoningLevel  string   `json:"reasoningLevel,omitempty"`
	ReasoningLevels []string `json:"reasoningLevels,omitempty"`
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
	Content    any                 `json:"content,omitempty"`
	ToolCalls  []openAIToolCallReq `json:"tool_calls,omitempty"`
	ToolCallID string              `json:"tool_call_id,omitempty"`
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
	Type     string            `json:"type"`
	Function openAIFunctionDef `json:"function"`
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
	Model           string               `json:"model"`
	Messages        []openAIMessage      `json:"messages"`
	Tools           []openAIToolDef      `json:"tools,omitempty"`
	Stream          bool                 `json:"stream"`
	StreamOptions   *openAIStreamOptions `json:"stream_options,omitempty"`
	Temperature     *float32             `json:"temperature,omitempty"`
	MaxTokens       *int                 `json:"max_tokens,omitempty"`
	ReasoningEffort string               `json:"reasoning_effort,omitempty"`
}

// 流式响应 Chunk 定义
type openAIStreamChunk struct {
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
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	// Usage 在最后一个 chunk 出现；开启 include_usage 时该 chunk 的 choices 为空。
	Usage *struct {
		PromptTokens        int `json:"prompt_tokens"`
		CompletionTokens    int `json:"completion_tokens"`
		TotalTokens         int `json:"total_tokens"`
		PromptTokensDetails *struct {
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
	reqBody, err := c.buildRequestBody(messages, toolDefs, includeUsage)
	if err != nil {
		return nil, fmt.Errorf("failed to build request body: %w", err)
	}

	url := fmt.Sprintf("%s/chat/completions", c.cfg.BaseURL)
	build := func() (*http.Request, error) {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(reqBody))
		if err != nil {
			return nil, fmt.Errorf("failed to create http request: %w", err)
		}
		httpReq.Header.Set("Content-Type", "application/json")
		// 显式设 UA：否则 net/http 会发 Go-http-client/1.1（见 config.UserAgent）。
		httpReq.Header.Set("User-Agent", config.UserAgent())
		if c.cfg.APIKey != "" {
			httpReq.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
		}
		return httpReq, nil
	}

	resp, err := postStream(ctx, c.httpClient, "model", build)
	if err != nil {
		// 部分 OpenAI 兼容端点不认 stream_options：去掉后重发一次，避免用量采集拖垮主流程。
		var apiErr *APIError
		if includeUsage && errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusBadRequest &&
			strings.Contains(strings.ToLower(apiErr.Body), "stream_options") {
			includeUsage = false
			if reqBody, err = c.buildRequestBody(messages, toolDefs, false); err != nil {
				return nil, fmt.Errorf("failed to build request body: %w", err)
			}
			resp, err = postStream(ctx, c.httpClient, "model", build)
		}
		// 档位透传后的兼容兜底：网关目录声明了 xhigh/max/ultra，但实际中转
		// 只接受官方三档。仅当 400 且错误体明确指向 reasoning 时降到 high 重试一次；
		// 不能因为任何 400 都吞掉思考字段，那会把真实参数错误伪装成成功。
		if err != nil && errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusBadRequest &&
			strings.Contains(strings.ToLower(apiErr.Body), "reasoning") {
			if level := downgradeRejectedReasoningLevel(c.cfg.ReasoningLevel); level != "" &&
				reasoningLevelDeclared(level, c.cfg.ReasoningLevels) {
				cfg := c.cfg
				cfg.ReasoningLevel = level
				if reqBody, err = c.buildRequestBodyWithConfig(cfg, messages, toolDefs, includeUsage); err != nil {
					return nil, fmt.Errorf("failed to build request body: %w", err)
				}
				resp, err = postStream(ctx, c.httpClient, "model", build)
			}
		}
		if err != nil {
			return nil, err
		}
	}
	defer resp.Body.Close()

	// SSE 流式解析与聚合
	reader := bufio.NewReader(resp.Body)
	var finalReasoning strings.Builder
	var finalText strings.Builder
	var usage types.TokenUsage
	toolMap := make(map[int]*toolCallAccumulator)

		for {
			line, readErr := reader.ReadString('\n')
			if readErr != nil {
				if readErr == io.EOF {
					break
				}
				// 异常中止时返回已收到的半轮输出，避免会话丢失已生成的文本
				var partialResp *loop.ModelStepResponse
				if finalText.Len() > 0 || len(toolMap) > 0 || finalReasoning.Len() > 0 {
					partialResp = &loop.ModelStepResponse{
						Reasoning: finalReasoning.String(),
						Text:      finalText.String(),
						ToolCalls: assembleOpenAIToolCalls(toolMap),
					}
					if !usage.IsZero() {
						partialResp.Usage = &usage
					}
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

		// usage-only chunk 的 choices 为空，必须在下面的空 choices 判断之前处理。
		if chunk.Usage != nil {
			usage = types.TokenUsage{
				PromptTokens:     chunk.Usage.PromptTokens,
				CompletionTokens: chunk.Usage.CompletionTokens,
				TotalTokens:      chunk.Usage.TotalTokens,
			}
			if chunk.Usage.PromptTokensDetails != nil {
				usage.CachedTokens = chunk.Usage.PromptTokensDetails.CachedTokens
			}
			usage = usage.Normalize()
		}

		if len(chunk.Choices) == 0 {
			continue
		}

		delta := chunk.Choices[0].Delta

		// 1. 处理思考流 (DeepSeek-R1)
		if delta.ReasoningContent != "" {
			finalReasoning.WriteString(delta.ReasoningContent)
			c.handler.emitReasoning(ctx, delta.ReasoningContent)
		}

		// 2. 处理回复文本正文
		if delta.Content != "" {
			finalText.WriteString(delta.Content)
			c.handler.emitText(ctx, delta.Content)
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
				acc.arguments.WriteString(tc.Function.Arguments)
			}
		}
	}

	finalToolCalls := assembleOpenAIToolCalls(toolMap)

	respPayload := &loop.ModelStepResponse{
		Reasoning: finalReasoning.String(),
		Text:      finalText.String(),
		ToolCalls: finalToolCalls,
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

func (c *Client) buildRequestBody(messages []types.ModelMessage, toolDefs []tools.ToolMetadata, includeUsage bool) ([]byte, error) {
	return c.buildRequestBodyWithConfig(c.cfg, messages, toolDefs, includeUsage)
}

// buildRequestBodyWithConfig 用给定配置构造请求体；仅用于失败后的降档重试，
// 正常请求仍走 c.cfg。
func (c *Client) buildRequestBodyWithConfig(cfg Config, messages []types.ModelMessage, toolDefs []tools.ToolMetadata, includeUsage bool) ([]byte, error) {
	var openAIMsgs []openAIMessage
	for _, m := range messages {
		oMsg := openAIMessage{
			Role: string(m.Role),
		}

		if m.Role == types.RoleTool {
			oMsg.ToolCallID = m.ToolCallID
			oMsg.Content = m.Content.Text
		} else {
			oMsg.Content = openAIMessageContent(m.Content)
		}

		if len(m.ToolCalls) > 0 {
			for _, tc := range m.ToolCalls {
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
		openAIMsgs = append(openAIMsgs, oMsg)
	}

	var openAITools []openAIToolDef
	for _, t := range toolDefs {
		openAITools = append(openAITools, openAIToolDef{
			Type: "function",
			Function: openAIFunctionDef{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  t.Parameters,
			},
		})
	}

	req := openAIChatRequest{
		Model:    c.cfg.Model,
		Messages: openAIMsgs,
		Stream:   true,
	}
	// 思考强度：只在模型目录声明了档位时才下发，避免给不支持的端点塞未知字段。
	req.ReasoningEffort = openAIReasoningEffort(cfg)
	if includeUsage {
		req.StreamOptions = &openAIStreamOptions{IncludeUsage: true}
	}
	if len(openAITools) > 0 {
		req.Tools = openAITools
	}
	if c.cfg.Temperature > 0 {
		req.Temperature = &c.cfg.Temperature
	}
	if c.cfg.MaxTokens > 0 {
		req.MaxTokens = &c.cfg.MaxTokens
	}

	return json.Marshal(req)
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
