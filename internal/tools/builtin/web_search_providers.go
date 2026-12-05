package builtin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/config"
)

// 直连搜索服务官方端点。Endpoint 字段可覆盖这些默认值，便于代理与自建网关。
const (
	defaultDeepSeekEndpoint   = "https://api.deepseek.com/v1/tools/search"
	defaultTavilyEndpoint     = "https://api.tavily.com/search"
	defaultBraveEndpoint      = "https://api.search.brave.com/res/v1/web/search"
	defaultExaEndpoint        = "https://api.exa.ai/search"
	defaultBochaEndpoint      = "https://api.bochaai.com/v1/web-search"
	defaultGoogleEndpoint     = "https://www.googleapis.com/customsearch/v1"
	defaultSearch1APIEndpoint = "https://api.search1api.com/search"
	defaultJinaEndpoint       = "https://s.jina.ai/"
	defaultFirecrawlEndpoint  = "https://api.firecrawl.dev/v2/search"
	defaultKagiEndpoint       = "https://kagi.com/api/v0/search"
	defaultAnspireEndpoint    = "https://plugin.anspire.cn/api/ntsearch/search"
	searxngSearchPath         = "/search"
	searchResponseMaxBytes    = 8 << 20
)

var webSearchProviderNames = map[string]string{
	config.WebSearchProviderDeepSeek:   "DeepSeek Search",
	config.WebSearchProviderTavily:     "Tavily",
	config.WebSearchProviderBrave:      "Brave Search",
	config.WebSearchProviderExa:        "Exa",
	config.WebSearchProviderBocha:      "Bocha",
	config.WebSearchProviderGoogle:     "Google PSE",
	config.WebSearchProviderSearXNG:    "SearXNG",
	config.WebSearchProviderSearch1API: "Search1API",
	config.WebSearchProviderJina:       "Jina Search",
	config.WebSearchProviderFirecrawl:  "Firecrawl",
	config.WebSearchProviderKagi:       "Kagi",
	config.WebSearchProviderAnspire:    "Anspire",
}

func providerAPIKey(provider config.WebSearchProviderConfig, envKeys ...string) string {
	if key := strings.TrimSpace(provider.APIKey); key != "" {
		return key
	}
	for _, envKey := range envKeys {
		if envKey == "" {
			continue
		}
		if key := strings.TrimSpace(os.Getenv(envKey)); key != "" {
			return key
		}
	}
	return ""
}

func providerEndpoint(provider config.WebSearchProviderConfig, fallback string) string {
	if endpoint := strings.TrimSpace(provider.Endpoint); endpoint != "" {
		return endpoint
	}
	return fallback
}

// providerReady 判断来源是否已启用且具备最小可用配置；
// 未启用或未配置的来源直接跳过，保持设置页勾选/开关是唯一启用入口。
func providerReady(provider config.WebSearchProviderConfig) bool {
	return provider.Enabled && provider.IsConfigured()
}

func providerDisplayName(id string) string {
	if name, ok := webSearchProviderNames[id]; ok {
		return name
	}
	return id
}

// searchDirectProviders 按配置顺序遍历直连搜索服务。
//
// 与 LobeHub SearchService.webSearch 对齐：单个来源报错或零结果时继续下一个，
// 全部失败/为空才视为本次直连检索失败。attempted 用于最终提示用户排查哪些来源。
func (t *WebSearchTool) searchDirectProviders(
	ctx context.Context,
	cfg config.WebSearchConfig,
	input WebSearchInput,
	maxResults int,
) (items []WebSearchResultItem, providerName string, attempted []string, lastErr error) {
	timeRange := normalizeSearchTimeRange(input.TimeRange)
	if timeRange == "" {
		timeRange = normalizeSearchTimeRange(cfg.TimeRange)
	}
	depths := providerDepths{
		search:  resolveTavilyDepth(cfg.TavilySearchDepth),
		extract: resolveTavilyDepth(cfg.TavilyExtractDepth),
	}
	for _, provider := range cfg.Providers {
		if !providerReady(provider) {
			continue
		}
		name := providerDisplayName(provider.ID)
		attempted = append(attempted, name)

		results, err := t.queryProviderWithParamFallback(ctx, provider, input, maxResults, timeRange, depths)
		if err != nil {
			lastErr = err
			continue
		}
		if len(results) > 0 {
			return results, name, attempted, nil
		}
		// 记录最后一次「成功但为空」的来源，全部来源为空时仍返回可读的空结果，
		// 而不是把整体误判成错误。
		providerName = name
	}
	return nil, providerName, attempted, lastErr
}

