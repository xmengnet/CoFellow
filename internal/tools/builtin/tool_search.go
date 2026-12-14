package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"liyp.cc/cofellow/internal/tools"
)

// 本文件实现「按需加载」模式下的工具检索入口（对齐原版 ZCode 的 ToolSearch，
// 见 packages/ui 上游的 core/src/tool/search/search.ts）。
//
// 为什么需要它：装几个官方插件后工具面会涨到 80+（PDF/Documents/Spreadsheets
// 各自带 10 余个 MCP 工具）。每轮把全部 schema 发给模型，token 成本与
// 模型的选择负担都随插件数量线性增长，而单个会话通常只用一两个插件工具。
// 按需加载让这些工具默认只公告名称，模型用本工具取回 schema 后才下发。
//
// 与原版 local 模式的差别：本实现是「提升式」——取回 schema 后，工具的完整定义
// 会进入下一步请求的 tools 列表，模型按名字正常调用；原版另外提供
// DeferredToolCall 做双层包装。少一层包装意味着权限、钩子、调度与卡片渲染
// 全部沿用既有路径，不需要为「控制工具」再开一套语义。

// ToolSearchToolName 是检索入口的注册名。执行循环按它识别「这条工具结果带着
// 提升标记」，因此两处必须引用同一个常量。
const ToolSearchToolName = "ToolSearch"

// ToolSearchDefaultResults 单次检索默认返回的工具条数（与原版一致）。
const ToolSearchDefaultResults = 5

// ToolSearchPromotedMarkerPrefix / Suffix 包住本次提升的工具名，供 TurnLoop 解析。
//
// 用 HTML 注释而不是自然语言：它不影响模型阅读，也不会被模型复述成工具名；
// 解析方一旦读不到标记就丢弃提升信息（fail-closed，模型下一步仍能看到
// 「未加载」的提示，不会误以为可以直接调用）。
const (
	ToolSearchPromotedMarkerPrefix = "<!--cofellow:promoted "
	ToolSearchPromotedMarkerSuffix = "-->"
)

// ToolSearchTool 按关键词检索被延迟加载的工具，并返回其完整 schema。
type ToolSearchTool struct {
	// Registry 是检索目录的兜底来源；为 nil 时查询恒为空。
	//
	// 执行期优先用 ctx 里的本轮注册表快照（见 catalogRegistry）：MCP 与插件
	// 工具是按会话/项目叠加在快照上的，并不进基础 Registry；只看这个字段
	// 会让已经公告过的工具永远检索不到，按需加载直接死锁。
	Registry *tools.Registry
}

// ToolSearchInput 一次检索的入参。
type ToolSearchInput struct {
	Query      string `json:"query"`
	MaxResults int    `json:"max_results,omitempty"`
}

func (t *ToolSearchTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:         "ToolSearch",
		Category:     "工具检索",
		DisplayTitle: "ToolSearch",
		Icon:         "search",
		Description: "检索按需加载的工具并返回完整参数定义。先用 select:<name> 精确指定，或用" +
			"空格分隔的关键词模糊检索；命中后下一步即可按名称直接调用该工具。",
		ReadOnly:       true,
		ConcurrentSafe: true,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"query": map[string]interface{}{
					"type": "string",
					"description": "select:<tool-name> 精确取回指定工具；或空格分隔的关键词" +
						"（如 \"pdf read document\"）。前缀 + 的词为必须命中项。",
				},
				"max_results": map[string]interface{}{
					"type":        "integer",
					"description": "模糊检索最多返回条数，默认 5。",
				},
			},
			"required": []string{"query"},
		},
	}
}

