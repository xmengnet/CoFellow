package model

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// AnthropicClient Anthropic Messages API 原生客户端 (支持 Claude 3.5 / 3.7 Sonnet 及 Extended Thinking)
type AnthropicClient struct {
	cfg        Config
	httpClient *http.Client
	handler    *StreamHandler
}

// NewAnthropicClient 创建 Anthropic 客户端
func NewAnthropicClient(cfg Config, handler *StreamHandler) *AnthropicClient {
	// 统一补上 /v1：内置预设与自建中转通常只填到域名或根路径，
	// 直接拼 /messages 会 404（见 baseurl.go 的实测记录）。
	cfg.BaseURL = NormalizeAnthropicBaseURL(cfg.BaseURL)

	return &AnthropicClient{
		cfg:        cfg,
		httpClient: newStreamHTTPClient(cfg.Timeout),
		handler:    handler,
	}
}

// Anthropic 请求与响应结构
// anthropicToolDef 是工具定义。
//
// CacheControl 标在最后一个工具上，表示「缓存到这里为止的前缀」——
// 工具定义在会话内恒定，是性价比最高的缓存段（见 anthropic_cache.go）。
type anthropicToolDef struct {
	Name         string                 `json:"name"`
	Description  string                 `json:"description"`
	InputSchema  any                    `json:"input_schema"`
	CacheControl *anthropicCacheControl `json:"cache_control,omitempty"`
}

