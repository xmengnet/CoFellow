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

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// OpenAI Responses API 客户端（gpt-5 系列的原生协议）。
//
// 与 Chat Completions 的三处硬差别，都是照着原版 ZCode 的 SDK 调用抄的
// （apps/zcode-cli/packages/adapters/tests/connectivity-probe-wire.test.ts）：
//  1. 路径是 {base}/responses（不是 /chat/completions）；
//  2. 输出上限字段叫 max_output_tokens（Chat 是 max_tokens，部分中转是 max_completion_tokens）；
//  3. 工具定义是扁平结构 {type,name,description,parameters}，工具结果是独立的
//     {type:"function_call_output", call_id, output} 条目，不再是 messages 里的一条。
//
// 流是 SSE，但事件名全部带 response. 前缀，且正文/思考/工具参数各走各的事件：
//
//	response.output_text.delta              → 正文
//	response.reasoning_summary_text.delta   → 思考摘要（用户能看到的思考流）
//	response.reasoning_text.delta           → 原始思考（部分供应商提供）
//	response.function_call_arguments.delta  → 工具参数分片
//	response.output_item.done               → 单个输出项收尾（补全 call id / 参数）
//	response.completed / incomplete / failed → 结束、usage、错误
//
// 旧实现连这个协议的路径都不存在，所以整文件是新增；骨架（postStream 重试、
// partial 返回、EmitTurnEvent 上报）与 openai.go 保持一致，便于两边同步修 bug。

// responsesClient OpenAI Responses API 客户端。
type responsesClient struct {
	cfg        Config
	httpClient *http.Client
	handler    *StreamHandler
}

// NewResponsesClient 创建 Responses 客户端。
func NewResponsesClient(cfg Config, handler *StreamHandler) *responsesClient {
	if strings.TrimSpace(cfg.BaseURL) == "" {
		cfg.BaseURL = "https://api.openai.com/v1"
	}
	cfg.BaseURL = strings.TrimSuffix(strings.TrimSpace(cfg.BaseURL), "/")

	return &responsesClient{
		cfg:        cfg,
		httpClient: newStreamHTTPClient(cfg.Timeout),
		handler:    handler,
	}
}

// responsesInputItem 是 input 数组里的一条。
//
// 用 any 承载 content：普通消息是内容块数组，工具输出/调用是各自的结构。
// 强类型化会让同一个字段有三种形态，反而更难读。
type responsesInputItem struct {
	Type    string `json:"type,omitempty"` // 空=普通消息；function_call_output 等
	Role    string `json:"role,omitempty"`
	Content any    `json:"content,omitempty"`
	CallID  string `json:"call_id,omitempty"`
	Output  string `json:"output,omitempty"`
	// function_call 回放用（历史 assistant 的工具调用）
	ID        string `json:"id,omitempty"`
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
}

// responsesContentPart 是消息内容里的一块。
type responsesContentPart struct {
	Type     string `json:"type"` // input_text | input_image | output_text
	Text     string `json:"text,omitempty"`
	ImageURL string `json:"image_url,omitempty"`
	Detail   string `json:"detail,omitempty"`
	// Annotations 是 output_text 上的引用（服务端联网工具的 url_citation）。
	Annotations []responsesAnnotation `json:"annotations,omitempty"`
}

// responsesAnnotation 一条引用角标。
//
// 兼容两种形态：Responses 把 url/title/区间放在顶层；Chat Completions 多包
// 一层 url_citation。同一个结构体两处复用，字段都按可选处理。
type responsesAnnotation struct {
	Type       string `json:"type"`
	URL        string `json:"url,omitempty"`
	Title      string `json:"title,omitempty"`
	StartIndex int    `json:"start_index,omitempty"`
	EndIndex   int    `json:"end_index,omitempty"`
	// Chat Completions 的嵌套形态。
	URLCitation *struct {
		URL        string `json:"url"`
		Title      string `json:"title"`
		StartIndex int    `json:"start_index"`
		EndIndex   int    `json:"end_index"`
	} `json:"url_citation,omitempty"`
}

