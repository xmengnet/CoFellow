package model

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/tools"
)

// 本文件实现「用户自定义请求覆盖」的合并语义。放在 model 包而不是 config 包：
// 合并规则必须与真实请求体同源，config 只负责磁盘形状。
//
// 三条规则：
//  1. Header：同名覆盖（大小写不敏感），空值跳过。内置头先写，用户头后写。
//  2. Body：顶层替换；两边都是 object 时递归合并；tools 是特例（追加去重）。
//  3. 保护键：model / messages / input / stream 等结构性字段不允许覆盖——
//     改错会让流式解析直接失败，且用户无法从界面上看出原因。

// IsProtectedCustomBodyKey / ProtectedCustomBodyKeys 的规则定义在 config 包：
// UI 要在弹窗里提示「哪些键改了不生效」，让它 import model 只为读一份常量
// 会把内核拖进表现层。
func IsProtectedCustomBodyKey(protocol, key string) bool {
	return config.IsProtectedCustomBodyKey(protocol, key)
}

// ProtectedCustomBodyKeys 返回某协议下全部保护键。
func ProtectedCustomBodyKeys(protocol string) []string {
	return config.ProtectedCustomBodyKeys(protocol)
}

// ApplyCustomHeaders 把用户自定义头写进请求。
//
// 调用点必须在设置完 Content-Type / Authorization / User-Agent 之后：
// 用户显式配置的头优先级最高，否则「自定义」就没有意义。
// 值为空的条目跳过——用空值表达「不加这个头」，而不是发一个空头。
func ApplyCustomHeaders(req *http.Request, headers []config.CustomHeader) {
	for _, header := range headers {
		name := strings.TrimSpace(header.Name)
		value := strings.TrimSpace(header.Value)
		if name == "" || value == "" {
			continue
		}
		req.Header.Set(name, value)
	}
}

