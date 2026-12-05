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
	// Type 是写入磁盘与做能力判定的规范类型（canonical），也是官方端点上的原名。
	Type string
	// WireNames 是该工具在其它渠道上的别名，按渠道识别后写进请求 tools[].type。
	//
	// 为什么需要别名：同一个 DeepSeek 模型经官方直连、new-api、one-api 等中转时
	// 认的 type 名并不相同。官方端点是 deepseek_web_search，而 new-api 系网关
	// 只认 web_search；发错名字时网关不会报错，而是**静默丢弃**该工具，
	// 表现成「模型声称自己不能联网」，极难排查。
	//
	// 规范类型保持不变，是为了让磁盘配置、能力判定与卡片识别三者稳定：
	// 只有真正写进请求体的名字随渠道变化。
	WireNames []string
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
		WireNames:      []string{"web_search"},
		Label:          "DeepSeek 联网搜索",
		Hint:           "由 DeepSeek 服务端搜索并带引用；开启思考模式后为深度搜索（可开页、页内查找）",
		Protocols:      []string{ProtocolOpenAI, ProtocolResponses},
		Match:          []string{"deepseek"},
		NeedsReasoning: true,
	},
	{
		Type:      "deepseek_read_url",
		WireNames: []string{"read_url"},
		Label:     "DeepSeek 链接读取",
		// 实测提醒：经实测，new-api 一类中转虽接受 read_url 却不真正开页
		// （请求的 input_tokens 与不带工具时完全一致，页面内容没有进上下文）。
		// 这里如实提示，避免用户以为勾上就能读网页。
		Hint:      "由服务端打开用户消息里的链接并读入上下文；部分中转会接受该参数但不真正开页",
		Protocols: []string{ProtocolOpenAI, ProtocolResponses},
		Match:     []string{"deepseek"},
	},
	{
		// OpenAI 的 web_search 自带开页能力，能力上覆盖搜索 + 抓取；
		// 与 DeepSeek 的 web_search 同名但语义更强，因此它就是自身的 wire 名，
		// 不参与 DeepSeek 的别名映射（别名解析按候选命中顺序，见 ResolveBuiltinWireNames）。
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

// BuiltinWireCandidates 返回某个规范类型在指定渠道上可尝试的 wire 名，首位为默认值。
//
// 官方端点用规范名（deepseek_web_search），中转普遍用短名（web_search）。
// 调用方（设置页探测、请求层）按顺序尝试，第一个被网关接受的即生效。
//
// 顺序刻意把规范名放首位：官方直连是文档主路径，中转是从属场景。
func BuiltinWireCandidates(canonical string) []string {
	canonical = strings.TrimSpace(canonical)
	if canonical == "" {
		return nil
	}
	out := []string{canonical}
	for _, spec := range BuiltinToolCatalog {
		if spec.Type != canonical {
			continue
		}
		for _, wire := range spec.WireNames {
			wire = strings.TrimSpace(wire)
			if wire != "" && !containsFold(out, wire) {
				out = append(out, wire)
			}
		}
		break
	}
	return out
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
//
// 名字冲突要小心：短名 web_search 既是 OpenAI 的规范类型，又是 DeepSeek 的
// 渠道别名。若只按名字集合判断，deepseek 模型上勾的 web_search 会被
// 「OpenAI 的 web_search 不在候选里」误杀。这里改用**归属判定**：
// 一个名字只要属于某个候选（规范名或它的别名），就算该候选生效。
func EffectiveBuiltinTools(providerID string, model ModelSpec, protocol string) []string {
	if len(model.BuiltinTools) == 0 {
		return nil
	}
	suggested := SuggestBuiltinTools(providerID, model, protocol)
	if len(suggested) == 0 {
		return nil
	}
	allowed := make(map[string]string, len(suggested)*2)
	for _, spec := range suggested {
		allowed[strings.ToLower(strings.TrimSpace(spec.Type))] = spec.Type
		for _, wire := range spec.WireNames {
			wire = strings.ToLower(strings.TrimSpace(wire))
			if wire == "" {
				continue
			}
			// 规范名优先：web_search 同属两处时保留它自己的规范身份，
			// 这样请求层能按同一个名字继续解析方言（见 ResolveBuiltinToolWire）。
			if _, taken := allowed[wire]; !taken {
				allowed[wire] = spec.Type
			}
		}
	}
	out := make([]string, 0, len(model.BuiltinTools))
	for _, toolType := range model.BuiltinTools {
		key := strings.ToLower(strings.TrimSpace(toolType))
		canonical, ok := allowed[key]
		if !ok || containsFold(out, canonical) {
			continue
		}
		out = append(out, canonical)
	}
	return out
}

// HasBuiltinServerSearch 判断内置工具里是否含「服务端联网」类工具。
//
// 同时认规范名与渠道别名：用户手改配置写 web_search 时也要被判成联网，
// 否则请求层会保留本地 WebSearch，与服务端搜索同时存在造成重复检索。
//
// 请求层据此摘掉本地 WebSearch / web_fetch：两者同时存在会重复检索、
// 双份计费，且卡片会同时出现两套。
func HasBuiltinServerSearch(toolTypes []string) bool {
	for _, toolType := range toolTypes {
		switch strings.ToLower(strings.TrimSpace(toolType)) {
		case "deepseek_web_search", "deepseek_read_url", "web_search", "read_url":
			return true
		}
	}
	return false
}

// 服务端内置工具的命名方言。
const (
	// BuiltinDialectAuto 按 BaseURL 自动判断：官方 DeepSeek 端点用原名，
	// 其余（中转/网关）用短别名。这是默认值。
	BuiltinDialectAuto = ""
	// BuiltinDialectOfficial 始终用规范名（deepseek_web_search / deepseek_read_url）。
	BuiltinDialectOfficial = "official"
	// BuiltinDialectRelay 始终用渠道别名（web_search / read_url）。
	BuiltinDialectRelay = "relay"
)

// IsOfficialDeepSeekEndpoint 判断 BaseURL 是否指向 DeepSeek 官方 API。
//
// 只做保守的域名包含判断：api.deepseek.com 是官方唯一公开端点。
// 宁可漏判（走别名）也不误判——误判会把原名发给不认它的中转，结果是被
// 静默丢弃，用户看到的是「模型说自己不能联网」。
func IsOfficialDeepSeekEndpoint(baseURL string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(baseURL)), "api.deepseek.com")
}

