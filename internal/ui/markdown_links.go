package ui

import (
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"

	chatmodel "liyp.cc/cofellow/internal/chat/model"
	"liyp.cc/cofellow/locales"
)

// 本文件把 Markdown 正文里的链接接到应用内（2026-11-27 报障）：
//
//	file:///home/me/repo/main.go   ← 以前只是蓝色超链接，点了没反应
//	internal/ui/chat.go#L120       ← 工作区相对路径同理
//
// 语义：
//   - http/https/mailto 交给系统浏览器（ui.SafeToOpen 白名单）；
//   - 本地文件：单击在右侧面板打开只读预览，右键菜单提供
//     「在侧栏中打开 / 在文件管理器中打开 / 复制路径」；
//   - 目录：直接用系统文件管理器打开；
//   - #heading 这类纯锚点在此为无操作（OnLink 会接管 mygo 的默认锚点滚动，
//     但聊天正文没有跨块锚点场景，宁可不动也不误开文件）。
//
// 安全边界：只打开磁盘上真实存在的路径；相对路径一律相对当前会话工作区解析，
// 不做任意网络请求，也不把未识别 scheme 交给系统 shell。

// markdownFileLinkPath 把链接目标解析成候选本地路径。
// ok=false 表示这不是一个本地文件链接，调用方应保持原来的链接语义。
func markdownFileLinkPath(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.HasPrefix(raw, "#") {
		return "", false
	}

	if strings.HasPrefix(strings.ToLower(raw), "file:") {
		return fileURLPath(raw)
	}

	// 带 scheme（mailto:、https:、javascript: …）或协议相对地址不是本地文件。
	if _, ok := splitLinkScheme(raw); ok || strings.HasPrefix(raw, "//") {
		return "", false
	}

	// 去掉 query/fragment 后再判断：`chat.go#L12`、`chat.go?plain=1`。
	path := raw
	if i := strings.IndexAny(path, "#?"); i >= 0 {
		path = path[:i]
	}
	if path == "" {
		return "", false
	}
	if decoded, err := url.PathUnescape(path); err == nil {
		path = decoded
	}
	path = chatmodel.StripWindowsDriveRoot(path)
	if base, ok := stripLineSuffix(path); ok {
		path = base
	}
	if !looksLikeLocalPath(path) {
		return "", false
	}
	return filepath.FromSlash(path), true
}

// fileURLPath 解析 file:// URL 的路径部分。
func fileURLPath(raw string) (string, bool) {
	if u, err := url.Parse(raw); err == nil && strings.EqualFold(u.Scheme, "file") {
		path := u.Path
		if path == "" {
			// file:relative/path 这种极少见写法把路径放在 Opaque 里。
			path = u.Opaque
		}
		if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
			// UNC：file://server/share/x → //server/share/x
			path = "//" + u.Host + path
		}
		// Windows 的 file:///C:/x 解析出来是 /C:/x，盘符前的斜杠要去掉。
		path = chatmodel.StripWindowsDriveRoot(path)
		if path != "" {
			return filepath.FromSlash(path), true
		}
	}
	// url.Parse 失败（例如路径里有未转义的控制字符）时退回直接裁剪。
	trimmed := raw
	if len(trimmed) >= len("file:") && strings.EqualFold(trimmed[:len("file:")], "file:") {
		trimmed = trimmed[len("file:"):]
	}
	trimmed = strings.TrimPrefix(trimmed, "//")
	trimmed = chatmodel.StripWindowsDriveRoot(trimmed)
	if trimmed == "" {
		return "", false
	}
	return filepath.FromSlash(trimmed), true
}