type anthropicImageSource struct {
	Type      string `json:"type"` // "base64"
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

type anthropicContentBlock struct {
	Type      string                `json:"type"` // "text", "tool_use", "tool_result", "image"
	Text      string                `json:"text,omitempty"`
	ID        string                `json:"id,omitempty"`
	Name      string                `json:"name,omitempty"`
	Input     map[string]any        `json:"input,omitempty"`
	ToolUseID string                `json:"tool_use_id,omitempty"`
	Content   string                `json:"content,omitempty"`
	Source    *anthropicImageSource `json:"source,omitempty"`
	// CacheControl 标记该块为缓存断点（仅 ephemeral）。
	CacheControl *anthropicCacheControl `json:"cache_control,omitempty"`
}

type anthropicMessage struct {
	Role    string                  `json:"role"` // "user", "assistant"
	Content []anthropicContentBlock `json:"content"`
}

type anthropicMessagesRequest struct {
	Model     string                 `json:"model"`
	Messages  []anthropicMessage     `json:"messages"`
	System    []anthropicSystemBlock `json:"system,omitempty"`
	Tools     []anthropicToolDef     `json:"tools,omitempty"`
	MaxTokens int                    `json:"max_tokens"`
	Stream    bool                   `json:"stream"`
	// Thinking 是扩展思考参数；算不出有效形态时不出现。
	Thinking *anthropicThinking `json:"thinking,omitempty"`
	// OutputConfig 承载自适应思考的 effort；仅在 adaptive 且档位是强度值时出现。
	OutputConfig *anthropicOutputConfig `json:"output_config,omitempty"`
}

// anthropicThinking 是 Messages API 的 thinking 配置。
//
// 三种形态（对应原版 builtin 规则里的三套 map）：
//   - enabled  + budget_tokens：旧模型（Claude 4 及更早），预算决定思考深度；
//   - adaptive + display      ：自适应型号（Opus 4.8/5、Sonnet 5、Fable/Mythos 5），
//     模型自己决定何时思考、想多深，强度改由 output_config.effort 表达；
//   - disabled                ：用户把档位选到 none/disabled。
type anthropicThinking struct {
	Type         string `json:"type"`                    // enabled | adaptive | disabled
	BudgetTokens int    `json:"budget_tokens,omitempty"` // 仅 enabled
	Display      string `json:"display,omitempty"`       // 仅 adaptive（"summarized"）
}

// anthropicOutputConfig 是自适应思考的强度配置。
type anthropicOutputConfig struct {
	Effort string `json:"effort"`
}

type anthropicUsage struct {
	InputTokens              int `json:"input_tokens,omitempty"`
	OutputTokens             int `json:"output_tokens,omitempty"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens,omitempty"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens,omitempty"`
}

// Anthropic SSE 事件结构
type anthropicSSEEvent struct {
	Type         string `json:"type"`
	Index        int    `json:"index,omitempty"`
	ContentBlock struct {
		Type  string `json:"type"`
		ID    string `json:"id,omitempty"`
		Name  string `json:"name,omitempty"`
		Input any    `json:"input,omitempty"`
	} `json:"content_block,omitempty"`
	Delta struct {
		Type        string `json:"type"`
		Text        string `json:"text,omitempty"`
		Thinking    string `json:"thinking,omitempty"`
		PartialJSON string `json:"partial_json,omitempty"`
		StopReason  string `json:"stop_reason,omitempty"`
	} `json:"delta,omitempty"`
	Message *struct {
		Usage anthropicUsage `json:"usage"`
	} `json:"message,omitempty"`
	Usage *anthropicUsage `json:"usage,omitempty"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// Chat 发起 Anthropic 流式单步推理
func (c *AnthropicClient) Chat(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	reqBody, err := c.buildRequestBody(ctx, messages, toolDefs)
	if err != nil {
		return nil, fmt.Errorf("failed to build anthropic request body: %w", err)
	}

	url := AnthropicMessagesURL(c.cfg.BaseURL)
	// 看门狗子 ctx 必须在构造请求之前派生：go 的正文读取只认构造请求时
	// 绑定的 ctx，读到一半再取消别的 ctx 不会打断阻塞中的 ReadString。
	readCtx, watchdog := newIdleWatchdog(ctx, streamIdleTimeout)
	defer watchdog.Close()
	build := func() (*http.Request, error) {
		httpReq, err := http.NewRequestWithContext(readCtx, http.MethodPost, url, bytes.NewReader(reqBody))
		if err != nil {
			return nil, fmt.Errorf("failed to create http request: %w", err)
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("anthropic-version", "2023-06-01")
		// 显式设 UA：否则 net/http 会发 Go-http-client/1.1（见 config.UserAgent）。
		httpReq.Header.Set("User-Agent", config.UserAgent())
		if c.cfg.APIKey != "" {
			httpReq.Header.Set("x-api-key", c.cfg.APIKey)
		}
		// 用户自定义头最后写：显式配置优先级高于内置默认。
		ApplyCustomHeaders(httpReq, c.cfg.CustomHeaders)
		return httpReq, nil
	}

	resp, err := postStream(ctx, c.httpClient, "anthropic", build)
	if err != nil {
		// provider 明确拒绝历史 thinking/signature（400）时，剥掉 reasoning
		// 重试一次；与具体供应商无关。
		if isReasoningRejectionError(err) {
			emitRetrying(ctx, "anthropic", types.RetryingPayload{
				Kind:        "reasoning_repair",
				Attempt:     1,
				MaxAttempts: 1,
				Reason:      "reasoning_rejected",
			})
			if reqBody, err = c.buildRequestBody(ctx, stripReasoningForRetry(messages), toolDefs); err != nil {
				return nil, fmt.Errorf("failed to build anthropic request body without reasoning: %w", err)
			}
			resp, err = postStream(ctx, c.httpClient, "anthropic", build)
		}
		if err != nil {
			return nil, err
		}
	}
	defer resp.Body.Close()

	// 拿到 200 之后才启动空闲计时（响应头阶段由 ResponseHeaderTimeout 兜底）。
	watchdog.Arm()
	reader := bufio.NewReader(resp.Body)
	var finalReasoning strings.Builder
	var finalText strings.Builder
	var usage types.TokenUsage
	toolsMap := make(map[int]*anthropicToolAccum)
	stopReason := ""

streamLoop:
	for {
		line, readErr := reader.ReadString('\n')
		if readErr == nil {
			watchdog.touch()
		}
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			var partialResp *loop.ModelStepResponse
			if finalText.Len() > 0 || len(toolsMap) > 0 || finalReasoning.Len() > 0 {
				partialResp = &loop.ModelStepResponse{
					Reasoning:    finalReasoning.String(),
					Text:         finalText.String(),
					ToolCalls:    assembleAnthropicToolCalls(toolsMap),
					FinishReason: stopReason,
				}
				if !usage.IsZero() {
					partialResp.Usage = &usage
				}
			}
			if idleErr := classifyStreamReadError(readErr, watchdog); idleErr != readErr {
				return partialResp, idleErr
			}
			return partialResp, &NetworkError{Provider: "anthropic", Op: "read stream", Err: readErr}
		}

		line = strings.TrimSpace(line)
		if line == "" || !strings.HasPrefix(line, "data:") {
			continue
		}

		dataPayload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if dataPayload == "[DONE]" {
			break
		}

		var event anthropicSSEEvent
		if err := json.Unmarshal([]byte(dataPayload), &event); err != nil {
			continue
		}

		switch event.Type {
		case "message_start":
			if event.Message != nil {
				u := event.Message.Usage
				usage.PromptTokens = u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens
				usage.CachedTokens = u.CacheReadInputTokens
				usage.CacheWriteTokens = u.CacheCreationInputTokens
			}

		case "message_delta":
			if event.Usage != nil && event.Usage.OutputTokens > 0 {
				usage.CompletionTokens = event.Usage.OutputTokens
			}
			if event.Delta.StopReason != "" {
				stopReason = event.Delta.StopReason
			}

		case "content_block_start":
			if event.ContentBlock.Type == "tool_use" {
				toolsMap[event.Index] = &anthropicToolAccum{
					id:   event.ContentBlock.ID,
					name: event.ContentBlock.Name,
				}
			}

		case "content_block_delta":
			switch event.Delta.Type {
			case "thinking_delta":
				if event.Delta.Thinking != "" {
					if err := observeReasoningDelta(ctx, event.Delta.Thinking); err != nil {
						return nil, err
					}
					finalReasoning.WriteString(event.Delta.Thinking)
					c.handler.emitReasoning(ctx, event.Delta.Thinking)
				}
			case "text_delta":
				if event.Delta.Text != "" {
					if err := observeTextDelta(ctx, event.Delta.Text); err != nil {
						return nil, err
					}
					finalText.WriteString(event.Delta.Text)
					c.handler.emitText(ctx, event.Delta.Text)
				}
			case "input_json_delta":
				if accum, ok := toolsMap[event.Index]; ok {
					if err := observeToolInputDelta(ctx, toolIndexKey(event.Index), event.Delta.PartialJSON); err != nil {
						return nil, err
					}
					accum.args.WriteString(event.Delta.PartialJSON)
				}
			}

		case "message_stop":
			// 注意：裸 break 只会跳出 switch，流会一直读到连接关闭。
			break streamLoop

		case "error":
			var partialResp *loop.ModelStepResponse
			if finalText.Len() > 0 || len(toolsMap) > 0 || finalReasoning.Len() > 0 {
				partialResp = &loop.ModelStepResponse{
					Reasoning:    finalReasoning.String(),
					Text:         finalText.String(),
					ToolCalls:    assembleAnthropicToolCalls(toolsMap),
					FinishReason: stopReason,
				}
				if !usage.IsZero() {
					partialResp.Usage = &usage
				}
			}
			if event.Error != nil && event.Error.Message != "" {
				// 流内 error event 是 provider 主动停止，不是断流：只有明确的
				// 限流/过载/超时才会被标成可恢复，其余默认 fail-closed。
				return partialResp, newProviderStreamError(
					"anthropic",
					event.Error.Type,
					event.Error.Type,
					event.Error.Message,
				)
			}
			return partialResp, newProviderStreamError("anthropic", "", "", "anthropic stream error")
		}
	}

	// 必须按 content_block index 顺序产出：Anthropic 的 tool_use 块顺序即模型意图顺序，
	// 用 map 迭代（旧实现）会让多工具调用的顺序随机，进而影响 ToolCall/ToolResult 的
	// 历史顺序与 UI 卡片排列。
	//
	toolCalls := assembleAnthropicToolCalls(toolsMap)
	if err := observeToolCalls(ctx, toolCalls); err != nil {
		return nil, err
	}

	usage = usage.Normalize()
	result := &loop.ModelStepResponse{
		Reasoning:    finalReasoning.String(),
		Text:         finalText.String(),
		ToolCalls:    toolCalls,
		FinishReason: stopReason,
	}
	if !usage.IsZero() {
		result.Usage = &usage
	}
	return result, nil
}

type anthropicToolAccum struct {
	id   string
	name string
	args strings.Builder
}

func assembleAnthropicToolCalls(toolsMap map[int]*anthropicToolAccum) []types.ModelToolCall {
	indices := make([]int, 0, len(toolsMap))
	for idx := range toolsMap {
		indices = append(indices, idx)
	}
	sort.Ints(indices)

	var toolCalls []types.ModelToolCall
	for _, idx := range indices {
		accum := toolsMap[idx]
		argsStr := accum.args.String()
		if argsStr == "" {
			argsStr = "{}"
		}
		toolCalls = append(toolCalls, types.ModelToolCall{
			ID:    accum.id,
			Name:  accum.name,
			Input: json.RawMessage(argsStr),
		})
	}
	return toolCalls
}

func (c *AnthropicClient) buildRequestBody(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) ([]byte, error) {
	// 请求投影：失败轮/空推理/跨轮/跨模型的历史 reasoning 在这里被剥掉。
	// Anthropic 当前不回放 reasoning，但失败轮与空消息同样不能进入请求。
	messages = projectHistoryMessages(messages, c.cfg)
	// 媒体预算：token 压缩管不住 base64 体积，超预算的历史图片降级成占位符。
	messages, err := projectMediaBudget(messages, DefaultRequestMediaBudgetBytes)
	if err != nil {
		return nil, err
	}
	var anthropicMsgs []anthropicMessage
	var systemText strings.Builder

	for _, m := range messages {
		if m.Role == types.RoleSystem {
			systemText.WriteString(m.Content.Text)
			systemText.WriteString("\n")
			continue
		}

		var blocks []anthropicContentBlock
		switch m.Role {
		case types.RoleUser:
			blocks = anthropicUserBlocks(m.Content)
			anthropicMsgs = append(anthropicMsgs, anthropicMessage{
				Role:    "user",
				Content: blocks,
			})

		case types.RoleAssistant:
			if m.Content.Text != "" {
				blocks = append(blocks, anthropicContentBlock{
					Type: "text",
					Text: m.Content.Text,
				})
			}
			for _, tc := range m.ToolCalls {
				var inputMap map[string]any
				_ = json.Unmarshal(tc.Input, &inputMap)
				blocks = append(blocks, anthropicContentBlock{
					Type:  "tool_use",
					ID:    tc.ID,
					Name:  tc.Name,
					Input: inputMap,
				})
			}
			anthropicMsgs = append(anthropicMsgs, anthropicMessage{
				Role:    "assistant",
				Content: blocks,
			})

		case types.RoleTool:
			blocks = append(blocks, anthropicContentBlock{
				Type:      "tool_result",
				ToolUseID: m.ToolCallID,
				Content:   m.Content.Text,
			})
			anthropicMsgs = append(anthropicMsgs, anthropicMessage{
				Role:    "user",
				Content: blocks,
			})
		}
	}

	var anthropicTools []anthropicToolDef
	for _, td := range toolDefs {
		anthropicTools = append(anthropicTools, anthropicToolDef{
			Name:        td.Name,
			Description: td.Description,
			InputSchema: toolParameters(td),
		})
	}

	maxTokens := c.cfg.MaxTokens
	if override, ok := types.MaxOutputTokensFromContext(ctx); ok && (maxTokens <= 0 || override < maxTokens) {
		maxTokens = override
	}
	if maxTokens <= 0 {
		maxTokens = 4096
	}

	var systemBlocks []anthropicSystemBlock
	if text := anthropicSystemText(messages); text != "" {
		// 单块而不是逐条 system 消息：断点只需落在整段末尾，
		// 拆成多块会白白消耗 4 个断点名额。
		systemBlocks = []anthropicSystemBlock{{Type: "text", Text: text}}
	}

	req := anthropicMessagesRequest{
		Model:     c.cfg.Model,
		Messages:  anthropicMsgs,
		System:    systemBlocks,
		Tools:     anthropicTools,
		MaxTokens: maxTokens,
		Stream:    true,
	}
	// 思考字段：自适应型号走 adaptive + output_config.effort，其余按预算换算。
	// 两者都不能表达时（模型没声明档位 / 档位不在列表内 / max_tokens 太小）不发该字段，
	// 退回模型默认行为（也避免被 API 以 budget_tokens < 1024 拒绝）。
	req.Thinking, req.OutputConfig = anthropicThinkingSpec(Config{
		Model:           c.cfg.Model,
		MaxTokens:       maxTokens,
		Protocol:        c.cfg.Protocol,
		ReasoningLevel:  c.cfg.ReasoningLevel,
		ReasoningLevels: c.cfg.ReasoningLevels,
		ReasoningMap:    c.cfg.ReasoningMap,
	})

	// 提示缓存断点：Anthropic 必须显式标记才会缓存（与 OpenAI 的自动缓存相反）。
	// 改造前一个断点都不打，直连时命中率为零，全靠中转网关帮忙。
	applyAnthropicCacheBreakpoints(&req)

	return marshalWithCustomBody(req, c.cfg, config.ProtocolAnthropic)
}

// anthropicThinkingSpec 决定本次请求要发的 thinking / output_config。
//
// 优先级：
//  1. 用户显式选了非默认映射时，一律按映射走（reasoningmap.go），
//     这样「thinking.budget」「thinking.adaptive」「thinking.toggle」可以手动指定，
//     不必依赖模型名猜测；
//  2. 否则按模型名判定：自适应型号 → adaptive + effort；其余 → enabled + budget。
//
// 返回 (nil, nil) 表示不发思考字段。
func anthropicThinkingSpec(cfg Config) (*anthropicThinking, *anthropicOutputConfig) {
	level := normalizeReasoningLevel(cfg.ReasoningLevel)
	declared := level != "" && reasoningLevelDeclared(level, cfg.ReasoningLevels)

	// 模型没声明档位：不猜能力，不发字段（与改造前的兜底语义一致）。
	if len(cfg.ReasoningLevels) == 0 {
		return nil, nil
	}

	// 显式映射优先，且四种 Anthropic 形态各自直接给出结果，不再回落到型号判定。
	// 早前这里的 budget 分支靠 fallthrough 落到下面的型号判定，导致「自适应型号 +
	// 显式选 budget」仍发 adaptive —— 用户的选择被静默吞掉。
	switch ParseReasoningMap(cfg.ReasoningMap) {
	case ReasoningMapThinkingAdaptive:
		thinking := &anthropicThinking{Type: "adaptive", Display: "summarized"}
		if declared && level != config.ReasoningNone {
			return thinking, &anthropicOutputConfig{Effort: level}
		}
		return thinking, nil
	case ReasoningMapThinkingToggle:
		if !declared {
			return nil, nil
		}
		if level == config.ReasoningNone {
			return &anthropicThinking{Type: "disabled"}, nil
		}
		return &anthropicThinking{Type: "enabled"}, nil
	case ReasoningMapThinkingBudget:
		if budget := anthropicThinkingBudget(cfg); budget > 0 {
			return &anthropicThinking{Type: "enabled", BudgetTokens: budget}, nil
		}
		return nil, nil
	case ReasoningMapNone:
		return nil, nil
	}

	// 自适应型号：adaptive + effort；显式 disabled 时按原版发 thinking.disabled。
	if anthropicAdaptiveModel(cfg.Model) {
		if declared && level == config.ReasoningNone {
			return &anthropicThinking{Type: "disabled"}, nil
		}
		thinking := &anthropicThinking{Type: "adaptive", Display: "summarized"}
		if !declared {
			return thinking, nil
		}
		return thinking, &anthropicOutputConfig{Effort: level}
	}

	// 旧模型：budget_tokens。
	if budget := anthropicThinkingBudget(Config{
		Model:           cfg.Model,
		MaxTokens:       cfg.MaxTokens,
		ReasoningLevel:  cfg.ReasoningLevel,
		ReasoningLevels: cfg.ReasoningLevels,
	}); budget > 0 {
		return &anthropicThinking{Type: "enabled", BudgetTokens: budget}, nil
	}
	return nil, nil
}

// anthropicUserBlocks 把统一内容块翻译成 Anthropic 的 content 数组。
// 纯文本保持单 text 块，兼容现有会话；图片转 base64 source，文本文件内联。
func anthropicUserBlocks(content types.ModelMessageContent) []anthropicContentBlock {
	if !content.HasBlocks() {
		return []anthropicContentBlock{{Type: "text", Text: content.Text}}
	}

	blocks := make([]anthropicContentBlock, 0, len(content.Blocks))
	for _, b := range content.Blocks {
		switch b.Type {
		case types.BlockText:
			if b.Text != "" {
				blocks = append(blocks, anthropicContentBlock{Type: "text", Text: b.Text})
			}
		case types.BlockImage:
			mediaType, data := splitDataURL(b.DataURL)
			if mediaType == "" {
				mediaType = b.MediaType
			}
			if data != "" && mediaType != "" {
				blocks = append(blocks, anthropicContentBlock{
					Type: "image",
					Source: &anthropicImageSource{
						Type:      "base64",
						MediaType: mediaType,
						Data:      data,
					},
				})
			} else if b.URI != "" {
				blocks = append(blocks, anthropicContentBlock{
					Type: "text",
					Text: fmt.Sprintf("[attached image: %s]", b.URI),
				})
			}
		case types.BlockFile:
			blocks = append(blocks, anthropicContentBlock{Type: "text", Text: renderAttachedFile(b)})
		}
	}
	if len(blocks) == 0 {
		return []anthropicContentBlock{{Type: "text", Text: content.Text}}
	}
	return blocks
}
