package builtin

import (
	"bytes"
	"fmt"
	"html"
	"io"
	"strings"

	nethtml "golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

const (
	// defaultMaxOutputChars 是单次 web_fetch 返回给模型的正文窗口大小。
	// 超长页面不再一次性丢弃尾部，而是按 offset_chars 分页续读。
	defaultMaxOutputChars = 80000
	// minMaxOutputChars 防止模型把窗口压到只够几行字的程度。
	minMaxOutputChars = 1000
	// maxAllowedOutputChars 是单次窗口的硬上限，避免一次灌爆上下文。
	maxAllowedOutputChars = 200000
	// truncateBoundaryLookback 是截断点向后找段落/行边界的最大回退字符数。
	truncateBoundaryLookback = 2000
)

// ExtractContent 根据 Content-Type 将 HTTP 响应体解析并提炼为 LLM 友好的 Markdown 或纯文本。
func ExtractContent(body []byte, contentType string) (string, error) {
	mime := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))

	// 中文站点大量使用 GBK/GB18030、Big5 等非 UTF-8 编码。x/net/html 只认 UTF-8，
	// 直接喂原字节会解析出乱码，因此先按 Content-Type 声明与页面 <meta> 归一化。
	raw := decodeToUTF8(body, contentType)

	// 如果非 text 或 json，判断是否为常见纯文本/数据格式
	if isTextLikeMIME(mime) && !isHTMLMIME(mime) {
		return strings.TrimSpace(raw), nil
	}

	if isHTMLMIME(mime) || bytes.Contains(bytes.ToLower([]byte(raw[:min(len(raw), 512)])), []byte("<html")) {
		return HTMLToMarkdown([]byte(raw))
	}

	// 兜底：尝试作为普通文本返回
	return strings.TrimSpace(raw), nil
}

// decodeToUTF8 把响应体按声明字符集转换为 UTF-8 字符串。
//
// charset.NewReader 会同时读取 Content-Type 的 charset 参数与 HTML <meta charset>，
// 两者都没有时按 UTF-8 处理；解码失败则原样返回，宁可乱码也不丢内容。
func decodeToUTF8(body []byte, contentType string) string {
	reader, err := charset.NewReader(bytes.NewReader(body), contentType)
	if err != nil {
		return string(body)
	}
	// 转码后 UTF-8 可能比原编码（如 GB18030）更长，留出 4 倍余量覆盖最坏情况。
	decoded, err := io.ReadAll(io.LimitReader(reader, int64(len(body)*4+1024)))
	if err != nil {
		return string(body)
	}
	return string(decoded)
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

// ContentWindow 是正文按字符窗口切分后的一段，带分页元信息。
type ContentWindow struct {
	Content    string // 已附带分页提示的窗口正文
	Offset     int    // 本次窗口的起始字符下标
	EndChar    int    // 本次窗口的实际结束字符下标（不含）
	TotalChars int    // 正文总字符数
	Truncated  bool   // 是否还有后续内容可读
}

// SliceContent 按字符偏移切出正文窗口，并在截断点向段落/行边界回退。
//
// 之前只有「超过 80000 字符就砍掉尾部」一条路径，模型拿到截断提示也无从续读，
// 长文页因此永远读不全。这里改成可定位的窗口：offset 从 0 开始，
// 每次返回窗口与下一次的 offset，模型用 offset_chars 翻页即可拿到全文。
func SliceContent(content string, offset, maxChars int) ContentWindow {
	runes := []rune(content)
	total := len(runes)

	if maxChars <= 0 {
		maxChars = defaultMaxOutputChars
	}
	if offset < 0 {
		offset = 0
	}
	if offset > total {
		offset = total
	}

	end := offset + maxChars
	if end >= total {
		return ContentWindow{
			Content:    string(runes[offset:]),
			Offset:     offset,
			EndChar:    total,
			TotalChars: total,
			Truncated:  false,
		}
	}

	// 截断点对齐到段落或行边界，避免把代码块、表格、句子切成两半。
	// 最多回退 truncateBoundaryLookback 字符，且必须保留有意义的窗口长度，
	// 否则孤零零一段空行没有阅读价值。
	//
	// 注意：续读时 offset 可能正好落在上一页吞掉的分隔空行之后，此时如果 hard-end
	// 之前找不到边界，cut 保持为 end，下面的硬切分支必须保证 end > offset。
	cut := end
	floor := end - truncateBoundaryLookback
	if minFloor := offset + maxChars/4; minFloor > floor {
		floor = minFloor
	}
	if idx := lastIndexRunes(runes, floor, cut, "\n\n"); idx > offset {
		cut = idx
	} else if idx := lastIndexRunes(runes, floor, cut, "\n"); idx > offset {
		cut = idx
	}

	body := strings.TrimRight(string(runes[offset:cut]), "\n")
	if offset > 0 {
		// 续读窗口可能从上一页吞掉的分隔空行开始，剥掉前导换行，
		// 否则模型会在正文开头看到一段空行。
		body = strings.TrimLeft(body, "\n")
	}
	if strings.TrimSpace(body) == "" {
		// 边界回退退化（例如整段都是换行）时退回硬切，保证每次都有进展。
		body = string(runes[offset:end])
		cut = end
	}

	var b strings.Builder
	b.WriteString(body)
	fmt.Fprintf(&b, "\n\n[WebFetch 分页：正文共 %d 字符，本次返回第 %d-%d 字符。", total, offset, cut)
	if cut < total {
		fmt.Fprintf(&b, "继续读取请用同一 URL 传 offset_chars=%d 读下一段。", cut)
	}
	b.WriteString("]")

	return ContentWindow{
		Content:    b.String(),
		Offset:     offset,
		EndChar:    cut,
		TotalChars: total,
		Truncated:  cut < total,
	}
}

// lastIndexRunes 在 runes[start:end] 内反向查找 sep 的起点下标，找不到返回 -1。
func lastIndexRunes(runes []rune, start, end int, sep string) int {
	if start < 0 {
		start = 0
	}
	if end > len(runes) {
		end = len(runes)
	}
	if start >= end {
		return -1
	}
	needle := []rune(sep)

	// 从 end-len(needle) 往前扫描，最大只需看回退窗口那段。
	for i := end - len(needle); i >= start; i-- {
		matched := true
		for j := range needle {
			if runes[i+j] != needle[j] {
				matched = false
				break
			}
		}
		if matched {
			return i
		}
	}
	return -1
}
