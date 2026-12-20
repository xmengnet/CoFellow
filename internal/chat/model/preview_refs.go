package model

import (
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// 本文件是「助手正文里的文件引用 → 预览卡片」的纯逻辑层，
// 对齐原版 ZCode 的 conversation-preview-artifacts.ts + assistantFileReferences.ts。
//
// 为什么需要它：浏览器截图能出现在会话里，是因为工具主动向 ArtifactSink
// 登记了产物；而模型在 bash 里写出的文件（尤其 /tmp 下的 png、log、html）
// 从来没人登记，于是「正文提到了、文件也真实存在、会话里却看不见」。
// 原版不依赖工具登记，而是从回复正文反推：Markdown 链接、file:// URL、
// 引号包裹的路径、裸路径。CoFellow 缺少的就是这一层。
//
// 与原版的差异（有意为之）：
//   - 原版白名单只有 md/html/docx/xlsx/pptx/pdf/音视频，图片走另一条通道；
//     CoFellow 的产物故事以截图为主，因此额外接受位图格式（png/jpg/…/webp），
//     让 /tmp 下的截图也能出现卡片；
//   - 原版 md/html 必须属于本轮改动文件才出卡（防止正文里随口提到的仓库
//     README 都长出一张卡）；这里保留同一规则，但把「本轮改动」的判定
//     交给调用方传入的 changedPaths。
//
// 完全纯函数：不做 IO、不碰 UI，手机端/Web 端将来复用同一条规则。

// maxPreviewReferences 是候选上限（对齐原版的 15 候选 / 10 可见）。
const (
	maxPreviewReferences = 15
	maxPreviewVisible    = 10
)

// PreviewKind 是文件引用能被哪种查看器打开。
type PreviewKind string

const (
	PreviewMarkdown PreviewKind = "markdown"
	PreviewHTML     PreviewKind = "html"
	PreviewPDF      PreviewKind = "pdf"
	PreviewImage    PreviewKind = "image"
	PreviewText     PreviewKind = "text"
	PreviewOffice   PreviewKind = "office"
)

// PreviewFileReference 是正文里命中白名单的一处文件引用。
type PreviewFileReference struct {
	// Start/End 是引用在正文里的字节区间，用于按出现顺序排序与去重。
	Start int
	End   int
	// Raw 是正文里原本的写法（未解析的路径），用于展示与调试。
	Raw string
	// Path 是解析后的绝对路径。
	Path string
	Kind PreviewKind
}

// previewExtensions 是白名单：只有这些扩展名值得长出一张卡片。
//
// 取舍：不放任何源码后缀。源码文件在工具卡（read/edit 卡）里已经能打开，
// 正文里随手提到的 main.go 不应该再变成卡片把对话撑长。
//
// 也不放 .svg：SVG 通常作为交互视图的源文件出现，正文里已经有 ::visualize
// 卡片；再长一张「相关文件」卡会和交互视图、工具卡里的图片重复。
// 需要看 SVG 时从工具卡或文件摘要打开。
var previewExtensions = map[string]PreviewKind{
	".md":       PreviewMarkdown,
	".markdown": PreviewMarkdown,
	".html":     PreviewHTML,
	".htm":      PreviewHTML,
	".pdf":      PreviewPDF,
	".png":      PreviewImage,
	".jpg":      PreviewImage,
	".jpeg":     PreviewImage,
	".gif":      PreviewImage,
	".webp":     PreviewImage,
	".bmp":      PreviewImage,
	".docx":     PreviewOffice,
	".xlsx":     PreviewOffice,
	".pptx":     PreviewOffice,
	".csv":      PreviewText,
	".log":      PreviewText,
	".txt":      PreviewText,
	".json":     PreviewText,
}

// extensionClass 返回扩展名对应的种类；不在白名单时返回空串。
func extensionClass(path string) PreviewKind {
	ext := strings.ToLower(filepath.Ext(cleanReferencePath(path)))
	return previewExtensions[ext]
}

// cleanReferencePath 去掉正文里常见的尾随标点与行号后缀。
//
// 正文里写 `internal/ui/chat.go`、`/tmp/a.png`、`main.go:12` 都合法，
// 行号与句号不是路径的一部分。
func cleanReferencePath(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.Trim(s, "`'\"“”‘’")
	s = strings.TrimRight(s, ".,;:!?，。！？；：、")
	// main.go:12 / main.go:12:3 → main.go
	if idx := strings.LastIndexByte(s, ':'); idx > 0 {
		rest := s[idx+1:]
		if rest != "" && isAllDigits(rest) || isLineCol(rest) {
			s = s[:idx]
		}
	}
	return s
}

func isAllDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// isLineCol 判定 "12:3" 这种行列后缀。
func isLineCol(s string) bool {
	parts := strings.Split(s, ":")
	if len(parts) != 2 {
		return false
	}
	return isAllDigits(parts[0]) && isAllDigits(parts[1])
}

// referencePatterns 是四类来源的正则，顺序即优先级：
// 越具体的写法越先解析，解析成功的区间会被保护起来，
// 避免同一个路径被后面的宽松规则再命中一次。
var (
	// `...` / "..." / '...' 包裹的路径（正文里最常见的推荐写法）。
	quotedPathRe = regexp.MustCompile("(?:`([^`\\n]+)`|\"([^\"\\n]+)\"|'([^'\\n]+)')")
	// [label](path) 里指向本地文件的 Markdown 链接。
	markdownLinkRe = regexp.MustCompile(`\[[^\]\n]*\]\(([^)\n]+)\)`)
	// file:// URL。
	fileURLRe = regexp.MustCompile(`(?i)\bfile://[^\s<>()\]` + "`" + `"']+`)
	// http(s) URL：先整体保护住，避免裸路径规则把 `https://x/a.png` 里的
	// `/x/a.png` 当成工作区相对路径。
	webURLRe = regexp.MustCompile(`(?i)\bhttps?://[^\s<>()\]` + "`" + `"']+`)
	// 裸路径：以 /、./、../、~/ 开头，或带目录分隔的相对路径。
	barePathRe = regexp.MustCompile(`(?:^|[\s(（"'` + "`" + `,，:：])((?:~[/\\]|\.{1,2}[/\\]|/|[A-Za-z0-9_.@()-]+[/\\])[^\s<>()\]"'` + "`" + `，。！？；：、]+)`)
)

// ExtractPreviewReferences 从助手正文里抽出值得出卡片的文件引用。
//
// workspace 用于解析相对路径与规范化绝对路径；changedPaths 是本轮工具
// 实际改动的文件（规范化后），md/html 只有属于改动集合时才出卡。
// homeDir 非空时才会把 ~/... 解析成绝对路径（原版默认拒绝 Home 相对路径）。
func ExtractPreviewReferences(content, workspace string, changedPaths []string, homeDir string) []PreviewFileReference {
	if strings.TrimSpace(content) == "" {
		return nil
	}
	changed := make(map[string]bool, len(changedPaths))
	for _, p := range changedPaths {
		if resolved := resolvePreviewPath(workspace, p, homeDir); resolved != "" {
			changed[normalizePreviewPath(resolved)] = true
		}
	}

	ranges := fencedCodeRanges(content)

	type candidate struct {
		ref  PreviewFileReference
		rank int
	}
	var found []candidate
	claimed := make([][2]int, 0, len(ranges))
	claimed = append(claimed, ranges...)

	claim := func(start, end int) bool {
		for _, r := range claimed {
			if start < r[1] && end > r[0] {
				return false
			}
		}
		claimed = append(claimed, [2]int{start, end})
		return true
	}

	add := func(raw string, start, end, rank int) {
		path := resolvePreviewPath(workspace, raw, homeDir)
		if path == "" {
			return
		}
		kind := extensionClass(path)
		if kind == "" {
			return
		}
		// md/html 必须本轮确实改过（原版同一规则）：正文里引用仓库里任意
		// README.md 不该长出卡片。
		if (kind == PreviewMarkdown || kind == PreviewHTML) && !changed[normalizePreviewPath(path)] {
			return
		}
		found = append(found, candidate{
			ref: PreviewFileReference{
				Start: start, End: end, Raw: strings.TrimSpace(raw), Path: path, Kind: kind,
			},
			rank: rank,
		})
	}

	// 1. 先把 http(s) URL 整体保护起来：它不是本地文件，也不该让裸路径规则
	// 从 URL 内部再捞出一段 `/x/a.png`。
	for _, m := range webURLRe.FindAllStringIndex(content, -1) {
		claimed = append(claimed, [2]int{m[0], m[1]})
	}

	// 2. 引号包裹（含行内代码）：最明确的写法。
	for _, m := range quotedPathRe.FindAllStringSubmatchIndex(content, -1) {
		raw := ""
		rawStart := -1
		for g := 1; g <= 3 && raw == ""; g++ {
			if m[2*g] >= 0 {
				raw = content[m[2*g]:m[2*g+1]]
				rawStart = m[2*g]
			}
		}
		if raw == "" {
			continue
		}
		// 行内代码里的路径很常见（`/tmp/a.png`），但代码块已由 claimed 挡住。
		if !claim(m[0], m[1]) {
			continue
		}
		add(raw, rawStart, rawStart+len(raw), 0)
	}

	// 2. Markdown 链接：只取目标部分，标签本身不是路径。
	for _, m := range markdownLinkRe.FindAllStringSubmatchIndex(content, -1) {
		start := m[2]
		end := m[3]
		raw := strings.TrimSpace(content[start:end])
		raw = strings.Trim(raw, "<>")
		if !claim(m[0], m[1]) {
			continue
		}
		add(raw, start, end, 1)
	}

	// 3. file:// URL。
	for _, m := range fileURLRe.FindAllStringIndex(content, -1) {
		if !claim(m[0], m[1]) {
			continue
		}
		raw := content[m[0]:m[1]]
		if path, ok := fileURLToPath(raw); ok {
			add(path, m[0], m[1], 2)
		}
	}

	// 4. 裸路径：最宽松，必须最后跑，且只接受白名单扩展名。
	for _, m := range barePathRe.FindAllStringSubmatchIndex(content, -1) {
		if len(m) < 4 || m[2] < 0 {
			continue
		}
		start := m[2]
		end := m[3]
		raw := content[start:end]
		// 裸路径规则会吃进 URL 片段（https://x/y.png），这里排除掉。
		if idx := strings.Index(raw, "://"); idx >= 0 {
			continue
		}
		if !claim(start, end) {
			continue
		}
		add(raw, start, end, 3)
	}

	// 去重：同一路径只保留第一次出现（原版按位置去重，保留最靠前的）。
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].ref.Path == found[j].ref.Path {
			return found[i].ref.Start < found[j].ref.Start
		}
		return found[i].ref.Start < found[j].ref.Start
	})
	seen := make(map[string]bool, len(found))
	out := make([]PreviewFileReference, 0, len(found))
	for _, c := range found {
		key := normalizePreviewPath(c.ref.Path)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, c.ref)
		if len(out) >= maxPreviewReferences {
			break
		}
	}
	return out
}

