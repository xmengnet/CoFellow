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
	"strings"
	"time"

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
}

// StreamHandler 流式回调处理器
type StreamHandler struct {
	OnReasoning func(chunk string)
	OnText      func(chunk string)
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
	Model         string               `json:"model"`
	Messages      []openAIMessage      `json:"messages"`
	Tools         []openAIToolDef      `json:"tools,omitempty"`
	Stream        bool                 `json:"stream"`
	StreamOptions *openAIStreamOptions `json:"stream_options,omitempty"`
	Temperature   *float32             `json:"temperature,omitempty"`
	MaxTokens     *int                 `json:"max_tokens,omitempty"`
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
			return nil, &NetworkError{Provider: "model", Op: "read stream", Err: readErr}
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
			if c.handler != nil && c.handler.OnReasoning != nil {
				c.handler.OnReasoning(delta.ReasoningContent)
			}
		}

		// 2. 处理回复文本正文
		if delta.Content != "" {
			finalText.WriteString(delta.Content)
			if c.handler != nil && c.handler.OnText != nil {
				c.handler.OnText(delta.Content)
			}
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

	// 拼装最终的 ToolCalls
	var finalToolCalls []types.ModelToolCall
	for idx := 0; idx < len(toolMap); idx++ {
		acc, ok := toolMap[idx]
		if !ok {
			continue
		}
		rawInput := json.RawMessage(acc.arguments.String())
		finalToolCalls = append(finalToolCalls, types.ModelToolCall{
			ID:    acc.id,
			Name:  acc.name,
			Input: rawInput,
		})
	}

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

func (c *Client) buildRequestBody(messages []types.ModelMessage, toolDefs []tools.ToolMetadata, includeUsage bool) ([]byte, error) {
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