// splitLinkScheme 报告字符串是否以 `scheme:` 开头，并返回 scheme。
func splitLinkScheme(raw string) (string, bool) {
	i := strings.IndexByte(raw, ':')
	if i <= 0 {
		return "", false
	}
	for j := 0; j < i; j++ {
		c := rune(raw[j])
		if j == 0 {
			if !unicode.IsLetter(c) {
				return "", false
			}
			continue
		}
		if !unicode.IsLetter(c) && !unicode.IsDigit(c) && c != '+' && c != '-' && c != '.' {
			return "", false
		}
	}
	scheme := strings.ToLower(raw[:i])
	// `C:/repo/main.go` 的盘符也符合 `单字母:`，但它后面紧跟分隔符，
	// 是所有真实 URI scheme 都不会出现的形状；按 Windows 绝对路径处理。
	if len(scheme) == 1 && i+1 < len(raw) && (raw[i+1] == '/' || raw[i+1] == '\\') {
		return "", false
	}
	return scheme, true
}

// stripLineSuffix 去掉 `path:12` / `path:12:3` 的行列号后缀。
// 只在后缀是纯数字且前半段不是 Windows 盘符时生效。
func stripLineSuffix(path string) (string, bool) {
	trimmed, ok := cutTrailingNumber(path)
	if !ok {
		return path, false
	}
	if base, ok := cutTrailingNumber(trimmed); ok && base != "" {
		// `path:12:3` 的列号也去掉。
		trimmed = base
	}
	// `C:` 是盘符，不是行号。
	if len(trimmed) <= 1 {
		return path, false
	}
	last := trimmed[len(trimmed)-1]
	if last == ':' {
		return path, false
	}
	return trimmed, true
}

// cutTrailingNumber 尝试把 `x:<数字>` 拆成 `x` 与数字。
func cutTrailingNumber(s string) (string, bool) {
	i := strings.LastIndexByte(s, ':')
	if i <= 0 || i == len(s)-1 {
		return s, false
	}
	digits := s[i+1:]
	for _, c := range digits {
		if c < '0' || c > '9' {
			return s, false
		}
	}
	if _, err := strconv.Atoi(digits); err != nil {
		return s, false
	}
	return s[:i], true
}