// ApplyCustomBody 把用户自定义字段合并进已序列化的请求体。
//
// 语义对齐 rikkahub 的 mergeCustomBody（用户从那边迁过来不用重新学），
// 只加一条特例：tools 追加去重。理由见 mergeToolsArray 的注释。
// 返回原始字节表示没有任何可应用的条目，调用方可以省一次序列化。
func ApplyCustomBody(raw []byte, items []config.CustomBody, protocol string) ([]byte, error) {
	if len(items) == 0 {
		return raw, nil
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(raw, &body); err != nil {
		return raw, fmt.Errorf("custom body: request is not a JSON object: %w", err)
	}
	applied := false
	for _, item := range items {
		key := strings.TrimSpace(item.Key)
		if key == "" || len(bytes.TrimSpace(item.Value)) == 0 || !json.Valid(item.Value) {
			continue
		}
		if IsProtectedCustomBodyKey(protocol, key) {
			// 静默跳过而不是报错：这条配置可能来自另一个协议的模型，
			// 让整轮请求失败对用户毫无帮助。
			continue
		}
		if key == "tools" {
			merged, err := mergeToolsArray(body["tools"], item.Value)
			if err != nil {
				return raw, err
			}
			body[key] = merged
			applied = true
			continue
		}
		if existing, ok := body[key]; ok {
			if merged, ok := mergeJSONObject(existing, item.Value); ok {
				body[key] = merged
				applied = true
				continue
			}
		}
		body[key] = append(json.RawMessage(nil), item.Value...)
		applied = true
	}
	if !applied {
		return raw, nil
	}
	return json.Marshal(body)
}

// mergeJSONObject 在两边都是 JSON object 时递归合并，否则报告 false 让调用方整体替换。
func mergeJSONObject(base, overlay json.RawMessage) (json.RawMessage, bool) {
	var baseObj, overlayObj map[string]json.RawMessage
	if err := json.Unmarshal(base, &baseObj); err != nil {
		return nil, false
	}
	if err := json.Unmarshal(overlay, &overlayObj); err != nil {
		return nil, false
	}
	for key, value := range overlayObj {
		if existing, ok := baseObj[key]; ok {
			if merged, ok := mergeJSONObject(existing, value); ok {
				baseObj[key] = merged
				continue
			}
		}
		baseObj[key] = value
	}
	out, err := json.Marshal(baseObj)
	if err != nil {
		return nil, false
	}
	return out, true
}

// mergeToolsArray 把用户 tools 追加到已声明的工具后面，按 type+name 去重。
//
// 为什么 tools 不能整体替换：这里的 tools 同时承载客户端函数工具（read/bash/…）
// 与服务端内置工具。用户写 {"tools":[...]} 的真实意图几乎总是「再加一个」，
// 整体替换会让这一轮 Agent 失去全部本地工具能力，而且现场很难看出原因。
func mergeToolsArray(base, overlay json.RawMessage) (json.RawMessage, error) {
	var baseTools, overlayTools []json.RawMessage
	if len(bytes.TrimSpace(base)) > 0 {
		if err := json.Unmarshal(base, &baseTools); err != nil {
			return nil, fmt.Errorf("custom body: existing tools is not an array: %w", err)
		}
	}
	if err := json.Unmarshal(overlay, &overlayTools); err != nil {
		return nil, fmt.Errorf("custom body: tools value must be an array: %w", err)
	}
	seen := make(map[string]bool, len(baseTools)+len(overlayTools))
	for _, tool := range baseTools {
		seen[toolIdentity(tool)] = true
	}
	for _, tool := range overlayTools {
		id := toolIdentity(tool)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		baseTools = append(baseTools, tool)
	}
	return json.Marshal(baseTools)
}

// toolIdentity 取工具的「类型 + 名字」作为去重键；宿主工具没有 name，只用 type。
func toolIdentity(raw json.RawMessage) string {
	var probe struct {
		Type string `json:"type"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(probe.Type)) + "|" + strings.ToLower(strings.TrimSpace(probe.Name))
}

// builtinToolSpecs 把规范类型解析成「即将写进请求体」的 spec 列表。
//
// dialect/baseURL 决定每个 spec 的 Type 用规范名还是渠道别名：官方
// api.deepseek.com 认 deepseek_web_search，而 new-api 一类网关只认
// web_search，发错名字会被静默丢弃（HTTP 200 但不执行任何检索）。
//
// 未知 type 原样透传：用户可能知道一个我们还没收录的上游工具，
// 只要上游认，就没有理由拦着。
func builtinToolSpecs(toolTypes []string, dialect, baseURL string) []config.BuiltinToolSpec {
	out := make([]config.BuiltinToolSpec, 0, len(toolTypes))
	wire := config.ResolveBuiltinToolWire(dialect, baseURL, toolTypes)
	for _, toolType := range toolTypes {
		toolType = strings.TrimSpace(toolType)
		if toolType == "" {
			continue
		}
		spec := config.BuiltinToolSpec{Type: toolType}
		for _, known := range config.BuiltinToolCatalog {
			if known.Type == toolType {
				spec = known
				break
			}
		}
		// 只改写进请求的名字，规范类型留给能力判定与卡片识别。
		if name, ok := wire[toolType]; ok && name != "" {
			spec.Type = name
		}
		out = append(out, spec)
	}
	return out
}

// LocalSearchToolNames 返回「服务端联网覆盖后应从本地工具面摘掉」的工具名。
//
// 与 FilterLocalSearchTools 共用同一套能力判定，供三条路径复用：
//   - 请求层摘 schema（FilterLocalSearchTools）；
//   - 执行层注册表摘工具（Runtime 构造 turnRegistry / 子代理白名单）；
//   - 技能层下架 web-search 技能（FormatSkillsPrompt）。
//
// 三者必须同一口径：只摘 schema 而不摘执行，模型仍能调用本地工具，
// 结果是服务端与直连各搜一次、双份计费并出现两套卡片。
//
// 返回的名字已小写归一，调用方按小写比较即可。
func LocalSearchToolNames(builtinTools []string) []string {
	dropSearch, dropFetch := serverSearchCoverage(builtinTools)
	if !dropSearch && !dropFetch {
		return nil
	}
	var out []string
	if dropSearch {
		out = append(out, "websearch", "web_search")
	}
	if dropFetch {
		out = append(out, "web_fetch", "webfetch", "fetch")
	}
	return out
}

// FilterLocalSearchTools 在启用服务端联网时摘掉本地 WebSearch / web_fetch。
//
// 冲突是真实存在的：两者同时下发时模型可能选本地工具，于是同一问题被搜两次
// （一次走服务端免费、一次走搜索 API 按次计费），界面上还会出现两套结果卡片。
// 用户勾选服务端搜索的意图就是「让模型自己搜」，本地工具此时是冗余的。
//
// 返回被摘掉的工具名，供上层记录或提示。
func FilterLocalSearchTools(toolDefs []tools.ToolMetadata, builtinTools []string) ([]tools.ToolMetadata, []string) {
	drop := LocalSearchToolNames(builtinTools)
	if len(drop) == 0 || len(toolDefs) == 0 {
		return toolDefs, nil
	}
	denied := make(map[string]bool, len(drop))
	for _, name := range drop {
		denied[name] = true
	}
	out := make([]tools.ToolMetadata, 0, len(toolDefs))
	var removed []string
	for _, def := range toolDefs {
		if denied[strings.ToLower(strings.TrimSpace(def.Name))] {
			removed = append(removed, def.Name)
			continue
		}
		out = append(out, def)
	}
	return out, removed
}

// serverSearchCoverage 报告内置工具覆盖了哪些本地搜索能力。
//
// 摘除范围按能力对齐，不搞一刀切：只开了搜索就只摘 WebSearch；
// 只有声明了链接读取（或自带开页的 web_search）才连 web_fetch 一起摘。
//
// 别名归一：入参在正常路径上已经过 EffectiveBuiltinTools 折叠成规范名，
// 因此裸 web_search 到达这里就代表 OpenAI 那一项（它自带开页，覆盖抓取）；
// DeepSeek 的短别名会先折回 deepseek_web_search，不会被误判成自带开页。
// 这里仍保留对短名的容忍，是为了让手改配置（绕过归一）也能被正确识别。
//
// 关键区别（实测得出）：deepseek 的 read_url 在部分中转上接受参数却不真正开页，
// 所以「只开 deepseek 搜索」时绝不能连 web_fetch 一起摘——那样会让模型彻底
// 失去读网页的能力。
func serverSearchCoverage(builtinTools []string) (search, fetch bool) {
	for _, toolType := range builtinTools {
		switch strings.ToLower(strings.TrimSpace(toolType)) {
		case "deepseek_web_search":
			search = true
		case "deepseek_read_url":
			fetch = true
		case "web_search":
			// OpenAI 的服务端搜索含开页，能力上覆盖本地抓取。
			search = true
			fetch = true
		case "read_url":
			fetch = true
		}
	}
	return search, fetch
}

// finalizeBody 在请求体（map 形态）落盘前应用用户自定义字段。
//
// 必须放在 buildRequestBody 内部：它在 stream_options 重试、reasoning repair
// 重试时会被重新调用，放在外面会导致重试时丢失用户配置。
func finalizeBody(body map[string]any, cfg Config, protocol string) ([]byte, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return ApplyCustomBody(raw, cfg.CustomBody, protocol)
}

// marshalWithCustomBody 是 Anthropic 客户端的等价入口。
//
// Anthropic 侧是强类型结构体直接序列化，没有 map 中间态；这里先 marshal
// 成字节再走同一套合并逻辑，保证三种协议的行为完全一致。
func marshalWithCustomBody(req any, cfg Config, protocol string) ([]byte, error) {
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	return ApplyCustomBody(raw, cfg.CustomBody, protocol)
}