// providerSearchParams 是一次来源请求可选的高级过滤参数。
type providerSearchParams struct {
	categories []string
	engines    []string
	timeRange  string
}

// providerDepths 是 Tavily 的搜索/提取深度。其他来源忽略这两个值。
type providerDepths struct {
	search  string
	extract string
}

// resolveTavilyDepth 只按配置字段解析深度；空值或非法值回落到 basic。
// GUI 的可观测行为必须由设置页决定，不读取宿主机 TAVILY_* 环境变量。
func resolveTavilyDepth(configured string) string {
	switch strings.ToLower(strings.TrimSpace(configured)) {
	case config.WebSearchDepthAdvanced:
		return config.WebSearchDepthAdvanced
	default:
		return config.WebSearchDepthBasic
	}
}

// buildProviderParamAttempts 复刻 LobeHub 的零结果降参顺序：
// 先带全部分类、引擎与时间范围请求；为空时去掉 searchEngines；
// 仍为空时清空所有高级参数；再换下一个来源。
func buildProviderParamAttempts(categories, engines []string, timeRange string) []providerSearchParams {
	attempts := []providerSearchParams{{categories: categories, engines: engines, timeRange: timeRange}}
	add := func(candidate providerSearchParams) {
		for _, existing := range attempts {
			if existing.timeRange == candidate.timeRange &&
				slices.Equal(existing.categories, candidate.categories) &&
				slices.Equal(existing.engines, candidate.engines) {
				return
			}
		}
		attempts = append(attempts, candidate)
	}
	if len(engines) > 0 {
		add(providerSearchParams{categories: categories, timeRange: timeRange})
	}
	if len(categories) > 0 || len(engines) > 0 || timeRange != "" {
		add(providerSearchParams{})
	}
	return attempts
}

// queryProviderWithParamFallback 在单个来源内执行降参重试，并对每次结果做域名过滤。
func (t *WebSearchTool) queryProviderWithParamFallback(
	ctx context.Context,
	provider config.WebSearchProviderConfig,
	input WebSearchInput,
	maxResults int,
	timeRange string,
	depths providerDepths,
) ([]WebSearchResultItem, error) {
	for _, params := range buildProviderParamAttempts(input.Categories, input.SearchEngines, timeRange) {
		results, err := t.querySearchProvider(
			ctx, provider, input.Query, params.categories, params.engines, maxResults, params.timeRange, depths,
		)
		if err != nil {
			return nil, err
		}
		filtered := make([]WebSearchResultItem, 0, len(results))
		for _, item := range results {
			if !matchesDomainFilter(item.URL, input.AllowedDomains, input.BlockedDomains) {
				continue
			}
			filtered = append(filtered, item)
			if len(filtered) >= maxResults {
				break
			}
		}
		if len(filtered) > 0 {
			return filtered, nil
		}
	}
	return nil, nil
}

func (t *WebSearchTool) querySearchProvider(
	ctx context.Context,
	provider config.WebSearchProviderConfig,
	query string,
	categories []string,
	engines []string,
	maxResults int,
	timeRange string,
	depths providerDepths,
) ([]WebSearchResultItem, error) {
	switch provider.ID {
	case config.WebSearchProviderDeepSeek:
		return t.searchDeepSeek(ctx, provider, query, maxResults, timeRange)
	case config.WebSearchProviderTavily:
		return t.searchTavily(ctx, provider, query, categories, maxResults, timeRange, depths.search)
	case config.WebSearchProviderBrave:
		return t.searchBrave(ctx, provider, query, maxResults, timeRange)
	case config.WebSearchProviderExa:
		return t.searchExa(ctx, provider, query, categories, maxResults, timeRange)
	case config.WebSearchProviderBocha:
		return t.searchBocha(ctx, provider, query, maxResults, timeRange)
	case config.WebSearchProviderGoogle:
		return t.searchGoogle(ctx, provider, query, maxResults, timeRange)
	case config.WebSearchProviderSearXNG:
		return t.searchSearXNG(ctx, provider, query, categories, engines, maxResults, timeRange)
	case config.WebSearchProviderSearch1API:
		return t.searchSearch1API(ctx, provider, query, maxResults, timeRange)
	case config.WebSearchProviderJina:
		return t.searchJina(ctx, provider, query, maxResults)
	case config.WebSearchProviderFirecrawl:
		return t.searchFirecrawl(ctx, provider, query, maxResults, timeRange)
	case config.WebSearchProviderKagi:
		return t.searchKagi(ctx, provider, query, maxResults)
	case config.WebSearchProviderAnspire:
		return t.searchAnspire(ctx, provider, query, maxResults, timeRange)
	default:
		return nil, fmt.Errorf("unsupported search provider %q", provider.ID)
	}
}