func (t *ToolSearchTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	var input ToolSearchInput
	if len(rawInput) > 0 {
		if err := json.Unmarshal(rawInput, &input); err != nil {
			return "", fmt.Errorf("invalid ToolSearch input: %w", err)
		}
	}
	query := strings.TrimSpace(input.Query)
	if query == "" {
		return "ToolSearch 需要 query：用 select:<tool-name> 精确取回，或用空格分隔的关键词检索。", nil
	}
	maxResults := input.MaxResults
	if maxResults <= 0 {
		maxResults = ToolSearchDefaultResults
	}

	catalog := deferrableCatalog(t.catalogRegistry(ctx))
	names := searchDeferredTools(query, catalog, maxResults)
	if len(names) == 0 {
		return fmt.Sprintf("没有匹配的按需加载工具：%q。可用 select:<name> 精确指定，或换一组关键词。", query), nil
	}

	metas := make(map[string]tools.ToolMetadata, len(names))
	for _, meta := range catalog {
		metas[meta.Name] = meta
	}

	var sb strings.Builder
	sb.WriteString("本次取回的工具定义如下，下一步即可直接按名称调用：\n<functions>\n")
	for _, name := range names {
		meta := metas[name]
		definition := map[string]any{
			"name":        meta.Name,
			"description": meta.Description,
			"parameters":  parametersOrEmpty(meta.Parameters),
		}
		encoded, err := json.Marshal(definition)
		if err != nil {
			continue
		}
		sb.WriteString("<function>")
		sb.Write(encoded)
		sb.WriteString("</function>\n")
	}
	sb.WriteString("</functions>\n")
	sb.WriteString(ToolSearchPromotedMarkerPrefix + strings.Join(names, ",") + ToolSearchPromotedMarkerSuffix)
	return sb.String(), nil
}

// catalogRegistry 返回本次检索使用的工具目录。
//
// 优先取本轮注册表快照：执行循环在每轮开始把 turnRegistry（基础 + 本会话的
// 插件/MCP 工具）放进 ctx，工具实例本身却挂在基础 Registry 里；只读
// t.Registry 会把按会话叠加的那一层全部漏掉。只有脱离执行循环的旧调用
// （测试、无会话路径）才回落到字段。
func (t *ToolSearchTool) catalogRegistry(ctx context.Context) *tools.Registry {
	if reg := tools.RegistryFromContext(ctx); reg != nil {
		return reg
	}
	if t == nil {
		return nil
	}
	return t.Registry
}

// deferrableCatalog 返回注册表里所有按需加载工具的元数据（按名称升序）。
func deferrableCatalog(reg *tools.Registry) []tools.ToolMetadata {
	if reg == nil {
		return nil
	}
	all := reg.List()
	out := make([]tools.ToolMetadata, 0, len(all))
	for _, meta := range all {
		if meta.Deferrable {
			out = append(out, meta)
		}
	}
	return out
}

// parametersOrEmpty 保证 schema 永远是对象：严格上游会拒绝 parameters=null 的工具定义。
func parametersOrEmpty(params any) any {
	if params != nil {
		return params
	}
	return map[string]any{"type": "object", "properties": map[string]any{}}
}

// searchDeferredTools 是原版 searchTools 的 Go 版：查询语法与打分保持同构，
// 让模型在 CoFellow 与原版之间迁移时不需要换一套写法。
//
//   - select:A,B      精确取回（逗号分隔，不去重以外的变换都不做）
//   - 完整名称匹配    直接命中该工具
//   - +term           必须命中（名称分词、描述或检索提示里出现）
//   - 其余关键词      按名称分词 / 整体名称 / 描述 / 检索提示加权排序
func searchDeferredTools(query string, catalog []tools.ToolMetadata, maxResults int) []string {
	trimmed := strings.TrimSpace(query)

	// select: 精确选择：只在命中时返回，不做模糊兜底。
	if rest, ok := cutPrefixFold(trimmed, "select:"); ok {
		var out []string
		seen := make(map[string]bool)
		for _, raw := range strings.Split(rest, ",") {
			name := strings.TrimSpace(raw)
			if name == "" || seen[name] {
				continue
			}
			for _, meta := range catalog {
				if meta.Name == name {
					out = append(out, name)
					seen[name] = true
					break
				}
			}
		}
		return out
	}

	// 完整名称直接命中，省掉分词与打分。
	for _, meta := range catalog {
		if strings.EqualFold(meta.Name, trimmed) {
			return []string{meta.Name}
		}
	}

	terms := strings.Fields(strings.ToLower(trimmed))
	if len(terms) == 0 {
		return nil
	}
	var required []string
	var keywords []string
	for _, term := range terms {
		if len(term) > 1 && strings.HasPrefix(term, "+") {
			required = append(required, term[1:])
			continue
		}
		keywords = append(keywords, term)
	}

	type scored struct {
		name  string
		score int
	}
	results := make([]scored, 0, len(catalog))
	for _, meta := range catalog {
		nameParts, coarse := tokenizeToolName(meta.Name)
		nameFull := strings.Join(nameParts, " ")
		description := strings.ToLower(meta.Description)

		// 必须命中项：名称或描述里都要出现。
		matchedAll := true
		for _, term := range required {
			if !containsAny(term, nameParts, coarse) && !containsFold(description, term) {
				matchedAll = false
				break
			}
		}
		if !matchedAll {
			continue
		}

		score := 0
		for _, term := range keywords {
			switch {
			case exactPart(nameParts, term):
				score += 10
			case containsAny(term, nameParts, coarse):
				score += 5
			}
			if containsFold(nameFull, term) && score == 0 {
				score += 3
			}
			if containsFold(description, term) {
				score += 2
			}
		}
		if score > 0 {
			results = append(results, scored{name: meta.Name, score: score})
		}
	}

	sort.SliceStable(results, func(i, j int) bool {
		if results[i].score != results[j].score {
			return results[i].score > results[j].score
		}
		return results[i].name < results[j].name
	})
	if maxResults > 0 && len(results) > maxResults {
		results = results[:maxResults]
	}
	names := make([]string, 0, len(results))
	for _, item := range results {
		names = append(names, item.name)
	}
	return names
}

