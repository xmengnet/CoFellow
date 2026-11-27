package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"zcode-go/internal/config"
	"zcode-go/internal/tools"
)

// WebSearchInput 网页搜索输入参数，对齐原版 ZCode 契约
type WebSearchInput struct {
	Query          string   `json:"query"`
	AllowedDomains []string `json:"allowed_domains,omitempty"`
	BlockedDomains []string `json:"blocked_domains,omitempty"`
	MaxResults     int      `json:"max_results,omitempty"`
	Categories     []string `json:"categories,omitempty"`
	SearchEngines  []string `json:"search_engines,omitempty"`
	TimeRange      string   `json:"time_range,omitempty"`
}

// WebSearchResultItem 单个搜索条目
type WebSearchResultItem struct {
	URL      string `json:"url"`
	Title    string `json:"title,omitempty"`
	Snippet  string `json:"snippet,omitempty"`
	SiteName string `json:"site_name,omitempty"`
	Date     string `json:"date,omitempty"`
}

// WebSearchTool 联网检索工具，实现方案 1（模型原生如 DeepSeek）与方案 3（MCP 兜底），支持 fail-open
type WebSearchTool struct {
	// ConfigProvider 可选：动态获取当前的 ModelConfig 与 Registry
	ConfigProvider func() (config.ModelConfig, *tools.Registry)
	// WebSearchConfigProvider 可选：动态获取全局 WebSearch 来源与行为配置
	WebSearchConfigProvider func() config.WebSearchConfig
	// HTTPClient 可选：自定义 HTTP Client（便于单测与代理控制）
	HTTPClient *http.Client
}

// NewWebSearchTool 创建 WebSearchTool 实例
func NewWebSearchTool(provider func() (config.ModelConfig, *tools.Registry)) *WebSearchTool {
	return &WebSearchTool{
		ConfigProvider: provider,
		HTTPClient: &http.Client{
			Timeout: 20 * time.Second,
		},
	}
}

// Metadata 返回工具元数据
func (t *WebSearchTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           "WebSearch",
		Category:       "网络检索",
		DisplayTitle:   "WebSearch",
		Icon:           "search",
		Description:    "联网搜索自然语言查询，返回精炼网页摘要与参考链接。支持模型原生检索、多个直连搜索服务按优先级回退，以及 MCP 搜索引擎兜底。",
		ReadOnly:       true,
		Destructive:    false,
		ConcurrentSafe: true,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"query": map[string]interface{}{
					"type":        "string",
					"description": "要搜索的关键词或自然语言查询语句",
				},
				"allowed_domains": map[string]interface{}{
					"type":        "array",
					"items":       map[string]interface{}{"type": "string"},
					"description": "可选，限定只返回属于这些域名的搜索结果（例如 [\"github.com\", \"golang.org\"]）",
				},
				"blocked_domains": map[string]interface{}{
					"type":        "array",
					"items":       map[string]interface{}{"type": "string"},
					"description": "可选，排除来自这些域名的搜索结果",
				},
				"max_results": map[string]interface{}{
					"type":        "integer",
					"description": "可选，期望返回的结果数量上限（默认 5，最大 10）",
				},
				"categories": map[string]interface{}{
					"type": "array",
					"items": map[string]interface{}{
						"type": "string",
						"enum": []string{"general", "images", "news", "science", "videos"},
					},
					"description": "可选，搜索分类。不同服务支持范围不同，不支持的服务会忽略该参数",
				},
				"search_engines": map[string]interface{}{
					"type":        "array",
					"items":       map[string]interface{}{"type": "string"},
					"description": "可选，指定搜索引擎名称（如 google、bing）。目前由 SearXNG 直接使用，Search1API 使用自动引擎选择",
				},
				"time_range": map[string]interface{}{
					"type":        "string",
					"enum":        []string{"anytime", "day", "week", "month", "year"},
					"description": "可选，结果时间范围；留空则使用设置页的全局时间范围",
				},
			},
			"required": []string{"query"},
		},
	}
}