// normalizeSearchTimeRange 把模型传入或设置页保存的时间范围收敛为 LobeHub 支持的枚举。
func normalizeSearchTimeRange(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "day", "week", "month", "year":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return ""
	}
}

// hasCategory 判断模型是否请求了某个搜索分类。
func hasCategory(categories []string, target string) bool {
	for _, category := range categories {
		if strings.EqualFold(strings.TrimSpace(category), target) {
			return true
		}
	}
	return false
}

// doSearchJSON 发起一次搜索 HTTP 请求并把响应解到 out。
func (t *WebSearchTool) doSearchJSON(
	ctx context.Context,
	method string,
	requestURL string,
	headers map[string]string,
	body any,
	out any,
) error {
	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(payload)
	}

	req, err := http.NewRequestWithContext(ctx, method, requestURL, reader)
	if err != nil {
		return fmt.Errorf("build request failed: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", config.UserAgent())
	for key, value := range headers {
		if strings.TrimSpace(key) != "" {
			req.Header.Set(key, value)
		}
	}

	client := t.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("请求失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("HTTP %s: %s", resp.Status, strings.TrimSpace(string(bodyBytes)))
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, searchResponseMaxBytes)).Decode(out); err != nil {
		return fmt.Errorf("解析响应失败: %w", err)
	}
	return nil
}

// searchDeepSeek 调用 DeepSeek 官方 Search API（POST /v1/tools/search）。
//
// 与其它来源不同，DeepSeek 的过滤不走独立字段：站点/语言/时间范围都要写进
// query 的检索语法（site:/lang:/after:/before:）。这里只把设置页的时间范围
// 翻译成 after:，域名过滤仍在统一的 matchesDomainFilter 里做。
func (t *WebSearchTool) searchDeepSeek(
	ctx context.Context,
	provider config.WebSearchProviderConfig,
	query string,
	maxResults int,
	timeRange string,
) ([]WebSearchResultItem, error) {
	apiKey := providerAPIKey(provider, "DEEPSEEK_API_KEY")
	body := map[string]any{
		"query":        deepSeekQueryWithTimeRange(query, timeRange),
		"count":        maxResults,
		"need_content": false,
	}
	var resp struct {
		Results []struct {
			Title    string `json:"title"`
			URL      string `json:"url"`
			Snippet  string `json:"snippet"`
			Summary  string `json:"summary"`
			SiteName string `json:"site_name"`
			Date     string `json:"date"`
		} `json:"results"`
	}
	err := t.doSearchJSON(ctx, http.MethodPost, providerEndpoint(provider, defaultDeepSeekEndpoint),
		map[string]string{"Authorization": "Bearer " + apiKey}, body, &resp)
	if err != nil {
		return nil, fmt.Errorf("DeepSeek: %w", err)
	}
	items := make([]WebSearchResultItem, 0, len(resp.Results))
	for _, result := range resp.Results {
		// snippet 是给人看的短摘要，summary 是给模型看的长摘要；
		// 结果会原样进模型上下文，优先用 summary，缺失时回落 snippet。
		snippet := strings.TrimSpace(result.Summary)
		if snippet == "" {
			snippet = strings.TrimSpace(result.Snippet)
		}
		items = append(items, WebSearchResultItem{
			URL:      result.URL,
			Title:    result.Title,
			Snippet:  snippet,
			SiteName: result.SiteName,
			Date:     result.Date,
		})
	}
	return items, nil
}

