package builtin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"zcode-go/internal/config"
	"zcode-go/internal/tools"
)

const (
	defaultMaxFetchBytes         = 2 * 1024 * 1024 // 2MB
	maxAllowedFetchBytes         = 5 * 1024 * 1024 // 5MB
	defaultFetchTimeout          = 15 * time.Second
	defaultUserAgent             = "Mozilla/5.0 (compatible; ZCode-WebFetch/1.0; +https://github.com/egoist/mygo)"
	defaultTavilyExtractEndpoint = "https://api.tavily.com/extract"
)

// WebFetchInput 输入参数
type WebFetchInput struct {
	URL      string `json:"url"`
	Prompt   string `json:"prompt,omitempty"`
	MaxBytes int    `json:"max_bytes,omitempty"`
}

// WebFetchTool 网页内容抓取与正文提取工具
type WebFetchTool struct {
	cache               *WebFetchCache
	allowPrivateForTest bool // 仅在单元测试环境下允许本地 mock server
	// directHTTPClient 仅单测注入：替换直连抓取客户端；为空走 buildSafeClient。
	directHTTPClient *http.Client
	// WebSearchConfigProvider 可选：读取 Tavily Key 与 extract_depth，用于直连失败时兜底。
	WebSearchConfigProvider func() config.WebSearchConfig
	// HTTPClient 可选：自定义 Tavily Extract 请求客户端（单测注入）。
	HTTPClient *http.Client
	// tavilyExtractEndpoint 单元测试覆盖 Tavily Extract 地址；生产为空走官方端点。
	tavilyExtractEndpoint string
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
		Description:    "获取指定 URL 网页内容，提取正文并转换为结构化 Markdown 文本，内置防 SSRF 与 15 分钟缓存。",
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
					"description": "可选：最大读取字节限制，默认 2097152 (2MB)，最大 5242880 (5MB)",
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

	// 2. 检查 15 分钟内存缓存
	if cached, ok := t.cache.Get(targetURL); ok {
		var b strings.Builder
		b.WriteString(fmt.Sprintf("[Cache Hit - %s]\n", cached.CachedAt.Format("15:04:05")))
		b.WriteString(fmt.Sprintf("URL: %s\n", cached.FinalURL))
		b.WriteString(fmt.Sprintf("Content-Type: %s\n", cached.ContentType))
		if input.Prompt != "" {
			b.WriteString(fmt.Sprintf("Prompt/Focus: %s\n", input.Prompt))
		}
		b.WriteString("\n")
		b.WriteString(cached.Content)
		return b.String(), nil
	}

	// 3. 计算大小上限
	maxBytes := defaultMaxFetchBytes
	if input.MaxBytes > 0 {
		maxBytes = min(input.MaxBytes, maxAllowedFetchBytes)
	}

	// 4. 发起安全 HTTP 请求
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
		return t.extractWithTavily(ctx, targetURL, input, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return t.extractWithTavily(ctx, targetURL, input,
			fmt.Errorf("HTTP %d %s for URL %q", resp.StatusCode, http.StatusText(resp.StatusCode), targetURL))
	}

	contentType := resp.Header.Get("Content-Type")

	// 限制响应体读取上限
	limitedReader := io.LimitReader(resp.Body, int64(maxBytes+1))
	body, err := io.ReadAll(limitedReader)
	if err != nil {
		return t.extractWithTavily(ctx, targetURL, input, fmt.Errorf("failed to read response body: %w", err))
	}

	if len(body) > maxBytes {
		body = body[:maxBytes]
	}

	// 5. 提取内容转换为 Markdown
	extracted, err := ExtractContent(body, contentType)
	if err != nil {
		return t.extractWithTavily(ctx, targetURL, input, fmt.Errorf("failed to extract content: %w", err))
	}
	if strings.TrimSpace(extracted) == "" {
		return t.extractWithTavily(ctx, targetURL, input, fmt.Errorf("页面正文为空，未提取到可读内容"))
	}

	// 安全截断字符数（防止几百 KB 文本全部灌入 prompt）
	truncatedContent, _ := TruncateContent(extracted, defaultMaxOutputChars)

	// 6. 写入内存缓存
	finalURL := resp.Request.URL.String()
	t.cache.Put(targetURL, CachedWebFetchResult{
		FinalURL:    finalURL,
		Status:      resp.StatusCode,
		ContentType: contentType,
		Content:     truncatedContent,
		CachedAt:    time.Now(),
	})

	// 7. 组织最终输出
	var out strings.Builder
	out.WriteString(fmt.Sprintf("URL: %s\n", finalURL))
	out.WriteString(fmt.Sprintf("Status: %d\n", resp.StatusCode))
	out.WriteString(fmt.Sprintf("Content-Type: %s\n", contentType))
	if input.Prompt != "" {
		out.WriteString(fmt.Sprintf("Prompt/Focus: %s\n", input.Prompt))
	}
	out.WriteString("\n")
	out.WriteString(truncatedContent)

	return out.String(), nil
}