// PreviewVisibleLimit 是正文下实际渲染的卡片数上限（对齐原版 10 张）。
func PreviewVisibleLimit() int { return maxPreviewVisible }

// resolvePreviewPath 把正文里的写法解析成绝对路径；无法解析时返回空串。
func resolvePreviewPath(workspace, raw, homeDir string) string {
	raw = cleanReferencePath(raw)
	// `/C:/x` 是模型去掉 file: 后的常见写法，Windows 上先还原成绝对路径。
	raw = StripWindowsDriveRoot(raw)
	if raw == "" {
		return ""
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "mailto:") || strings.HasPrefix(lower, "javascript:") {
		return ""
	}
	if strings.HasPrefix(lower, "file://") {
		if p, ok := fileURLToPath(raw); ok {
			return p
		}
		return ""
	}

	// ~/x：只有调用方给了 homeDir 才解析。
	// 原版默认拒绝 Home 相对路径（它是 shell 展示路径，不稳定）；这里保持
	// 同一默认，仅当宿主显式提供 home 时才接受。
	if strings.HasPrefix(raw, "~") {
		if homeDir == "" {
			return ""
		}
		if raw == "~" {
			return filepath.Clean(homeDir)
		}
		if strings.HasPrefix(raw, "~/") || strings.HasPrefix(raw, "~\\") {
			return filepath.Join(homeDir, raw[2:])
		}
		// ~other/... 不是当前用户的家目录，无法可靠解析。
		return ""
	}

	if filepath.IsAbs(raw) {
		return filepath.Clean(raw)
	}
	// Windows 盘符路径在 Linux 上不是绝对路径，但也不该拼工作区。
	if len(raw) >= 2 && unicode.IsLetter(rune(raw[0])) && raw[1] == ':' {
		return filepath.Clean(raw)
	}
	if workspace == "" {
		return ""
	}
	return filepath.Join(workspace, filepath.FromSlash(raw))
}