// deepSeekQueryWithTimeRange 把时间范围翻成 DeepSeek 检索语法的 after: 算子。
// 已经是 anytime 或空值时保持原样，避免往查询里塞模型没要求的约束。
func deepSeekQueryWithTimeRange(query, timeRange string) string {
	days := map[string]int{"day": 1, "week": 7, "month": 30, "year": 365}[timeRange]
	if days == 0 {
		return query
	}
	after := time.Now().AddDate(0, 0, -days).Format("2006-01-02")
	return strings.TrimSpace(query) + " after:" + after
}

func (t *WebSearchTool) searchTavily(
	ctx context.Context,
	provider config.WebSearchProviderConfig,
	query string,
	categories []string,
	maxResults int,
	timeRange string,
	searchDepth string,
) ([]WebSearchResultItem, error) {
	apiKey := providerAPIKey(provider, "TAVILY_API_KEY")
	body := map[string]any{
		"query":               query,
		"max_results":         maxResults,
		"include_answer":      false,
		"include_images":      false,
		"include_raw_content": false,
		"search_depth":        searchDepth,
	}
	if timeRange != "" && timeRange != "anytime" {
		body["time_range"] = timeRange
	}
	// Tavily 只接受 news / general 两个 topic；images/science 等分类不强行映射。
	if hasCategory(categories, "news") {
		body["topic"] = "news"
	} else if hasCategory(categories, "general") {
		body["topic"] = "general"
	}
	var resp struct {
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Content string `json:"content"`
		} `json:"results"`
	}
	err := t.doSearchJSON(ctx, http.MethodPost, providerEndpoint(provider, defaultTavilyEndpoint),
		map[string]string{"Authorization": "Bearer " + apiKey}, body, &resp)
	if err != nil {
		return nil, fmt.Errorf("Tavily: %w", err)
	}
	items := make([]WebSearchResultItem, 0, len(resp.Results))
	for _, result := range resp.Results {
		items = append(items, WebSearchResultItem{
			URL: result.URL, Title: result.Title, Snippet: result.Content,
		})
	}
	return items, nil
}

func braveFreshness(timeRange string) string {
	switch timeRange {
	case "day":
		return "pd"
	case "week":
		return "pw"
	case "month":
		return "pm"
	case "year":
		return "py"
	default:
		return ""
	}
}

func (t *WebSearchTool) searchBrave(
	ctx context.Context,
	provider config.WebSearchProviderConfig,
	query string,
	maxResults int,
	timeRange string,
) ([]WebSearchResultItem, error) {
	apiKey := providerAPIKey(provider, "BRAVE_API_KEY")
	endpoint, err := url.Parse(providerEndpoint(provider, defaultBraveEndpoint))
	if err != nil {
		return nil, fmt.Errorf("Brave: 接口地址不合法: %w", err)
	}
	params := endpoint.Query()
	params.Set("q", query)
	params.Set("count", fmt.Sprintf("%d", maxResults))
	params.Set("result_filter", "web")
	if freshness := braveFreshness(timeRange); freshness != "" {
		params.Set("freshness", freshness)
	}
	endpoint.RawQuery = params.Encode()

	var resp struct {
		Web struct {
			Results []struct {
				Title       string `json:"title"`
				URL         string `json:"url"`
				Description string `json:"description"`
			} `json:"results"`
		} `json:"web"`
	}
	err = t.doSearchJSON(ctx, http.MethodGet, endpoint.String(),
		map[string]string{"X-Subscription-Token": apiKey}, nil, &resp)
	if err != nil {
		return nil, fmt.Errorf("Brave: %w", err)
	}
	items := make([]WebSearchResultItem, 0, len(resp.Web.Results))
	for _, result := range resp.Web.Results {
		items = append(items, WebSearchResultItem{
			URL: result.URL, Title: result.Title, Snippet: result.Description,
		})
	}
	return items, nil
}

func exaDateRange(timeRange string) (start, end string) {
	days := map[string]int{"day": 1, "week": 7, "month": 30, "year": 365}[timeRange]
	if days == 0 {
		return "", ""
	}
	now := time.Now()
	return now.AddDate(0, 0, -days).UTC().Format(time.RFC3339), now.UTC().Format(time.RFC3339)
}