// Execute 执行网页搜索，按 方案 1（原生搜索 API）-> 方案 3（MCP 工具兜底）-> Fail-Open 降级
func (t *WebSearchTool) Execute(ctx context.Context, inputRaw json.RawMessage) (string, error) {
	var input WebSearchInput
	if len(inputRaw) > 0 {
		_ = json.Unmarshal(inputRaw, &input)
	}
	query := strings.TrimSpace(input.Query)
	if query == "" {
		return "WebSearch: query 参数不能为空", nil
	}

	maxResults := input.MaxResults
	if maxResults <= 0 {
		maxResults = 5
	}
	if maxResults > 10 {
		maxResults = 10
	}

	var modelCfg config.ModelConfig
	var reg *tools.Registry
	if t.ConfigProvider != nil {
		modelCfg, reg = t.ConfigProvider()
	}

	var searchCfg config.WebSearchConfig
	if t.WebSearchConfigProvider != nil {
		searchCfg = t.WebSearchConfigProvider()
	} else {
		searchCfg = config.DefaultWebSearchConfig()
	}
	searchCfg.Normalize()
	if !searchCfg.Enabled {
		return fmt.Sprintf(`Web search results for query: %q

Status: Disabled.
Notice: 联网检索功能已在系统设置中停用（新安装与未配置的旧默认均为关闭）。
Suggestion: 请在 设置 -> 插件 -> CoFellow 联网搜索 中打开总开关，并勾选、配置至少一个搜索来源。`, query), nil
	}
	// 合并全局默认域名过滤规则
	if len(searchCfg.AllowedDomains) > 0 {
		input.AllowedDomains = mergeDomains(input.AllowedDomains, searchCfg.AllowedDomains)
	}
	if len(searchCfg.BlockedDomains) > 0 {
		input.BlockedDomains = mergeDomains(input.BlockedDomains, searchCfg.BlockedDomains)
	}
	if input.MaxResults <= 0 && searchCfg.MaxResults > 0 {
		maxResults = searchCfg.MaxResults
	}

	source := searchCfg.Source
	if source == "" {
		source = "auto"
	}

	// 1. 若配置为内置原生或自动协商：尝试模型供应商提供的搜索 API
	if source == "builtin" || source == "auto" {
		items, ok, builtinErr := t.tryDeepSeekSearch(ctx, modelCfg, searchCfg, input, maxResults)
		if ok {
			return formatSearchResults(query, items, "DeepSeek Search"), nil
		}
		if source == "builtin" {
			// 显式指定内置且未配置或失败时，直接 fail-open，不越界调用直连/MCP。
			// 有错误时把根因带上：只提示「未检测到 Key」会把配额/鉴权失败误报成没配置。
			detail := "未检测到有效的 DeepSeek API Key 或端点配置。"
			if builtinErr != nil {
				detail = fmt.Sprintf("调用 DeepSeek Search API 失败：%v", builtinErr)
			}
			return fmt.Sprintf(`Web search results for query: %q

Status: Builtin search unavailable.
Notice: 当前配置为「内置模型原生」，但%s
Suggestion: 请在 设置 -> 插件 -> CoFellow 联网搜索 中配置 DeepSeek 的 API Key（或直接选用 DeepSeek 搜索来源），或切换为「自动协商」/「直连搜索引擎」。`, query, detail), nil
		}
	}

	// 2. 直连搜索服务：按配置顺序回退（Tavily / Brave / Exa / Bocha / Google / SearXNG）
	if source == config.WebSearchSourceProvider || source == config.WebSearchSourceAuto {
		items, providerName, attempted, lastErr := t.searchDirectProviders(ctx, searchCfg, input, maxResults)
		if len(items) > 0 {
			return formatSearchResults(query, items, providerName), nil
		}
		if source == config.WebSearchSourceProvider {
			if len(attempted) == 0 {
				return fmt.Sprintf(`Web search results for query: %q

Status: No direct search provider configured.
Notice: 当前配置为「直连搜索引擎」，但尚未启用或填写任何可用来源。
Suggestion: 请在 设置 -> 插件 -> CoFellow 联网搜索 中填写任一支持的搜索服务凭证（Tavily / Brave / Exa / Bocha / Google / Search1API / Jina / Firecrawl / Kagi / Anspire），或配置 SearXNG 实例地址。`, query), nil
			}
			// 与 LobeHub 一致：至少有一个来源成功返回了空结果时，本次检索算完成，
			// 不把后续来源的错误误报成整体失败。
			if providerName != "" {
				return formatSearchResults(query, nil, providerName), nil
			}
			detail := "所有已配置来源均未返回有效结果。"
			if lastErr != nil {
				detail = fmt.Sprintf("最后一次错误: %v", lastErr)
			}
			return fmt.Sprintf(`Web search results for query: %q

Status: Direct search failed.
Providers: %s
Notice: %s
Suggestion: 请检查 API Key、额度与网络连通性，或切换为「自动协商」以允许 MCP 兜底。`, query, strings.Join(attempted, ", "), detail), nil
		}
	}

	// 3. 若配置为自定义 MCP 或自动协商兜底：尝试 MCP 搜索引擎
	if source == "mcp" || source == "auto" {
		if mcpOut, ok := t.tryMCPSearch(ctx, reg, searchCfg.MCPToolName, input); ok {
			var sb strings.Builder
			srcName := "MCP Fallback"
			if searchCfg.MCPToolName != "" {
				srcName = "MCP: " + searchCfg.MCPToolName
			} else if source == "mcp" {
				srcName = "MCP"
			}
			sb.WriteString(fmt.Sprintf("Web search results for query: %q (via %s)\n\n", query, srcName))
			sb.WriteString(mcpOut)
			sb.WriteString("\n\nREMINDER: You MUST include the sources above in your response to the user using markdown hyperlinks.\n")
			return strings.TrimSpace(sb.String()), nil
		}
		if source == "mcp" {
			targetName := searchCfg.MCPToolName
			if targetName == "" {
				targetName = "未指定工具名"
			}
			return fmt.Sprintf(`Web search results for query: %q

Status: Custom MCP tool unavailable.
Notice: 当前配置为使用自定义 MCP 搜索 (%s)，但在当前工具注册表中未找到或执行未产生有效结果。
Suggestion: 请在设置中检查 MCP 服务器是否已正常启动并注册了搜索工具。`, query, targetName), nil
		}
	}

	// 4. Fail-Open 优雅降级保护：即使无可用搜索源也不抛出致命 Error，返回友好说明
	failOpenNotice := fmt.Sprintf(`Web search results for query: %q

Status: No active search provider configured.
Notice: 当前环境未配置可用的原生搜索 API、直连搜索服务或 MCP 搜索插件。
Suggestion: 您可在 设置 -> 插件 -> CoFellow 联网搜索 中填写 Tavily / Brave / Exa / Bocha / Google / Search1API / Jina / Firecrawl / Kagi / Anspire 密钥，或配置 SearXNG 地址；对于已知网址，亦可直接使用内置的 web_fetch 工具抓取网页内容。

REMINDER: If you cannot obtain online search results, please inform the user transparently and proceed based on your existing knowledge.`, query)

	return failOpenNotice, nil
}

