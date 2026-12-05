package builtin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/tools"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	defaultMaxFetchBytes         = 2 * 1024 * 1024 // 2MB
	maxAllowedFetchBytes         = 5 * 1024 * 1024 // 5MB
	defaultFetchTimeout          = 15 * time.Second
	defaultRemoteFetchTimeout    = 60 * time.Second
	defaultUserAgent             = "Mozilla/5.0 (compatible; ZCode-WebFetch/1.0; +https://github.com/egoist/mygo)"
	defaultTavilyExtractEndpoint = "https://api.tavily.com/extract"
	defaultDeepSeekFetchEndpoint = "https://api.deepseek.com/v1/tools/fetch"
)

// WebFetchInput 输入参数
type WebFetchInput struct {
	URL    string `json:"url"`
	Prompt string `json:"prompt,omitempty"`
	// MaxBytes 限制从网络读取的响应体字节数，与输出字符窗口无关。
	MaxBytes int `json:"max_bytes,omitempty"`
	// OffsetChars 分页起点（字符下标，从 0 开始），用于续读超长正文。
	OffsetChars int `json:"offset_chars,omitempty"`
	// MaxChars 单次返回的字符窗口，默认 80000，上限 200000。
	MaxChars int `json:"max_chars,omitempty"`
}

// WebFetchTool 网页内容抓取与正文提取工具
type WebFetchTool struct {
	cache               *WebFetchCache
	allowPrivateForTest bool // 仅在单元测试环境下允许本地 mock server
	// directHTTPClient 仅单测注入：替换直连抓取客户端；为空走 buildSafeClient。
	directHTTPClient *http.Client
	// WebSearchConfigProvider 可选：读取同 ID 搜索来源的 API Key 与 Tavily 深度。
	WebSearchConfigProvider func() config.WebSearchConfig
	// WebFetchConfigProvider 可选：读取网页抓取来源模式与回退链。
	WebFetchConfigProvider func() config.WebFetchConfig
	// HTTPClient 可选：自定义第三方抓取请求客户端（单测注入）。
	HTTPClient *http.Client
	// tavilyExtractEndpoint 单元测试覆盖 Tavily Extract 地址；生产为空走官方端点。
	tavilyExtractEndpoint string
	// deepSeekFetchEndpoint 单元测试覆盖 DeepSeek Fetch 地址；生产为空走官方端点。
	deepSeekFetchEndpoint string
}

// NewWebFetchTool 创建 WebFetchTool 实例
func NewWebFetchTool() *WebFetchTool {
	return &WebFetchTool{
		cache: NewWebFetchCache(100, 15*time.Minute),
	}
}

// Metadata 返回工具元数据
func (t *WebFetchTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           "web_fetch",
		Category:       "网络检索",
		DisplayTitle:   "web_fetch",
		Icon:           "globe",
		Description:    "获取指定 URL 网页内容，提取正文并转换为结构化 Markdown 文本；默认直连抓取，失败时可按设置回退到 DeepSeek Fetch / Tavily Extract；超长正文按 offset_chars 分页续读，内置防 SSRF 与 15 分钟缓存。",
		ReadOnly:       true,
		Destructive:    false,
		ConcurrentSafe: true,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"url": map[string]interface{}{
					"type":        "string",
					"description": "要抓取内容的公网 HTTP 或 HTTPS 网址",
				},
				"prompt": map[string]interface{}{
					"type":        "string",
					"description": "可选：对抓取内容提取或关注的重点提炼提示",
				},
				"max_bytes": map[string]interface{}{
					"type":        "integer",
					"description": "可选：从网络读取的响应体字节上限，默认 2097152 (2MB)，最大 5242880 (5MB)；与输出字符窗口无关",
				},
				"offset_chars": map[string]interface{}{
					"type":        "integer",
					"description": "可选：分页起点（字符下标，从 0 开始）。上次结果提示「继续读取请传 offset_chars=N」时填 N 读下一段",
				},
				"max_chars": map[string]interface{}{
					"type":        "integer",
					"description": "可选：单次返回的正文窗口字符数，默认 80000，上限 200000；正文未超过窗口时一次返回全文",
				},
			},
			"required": []string{"url"},
		},
	}
}