func (t *WebSearchTool) searchExa(
	ctx context.Context,
	provider config.WebSearchProviderConfig,
	query string,
	categories []string,
	maxResults int,
	timeRange string,
) ([]WebSearchResultItem, error) {
	apiKey := providerAPIKey(provider, "EXA_API_KEY")
	body := map[string]any{
		"query":      query,
		"numResults": maxResults,
		"type":       "auto",
		"contents": map[string]any{
			"text": map[string]any{"maxCharacters": 1000},
		},
	}
	if start, end := exaDateRange(timeRange); start != "" {
		body["startPublishedDate"] = start
		body["endPublishedDate"] = end
	}
	// Exa 当前只有 news 分类可与通用网页检索区分。
	if hasCategory(categories, "news") {
		body["category"] = "news"
	}
	var resp struct {
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Text    string `json:"text"`
			Summary string `json:"summary"`
		} `json:"results"`
	}
	err := t.doSearchJSON(ctx, http.MethodPost, providerEndpoint(provider, defaultExaEndpoint),
		map[string]string{"x-api-key": apiKey}, body, &resp)
	if err != nil {
		return nil, fmt.Errorf("Exa: %w", err)
	}
	items := make([]WebSearchResultItem, 0, len(resp.Results))
	for _, result := range resp.Results {
		snippet := result.Text
		if snippet == "" {
			snippet = result.Summary
		}
		items = append(items, WebSearchResultItem{
			URL: result.URL, Title: result.Title, Snippet: snippet,
		})
	}
	return items, nil
}

func bochaFreshness(timeRange string) string {
	switch timeRange {
	case "day":
		return "oneDay"
	case "week":
		return "oneWeek"
	case "month":
		return "oneMonth"
	case "year":
		return "oneYear"
	default:
		return ""
	}
}

func (t *WebSearchTool) searchBocha(
	ctx context.Context,
	provider config.WebSearchProviderConfig,
	query string,
	maxResults int,
	timeRange string,
) ([]WebSearchResultItem, error) {
	apiKey := providerAPIKey(provider, "BOCHA_API_KEY")
	body := map[string]any{
		"query":   query,
		"count":   maxResults,
		"summary": true,
	}
	if freshness := bochaFreshness(timeRange); freshness != "" {
		body["freshness"] = freshness
	}
	var resp struct {
		Data struct {
			WebPages struct {
				Value []struct {
					Name    string `json:"name"`
					URL     string `json:"url"`
					Snippet string `json:"snippet"`
					Summary string `json:"summary"`
				} `json:"value"`
			} `json:"webPages"`
		} `json:"data"`
	}
	err := t.doSearchJSON(ctx, http.MethodPost, providerEndpoint(provider, defaultBochaEndpoint),
		map[string]string{"Authorization": "Bearer " + apiKey}, body, &resp)
	if err != nil {
		return nil, fmt.Errorf("Bocha: %w", err)
	}
	items := make([]WebSearchResultItem, 0, len(resp.Data.WebPages.Value))
	for _, result := range resp.Data.WebPages.Value {
		snippet := result.Summary
		if snippet == "" {
			snippet = result.Snippet
		}
		items = append(items, WebSearchResultItem{
			URL: result.URL, Title: result.Name, Snippet: snippet,
		})
	}
	return items, nil
}

func googleDateRestrict(timeRange string) string {
	switch timeRange {
	case "day":
		return "d1"
	case "week":
		return "w1"
	case "month":
		return "m1"
	case "year":
		return "y1"
	default:
		return ""
	}
}