// tryDeepSeekSearch 调用 DeepSeek 官方 Search API（POST /v1/tools/search）。
//
// 这是「内置模型原生」模式：Key 依次取 webSearch.apiKey、设置页 DeepSeek 来源行
// 的 Key、模型供应商 Key、DEEPSEEK_API_KEY。
//
// 端点解析顺序：webSearch.endpoint → DeepSeek 来源行的 endpoint → 模型 BaseURL
// 的 origin + /v1/tools/search → 官方默认值（空串交给 searchDeepSeek 兜底）。
//
// 旧实现把路径猜成 /search、字段猜成 max_results，与官方契约不符（官方是
// /v1/tools/search 与 count），实际调用必然 404 或字段被忽略。
func (t *WebSearchTool) tryDeepSeekSearch(ctx context.Context, modelCfg config.ModelConfig, searchCfg config.WebSearchConfig, input WebSearchInput, maxResults int) ([]WebSearchResultItem, bool, error) {
	providerKey, providerEndpoint := deepSeekProviderCredentials(searchCfg)

	apiKey := strings.TrimSpace(searchCfg.APIKey)
	if apiKey == "" {
		// 设置页的「DeepSeek 搜索」来源行与这里指向同一个官方接口；
		// 用户在那一行填了 Key 时，内置原生模式也应直接可用，而不是
		// 因为「模式选的是内置」就报未配置。
		apiKey = providerKey
	}
	if apiKey == "" {
		apiKey = strings.TrimSpace(os.Getenv("DEEPSEEK_API_KEY"))
	}

	endpoint := strings.TrimSpace(searchCfg.Endpoint)
	if endpoint == "" {
		endpoint = providerEndpoint
	}
	// 端点来自用户显式配置时无需再判断模型是不是 DeepSeek；
	// 只有「靠模型推断」这条路才要求当前模型指向 DeepSeek。
	explicitEndpoint := endpoint != ""
	if !explicitEndpoint {
		endpoint = deepSeekEndpointFromBaseURL(modelCfg.BaseURL)
	}

	if apiKey == "" {
		// 没配独立 Key 时退回模型供应商 Key；非 DeepSeek 模型拿它去调
		// DeepSeek 官方接口只会 401，因此这条兜底只在模型指向 DeepSeek 时成立。
		if !isDeepSeekModel(modelCfg) {
			return nil, false, nil
		}
		apiKey = strings.TrimSpace(modelCfg.APIKey)
		if apiKey == "" {
			return nil, false, nil
		}
	}
	if endpoint == "" && !isDeepSeekModel(modelCfg) {
		// 既没有显式端点、模型也不是 DeepSeek：不能用官方默认端点去猜。
		return nil, false, nil
	}

	timeRange := normalizeSearchTimeRange(input.TimeRange)
	if timeRange == "" {
		timeRange = normalizeSearchTimeRange(searchCfg.TimeRange)
	}
	items, err := t.searchDeepSeek(ctx, config.WebSearchProviderConfig{
		ID:       config.WebSearchProviderDeepSeek,
		APIKey:   apiKey,
		Endpoint: endpoint,
	}, input.Query, maxResults, timeRange)
	if err != nil {
		// 报错时返回 ok=false：auto 模式要继续回退到直连来源与 MCP，
		// 不能因为一层失败就把整条链掐断。
		return nil, false, err
	}

	filtered := items[:0]
	for _, item := range items {
		if matchesDomainFilter(item.URL, input.AllowedDomains, input.BlockedDomains) {
			filtered = append(filtered, item)
		}
	}
	return filtered, true, nil
}