// tokenizeToolName 把工具名拆成检索用的分词与粗粒度整名。
//
// MCP 工具名有两类常见形态：`pdf__read_document`（命名空间分隔）与
// `pdf_read_document`（下划线）。两者都按 `_` / `.` / 空白切分，同时保留
// 命名空间那一层，避免 "pdf" 这类前缀只在一处命中。
func tokenizeToolName(name string) (parts []string, coarse []string) {
	lower := strings.ToLower(name)

	// 命名空间形式：namespace__tool。
	if idx := strings.Index(lower, "__"); idx > 0 {
		namespace := lower[:idx]
		toolPart := lower[idx+2:]
		coarse = []string{namespace, toolPart}
		parts = append([]string{}, splitNameWords(namespace)...)
		parts = append(parts, splitNameWords(toolPart)...)
		return parts, coarse
	}
	return splitNameWords(lower), nil
}

func splitNameWords(name string) []string {
	fields := strings.FieldsFunc(name, func(r rune) bool {
		return r == '_' || r == '.' || r == '-' || r == ' ' || r == '/'
	})
	out := make([]string, 0, len(fields))
	for _, field := range fields {
		if field != "" {
			out = append(out, field)
		}
	}
	return out
}

func exactPart(parts []string, term string) bool {
	for _, part := range parts {
		if part == term {
			return true
		}
	}
	return false
}

func containsAny(term string, lists ...[]string) bool {
	for _, list := range lists {
		for _, value := range list {
			if strings.Contains(value, term) {
				return true
			}
		}
	}
	return false
}

func containsFold(haystack, needle string) bool {
	if needle == "" {
		return false
	}
	return strings.Contains(strings.ToLower(haystack), needle)
}

// cutPrefixFold 是大小写不敏感的前缀裁剪（select: / SELECT: 都接受）。
func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) < len(prefix) || !strings.EqualFold(s[:len(prefix)], prefix) {
		return "", false
	}
	return s[len(prefix):], true
}

// ParsePromotedToolNames 从 ToolSearch 的输出里取出本次提升的工具名。
// 标记缺失或格式错误时返回 nil——调用方必须当作「没有提升」处理。
func ParsePromotedToolNames(output string) []string {
	start := strings.LastIndex(output, ToolSearchPromotedMarkerPrefix)
	if start < 0 {
		return nil
	}
	rest := output[start+len(ToolSearchPromotedMarkerPrefix):]
	end := strings.Index(rest, ToolSearchPromotedMarkerSuffix)
	if end < 0 {
		return nil
	}
	var names []string
	for _, raw := range strings.Split(rest[:end], ",") {
		if name := strings.TrimSpace(raw); name != "" {
			names = append(names, name)
		}
	}
	return names
}