// toCitation 归一化成 types.Citation；非引用类 annotation 返回 false。
func (a responsesAnnotation) toCitation() (types.Citation, bool) {
	if a.URLCitation != nil && a.URLCitation.URL != "" {
		return types.Citation{
			URL:   a.URLCitation.URL,
			Title: a.URLCitation.Title,
			Start: a.URLCitation.StartIndex,
			End:   a.URLCitation.EndIndex,
		}, true
	}
	if a.URL == "" || a.Type != "url_citation" {
		return types.Citation{}, false
	}
	return types.Citation{URL: a.URL, Title: a.Title, Start: a.StartIndex, End: a.EndIndex}, true
}

// responsesTool 是工具定义：扁平结构，没有 Chat 的 function 嵌套层。
type responsesTool struct {
	// Type 是 "function" 或宿主工具（如 "image_generation"）。
	Type string `json:"type"`
	// Name 只在 function 工具上出现；宿主工具没有名字，必须 omitempty。
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	Parameters  any    `json:"parameters,omitempty"`
}

type responsesReasoning struct {
	Effort string `json:"effort,omitempty"`
}

type responsesRequest struct {
	Model           string               `json:"model"`
	Input           []responsesInputItem `json:"input"`
	Tools           []responsesTool      `json:"tools,omitempty"`
	Stream          bool                 `json:"stream"`
	MaxOutputTokens *int                 `json:"max_output_tokens,omitempty"`
	Temperature     *float32             `json:"temperature,omitempty"`
	// Store 显式 false：不把对话留在服务端，避免多一轮隐私面与额外的数据管理责任。
	Store bool `json:"store"`
	// PromptCacheKey 把「同前缀」的请求归到同一条缓存线，提升自动缓存的命中率。
	// 按 system+tools 的指纹派生（见 responses_cache.go），空值时不发该字段。
	PromptCacheKey string `json:"prompt_cache_key,omitempty"`
}

// responsesStreamEvent 是 SSE 事件的松散映射。
//
// 不按事件类型拆成十几个结构体：字段名在各家实现里一致但事件种类多，
// 一个 union 结构按 Type 分支读更省代码，也不会因为新增一个不关心的事件就解析失败。
type responsesStreamEvent struct {
	Type string `json:"type"`

	// delta 类事件：文本增量。
	Delta string `json:"delta,omitempty"`
	// delta 类事件：思考摘要增量（部分实现用 summary_text）。
	SummaryText string `json:"summary_text,omitempty"`
	// Annotation 是 response.output_text.annotation.added 的载荷。
	Annotation *responsesAnnotation `json:"annotation,omitempty"`

	// output_index 标识同一个输出项，用于把参数分片聚合到正确的工具调用上。
	OutputIndex int    `json:"output_index,omitempty"`
	ItemID      string `json:"item_id,omitempty"`

	// output_item.done / completed 里会带完整 item。
	Item *responsesOutputItem `json:"item,omitempty"`

	// response.completed / incomplete / failed 的负载。
	Response *responsesResponsePayload `json:"response,omitempty"`

	// response.failed / error 事件的错误体。
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    any    `json:"code"`
	} `json:"error,omitempty"`
	Message string `json:"message,omitempty"`
}