func (t *WebSearchTool) searchGoogle(
	ctx context.Context,
	provider config.WebSearchProviderConfig,
	query string,
	maxResults int,
	timeRange string,
) ([]WebSearchResultItem, error) {
	apiKey := providerAPIKey(provider, "GOOGLE_PSE_API_KEY")
	engineID := strings.TrimSpace(provider.EngineID)
	if engineID == "" {
		engineID = strings.TrimSpace(os.Getenv("GOOGLE_PSE_ENGINE_ID"))
	}
	endpoint, err := url.Parse(providerEndpoint(provider, defaultGoogleEndpoint))
	if err != nil {
		return nil, fmt.Errorf("Google PSE: 接口地址不合法: %w", err)
	}
	params := endpoint.Query()
	params.Set("q", query)
	params.Set("key", apiKey)
	params.Set("cx", engineID)
	params.Set("num", fmt.Sprintf("%d", maxResults))
	if restrict := googleDateRestrict(timeRange); restrict != "" {
		params.Set("dateRestrict", restrict)
	}
	endpoint.RawQuery = params.Encode()

	var resp struct {
		Items []struct {
			Title   string `json:"title"`
			Link    string `json:"link"`
			Snippet string `json:"snippet"`
		} `json:"items"`
	}
	if err := t.doSearchJSON(ctx, http.MethodGet, endpoint.String(), nil, nil, &resp); err != nil {
		return nil, fmt.Errorf("Google PSE: %w", err)
	}
	items := make([]WebSearchResultItem, 0, len(resp.Items))
	for _, result := range resp.Items {
		items = append(items, WebSearchResultItem{
			URL: result.Link, Title: result.Title, Snippet: result.Snippet,
		})
	}
	return items, nil
}

func searxngURL(base string) string {
	base = strings.TrimSpace(base)
	if base == "" {
		return ""
	}
	if strings.HasSuffix(strings.TrimRight(base, "/"), searxngSearchPath) {
		return base
	}
	return strings.TrimRight(base, "/") + searxngSearchPath
}

func (t *WebSearchTool) searchSearXNG(
	ctx context.Context,
	provider config.WebSearchProviderConfig,
	query string,
	categories []string,
	engines []string,
	maxResults int,
	timeRange string,
) ([]WebSearchResultItem, error) {
	base := providerEndpoint(provider, strings.TrimSpace(os.Getenv("SEARXNG_URL")))
	endpoint, err := url.Parse(searxngURL(base))
	if err != nil {
		return nil, fmt.Errorf("SearXNG: 接口地址不合法: %w", err)
	}
	params := endpoint.Query()
	params.Set("q", query)
	params.Set("format", "json")
	if len(categories) > 0 {
		params.Set("categories", strings.Join(categories, ","))
	} else {
		params.Set("categories", "general")
	}
	if len(engines) > 0 {
		params.Set("engines", strings.Join(engines, ","))
	}
	if timeRange != "" && timeRange != "anytime" {
		params.Set("time_range", timeRange)
	}
	endpoint.RawQuery = params.Encode()

	var resp struct {
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Content string `json:"content"`
		} `json:"results"`
	}
	if err := t.doSearchJSON(ctx, http.MethodGet, endpoint.String(), nil, nil, &resp); err != nil {
		return nil, fmt.Errorf("SearXNG: %w", err)
	}
	items := make([]WebSearchResultItem, 0, len(resp.Results))
	for _, result := range resp.Results {
		items = append(items, WebSearchResultItem{
			URL: result.URL, Title: result.Title, Snippet: result.Content,
		})
		if len(items) >= maxResults {
			break
		}
	}
	return items, nil
}

func search1APITimeRange(timeRange string) string {
	switch timeRange {
	case "day":
		return "day"
	case "week", "month":
		// Search1API 没有 week，按 LobeHub 的实现回退到 month。
		return "month"
	case "year":
		return "year"
	default:
		return ""
	}
}

func (t *WebSearchTool) searchSearch1API(
	ctx context.Context,
	provider config.WebSearchProviderConfig,
	query string,
	maxResults int,
	timeRange string,
) ([]WebSearchResultItem, error) {
	apiKey := providerAPIKey(provider, "SEARCH1API_SEARCH_API_KEY", "SEARCH1API_API_KEY")
	item := map[string]any{
		"query":         query,
		"max_results":   maxResults,
		"crawl_results": 0,
		"image":         false,
	}
	if mapped := search1APITimeRange(timeRange); mapped != "" {
		item["time_range"] = mapped
	}
	var resp struct {
		Results []struct {
			Success bool `json:"success"`
			Data    *struct {
				Results []struct {
					Title   string `json:"title"`
					Link    string `json:"link"`
					Content string `json:"content"`
					Snippet string `json:"snippet"`
				} `json:"results"`
			} `json:"data"`
		} `json:"results"`
	}
	err := t.doSearchJSON(ctx, http.MethodPost, providerEndpoint(provider, defaultSearch1APIEndpoint),
		map[string]string{"Authorization": "Bearer " + apiKey}, []map[string]any{item}, &resp)
	if err != nil {
		return nil, fmt.Errorf("Search1API: %w", err)
	}
	items := make([]WebSearchResultItem, 0, maxResults)
	for _, group := range resp.Results {
		if !group.Success || group.Data == nil {
			continue
		}
		for _, result := range group.Data.Results {
			snippet := result.Content
			if snippet == "" {
				snippet = result.Snippet
			}
			items = append(items, WebSearchResultItem{
				URL: result.Link, Title: result.Title, Snippet: snippet,
			})
			if len(items) >= maxResults {
				return items, nil
			}
		}
	}
	return items, nil
}

