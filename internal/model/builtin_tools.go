package model

import (
	"encoding/json"
	"fmt"
	"strings"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// 本文件处理「服务端内置工具」在客户端侧的记账：
//
// 上游执行搜索/开页/出图，客户端不执行任何工具，但必须把结果落成一条
// 工具调用，才能复用现有的卡片渲染、历史快照与用量统计。
//
// 关键约定：这类调用一律带 ProviderExecuted=true。
//   - 请求回放时跳过（上游没有对应的 function 定义，回放会被拒）；
//   - StablePrefix / fork 检查把它当作已闭合，不会卡住前缀；
//   - 循环层跳过权限检查与调度器，直接按「已结算」处理。

// providerExecutedCallIDs 收集历史里 Provider 端已执行调用的 ID。
//
// 工具结果消息需要按这个集合跳过：只跳过 assistant 的 function_call 而把
// 结果留在请求里，会出现没有调用方的孤儿 function_call_output。
func providerExecutedCallIDs(messages []types.ModelMessage) map[string]bool {
	var out map[string]bool
	for _, m := range messages {
		if m.Role != types.RoleAssistant {
			continue
		}
		for _, call := range m.ToolCalls {
			if !isProviderExecutedCall(call) {
				continue
			}
			if out == nil {
				out = make(map[string]bool)
			}
			out[call.ID] = true
		}
	}
	return out
}

// isProviderExecutedCall 判断调用是否已由 Provider 端执行。
func isProviderExecutedCall(call types.ModelToolCall) bool {
	return call.ProviderExecuted != nil && *call.ProviderExecuted
}

// providerExecutedFlag 返回一个指向 true 的独立指针（每次新分配，
// 避免多处调用共享同一地址后被意外改写）。
func providerExecutedFlag() *bool {
	flag := true
	return &flag
}

// builtinSearchToolName 把服务端调用翻成卡片能识别的工具名。
//
// 读链接与开页归到 web_fetch（抓取卡片），其余归到 web_search（搜索卡片）。
func builtinSearchToolName(kind, actionType string) string {
	switch actionType {
	case "read_link", "open_page", "find_in_page":
		return "web_fetch"
	}
	switch kind {
	case "read_link", "image_search", "deep_image_search":
		if kind == "read_link" {
			return "web_fetch"
		}
	}
	return "web_search"
}

// builtinSearchInput 构造工具卡片的输入 JSON。
//
// 保留 action/sources/page 原样：卡片与排障都要看原始结构，
// 提前压扁成展示字段会让「为什么没搜到」无从查起。
func builtinSearchInput(call builtinSearchCall) json.RawMessage {
	payload := map[string]any{
		"kind":   call.kind,
		"action": call.action,
	}
	if len(call.sources) > 0 {
		payload["sources"] = call.sources
	}
	if call.page != nil {
		payload["page"] = call.page
	}
	if call.errCode != "" {
		payload["error"] = map[string]string{"code": call.errCode}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return json.RawMessage("{}")
	}
	return raw
}

// builtinSearchCall 是一次服务端调用的中间表示，供两种协议共用。
type builtinSearchCall struct {
	id      string
	kind    string
	action  map[string]any
	sources []tools.WebSearchResult
	page    map[string]string
	errCode string
	queries []string
	readURL string
}

// builtinSearchOutput 生成与本地 WebSearch 完全一致的文本契约。
//
// 一致性是刻意的：UI 的搜索卡片只认这一种文本，两种来源用同一种格式，
// 卡片渲染与「引用来源」的展示才能零改动复用。
func builtinSearchOutput(call builtinSearchCall) string {
	switch {
	case len(call.sources) > 0:
		query := strings.Join(call.queries, " / ")
		if query == "" {
			query = call.readURL
		}
		return tools.FormatWebSearchResults(query, call.sources, "DeepSeek Search")
	case call.page != nil:
		title := call.page["title"]
		if title == "" {
			title = call.page["url"]
		}
		return fmt.Sprintf("Fetched page: %s\n\nURL: %s", title, call.page["url"])
	case call.errCode != "":
		return fmt.Sprintf("Server-side tool failed: %s", call.errCode)
	default:
		if call.readURL != "" {
			return fmt.Sprintf("Opened page: %s", call.readURL)
		}
		return "Server-side tool completed."
	}
}

// builtinSearchToolCall 把中间表示落成一条 ProviderExecuted 的工具调用。
func builtinSearchToolCall(call builtinSearchCall) types.ModelToolCall {
	id := call.id
	if id == "" {
		id = "srvtoolu_" + call.kind
	}
	return types.ModelToolCall{
		ID:               id,
		Name:             builtinSearchToolName(call.kind, actionTypeOf(call.action)),
		Input:            builtinSearchInput(call),
		ProviderExecuted: providerExecutedFlag(),
		// 结果文本随调用一起带出：客户端不执行，但转录与卡片需要它。
		ProviderOutput: builtinSearchOutput(call),
	}
}

func actionTypeOf(action map[string]any) string {
	if action == nil {
		return ""
	}
	if v, ok := action["type"].(string); ok {
		return v
	}
	return ""
}

// responsesWebSearchCall 把一条 Responses 的 web_search_call 转成工具调用。
//
// 兼容两处来源：流式的 output_item（sources/page 在顶层）与非流式的
// action 内嵌 sources（DeepSeek 的 action.sources 只在非流式出现）。
func responsesWebSearchCall(item responsesOutputItem) types.ModelToolCall {
	call := builtinSearchCall{
		id:      item.ID,
		kind:    item.Kind,
		page:    map[string]string{},
		errCode: "",
	}
	if item.Action != nil {
		call.action = map[string]any{
			"type":    item.Action.Type,
			"queries": item.Action.Queries,
			"url":     item.Action.URL,
			"pattern": item.Action.Pattern,
		}
		call.queries = item.Action.Queries
		call.readURL = item.Action.URL
		for _, src := range item.Action.Sources {
			call.sources = append(call.sources, responsesWebSourceResult(src))
		}
	}
	for _, src := range item.Sources {
		call.sources = append(call.sources, responsesWebSourceResult(src))
	}
	if item.Page != nil {
		call.page = map[string]string{
			"url":          item.Page.URL,
			"title":        item.Page.Title,
			"published_at": item.Page.Published,
		}
	}
	if item.Error != nil {
		call.errCode = item.Error.Code
	}
	return builtinSearchToolCall(call)
}

func responsesWebSourceResult(src responsesWebSource) tools.WebSearchResult {
	return tools.WebSearchResult{
		Title:    src.Title,
		URL:      src.URL,
		Snippet:  src.Snippet,
		SiteName: src.SiteName,
		Date:     src.Published,
	}
}

// chatServerToolCall 是 Chat Completions 的 message.server_tool_calls 条目。
//
// 形态与 Responses 的 web_search_call 不同：按「步骤」分组，每一步带自己的
// reasoning_content 与 calls 数组。这里只取调用本身，思考文本已经在
// reasoning_content 主通道里流过。
type chatServerToolCall struct {
	Index     int                    `json:"index"`
	ID        string                 `json:"id"`
	Type      string                 `json:"type"`
	Kind      string                 `json:"kind"`
	Status    string                 `json:"status"`
	Action    *responsesWebAction    `json:"action"`
	Sources   []responsesWebSource   `json:"sources"`
	Page      *responsesWebPage      `json:"page"`
	Signature string                 `json:"signature"`
	Error     *responsesWebCallError `json:"error"`
}

// chatServerToolCallToModel 把 Chat 的服务端调用转成统一的工具调用。
func chatServerToolCallToModel(raw chatServerToolCall) types.ModelToolCall {
	call := builtinSearchCall{
		id:   raw.ID,
		kind: raw.Kind,
		page: map[string]string{},
	}
	if raw.Action != nil {
		call.action = map[string]any{
			"type":    raw.Action.Type,
			"queries": raw.Action.Queries,
			"url":     raw.Action.URL,
			"pattern": raw.Action.Pattern,
		}
		call.queries = raw.Action.Queries
		call.readURL = raw.Action.URL
		for _, src := range raw.Action.Sources {
			call.sources = append(call.sources, responsesWebSourceResult(src))
		}
	}
	for _, src := range raw.Sources {
		call.sources = append(call.sources, responsesWebSourceResult(src))
	}
	if raw.Page != nil {
		call.page = map[string]string{
			"url":          raw.Page.URL,
			"title":        raw.Page.Title,
			"published_at": raw.Page.Published,
		}
	}
	if raw.Error != nil {
		call.errCode = raw.Error.Code
	}
	return builtinSearchToolCall(call)
}

// mergeChatServerToolCall 把后到的事件字段补进已有条目。
//
// 只补空值，不覆盖已有值：call_completed 的 status 是最终状态，
// 而 action/kind 只在 call_started 里出现，反过来不成立。
func mergeChatServerToolCall(dst *chatServerToolCall, src chatServerToolCall) {
	if dst.Kind == "" {
		dst.Kind = src.Kind
	}
	if dst.Action == nil && src.Action != nil {
		dst.Action = src.Action
	}
	if len(dst.Sources) == 0 && len(src.Sources) > 0 {
		dst.Sources = src.Sources
	}
	if dst.Page == nil && src.Page != nil {
		dst.Page = src.Page
	}
	if dst.Signature == "" {
		dst.Signature = src.Signature
	}
	if dst.Error == nil && src.Error != nil {
		dst.Error = src.Error
	}
	if src.Status != "" {
		dst.Status = src.Status
	}
}

// ServerSearchInstruction 返回启用服务端联网时追加到系统提示的说明。
//
// 为什么必须追加：启用服务端搜索后本地 WebSearch / web_fetch 会被摘掉，
// 若提示词仍按「用 WebSearch 工具」写，模型会退而用 read/bash 去抓网页
// （实测确实会），或者干脆声称自己没有联网能力。这段说明把能力边界讲清楚，
// 让模型知道「直接发起搜索」就是正确路径。
func ServerSearchInstruction(builtinTools []string) string {
	search, fetch := serverSearchCoverage(builtinTools)
	if !search && !fetch {
		return ""
	}
	var lines []string
	lines = append(lines, "## 服务端联网")
	if search && fetch {
		lines = append(lines, "本模型已启用服务端联网工具（搜索与链接读取）：需要联网时直接回答或发起搜索，由上游服务端执行并返回带引用的结果。")
	} else if search {
		lines = append(lines, "本模型已启用服务端联网搜索：需要联网时直接回答或发起搜索，由上游服务端执行并返回带引用的结果。")
	} else {
		lines = append(lines, "本模型已启用服务端链接读取：用户给出链接时，上游会自行打开页面并读入上下文。")
	}
	// 能力边界按**实际覆盖情况**生成，不能一律写「本地没有 WebSearch」：
	// 只开 deepseek_read_url 时本地 WebSearch 仍保留，写错会让模型放弃
	// 一个它其实拥有的工具。
	switch {
	case search && fetch:
		lines = append(lines, "本地没有 WebSearch / web_fetch 工具，也不要用 read、bash 或 curl 去抓取网页；没有搜到结果时如实说明，不要编造来源。")
	case search:
		lines = append(lines, "本地 WebSearch 已由服务端搜索取代，请直接发起搜索；不要用 read、bash 或 curl 去抓取网页。需要打开具体链接时可使用本地 web_fetch。没有搜到结果时如实说明，不要编造来源。")
	default: // 仅覆盖链接读取
		lines = append(lines, "本地 web_fetch 已由服务端链接读取取代，用户给出链接时上游会自行打开；本地 WebSearch 仍然可用，需要检索时照常调用它。")
	}
	// 技能与能力的矛盾必须显式说明：`web-search` 技能描述的是本地 WebSearch
	// 的参数与来源链，在服务端搜索接管后已不适用，本清单里也不再列出它。
	if search {
		lines = append(lines, "`web-search` 技能描述的是本地 WebSearch 的用法，本模型不适用，无需加载。")
	}
	return strings.Join(lines, "\n")
}