// Execute 执行网页抓取
func (t *WebFetchTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var input WebFetchInput
	if err := json.Unmarshal(rawInput, &input); err != nil {
		return "", fmt.Errorf("invalid web_fetch input: %w", err)
	}

	targetURL := strings.TrimSpace(input.URL)
	if targetURL == "" {
		return "", fmt.Errorf("url cannot be empty")
	}

	// 1. SSRF 与 URL 合法性预检
	if !t.allowPrivateForTest {
		if _, err := ValidateWebFetchURL(targetURL); err != nil {
			return "", err
		}
	} else {
		// 测试模式仅做基本协议校验
		parsed, err := url.ParseRequestURI(targetURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return "", fmt.Errorf("invalid URL format: %v", err)
		}
	}

	// 2. 检查 15 分钟内存缓存。缓存保存的是全文，分页在渲染输出时应用，
	//    因此同一 URL 的后续 offset_chars 请求不会再打网络。
	if cached, ok := t.cache.Get(targetURL); ok {
		return t.renderCached(cached, input), nil
	}

	// 3. 计算大小上限
	maxBytes := defaultMaxFetchBytes
	if input.MaxBytes > 0 {
		maxBytes = min(input.MaxBytes, maxAllowedFetchBytes)
	}

	// 4. 按配置选择抓取路径。auto 保持旧行为：直连优先，失败后回退到
	//    已启用的第三方来源；provider 模式直接跳过直连。
	fetchCfg := t.webFetchConfig()
	source := fetchCfg.Source
	if source == "" {
		source = config.WebFetchSourceAuto
	}
	directAttempted := source != config.WebFetchSourceProvider
	var directErr error
	if directAttempted {
		out, err := t.fetchDirect(ctx, targetURL, input, maxBytes)
		if err == nil {
			return out, nil
		}
		directErr = err
		if source == config.WebFetchSourceDirect {
			return "", err
		}
	} else {
		directErr = fmt.Errorf("web_fetch 直连已关闭（source=provider）")
	}

	return t.fetchWithProviders(ctx, targetURL, input, directErr, directAttempted, fetchCfg)
}

// webFetchConfig 读取并归一化抓取配置。未注入 provider 时使用默认值，
// 保持旧行为（直连优先 + Tavily Extract 兜底）。
func (t *WebFetchTool) webFetchConfig() config.WebFetchConfig {
	cfg := config.DefaultWebFetchConfig()
	if t.WebFetchConfigProvider != nil {
		cfg = t.WebFetchConfigProvider()
	}
	cfg.Normalize()
	return cfg
}

// webSearchConfig 读取搜索配置，仅用于复用同 ID 来源的 API Key 与 Tavily 深度。
func (t *WebFetchTool) webSearchConfig() config.WebSearchConfig {
	cfg := config.DefaultWebSearchConfig()
	if t.WebSearchConfigProvider != nil {
		cfg = t.WebSearchConfigProvider()
	}
	cfg.Normalize()
	return cfg
}