func jinaEndpoint(provider config.WebSearchProviderConfig) string {
	endpoint := providerEndpoint(provider, defaultJinaEndpoint)
	if strings.HasSuffix(endpoint, "/") {
		return endpoint
	}
	return endpoint + "/"
}

func (t *WebSearchTool) searchJina(
	ctx context.Context,
	provider config.WebSearchProviderConfig,
	query string,
	maxResults int,
) ([]WebSearchResultItem, error) {
	apiKey := providerAPIKey(provider, "JINA_READER_API_KEY", "JINA_API_KEY")
	headers := map[string]string{
		"Authorization":  "Bearer " + apiKey,
		"X-Respond-With": "no-content",
	}
	var resp struct {
		Data []struct {
			Title       string `json:"title"`
			URL         string `json:"url"`
			Description string `json:"description"`
			Content     string `json:"content"`
		} `json:"data"`
	}
	if err := t.doSearchJSON(ctx, http.MethodPost, jinaEndpoint(provider),
		headers, map[string]string{"q": query}, &resp); err != nil {
		return nil, fmt.Errorf("Jina Search: %w", err)
	}
	items := make([]WebSearchResultItem, 0, len(resp.Data))
	for _, result := range resp.Data {
		snippet := result.Description
		if snippet == "" {
			snippet = result.Content
		}
		items = append(items, WebSearchResultItem{
			URL: result.URL, Title: result.Title, Snippet: snippet,
		})
		if len(items) >= maxResults {
			break
		}
	}
	return items, nil
}

func firecrawlTBS(timeRange string) string {
	switch timeRange {
	case "day":
		return "qdr:d"
	case "week":
		return "qdr:w"
	case "month":
		return "qdr:m"
	case "year":
		return "qdr:y"
	default:
		return ""
	}
}

func (t *WebSearchTool) searchFirecrawl(
	ctx context.Context,
	provider config.WebSearchProviderConfig,
	query string,
	maxResults int,
	timeRange string,
) ([]WebSearchResultItem, error) {
	apiKey := providerAPIKey(provider, "FIRECRAWL_API_KEY")
	body := map[string]any{
		"query":   query,
		"limit":   maxResults,
		"sources": []map[string]string{{"type": "web"}, {"type": "news"}},
	}
	if tbs := firecrawlTBS(timeRange); tbs != "" {
		body["tbs"] = tbs
	}
	var resp struct {
		Data struct {
			Web []struct {
				Title       string `json:"title"`
				URL         string `json:"url"`
				Description string `json:"description"`
				Markdown    string `json:"markdown"`
			} `json:"web"`
			News []struct {
				Title    string `json:"title"`
				URL      string `json:"url"`
				Snippet  string `json:"snippet"`
				Markdown string `json:"markdown"`
			} `json:"news"`
			Images []struct {
				Title    string `json:"title"`
				ImageURL string `json:"imageUrl"`
				URL      string `json:"url"`
			} `json:"images"`
		} `json:"data"`
	}
	err := t.doSearchJSON(ctx, http.MethodPost, providerEndpoint(provider, defaultFirecrawlEndpoint),
		map[string]string{"Authorization": "Bearer " + apiKey}, body, &resp)
	if err != nil {
		return nil, fmt.Errorf("Firecrawl: %w", err)
	}
	items := make([]WebSearchResultItem, 0, maxResults)
	for _, result := range resp.Data.Web {
		snippet := result.Description
		if snippet == "" {
			snippet = result.Markdown
		}
		items = append(items, WebSearchResultItem{
			URL: result.URL, Title: result.Title, Snippet: snippet,
		})
		if len(items) >= maxResults {
			return items, nil
		}
	}
	for _, result := range resp.Data.News {
		snippet := result.Snippet
		if snippet == "" {
			snippet = result.Markdown
		}
		items = append(items, WebSearchResultItem{
			URL: result.URL, Title: result.Title, Snippet: snippet,
		})
		if len(items) >= maxResults {
			break
		}
	}
	for _, result := range resp.Data.Images {
		imageURL := result.ImageURL
		if imageURL == "" {
			imageURL = result.URL
		}
		items = append(items, WebSearchResultItem{
			URL: imageURL, Title: result.Title, Snippet: result.Title,
		})
		if len(items) >= maxResults {
			break
		}
	}
	return items, nil
}