// fileURLToPath 解析 file:// URL 的成本地路径（与原版 parseAssistantFileUrlPath 同义）。
func fileURLToPath(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !strings.EqualFold(u.Scheme, "file") {
		return "", false
	}
	p := u.Path
	if p == "" {
		p = u.Opaque
	}
	if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		p = "//" + u.Host + p
	}
	if p == "" {
		return "", false
	}
	// Windows 的 file:///C:/x 解析出来是 /C:/x，盘符前的斜杠要去掉。
	p = StripWindowsDriveRoot(p)
	return filepath.FromSlash(p), true
}

// normalizePreviewPath 做去重用的规范化：绝对、无反斜杠、无重复分隔符。
func normalizePreviewPath(p string) string {
	if p == "" {
		return ""
	}
	p = strings.ReplaceAll(p, "\\", "/")
	if abs, err := filepath.Abs(filepath.FromSlash(p)); err == nil {
		p = strings.ReplaceAll(abs, "\\", "/")
	}
	return strings.TrimSuffix(p, "/")
}

// fencedCodeRanges 返回正文里**围栏代码块**的字节区间。
//
// 为什么不连行内代码一起排除：正文里推荐路径的写法恰恰是行内代码
// （“ `/tmp/a.png` “），原版的 DELIMITED_FILE_PATH_RE 也把反引号当作
// 合法定界符。真正要挡的是整段代码块——里面出现的路径只是脚本内容，
// 不该长成卡片。区间是字节下标，与正则对齐。
func fencedCodeRanges(content string) [][2]int {
	var out [][2]int
	inFence := false
	fenceStart := 0
	lineStart := 0
	runes := []rune(content)
	// rune 下标 → 字节下标。
	byteAt := make([]int, len(runes)+1)
	off := 0
	for i, r := range runes {
		byteAt[i] = off
		off += len(string(r))
	}
	byteAt[len(runes)] = off

	closeFence := func(runeEnd int) {
		out = append(out, [2]int{byteAt[fenceStart], byteAt[runeEnd]})
		inFence = false
	}
	for i := 0; i <= len(runes); i++ {
		if i < len(runes) && runes[i] != '\n' {
			continue
		}
		line := string(runes[lineStart:i])
		trimmed := strings.TrimLeft(line, " \t")
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			if inFence {
				closeFence(i)
			} else {
				inFence = true
				fenceStart = lineStart
			}
		}
		lineStart = i + 1
	}
	if inFence {
		// 未闭合的围栏按「到文末都是代码」处理：流式渲染时经常停在这里。
		closeFence(len(runes))
	}
	return out
}