// looksLikeLocalPath 判断无 scheme 的链接目标是否值得当作本地路径尝试。
//
// 判据故意宽松：真正的「是不是文件」由 resolveMarkdownFileLink 的 os.Stat 决定。
// 这里只挡住 `README`（无扩展名的裸词）这类正文链接，避免把普通相对 URL 全部接管。
func looksLikeLocalPath(path string) bool {
	if path == "" {
		return false
	}
	if filepath.IsAbs(path) || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, "..") {
		return true
	}
	if strings.HasPrefix(path, "./") {
		return true
	}
	if strings.Contains(path, "/") || strings.Contains(path, `\`) {
		return true
	}
	// 裸文件名只在带扩展名时尝试（`main.go`、`app.log`），`docs` 这类留给路由器语义。
	return strings.Contains(filepath.Base(path), ".")
}

// resolveMarkdownFileLink 把链接目标落到磁盘上的真实路径。
// 相对路径按当前会话工作区展开；文件必须真实存在。
func (app *ChatApp) resolveMarkdownFileLink(raw string) (string, bool) {
	path, ok := markdownFileLinkPath(raw)
	if !ok {
		return "", false
	}
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", false
		}
		path = filepath.Join(home, strings.TrimLeft(path[1:], `/\`))
	}
	if !filepath.IsAbs(path) {
		root := app.resolveCurrentWorkspaceRoot()
		if root == "" {
			return "", false
		}
		path = filepath.Join(root, path)
	}
	path = filepath.Clean(path)
	if _, err := os.Stat(path); err != nil {
		return "", false
	}
	return path, true
}

// openMarkdownLink 是 Markdown 正文链接的单击处理器（Options.OnLink）。
func (app *ChatApp) openMarkdownLink(c *ui.Context, dest string) {
	dest = strings.TrimSpace(dest)
	if strings.HasPrefix(dest, chatmodel.KnowledgeCitationPrefix) {
		// 知识库引用角标：路由到「打开该片段全文」，不当外链处理。
		app.OpenKnowledgeCitation(strings.TrimPrefix(dest, chatmodel.KnowledgeCitationPrefix))
		return
	}
	if dest == "" || strings.HasPrefix(dest, "#") {
		// 纯锚点保持 mygo 的原文内滚动（设置 OnLink 后不会再走它的默认分支，
		// 但聊天正文里几乎没有跨块锚点，这里按无操作处理最安全）。
		return
	}
	if ui.SafeToOpen(dest) {
		c.OpenURL(dest)
		return
	}
	path, ok := app.resolveMarkdownFileLink(dest)
	if !ok {
		app.StatusMessage = locales.MarkdownLinkOpenFailed(dest)
		return
	}
	app.openLocalPath(path)
}

// openLocalPath 按文件类型选择打开方式：目录进文件管理器，
// 二进制交给系统默认程序，文本/代码/SVG 进右侧只读预览。
func (app *ChatApp) openLocalPath(path string) {
	info, err := os.Stat(path)
	if err != nil {
		app.StatusMessage = locales.MarkdownLinkFileMissing(path)
		return
	}
	if info.IsDir() {
		openInFileManager(path)
		app.StatusMessage = locales.MarkdownLinkOpenedInFileManager(path)
		return
	}
	if isBinaryPreviewPath(path) {
		openFileInDefaultApp(path)
		app.StatusMessage = locales.MarkdownLinkOpenedWithDefault(path)
		return
	}
	app.OpenFileTab(path, "")
	app.StatusMessage = locales.MarkdownLinkOpenedInSidePane(path)
}

// isBinaryPreviewPath 报告该扩展名不适合塞进文本预览。
func isBinaryPreviewPath(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".ico", ".tiff",
		".mp3", ".wav", ".flac", ".ogg", ".m4a", ".aac",
		".mp4", ".mov", ".mkv", ".webm", ".avi",
		".pdf", ".zip", ".gz", ".tar", ".7z", ".rar", ".xz", ".bz2",
		".exe", ".dll", ".so", ".dylib", ".o", ".a", ".bin", ".class", ".wasm",
		".db", ".sqlite", ".sqlite3", ".ttf", ".otf", ".woff", ".woff2":
		return true
	}
	return false
}

// markdownLinkMenu 是链接的右键菜单（Options.LinkMenu）。
// 菜单代替正文选区菜单出现，所以末尾补 EditItems 保留复制/全选。
func (app *ChatApp) markdownLinkMenu(c *ui.Context, m *ui.Menu, dest string) {
	dest = strings.TrimSpace(dest)
	if path, ok := app.resolveMarkdownFileLink(dest); ok {
		// 目录没有「侧栏预览」可言，只给文件管理器入口。
		isDir := false
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			isDir = true
		}
		if !isDir {
			if m.Item(locales.MarkdownLinkOpenInSidePane()).Chosen() {
				app.openLocalPath(path)
			}
		}
		if m.Item(locales.MarkdownLinkOpenInFileManager()).Chosen() {
			openInFileManager(path)
			app.StatusMessage = locales.MarkdownLinkOpenedInFileManager(path)
		}
		if m.Item(locales.MarkdownLinkCopyPath()).Chosen() {
			c.WriteClipboard(path)
			app.StatusMessage = locales.MarkdownLinkPathCopied()
		}
		m.Separator()
		m.EditItems()
		return
	}

	if ui.SafeToOpen(dest) {
		if m.Item(locales.MarkdownLinkOpenInBrowser()).Chosen() {
			c.OpenURL(dest)
		}
		if m.Item(locales.MarkdownLinkCopyLink()).Chosen() {
			c.WriteClipboard(dest)
			app.StatusMessage = locales.MarkdownLinkLinkCopied()
		}
		m.Separator()
		m.EditItems()
		return
	}

	if dest != "" {
		if m.Item(locales.MarkdownLinkCopyLink()).Chosen() {
			c.WriteClipboard(dest)
			app.StatusMessage = locales.MarkdownLinkLinkCopied()
		}
		m.Separator()
	}
	m.EditItems()
}