// responsesOutputItem 是输出数组里的一项（message / reasoning / function_call）。
type responsesOutputItem struct {
	Type      string                 `json:"type"` // message | reasoning | function_call
	ID        string                 `json:"id,omitempty"`
	Role      string                 `json:"role,omitempty"`
	CallID    string                 `json:"call_id,omitempty"`
	Name      string                 `json:"name,omitempty"`
	Arguments string                 `json:"arguments,omitempty"`
	Content   []responsesContentPart `json:"content,omitempty"`
	Summary   []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"summary,omitempty"`
	// Status 是单项状态；incomplete 表示被截断。
	Status string `json:"status,omitempty"`
	// Result / OutputFormat 只用于 type=image_generation_call：
	// result 是裸 base64，output_format 是 png/jpeg/webp。
	Result       string `json:"result,omitempty"`
	OutputFormat string `json:"output_format,omitempty"`
	// 以下字段只用于 type=web_search_call（DeepSeek 服务端联网扩展）。
	// kind: search / deep_search / read_link / image_search / deep_image_search；
	// action 是本次调用的参数，sources/page 是结果，signature 用于多轮回传。
	Kind      string                 `json:"kind,omitempty"`
	Action    *responsesWebAction    `json:"action,omitempty"`
	Sources   []responsesWebSource   `json:"sources,omitempty"`
	Page      *responsesWebPage      `json:"page,omitempty"`
	Signature string                 `json:"signature,omitempty"`
	Error     *responsesWebCallError `json:"error,omitempty"`
}

// responsesWebAction 是 web_search_call 的参数。
type responsesWebAction struct {
	Type    string   `json:"type"` // search | open_page | find_in_page | read_link
	Queries []string `json:"queries,omitempty"`
	URL     string   `json:"url,omitempty"`
	Pattern string   `json:"pattern,omitempty"`
	// Sources 只在非流式响应里出现（流式在 action 外层的 sources 字段）。
	Sources []responsesWebSource `json:"sources,omitempty"`
}

// responsesWebSource 一条搜索来源。
type responsesWebSource struct {
	Type      string `json:"type,omitempty"`
	URL       string `json:"url"`
	Title     string `json:"title,omitempty"`
	Snippet   string `json:"snippet,omitempty"`
	SiteName  string `json:"site_name,omitempty"`
	Published string `json:"published_at,omitempty"`
}

// responsesWebPage 打开的页面。
type responsesWebPage struct {
	URL       string `json:"url"`
	Title     string `json:"title,omitempty"`
	Published string `json:"published_at,omitempty"`
}

// responsesWebCallError 失败的服务端调用。
type responsesWebCallError struct {
	Code string `json:"code,omitempty"`
}

// responsesResponsePayload 是 response.completed 等事件的主负载。
type responsesResponsePayload struct {
	ID     string                `json:"id,omitempty"`
	Status string                `json:"status,omitempty"`
	Output []responsesOutputItem `json:"output,omitempty"`
	Error  *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    any    `json:"code"`
	} `json:"error,omitempty"`
	IncompleteDetails *struct {
		Reason string `json:"reason"`
	} `json:"incomplete_details,omitempty"`
	Usage *struct {
		InputTokens        int `json:"input_tokens"`
		OutputTokens       int `json:"output_tokens"`
		TotalTokens        int `json:"total_tokens"`
		InputTokensDetails *struct {
			CachedTokens int `json:"cached_tokens"`
		} `json:"input_tokens_details"`
	} `json:"usage,omitempty"`
}

// Chat 发起一次 Responses 流式推理。
func (c *responsesClient) Chat(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	reqBody, err := c.buildRequestBody(ctx, messages, toolDefs)
	if err != nil {
		return nil, fmt.Errorf("failed to build responses request body: %w", err)
	}

	url := c.cfg.BaseURL + "/responses"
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
		httpReq.Header.Set("Accept", "text/event-stream")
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
		reasoningRepaired := false
		// provider 明确拒绝历史 reasoning（400）时，剥掉 reasoning 重试一次。
		if isReasoningRejectionError(err) {
			reasoningRepaired = true
			emitRetrying(ctx, "model", types.RetryingPayload{
				Kind:        "reasoning_repair",
				Attempt:     1,
				MaxAttempts: 1,
				Reason:      "reasoning_rejected",
			})
			if reqBody, err = c.buildRequestBody(ctx, stripReasoningForRetry(messages), toolDefs); err != nil {
				return nil, fmt.Errorf("failed to build responses request body without reasoning: %w", err)
			}
			resp, err = postStream(ctx, c.httpClient, "model", build)
		}
		// 笼统 400（网关把上游故障包成无字段名的 400）原样再试一次。
		// 与 openai.go 同一套判定：改名重发对 Responses 同样成立，因为请求体没有
		// 需要裁剪的可选字段——对方的 400 只可能是瞬时故障或真实参数错误。
		var apiErr *APIError
		if err != nil && !reasoningRepaired && errors.As(err, &apiErr) && retryableBadRequest(apiErr) {
			resp, err = postStream(ctx, c.httpClient, "model", build)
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
	finishReason := ""
	// 工具调用按 output_index 聚合：参数是分片下发的，只有 done 事件才带完整
	// call_id 与 arguments。用 map 而不是切片，因为分片可能乱序到达。
	toolCalls := make(map[int]*toolCallAccumulator)
	// 从 completed 事件的 output 里回填的工具调用（部分中转不发 output_item.done）。
	finalItems := make(map[string]types.ModelToolCall)
	// image_generation_call 的结果是裸 base64；按 data URL 去重后汇总。
	var finalImages []types.ContentBlock
	imageSeen := make(map[string]bool)
	// 正文引用角标：流式走 annotation.added，completed 里再回填一次；
	// 两处都收并按 (url,start,end) 去重，避免同一角标重复出现。
	var citations []types.Citation
	citationSeen := make(map[string]bool)
	addCitation := func(c types.Citation) {
		key := fmt.Sprintf("%s|%d|%d", c.URL, c.Start, c.End)
		if c.URL == "" || citationSeen[key] {
			return
		}
		citationSeen[key] = true
		citations = append(citations, c)
	}
	collectCitations := func(items []responsesOutputItem) {
		for _, item := range items {
			if item.Type != "message" {
				continue
			}
			for _, part := range item.Content {
				for _, ann := range part.Annotations {
					if c, ok := ann.toCitation(); ok {
						addCitation(c)
					}
				}
			}
		}
	}
	// 服务端联网调用：按 id 去重（done 与 completed 可能各来一次）。
	var webCalls []types.ModelToolCall
	webCallSeen := make(map[string]bool)
	collectWebSearchItems := func(items []responsesOutputItem) {
		for _, item := range items {
			if item.Type != "web_search_call" {
				continue
			}
			call := responsesWebSearchCall(item)
			if webCallSeen[call.ID] {
				continue
			}
			webCallSeen[call.ID] = true
			webCalls = append(webCalls, call)
		}
	}
	collectImageItems := func(items []responsesOutputItem) {
		for _, item := range items {
			if item.Type != "image_generation_call" || strings.TrimSpace(item.Result) == "" {
				continue
			}
			mime := strings.TrimSpace(item.OutputFormat)
			if mime == "" {
				mime = "png"
			}
			url := "data:image/" + mime + ";base64," + item.Result
			if imageSeen[url] {
				continue
			}
			imageSeen[url] = true
			finalImages = append(finalImages, types.ContentBlock{
				Type:      types.BlockImage,
				MediaType: "image/" + mime,
				DataURL:   url,
				Name:      fmt.Sprintf("generated-%d.%s", len(finalImages)+1, mime),
			})
		}
	}

	// partial 把已收到的半轮结果与错误一起返回：异常中止时不能丢已生成的正文。
	partial := func() *loop.ModelStepResponse {
		if finalText.Len() == 0 && finalReasoning.Len() == 0 && len(toolCalls) == 0 && len(finalItems) == 0 &&
			len(finalImages) == 0 && len(webCalls) == 0 {
			return nil
		}
		respPayload := &loop.ModelStepResponse{
			Reasoning:    finalReasoning.String(),
			Text:         finalText.String(),
			ToolCalls:    append(responsesToolCalls(toolCalls, finalItems), webCalls...),
			Images:       finalImages,
			Citations:    citations,
			FinishReason: finishReason,
		}
		if !usage.IsZero() {
			respPayload.Usage = &usage
		}
		return respPayload
	}

	for {
		line, readErr := reader.ReadString('\n')
		if readErr == nil {
			watchdog.touch()
		}
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			if idleErr := classifyStreamReadError(readErr, watchdog); idleErr != readErr {
				return partial(), idleErr
			}
			return partial(), &NetworkError{Provider: "model", Op: "read stream", Err: readErr}
		}

		line = strings.TrimSpace(line)
		if line == "" || !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}

		var ev responsesStreamEvent
		if err := json.Unmarshal([]byte(payload), &ev); err != nil {
			continue
		}

		switch ev.Type {
		case "response.output_text.delta":
			if ev.Delta != "" {
				if err := observeTextDelta(ctx, ev.Delta); err != nil {
					return nil, err
				}
				finalText.WriteString(ev.Delta)
				c.handler.emitText(ctx, ev.Delta)
			}

		case "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
			chunk := ev.Delta
			if chunk == "" {
				chunk = ev.SummaryText
			}
			if chunk != "" {
				if err := observeReasoningDelta(ctx, chunk); err != nil {
					return nil, err
				}
				finalReasoning.WriteString(chunk)
				c.handler.emitReasoning(ctx, chunk)
			}

		case "response.output_text.annotation.added":
			if ev.Annotation != nil {
				if c, ok := ev.Annotation.toCitation(); ok {
					addCitation(c)
				}
			}

		case "response.function_call_arguments.delta":
			// 参数分片只做重复检测：累加仍由 output_item.done / completed 的
			// 完整参数回填（现有实现），避免同一段参数在窗口里写两遍。
			if ev.Delta != "" {
				if err := observeToolInputDelta(ctx, toolIndexKey(ev.OutputIndex), ev.Delta); err != nil {
					return nil, err
				}
			}
			c.accToolCall(toolCalls, ev.OutputIndex)

		case "response.function_call_arguments.done":
			acc := c.accToolCall(toolCalls, ev.OutputIndex)
			if ev.ItemID != "" && acc.id == "" {
				acc.id = ev.ItemID
			}

		case "response.output_item.added", "response.output_item.done":
			if ev.Item != nil {
				if ev.Item.Type == "function_call" {
					acc := c.accToolCall(toolCalls, ev.OutputIndex)
					if ev.Item.CallID != "" {
						acc.id = ev.Item.CallID
					}
					if ev.Item.Name != "" {
						acc.name = ev.Item.Name
					}
					if ev.Item.Arguments != "" && acc.arguments.Len() == 0 {
						acc.arguments.WriteString(ev.Item.Arguments)
					}
					if ev.Item.Status == "incomplete" {
						finishReason = "length"
					}
				}
				// image_generation_call 的 result 通常只在 done/completed 里完整出现。
				collectImageItems([]responsesOutputItem{*ev.Item})
				// web_search_call 只在 done 事件里带完整 action/sources/page；
				// added 事件只有 type 与 id，跳过避免产生空卡片。
				if ev.Item.Type == "web_search_call" && ev.Type == "response.output_item.done" {
					collectWebSearchItems([]responsesOutputItem{*ev.Item})
				}
			}

		case "response.completed", "response.incomplete":
			if ev.Response != nil {
				c.applyFinalResponse(ev.Response, &usage, finalItems, &finishReason)
				collectImageItems(ev.Response.Output)
				collectWebSearchItems(ev.Response.Output)
				collectCitations(ev.Response.Output)
			}

		case "response.failed", "error":
			// 200 的 SSE 里报错必须立刻终止：继续读完只会得到空响应，
			// 上层会把「没有正文」误判成成功。流内 error 默认不可恢复，
			// 只有明确的限流/过载/超时才会被标成可重试。
			code, typ, message := responsesStreamErrorFields(ev)
			return partial(), newProviderStreamError("model", code, typ, message)
		}
	}

	finalToolCalls := append(responsesToolCalls(toolCalls, finalItems), webCalls...)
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

// accToolCall 取（或创建）某个 output_index 的累加器。
func (c *responsesClient) accToolCall(m map[int]*toolCallAccumulator, index int) *toolCallAccumulator {
	acc, ok := m[index]
	if !ok {
		acc = &toolCallAccumulator{}
		m[index] = acc
	}
	return acc
}

// applyFinalResponse 把 completed/incomplete 事件的完整输出与 usage 落进结果。
func (c *responsesClient) applyFinalResponse(
	resp *responsesResponsePayload,
	usage *types.TokenUsage,
	finalItems map[string]types.ModelToolCall,
	finishReason *string,
) {
	if resp.Usage != nil {
		*usage = types.TokenUsage{
			PromptTokens:     resp.Usage.InputTokens,
			CompletionTokens: resp.Usage.OutputTokens,
			TotalTokens:      resp.Usage.TotalTokens,
		}
		if resp.Usage.InputTokensDetails != nil && resp.Usage.InputTokensDetails.CachedTokens > 0 {
			usage.CachedTokens = resp.Usage.InputTokensDetails.CachedTokens
		}
		*usage = usage.Normalize()
	}

	if resp.IncompleteDetails != nil && resp.IncompleteDetails.Reason != "" {
		*finishReason = resp.IncompleteDetails.Reason
	} else if resp.Status != "" && resp.Status != "completed" {
		*finishReason = resp.Status
	}

	for _, item := range resp.Output {
		if item.Type != "function_call" {
			continue
		}
		call := types.ModelToolCall{
			ID:    item.CallID,
			Name:  item.Name,
			Input: json.RawMessage(item.Arguments),
		}
		if call.ID == "" {
			call.ID = item.ID
		}
		if !json.Valid(call.Input) {
			// 参数不是合法 JSON 时给空对象：上层按空参数执行会报缺失字段，
			// 比让整个工具调用因为解析失败而消失要好定位。
			call.Input = json.RawMessage("{}")
		}
		if call.ID != "" {
			finalItems[call.ID] = call
		}
	}
}

// responsesToolCalls 合并「流式累加」与「completed 回填」两份结果。
//
// 优先级：累加器里有 call_id 的用累加器（分片拼接最完整）；
// 只出现在 completed.output 里的补进来（部分中转不发 output_item.done）。
func responsesToolCalls(acc map[int]*toolCallAccumulator, final map[string]types.ModelToolCall) []types.ModelToolCall {
	out := make([]types.ModelToolCall, 0, len(acc)+len(final))
	seen := make(map[string]bool, len(acc)+len(final))

	indices := make([]int, 0, len(acc))
	for idx := range acc {
		indices = append(indices, idx)
	}
	sort.Ints(indices)

	for _, idx := range indices {
		a := acc[idx]
		if a.name == "" {
			continue
		}
		id := a.id
		if id == "" {
			id = fmt.Sprintf("call_%d", idx)
		}
		raw := strings.TrimSpace(a.arguments.String())
		if raw == "" {
			raw = "{}"
		}
		if !json.Valid([]byte(raw)) {
			raw = "{}"
		}
		seen[id] = true
		out = append(out, types.ModelToolCall{
			ID:    id,
			Name:  a.name,
			Input: json.RawMessage(raw),
		})
	}

	ids := make([]string, 0, len(final))
	for id := range final {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if seen[id] {
			continue
		}
		out = append(out, final[id])
	}
	return out
}

// buildRequestBody 构造 /responses 请求体。
func (c *responsesClient) buildRequestBody(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) ([]byte, error) {
	cfg := c.cfg
	// 请求投影：失败轮/空推理/跨轮/跨模型的历史 reasoning 在这里被剥掉。
	messages = projectHistoryMessages(messages, cfg)
	// 媒体预算：token 压缩管不住 base64 体积，超预算的历史图片降级成占位符。
	messages, err := projectMediaBudget(messages, DefaultRequestMediaBudgetBytes)
	if err != nil {
		return nil, err
	}
	items := make([]responsesInputItem, 0, len(messages))
	// 服务端内置工具（web_search_call 等）由上游执行，客户端没有对应的
	// function 定义；把它们的调用与结果回放成 function_call/function_call_output
	// 会被上游以「未知函数」拒绝，因此整条链一起跳过。
	providerExecuted := providerExecutedCallIDs(messages)

	// system 文本单独收集一份，只用于派生 prompt_cache_key
	// （Responses 没有独立 system 字段，它也是 input 里的项）。
	var systemText strings.Builder
	var toolNames []string

	for _, m := range messages {
		switch m.Role {
		case types.RoleSystem:
			// Responses 没有独立的 system 字段：system 就是 input 里的第一条消息。
			if t := strings.TrimSpace(m.Content.Text); t != "" {
				if systemText.Len() > 0 {
					systemText.WriteString("\n\n")
				}
				systemText.WriteString(t)
			}
			// 启用服务端联网时补一段能力说明：本地搜索工具已被摘掉，
			// 不说明的话模型会以为没有联网能力（或改用 read/bash 抓网页）。
			content := responsesMessageContent(m.Content)
			if hint := ServerSearchInstruction(cfg.BuiltinTools); hint != "" {
				text := strings.TrimSpace(m.Content.Text)
				if text == "" {
					content = hint
				} else {
					content = text + "\n\n" + hint
				}
			}
			items = append(items, responsesInputItem{
				Role:    "system",
				Content: content,
			})

		case types.RoleAssistant:
			// 正文：只有非空时才发，避免出现空 content 的 assistant 项。
			if strings.TrimSpace(m.Content.Text) != "" || m.Content.HasBlocks() {
				items = append(items, responsesInputItem{
					Role:    "assistant",
					Content: responsesMessageContent(m.Content),
				})
			}
			// 历史工具调用：回放成 function_call 项，否则下一轮模型看不到自己调过什么。
			for _, tc := range m.ToolCalls {
				if isProviderExecutedCall(tc) {
					continue
				}
				items = append(items, responsesInputItem{
					Type:      "function_call",
					CallID:    tc.ID,
					Name:      tc.Name,
					Arguments: string(tc.Input),
				})
			}

		case types.RoleTool:
			if providerExecuted[m.ToolCallID] {
				continue
			}
			// 工具结果是独立的顶层项，不是 user 消息里的 content 块。
			items = append(items, responsesInputItem{
				Type:   "function_call_output",
				CallID: m.ToolCallID,
				Output: m.Content.Text,
			})

		default: // user
			items = append(items, responsesInputItem{
				Role:    "user",
				Content: responsesMessageContent(m.Content),
			})
		}
	}

	// 启用了服务端联网时摘掉本地搜索工具：两者并存会重复检索、双份计费，
	// 界面上还会同时出现两套结果卡片。
	toolDefs, _ = FilterLocalSearchTools(toolDefs, cfg.BuiltinTools)

	tools := make([]responsesTool, 0, len(toolDefs))
	toolNames = make([]string, 0, len(toolDefs))
	for _, t := range toolDefs {
		tools = append(tools, responsesTool{
			Type:        "function",
			Name:        t.Name,
			Description: t.Description,
			Parameters:  toolParameters(t),
		})
		toolNames = append(toolNames, t.Name)
	}
	// 用户勾选的服务端内置工具：只有 type，没有 name/parameters。
	// image_generation 由能力自动追加（见下），避免用户重复勾选时出现两份。
	hasImageGeneration := false
	// 名字按方言解析：官方端点用规范名，中转用短别名（见 config.ResolveBuiltinToolWire）。
	for _, spec := range builtinToolSpecs(cfg.BuiltinTools, cfg.BuiltinToolDialect, cfg.BaseURL) {
		if spec.Type == "image_generation" {
			hasImageGeneration = true
		}
		tools = append(tools, responsesTool{Type: spec.Type})
		toolNames = append(toolNames, spec.Type)
	}

	// Responses 的出图是宿主工具而不是函数：模型声明了图片输出能力时补上，
	// 让它在需要时直接调用；不支持该工具的模型不会拿到这个字段。
	if cfg.SupportsImageOutput && !hasImageGeneration {
		tools = append(tools, responsesTool{Type: "image_generation"})
		toolNames = append(toolNames, "image_generation")
	}

	maxTokens := cfg.MaxTokens
	if override, ok := types.MaxOutputTokensFromContext(ctx); ok && (maxTokens <= 0 || override < maxTokens) {
		maxTokens = override
	}
	if maxTokens > 0 {
		// Responses 不接受小于 16 的输出上限（pi 的 openai-responses.ts 记录过同一限制）。
		const minOutput = 16
		if maxTokens < minOutput {
			maxTokens = minOutput
		}
	}

	req := responsesRequest{
		Model:           cfg.Model,
		Input:           items,
		Tools:           tools,
		Stream:          true,
		MaxOutputTokens: nilIfZero(maxTokens),
		Temperature:     nilIfZeroFloat(cfg.Temperature),
		Store:           false,
		// prompt_cache_key 让服务端把「同前缀」的请求归到同一条缓存线。
		// 按前缀指纹派生而不是会话 ID，见 responses_cache.go。
		PromptCacheKey: responsesPromptCacheKey(systemText.String(), toolNames),
	}

	raw, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	applyReasoningMap(body, cfg)
	return finalizeBody(body, cfg, config.ProtocolResponses)
}

// responsesMessageContent 把统一内容块翻译成 Responses 的内容数组。
// 纯文本保持字符串（官方接受字符串简写）；带图片/文件时用数组。
func responsesMessageContent(c types.ModelMessageContent) any {
	if !c.HasBlocks() {
		return c.Text
	}

	parts := make([]responsesContentPart, 0, len(c.Blocks))
	for _, b := range c.Blocks {
		switch b.Type {
		case types.BlockText:
			if b.Text != "" {
				parts = append(parts, responsesContentPart{Type: "input_text", Text: b.Text})
			}
		case types.BlockImage:
			url := strings.TrimSpace(b.DataURL)
			if url == "" {
				url = strings.TrimSpace(b.URI)
			}
			if url != "" {
				parts = append(parts, responsesContentPart{
					Type:     "input_image",
					ImageURL: url,
					Detail:   b.Detail,
				})
			}
		case types.BlockFile:
			parts = append(parts, responsesContentPart{Type: "input_text", Text: renderAttachedFile(b)})
		}
	}
	if len(parts) == 0 {
		return c.Text
	}
	return parts
}

// responsesStreamErrorFields 把事件里的错误信息拆成结构化字段。
// message/type/code 可能出现在事件顶层、ev.Error 或 ev.Response.Error，
// 按同一优先级取第一个非空值。
func responsesStreamErrorFields(ev responsesStreamEvent) (code, typ, message string) {
	message = strings.TrimSpace(ev.Message)
	if ev.Error != nil {
		if message == "" {
			message = strings.TrimSpace(ev.Error.Message)
		}
		typ = ev.Error.Type
		code = providerCodeString(ev.Error.Code)
	}
	if ev.Response != nil && ev.Response.Error != nil {
		if message == "" {
			message = strings.TrimSpace(ev.Response.Error.Message)
		}
		if typ == "" {
			typ = ev.Response.Error.Type
		}
		if code == "" {
			code = providerCodeString(ev.Response.Error.Code)
		}
	}
	if message == "" {
		message = "responses stream returned an error"
	}
	return code, typ, message
}

// nilIfZero / nilIfZeroFloat 让可选字段在零值时从请求体里消失（omitempty 语义）。
//
// 指针字段不能用 omitempty 表达「0 就是不填」：0 是合法值（temperature 0 表示确定性输出），
// 但 Responses 里温度也不接受 0 以外的省略组合，因此仍按「未配置=不发」处理。
func nilIfZero(v int) *int {
	if v <= 0 {
		return nil
	}
	return &v
}

func nilIfZeroFloat(v float32) *float32 {
	if v <= 0 {
		return nil
	}
	return &v
}