// fetchDirect 执行内置直连抓取：安全 HTTP 请求 + HTML/文本转 Markdown。
func (t *WebFetchTool) fetchDirect(ctx context.Context, targetURL string, input WebFetchInput, maxBytes int) (string, error) {
	client := t.buildSafeClient()
	if t.directHTTPClient != nil {
		client = t.directHTTPClient
	}

	reqCtx, cancel := context.WithTimeout(ctx, defaultFetchTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, targetURL, nil)
	if err != nil {
		return "", fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/json,text/plain;q=0.9,*/*;q=0.8")

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("HTTP %d %s for URL %q", resp.StatusCode, http.StatusText(resp.StatusCode), targetURL)
	}

	contentType := resp.Header.Get("Content-Type")

	// 限制响应体读取上限
	limitedReader := io.LimitReader(resp.Body, int64(maxBytes+1))
	body, err := io.ReadAll(limitedReader)
	if err != nil {
		return "", fmt.Errorf("failed to read response body: %w", err)
	}

	if len(body) > maxBytes {
		body = body[:maxBytes]
	}

	// 5. 提取内容转换为 Markdown
	extracted, err := ExtractContent(body, contentType)
	if err != nil {
		return "", fmt.Errorf("failed to extract content: %w", err)
	}
	if strings.TrimSpace(extracted) == "" {
		return "", fmt.Errorf("页面正文为空，未提取到可读内容")
	}

	// 6. 缓存保存全文而非窗口：同一 URL 的续读请求（offset_chars）才不会重复抓取，
	//    也不会因为先读第 1 页就丢掉后面的内容。
	finalURL := resp.Request.URL.String()
	t.cache.Put(targetURL, CachedWebFetchResult{
		FinalURL:    finalURL,
		Status:      resp.StatusCode,
		ContentType: contentType,
		Content:     extracted,
		CachedAt:    time.Now(),
	})

	// 7. 组织最终输出：按 offset_chars/max_chars 切出本次窗口
	return t.renderContent(finalURL, resp.StatusCode, contentType, extracted, input), nil
}

// renderCached 用缓存全文渲染本次窗口，命中缓存时在头部标注时间。
func (t *WebFetchTool) renderCached(cached CachedWebFetchResult, input WebFetchInput) string {
	out := t.renderContent(cached.FinalURL, cached.Status, cached.ContentType, cached.Content, input)
	if cached.CachedAt.IsZero() {
		return out
	}
	return fmt.Sprintf("[Cache Hit - %s]\n%s", cached.CachedAt.Format("15:04:05"), out)
}

// renderContent 组装工具输出：元信息头 + 正文窗口。
// 分页提示由 SliceContent 附在正文尾部，这里只负责头部字段与窗口选择。
func (t *WebFetchTool) renderContent(finalURL string, status int, contentType, fullContent string, input WebFetchInput) string {
	maxChars := input.MaxChars
	if maxChars <= 0 {
		maxChars = defaultMaxOutputChars
	}
	maxChars = min(max(maxChars, minMaxOutputChars), maxAllowedOutputChars)

	window := SliceContent(fullContent, input.OffsetChars, maxChars)

	var out strings.Builder
	out.WriteString(fmt.Sprintf("URL: %s\n", finalURL))
	out.WriteString(fmt.Sprintf("Status: %d\n", status))
	out.WriteString(fmt.Sprintf("Content-Type: %s\n", contentType))
	out.WriteString(fmt.Sprintf("Chars: %d-%d / %d\n", window.Offset, window.EndChar, window.TotalChars))
	if input.Prompt != "" {
		out.WriteString(fmt.Sprintf("Prompt/Focus: %s\n", input.Prompt))
	}
	out.WriteString("\n")
	out.WriteString(window.Content)
	return out.String()
}

// fetchWithProviders 按配置顺序调用第三方抓取来源。
//
// 只有启用且能取到 API Key 的来源才会发请求。auto 模式下所有来源都不可用时
// 返回直连错误，不把根因伪装成第三方不可用；provider 模式下则明确提示缺少
// 来源或 Key，便于用户去设置页补齐。
func (t *WebFetchTool) fetchWithProviders(
	ctx context.Context,
	targetURL string,
	input WebFetchInput,
	directErr error,
	directAttempted bool,
	cfg config.WebFetchConfig,
) (string, error) {
	searchCfg := t.webSearchConfig()
	enabledCount := 0
	keyedCount := 0
	var lastErr error

	for _, provider := range cfg.Providers {
		if !provider.Enabled {
			continue
		}
		enabledCount++
		apiKey := webFetchProviderAPIKey(provider.ID, searchCfg)
		if strings.TrimSpace(apiKey) == "" {
			continue
		}
		keyedCount++

		content, finalURL, err := t.fetchWithProvider(ctx, provider.ID, targetURL, apiKey, searchCfg)
		if err != nil {
			lastErr = err
			continue
		}
		if strings.TrimSpace(content) == "" {
			lastErr = fmt.Errorf("%s 未返回正文", webFetchProviderDisplayName(provider.ID))
			continue
		}

		contentType := webFetchProviderContentType(provider.ID, directAttempted)
		t.cache.Put(targetURL, CachedWebFetchResult{
			FinalURL:    finalURL,
			Status:      http.StatusOK,
			ContentType: contentType,
			Content:     content,
			CachedAt:    time.Now(),
		})
		return t.renderContent(finalURL, http.StatusOK, contentType, content, input), nil
	}

	if lastErr != nil {
		if directErr != nil {
			return "", fmt.Errorf("%w（%s）", directErr, lastErr.Error())
		}
		return "", lastErr
	}
	if keyedCount == 0 {
		if directAttempted {
			// 保持旧行为：没有可用第三方 Key 时，最终错误就是直连根因，
			// 不额外提某个具体服务名。
			return "", directErr
		}
		if enabledCount == 0 {
			return "", fmt.Errorf("web_fetch: 当前配置为仅第三方抓取，但没有启用任何来源；请启用 DeepSeek 或 Tavily")
		}
		return "", fmt.Errorf("web_fetch: 已启用的抓取来源缺少 API Key；请在上方联网搜索来源中填写对应 Key")
	}
	if directErr != nil {
		return "", directErr
	}
	return "", fmt.Errorf("web_fetch: 抓取来源未返回正文")
}

func webFetchProviderAPIKey(id string, cfg config.WebSearchConfig) string {
	switch id {
	case config.WebFetchProviderDeepSeek:
		return providerAPIKey(findProvider(cfg.Providers, config.WebSearchProviderDeepSeek), "DEEPSEEK_API_KEY")
	case config.WebFetchProviderTavily:
		return providerAPIKey(findProvider(cfg.Providers, config.WebSearchProviderTavily), "TAVILY_API_KEY")
	default:
		return ""
	}
}

func webFetchProviderDisplayName(id string) string {
	switch id {
	case config.WebFetchProviderDeepSeek:
		return "DeepSeek Fetch"
	case config.WebFetchProviderTavily:
		return "Tavily Extract"
	default:
		return id
	}
}

func webFetchProviderContentType(id string, fallback bool) string {
	switch id {
	case config.WebFetchProviderDeepSeek:
		if fallback {
			return "text/markdown (DeepSeek Fetch fallback)"
		}
		return "text/markdown (DeepSeek Fetch)"
	case config.WebFetchProviderTavily:
		if fallback {
			return "text/markdown (Tavily Extract fallback)"
		}
		return "text/markdown (Tavily Extract)"
	default:
		return "text/markdown"
	}
}

func (t *WebFetchTool) fetchWithProvider(
	ctx context.Context,
	id string,
	targetURL string,
	apiKey string,
	searchCfg config.WebSearchConfig,
) (string, string, error) {
	switch id {
	case config.WebFetchProviderDeepSeek:
		return t.fetchDeepSeek(ctx, targetURL, apiKey)
	case config.WebFetchProviderTavily:
		return t.fetchTavily(ctx, targetURL, apiKey, searchCfg)
	default:
		return "", "", fmt.Errorf("unsupported web_fetch provider %q", id)
	}
}

// fetchDeepSeek 调用 DeepSeek 官方网页抓取接口 POST /v1/tools/fetch。
// 请求体只有 url，响应返回 title 与 Markdown content。
func (t *WebFetchTool) fetchDeepSeek(ctx context.Context, targetURL, apiKey string) (string, string, error) {
	payload, err := json.Marshal(map[string]any{"url": targetURL})
	if err != nil {
		return "", "", err
	}

	reqCtx, cancel := context.WithTimeout(ctx, defaultRemoteFetchTimeout)
	defer cancel()
	endpoint := strings.TrimSpace(t.deepSeekFetchEndpoint)
	if endpoint == "" {
		endpoint = defaultDeepSeekFetchEndpoint
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", "", fmt.Errorf("DeepSeek Fetch 请求构造失败: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", config.UserAgent())

	client := t.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("DeepSeek Fetch 请求失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(maxAllowedFetchBytes)))
	if err != nil {
		return "", "", fmt.Errorf("DeepSeek Fetch 读取响应失败: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", fmt.Errorf("DeepSeek Fetch HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed struct {
		Title   string `json:"title"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", "", fmt.Errorf("DeepSeek Fetch 响应解析失败: %w", err)
	}
	content := strings.TrimSpace(parsed.Content)
	if content == "" {
		return "", "", fmt.Errorf("DeepSeek Fetch 未返回正文")
	}
	return content, targetURL, nil
}

// fetchTavily 调用 Tavily Extract。API Key 与抓取深度复用 WebSearch 中
// Tavily 来源的配置，避免设置页出现第二份凭证。
func (t *WebFetchTool) fetchTavily(
	ctx context.Context,
	targetURL string,
	apiKey string,
	searchCfg config.WebSearchConfig,
) (string, string, error) {
	depth := resolveTavilyDepth(searchCfg.TavilyExtractDepth)
	payload, err := json.Marshal(map[string]any{
		"urls":           targetURL,
		"extract_depth":  depth,
		"include_images": false,
	})
	if err != nil {
		return "", "", err
	}

	reqCtx, cancel := context.WithTimeout(ctx, defaultRemoteFetchTimeout)
	defer cancel()
	endpoint := strings.TrimSpace(t.tavilyExtractEndpoint)
	if endpoint == "" {
		endpoint = defaultTavilyExtractEndpoint
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", "", fmt.Errorf("Tavily Extract 请求构造失败: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", config.UserAgent())

	client := t.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("Tavily Extract 请求失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(maxAllowedFetchBytes)))
	if err != nil {
		return "", "", fmt.Errorf("Tavily Extract 读取响应失败: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", fmt.Errorf("Tavily Extract HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed struct {
		Results []struct {
			URL        string `json:"url"`
			RawContent string `json:"raw_content"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", "", fmt.Errorf("Tavily Extract 响应解析失败: %w", err)
	}
	finalURL := targetURL
	for _, result := range parsed.Results {
		if strings.TrimSpace(result.RawContent) == "" {
			continue
		}
		if strings.TrimSpace(result.URL) != "" {
			finalURL = result.URL
		}
		return strings.TrimSpace(result.RawContent), finalURL, nil
	}
	return "", "", fmt.Errorf("Tavily Extract 未返回正文")
}

// findProvider 返回指定 ID 的来源配置；找不到时返回空配置（仍可通过环境变量取 Key）。
func findProvider(providers []config.WebSearchProviderConfig, id string) config.WebSearchProviderConfig {
	for _, provider := range providers {
		if provider.ID == id {
			return provider
		}
	}
	return config.WebSearchProviderConfig{ID: id}
}

// buildSafeClient 构造具备安全 Dial 和重定向防逃逸机制的 HTTP Client
func (t *WebFetchTool) buildSafeClient() *http.Client {
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}

	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if t.allowPrivateForTest {
				return dialer.DialContext(ctx, network, addr)
			}

			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}

			// 解析并校验实际 IP，防御 DNS 重绑定攻击
			ips, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
			if err != nil {
				return nil, fmt.Errorf("DNS lookup failed for %s: %w", host, err)
			}

			var dialIP net.IP
			for _, ip := range ips {
				if !IsPublicOrFakeIP(ip) {
					return nil, fmt.Errorf("egress blocked: resolved to private/forbidden IP %s", ip.String())
				}
				if dialIP == nil && !fakeIPCIDR.Contains(ip.To4()) {
					dialIP = ip
				}
			}
			if dialIP == nil {
				for _, ip := range ips {
					if IsPublicOrFakeIP(ip) {
						dialIP = ip
						break
					}
				}
			}

			return dialer.DialContext(ctx, network, net.JoinHostPort(dialIP.String(), port))
		},
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 12 * time.Second,
		MaxIdleConns:          10,
		IdleConnTimeout:       30 * time.Second,
	}

	return &http.Client{
		Transport: transport,
		Timeout:   defaultFetchTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("stopped after 5 redirects")
			}
			if !t.allowPrivateForTest {
				if _, err := ValidateWebFetchURL(req.URL.String()); err != nil {
					return fmt.Errorf("redirect blocked: %w", err)
				}
			}
			return nil
		},
	}
}