// extractWithTavily 在直连抓取失败时改用 Tavily Extract 兜底。
//
// 触发条件：HTTP 错误、TLS/DNS/代理失败、正文为空。未配置 Tavily Key 时不发请求，
// 直接把直连错误返回给模型，避免把根因伪装成“Tavily 不可用”。
func (t *WebFetchTool) extractWithTavily(ctx context.Context, targetURL string, input WebFetchInput, directErr error) (string, error) {
	cfg := config.DefaultWebSearchConfig()
	if t.WebSearchConfigProvider != nil {
		cfg = t.WebSearchConfigProvider()
	}
	cfg.Normalize()

	tavily := findProvider(cfg.Providers, config.WebSearchProviderTavily)
	apiKey := providerAPIKey(tavily, "TAVILY_API_KEY")
	if strings.TrimSpace(apiKey) == "" {
		return "", directErr
	}

	depth := resolveTavilyDepth(cfg.TavilyExtractDepth)
	payload, err := json.Marshal(map[string]any{
		"urls":           targetURL,
		"extract_depth":  depth,
		"include_images": false,
	})
	if err != nil {
		return "", directErr
	}

	reqCtx, cancel := context.WithTimeout(ctx, defaultFetchTimeout)
	defer cancel()
	endpoint := t.tavilyExtractEndpoint
	if strings.TrimSpace(endpoint) == "" {
		endpoint = defaultTavilyExtractEndpoint
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", directErr
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", config.UserAgent())

	client := t.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w（Tavily Extract 兜底失败: %v）", directErr, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(maxAllowedFetchBytes)))
	if err != nil {
		return "", fmt.Errorf("%w（Tavily Extract 读取响应失败: %v）", directErr, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("%w（Tavily Extract HTTP %d: %s）", directErr, resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed struct {
		Results []struct {
			URL        string `json:"url"`
			RawContent string `json:"raw_content"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", fmt.Errorf("%w（Tavily Extract 响应解析失败: %v）", directErr, err)
	}
	content := ""
	finalURL := targetURL
	for _, result := range parsed.Results {
		if strings.TrimSpace(result.RawContent) == "" {
			continue
		}
		content = strings.TrimSpace(result.RawContent)
		if strings.TrimSpace(result.URL) != "" {
			finalURL = result.URL
		}
		break
	}
	if content == "" {
		return "", fmt.Errorf("%w（Tavily Extract 未返回正文）", directErr)
	}

	truncated, _ := TruncateContent(content, defaultMaxOutputChars)
	t.cache.Put(targetURL, CachedWebFetchResult{
		FinalURL:    finalURL,
		Status:      resp.StatusCode,
		ContentType: "text/markdown",
		Content:     truncated,
		CachedAt:    time.Now(),
	})

	var out strings.Builder
	out.WriteString(fmt.Sprintf("URL: %s\n", finalURL))
	out.WriteString(fmt.Sprintf("Status: %d\n", resp.StatusCode))
	out.WriteString("Content-Type: text/markdown (Tavily Extract fallback)\n")
	if input.Prompt != "" {
		out.WriteString(fmt.Sprintf("Prompt/Focus: %s\n", input.Prompt))
	}
	out.WriteString("\n")
	out.WriteString(truncated)
	return out.String(), nil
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
