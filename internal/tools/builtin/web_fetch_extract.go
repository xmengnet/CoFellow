package builtin

import (
	"bytes"
	"fmt"
	"html"
	"strings"

	nethtml "golang.org/x/net/html"
)

const defaultMaxOutputChars = 80000

// ExtractContent 根据 Content-Type 将 HTTP 响应体解析并提炼为 LLM 友好的 Markdown 或纯文本。
func ExtractContent(body []byte, contentType string) (string, error) {
	mime := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))

	// 如果非 text 或 json，判断是否为常见纯文本/数据格式
	if isTextLikeMIME(mime) && !isHTMLMIME(mime) {
		return strings.TrimSpace(string(body)), nil
	}

	if isHTMLMIME(mime) || bytes.Contains(bytes.ToLower(body[:min(len(body), 512)]), []byte("<html")) {
		return HTMLToMarkdown(body)
	}

	// 兜底：尝试作为普通文本返回
	return strings.TrimSpace(string(body)), nil
}

func isHTMLMIME(mime string) bool {
	return mime == "text/html" || mime == "application/xhtml+xml" || strings.Contains(mime, "html")
}

func isTextLikeMIME(mime string) bool {
	if strings.HasPrefix(mime, "text/") {
		return true
	}
	switch mime {
	case "application/json", "application/ld+json", "application/xml",
		"application/javascript", "application/x-yaml", "text/yaml", "text/csv":
		return true
	}
	return false
}

// HTMLToMarkdown 将 HTML 字节流解析为结构化 Markdown。
func HTMLToMarkdown(data []byte) (string, error) {
	doc, err := nethtml.Parse(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("failed to parse HTML: %w", err)
	}

	var buf bytes.Buffer
	renderNode(&buf, doc, 0)

	cleaned := cleanMarkdown(buf.String())
	return cleaned, nil
}

func renderNode(buf *bytes.Buffer, n *nethtml.Node, depth int) {
	if n == nil {
		return
	}

	switch n.Type {
	case nethtml.TextNode:
		text := html.UnescapeString(n.Data)
		// 避免多余空白折叠
		text = collapseSpaces(text)
		if text != "" {
			buf.WriteString(text)
		}
		return

	case nethtml.ElementNode:
		tag := strings.ToLower(n.Data)

		// 忽略无关与噪音标签
		switch tag {
		case "script", "style", "noscript", "svg", "canvas", "iframe", "head":
			return
		}

		switch tag {
		case "h1":
			buf.WriteString("\n\n# ")
			renderChildren(buf, n, depth+1)
			buf.WriteString("\n\n")
			return
		case "h2":
			buf.WriteString("\n\n## ")
			renderChildren(buf, n, depth+1)
			buf.WriteString("\n\n")
			return
		case "h3":
			buf.WriteString("\n\n### ")
			renderChildren(buf, n, depth+1)
			buf.WriteString("\n\n")
			return
		case "h4":
			buf.WriteString("\n\n#### ")
			renderChildren(buf, n, depth+1)
			buf.WriteString("\n\n")
			return
		case "h5":
			buf.WriteString("\n\n##### ")
			renderChildren(buf, n, depth+1)
			buf.WriteString("\n\n")
			return
		case "h6":
			buf.WriteString("\n\n###### ")
			renderChildren(buf, n, depth+1)
			buf.WriteString("\n\n")
			return

		case "p":
			buf.WriteString("\n\n")
			renderChildren(buf, n, depth+1)
			buf.WriteString("\n\n")
			return

		case "br":
			buf.WriteString("\n")
			return

		case "a":
			var href string
			for _, attr := range n.Attr {
				if strings.ToLower(attr.Key) == "href" {
					href = strings.TrimSpace(attr.Val)
					break
				}
			}
			var linkText bytes.Buffer
			renderChildren(&linkText, n, depth+1)
			lt := strings.TrimSpace(linkText.String())
			if href != "" && lt != "" && !strings.HasPrefix(href, "javascript:") {
				buf.WriteString(fmt.Sprintf("[%s](%s)", lt, href))
			} else if lt != "" {
				buf.WriteString(lt)
			}
			return

		case "strong", "b":
			buf.WriteString("**")
			renderChildren(buf, n, depth+1)
			buf.WriteString("**")
			return

		case "em", "i":
			buf.WriteString("*")
			renderChildren(buf, n, depth+1)
			buf.WriteString("*")
			return

		case "code":
			// 如果在 pre 标签内，直接输出代码文本
			if n.Parent != nil && strings.ToLower(n.Parent.Data) == "pre" {
				renderChildren(buf, n, depth+1)
			} else {
				buf.WriteString("`")
				renderChildren(buf, n, depth+1)
				buf.WriteString("`")
			}
			return

		case "pre":
			buf.WriteString("\n\n```\n")
			renderChildren(buf, n, depth+1)
			buf.WriteString("\n```\n\n")
			return

		case "blockquote":
			var quoteBuf bytes.Buffer
			renderChildren(&quoteBuf, n, depth+1)
			lines := strings.Split(strings.TrimSpace(quoteBuf.String()), "\n")
			buf.WriteString("\n\n")
			for _, line := range lines {
				if strings.TrimSpace(line) != "" {
					buf.WriteString("> " + strings.TrimSpace(line) + "\n")
				}
			}
			buf.WriteString("\n")
			return

		case "li":
			buf.WriteString("\n- ")
			renderChildren(buf, n, depth+1)
			buf.WriteString("\n")
			return

		case "ul", "ol":
			buf.WriteString("\n")
			renderChildren(buf, n, depth+1)
			buf.WriteString("\n")
			return

		case "hr":
			buf.WriteString("\n\n---\n\n")
			return

		case "div", "section", "article", "header", "footer", "main":
			buf.WriteString("\n")
			renderChildren(buf, n, depth+1)
			buf.WriteString("\n")
			return
		}
	}

	renderChildren(buf, n, depth+1)
}

func renderChildren(buf *bytes.Buffer, n *nethtml.Node, depth int) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		renderNode(buf, c, depth)
	}
}

func collapseSpaces(s string) string {
	var b strings.Builder
	inSpace := false
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
			if !inSpace {
				b.WriteRune(' ')
				inSpace = true
			}
		} else {
			b.WriteRune(r)
			inSpace = false
		}
	}
	return b.String()
}

func cleanMarkdown(s string) string {
	lines := strings.Split(s, "\n")
	var result []string
	lastEmpty := false

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			if !lastEmpty {
				result = append(result, "")
				lastEmpty = true
			}
		} else {
			result = append(result, trimmed)
			lastEmpty = false
		}
	}

	return strings.TrimSpace(strings.Join(result, "\n"))
}

// TruncateContent 如果内容超过上限字符数，在字符边界进行安全截断并附带提示。
func TruncateContent(content string, maxChars int) (string, bool) {
	if maxChars <= 0 {
		maxChars = defaultMaxOutputChars
	}

	runes := []rune(content)
	if len(runes) <= maxChars {
		return content, false
	}

	suffix := "\n\n[WebFetch 内容已截断：超过最大限制]"
	head := string(runes[:maxChars])
	return head + suffix, true
}