func (t *WebSearchTool) searchKagi(
	ctx context.Context,
	provider config.WebSearchProviderConfig,
	query string,
	maxResults int,
) ([]WebSearchResultItem, error) {
	apiKey := providerAPIKey(provider, "KAGI_API_KEY")
	endpoint, err := url.Parse(providerEndpoint(provider, defaultKagiEndpoint))
	if err != nil {
		return nil, fmt.Errorf("Kagi: 接口地址不合法: %w", err)
	}
	params := endpoint.Query()
	params.Set("q", query)
	params.Set("limit", fmt.Sprintf("%d", maxResults))
	endpoint.RawQuery = params.Encode()

	var resp struct {
		Data []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Snippet string `json:"snippet"`
		} `json:"data"`
	}
	if err := t.doSearchJSON(ctx, http.MethodGet, endpoint.String(),
		map[string]string{"Authorization": "Bot " + apiKey}, nil, &resp); err != nil {
		return nil, fmt.Errorf("Kagi: %w", err)
	}
	items := make([]WebSearchResultItem, 0, len(resp.Data))
	for _, result := range resp.Data {
		items = append(items, WebSearchResultItem{
			URL: result.URL, Title: result.Title, Snippet: result.Snippet,
		})
		if len(items) >= maxResults {
			break
		}
	}
	return items, nil
}

func anspireTimeRange(timeRange string) (from, to string) {
	days := map[string]int{"day": 1, "week": 7, "month": 30, "year": 365}[timeRange]
	if days == 0 {
		return "", ""
	}
	now := time.Now().UTC()
	format := func(v time.Time) string {
		return v.Format("2006-01-02 15:04:05")
	}
	return format(now.AddDate(0, 0, -days)), format(now)
}

func (t *WebSearchTool) searchAnspire(
	ctx context.Context,
	provider config.WebSearchProviderConfig,
	query string,
	maxResults int,
	timeRange string,
) ([]WebSearchResultItem, error) {
	apiKey := providerAPIKey(provider, "ANSPIRE_API_KEY")
	endpoint, err := url.Parse(providerEndpoint(provider, defaultAnspireEndpoint))
	if err != nil {
		return nil, fmt.Errorf("Anspire: 接口地址不合法: %w", err)
	}
	params := endpoint.Query()
	params.Set("query", query)
	params.Set("top_k", fmt.Sprintf("%d", maxResults))
	params.Set("mode", "0")
	if from, to := anspireTimeRange(timeRange); from != "" {
		params.Set("FromTime", from)
		params.Set("ToTime", to)
	}
	endpoint.RawQuery = params.Encode()

	var resp struct {
		Results []struct {
			Title   string  `json:"title"`
			URL     string  `json:"url"`
			Content string  `json:"content"`
			Score   float64 `json:"score"`
		} `json:"results"`
	}
	if err := t.doSearchJSON(ctx, http.MethodGet, endpoint.String(),
		map[string]string{"Authorization": "Bearer " + apiKey}, nil, &resp); err != nil {
		return nil, fmt.Errorf("Anspire: %w", err)
	}
	items := make([]WebSearchResultItem, 0, len(resp.Results))
	for _, result := range resp.Results {
		items = append(items, WebSearchResultItem{
			URL: result.URL, Title: result.Title, Snippet: result.Content,
		})
		if len(items) >= maxResults {
			break
		}
	}
	return items, nil
}