// ResolveBuiltinToolWire 返回「规范类型 → 请求内实际 type 名」的映射。
//
// 返回 nil 表示全部沿用规范名，调用方无需查表。
//
// 为什么需要这张表：实测 new-api/magpie 网关只认 web_search / read_url，
// 发 deepseek_web_search 会被静默丢弃（HTTP 200 但不执行任何检索）；
// 而官方 api.deepseek.com 文档用的是带前缀的原名。
func ResolveBuiltinToolWire(dialect, baseURL string, builtinTools []string) map[string]string {
	if len(builtinTools) == 0 {
		return nil
	}
	useAlias := false
	switch dialect {
	case BuiltinDialectOfficial:
		useAlias = false
	case BuiltinDialectRelay:
		useAlias = true
	default: // auto
		useAlias = !IsOfficialDeepSeekEndpoint(baseURL)
	}
	if !useAlias {
		return nil
	}
	var out map[string]string
	for _, toolType := range builtinTools {
		toolType = strings.TrimSpace(toolType)
		if toolType == "" {
			continue
		}
		candidates := BuiltinWireCandidates(toolType)
		if len(candidates) < 2 {
			continue
		}
		if out == nil {
			out = make(map[string]string, len(builtinTools))
		}
		out[toolType] = candidates[1]
	}
	return out
}
