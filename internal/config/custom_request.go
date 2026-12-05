package config

import (
	"encoding/json"
	"strings"
)

// CustomHeader 一条用户自定义请求头。
//
// 只做「追加/覆盖」，不做删除：想让某个内置头失效（例如去掉 Authorization），
// 把它设为空值是明确的用户意图，请求层会跳过空值而不是发一个空头。
type CustomHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// CustomBody 一条用户自定义请求体字段。
//
// Value 用 json.RawMessage 原样保留用户输入：任何规范化都会让「用户看到什么」
// 与「实际发出去什么」不一致，排查请求体问题时反而更难。
type CustomBody struct {
	Key   string          `json:"key"`
	Value json.RawMessage `json:"value"`
}

// ValidCustomHeaders 过滤掉名字为空或值里带换行的条目。
//
// 换行必须拒绝：net/http 会把它当成非法头直接让请求失败，且这类值通常是
// 从别处粘进来的多行文本，就地丢弃比让整轮请求 400 更友好。
func ValidCustomHeaders(headers []CustomHeader) []CustomHeader {
	if len(headers) == 0 {
		return nil
	}
	out := make([]CustomHeader, 0, len(headers))
	for _, h := range headers {
		name := strings.TrimSpace(h.Name)
		value := strings.TrimSpace(h.Value)
		if name == "" || value == "" || strings.ContainsAny(name, " \t\r\n:") || strings.ContainsAny(value, "\r\n") {
			continue
		}
		out = append(out, CustomHeader{Name: name, Value: value})
	}
	return out
}

// ValidCustomBody 过滤掉空 key 与非法 JSON 值。
//
// 非法 JSON 在保存时已经由 UI 拦一次；这里再拦一次是为了让手改 config.json
// 的用户不至于把整轮请求变成 400——坏条目单独丢弃，其余条目照常生效。
func ValidCustomBody(items []CustomBody) []CustomBody {
	if len(items) == 0 {
		return nil
	}
	out := make([]CustomBody, 0, len(items))
	for _, item := range items {
		key := strings.TrimSpace(item.Key)
		if key == "" {
			continue
		}
		value := item.Value
		if len(strings.TrimSpace(string(value))) == 0 {
			continue
		}
		if !json.Valid(value) {
			continue
		}
		out = append(out, CustomBody{Key: key, Value: value})
	}
	return out
}

// customBodyProtectedKeys 按协议列出禁止自定义 body 覆盖的顶层键。
//
// stream 必须禁：设成 false 会让 SSE 解析器拿不到任何事件；
// model 必须禁：改了会让用量统计与缓存键错位；
// 消息体必须禁：覆盖后历史消息与工具调用闭合关系会断，模型侧直接 400。
var customBodyProtectedKeys = map[string][]string{
	ProtocolOpenAI: {
		"model", "messages", "stream", "stream_options",
	},
	ProtocolResponses: {
		"model", "input", "stream", "store",
	},
	ProtocolAnthropic: {
		"model", "messages", "stream", "system",
	},
}

// IsProtectedCustomBodyKey 报告某协议下该顶层键是否禁止覆盖。
func IsProtectedCustomBodyKey(protocol, key string) bool {
	protocol = NormalizeProtocol(protocol)
	for _, protected := range customBodyProtectedKeys[protocol] {
		if strings.EqualFold(protected, key) {
			return true
		}
	}
	return false
}

// ProtectedCustomBodyKeys 返回某协议下全部保护键，供 UI 提示使用。
func ProtectedCustomBodyKeys(protocol string) []string {
	protocol = NormalizeProtocol(protocol)
	return append([]string(nil), customBodyProtectedKeys[protocol]...)
}

// BuiltinToolSpec 一个服务端内置工具的候选定义。
//
// 这些工具由上游在服务端执行（搜索、抓取、出图），客户端只负责声明和展示结果，
// 因此它们的「可用性」取决于模型与协议，而不是本地注册表。
type BuiltinToolSpec struct {
	// Type 是写进请求 tools[].type 的原始值。
	Type string
	// Label 是设置页展示名。
	Label string
	// Hint 是一句话说明，直接展示给用户。
	Hint string
	// Protocols 限定可用的协议（空=不限）。
	Protocols []string
	// Match 是模型 ID / 供应商 ID 的包含匹配关键词（小写，空=不限）。
	//
	// 用包含匹配而不是精确相等：中转普遍给模型加前缀（auto/deepseek-v4.1-flash），
	// 精确匹配会让建议在换渠道后全部消失。
	Match []string
	// NeedsReasoning 表示该工具在思考模式下才有完整能力（如 DeepSeek 深度搜索）。
	// 仅用于 UI 提示，不参与可用性判定。
	NeedsReasoning bool
	// NeedsImageOutput 表示要求模型能直接产出图片。
	NeedsImageOutput bool
}