// isDeepSeekModel 判断当前模型是否走 DeepSeek 官方接口。
func isDeepSeekModel(modelCfg config.ModelConfig) bool {
	return strings.Contains(strings.ToLower(modelCfg.BaseURL), "deepseek") ||
		strings.Contains(strings.ToLower(modelCfg.ModelName), "deepseek")
}

// deepSeekEndpointFromBaseURL 从模型 BaseURL 推导 DeepSeek 搜索端点。
// 只取 scheme+host，再拼固定路径：模型 BaseURL 可能是 /v1、/chat/completions、
// /anthropic 等多种形态，逐段裁剪容易留下半截路径。
func deepSeekEndpointFromBaseURL(baseURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || parsed.Host == "" {
		return ""
	}
	host := strings.ToLower(parsed.Hostname())
	if !strings.Contains(host, "deepseek.com") && host != "127.0.0.1" && host != "localhost" {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host + "/v1/tools/search"
}

// deepSeekProviderCredentials 取来源链里 DeepSeek 行填写的 Key 与端点
// （不含环境变量：IsConfigured 已覆盖环境变量兜底，这里只关心用户在设置页填的值）。
func deepSeekProviderCredentials(cfg config.WebSearchConfig) (apiKey, endpoint string) {
	for _, provider := range cfg.Providers {
		if provider.ID == config.WebSearchProviderDeepSeek {
			return strings.TrimSpace(provider.APIKey), strings.TrimSpace(provider.Endpoint)
		}
	}
	return "", ""
}

// tryMCPSearch 尝试在注册中心中发现并调用 MCP 搜索工具
func (t *WebSearchTool) tryMCPSearch(ctx context.Context, reg *tools.Registry, preferredToolName string, input WebSearchInput) (string, bool) {
	if reg == nil {
		return "", false
	}

	// 优先尝试显式指定的 MCP 工具
	if preferredToolName != "" {
		if tool, ok := reg.Get(preferredToolName); ok && tool != nil {
			payload, _ := json.Marshal(map[string]interface{}{
				"query": input.Query,
				"q":     input.Query,
				"input": input.Query,
			})
			out, err := tool.Execute(ctx, payload)
			if err == nil && strings.TrimSpace(out) != "" {
				return out, true
			}
		}
	}

	for _, meta := range reg.List() {
		nameLower := strings.ToLower(meta.Name)
		if nameLower == "websearch" || nameLower == "web_search" {
			continue
		}
		isMCPSearch := strings.Contains(nameLower, "search") ||
			strings.HasPrefix(nameLower, "mcp__") && (strings.Contains(nameLower, "web") || strings.Contains(nameLower, "google") || strings.Contains(nameLower, "brave"))

		if !isMCPSearch {
			continue
		}

		mcpTool, ok := reg.Get(meta.Name)
		if !ok || mcpTool == nil {
			continue
		}

		payload, _ := json.Marshal(map[string]interface{}{
			"query": input.Query,
			"q":     input.Query,
			"input": input.Query,
		})

		out, err := mcpTool.Execute(ctx, payload)
		if err == nil && strings.TrimSpace(out) != "" {
			return out, true
		}
	}

	return "", false
}

// mergeDomains 合并域名列表并去重
func mergeDomains(base, extra []string) []string {
	seen := make(map[string]bool)
	var res []string
	for _, d := range append(base, extra...) {
		d = strings.ToLower(strings.TrimSpace(d))
		if d != "" && !seen[d] {
			seen[d] = true
			res = append(res, d)
		}
	}
	return res
}

// matchesDomainFilter 域名过滤辅助逻辑
func matchesDomainFilter(rawURL string, allowedDomains, blockedDomains []string) bool {
	if len(allowedDomains) == 0 && len(blockedDomains) == 0 {
		return true
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return false
	}
	hostname := strings.ToLower(u.Hostname())

	matches := func(domain string) bool {
		domain = strings.ToLower(strings.TrimSpace(domain))
		return hostname == domain || strings.HasSuffix(hostname, "."+domain)
	}

	if len(allowedDomains) > 0 {
		matched := false
		for _, ad := range allowedDomains {
			if matches(ad) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}

	if len(blockedDomains) > 0 {
		for _, bd := range blockedDomains {
			if matches(bd) {
				return false
			}
		}
	}

	return true
}

// formatSearchResults 格式化搜索结果，对齐原版 ZCode 契约
func formatSearchResults(query string, items []WebSearchResultItem, sourceName string) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Web search results for query: %q", query))
	if sourceName != "" {
		sb.WriteString(fmt.Sprintf(" (via %s)", sourceName))
	}
	sb.WriteString("\n\n")

	if len(items) == 0 {
		sb.WriteString("No relevant web search results found for the given query and domain filters.\n\n")
	} else {
		sb.WriteString("Links:\n")
		for _, item := range items {
			displayTitle := item.Title
			if displayTitle == "" {
				displayTitle = item.URL
			}
			snippet := strings.TrimSpace(item.Snippet)
			if snippet != "" {
				sb.WriteString(fmt.Sprintf("- [%s](%s) - %s\n", displayTitle, item.URL, snippet))
			} else {
				sb.WriteString(fmt.Sprintf("- [%s](%s)\n", displayTitle, item.URL))
			}
		}
		sb.WriteString("\n")
	}

	sb.WriteString("REMINDER: You MUST include the sources above in your response to the user using markdown hyperlinks.\n")
	return strings.TrimSpace(sb.String())
}