// BuiltinToolCatalog 是全部已知的服务端内置工具。
//
// 这里只放「客户端需要特殊处理」的工具：声明方式特殊（无 name/parameters），
// 或返回结构特殊（web_search_call / image_generation_call）。普通的
// function 工具走本地工具注册表，不进这张表。
var BuiltinToolCatalog = []BuiltinToolSpec{
	{
		Type:           "deepseek_web_search",
		Label:          "DeepSeek 联网搜索",
		Hint:           "由 DeepSeek 服务端搜索并带引用；开启思考模式后为深度搜索（可开页、页内查找）",
		Protocols:      []string{ProtocolOpenAI, ProtocolResponses},
		Match:          []string{"deepseek"},
		NeedsReasoning: true,
	},
	{
		Type:      "deepseek_read_url",
		Label:     "DeepSeek 链接读取",
		Hint:      "由服务端打开用户消息里的链接并读入上下文，不占用本地抓取工具",
		Protocols: []string{ProtocolOpenAI, ProtocolResponses},
		Match:     []string{"deepseek"},
	},
	{
		Type:      "web_search",
		Label:     "服务端联网搜索",
		Hint:      "OpenAI Responses 协议的服务端搜索；仅部分模型支持",
		Protocols: []string{ProtocolResponses},
		Match:     []string{"gpt-5", "gpt-6", "o3", "o4"},
	},
	{
		Type:             "image_generation",
		Label:            "服务端出图",
		Hint:             "模型在回复里直接生成图片；仅支持出图的模型可用",
		Protocols:        []string{ProtocolResponses},
		NeedsImageOutput: true,
	},
}

// SuggestBuiltinTools 按供应商、模型与协议给出可勾选的内置工具候选。
//
// 返回空表示「这个模型没有可用的服务端工具」，UI 据此整段隐藏——不给用户
// 看一堆点了必然 400 的选项。
func SuggestBuiltinTools(providerID string, model ModelSpec, protocol string) []BuiltinToolSpec {
	protocol = NormalizeProtocol(protocol)
	haystack := strings.ToLower(strings.TrimSpace(providerID + " " + model.ID + " " + model.Name))
	var out []BuiltinToolSpec
	for _, spec := range BuiltinToolCatalog {
		if len(spec.Protocols) > 0 && !containsFold(spec.Protocols, protocol) {
			continue
		}
		if spec.NeedsImageOutput && !model.SupportsImageOutput {
			continue
		}
		if len(spec.Match) > 0 && !anyContains(haystack, spec.Match) {
			continue
		}
		out = append(out, spec)
	}
	return out
}

// BuiltinToolLabel 返回内置工具的展示名，未知 type 原样返回。
func BuiltinToolLabel(toolType string) string {
	for _, spec := range BuiltinToolCatalog {
		if spec.Type == toolType {
			return spec.Label
		}
	}
	return toolType
}

func anyContains(haystack string, needles []string) bool {
	for _, needle := range needles {
		if strings.Contains(haystack, strings.ToLower(needle)) {
			return true
		}
	}
	return false
}

func containsFold(list []string, want string) bool {
	for _, item := range list {
		if strings.EqualFold(item, want) {
			return true
		}
	}
	return false
}

// EffectiveBuiltinTools 返回模型实际生效的内置工具 type 列表。
//
// 只保留仍在建议里的条目：模型换了协议或换了名字后，旧选择不会继续生效，
// 避免「界面上看不到、请求里还在发」这种最难排查的状态。
func EffectiveBuiltinTools(providerID string, model ModelSpec, protocol string) []string {
	if len(model.BuiltinTools) == 0 {
		return nil
	}
	suggested := SuggestBuiltinTools(providerID, model, protocol)
	if len(suggested) == 0 {
		return nil
	}
	allowed := make(map[string]bool, len(suggested))
	for _, spec := range suggested {
		allowed[spec.Type] = true
	}
	out := make([]string, 0, len(model.BuiltinTools))
	for _, toolType := range model.BuiltinTools {
		if allowed[toolType] && !containsFold(out, toolType) {
			out = append(out, toolType)
		}
	}
	return out
}

// HasBuiltinServerSearch 判断内置工具里是否含「服务端联网」类工具。
//
// 请求层据此摘掉本地 WebSearch / web_fetch：两者同时存在会重复检索、
// 双份计费，且卡片会同时出现两套。
func HasBuiltinServerSearch(toolTypes []string) bool {
	for _, toolType := range toolTypes {
		switch toolType {
		case "deepseek_web_search", "deepseek_read_url", "web_search":
			return true
		}
	}
	return false
}
