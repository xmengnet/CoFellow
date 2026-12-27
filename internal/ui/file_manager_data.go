package ui

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/locales"
)

// 本文件承载侧栏「文件」（目录树 + 预览）标签页的载荷与异步读写调度。
//
// 并发纪律：所有 os.ReadDir / git status / os.ReadFile 都在后台 goroutine 执行，
// 后台 goroutine 绝不读写 UI 状态结构体；结果通过 app.dispatchUI 投递回 UI 线程后，
// 再按 generation 号丢弃过期回包并合并进 tab 数据。

// previewMaxTextBytes 是文本预览的读取上限（与预览面板规格一致的 512KB）。
const previewMaxTextBytes = 512 * 1024

const fileManagerDefaultNavWidth float32 = 192

// fileManagerWatchInterval 是展开目录与预览文件的变更巡检周期。
const fileManagerWatchInterval = 2 * time.Second

// fileManagerSearchIndexTTL 是文件名搜索索引缓存有效期。
const fileManagerSearchIndexTTL = 5 * time.Second

// FileManagerTabData 是「文件」页签的数据：左侧懒加载目录树 + 右侧当前文件预览。
type FileManagerTabData struct {
	Root          string
	WorkspaceName string

	// tree 是目录树纯数据模型；只在 UI 线程读写。
	tree *fileTreeModel

	// NavOpen 是目录栏是否显示；窄屏临时收起时临时覆盖，不改工作区偏好。
	NavOpen bool
	// navOverride 记录窄屏下的临时选择；nil 表示跟随工作区持久偏好。
	navOverride *bool
	// NavWidth 是目录栏宽度（DIP），可拖拽。
	NavWidth float32

	// 搜索
	SearchQuery   string
	SearchIndex   []fileTreeSearchEntry
	SearchIndexAt time.Time
	searchErr     string
	searchLoading bool
	searchGen     int
	// searchDirty 表示当前已建索引需要按最新 Query 重建缓存窗口。
	lastSearchBuildQuery string

	// 预览：nil 表示尚未选中文件（预览区显示引导空态）。
	Preview *FileTabData
	// MarkdownSource 记录用户手动切到源码；nil 表示跟随默认（.md 默认预览）。
	MarkdownSource *bool
	// WrapLines 记录自动换行开关；nil 时按类型默认（代码 false、纯文本/md true）。
	WrapLines *bool
	// Scroll 记录预览区与目录区滚动位置。
	PreviewScroll ui.ScrollState
	TreeScroll    ui.ScrollState
	// HighlightStart / HighlightEnd 是行号定位高亮区间（闭区间，0 表示无）。
	HighlightStart    int
	HighlightEnd      int
	pendingScrollLine int
	// HighlightApplied 标记本轮定位已完成，避免重开/刷新后反复跳回定位行。
	HighlightApplied bool

	// 顶栏菜单开关（用于受控 PopoverMenuButton 或原生菜单）。
	OpenMenuOpen bool
	RootMenuOpen bool
	// lastBreadcrumbPath 记录面包屑上次对应的文件，切换时把面包屑滚到最右。
	lastBreadcrumbPath string

	// 异步代次：每次新请求 +1，回包代次不一致直接丢弃。
	dirGen      int
	gitGen      int
	previewGen  int
	gitLoading  bool
	loadingDirs map[string]int
	// dirModTimes 记录最近一次已知的目录 mtime，用于轻量巡检变更。
	dirModTimes map[string]time.Time
	// lastWatchAt 控制变更巡检周期，不在每帧执行系统调用。
	lastWatchAt time.Time
	// watchRunning 防止巡检 goroutine 重叠。
	watchRunning bool

	// ImageOnly / BinaryNotice 由 loadPreview 设置（不可预览的二进制文件）。
	PreviewBinary bool
	PreviewErr    string
	PreviewTrunc  bool

	// pending 是后台读盘完成后待 UI 线程执行的合并闭包。
	// 后台 goroutine 只入队，绝不直接读写本结构体；渲染帧首统一 drain，
	// 因此所有字段访问都发生在 UI 线程（生产与测试一致）。
	pendingMu sync.Mutex
	pending   []func()
}

// newFileManagerTabData 创建一个文件管理器页签载荷，不触发磁盘 IO。
func newFileManagerTabData(root string) *FileManagerTabData {
	name := sidePaneTabTitle(root)
	return &FileManagerTabData{
		Root:          root,
		WorkspaceName: name,
		tree:          newFileTreeModel(root),
		NavOpen:       true,
		NavWidth:      fileManagerDefaultNavWidth,
		loadingDirs:   make(map[string]int),
		dirModTimes:   make(map[string]time.Time),
	}
}

// markdownPreviewActive 报告当前文件是否应以 Markdown 渲染预览展示。
func (data *FileManagerTabData) markdownPreviewActive() bool {
	if data.Preview == nil || !isMarkdownPath(data.Preview.Path) {
		return false
	}
	if data.MarkdownSource != nil {
		return !*data.MarkdownSource
	}
	return true
}

// wrapLinesActive 返回自动换行状态。
func (data *FileManagerTabData) wrapLinesActive() bool {
	if data.WrapLines != nil {
		return *data.WrapLines
	}
	return wrapDefaultForPath(data.PreviewPath())
}

func (data *FileManagerTabData) PreviewPath() string {
	if data.Preview == nil {
		return ""
	}
	return data.Preview.Path
}

func isMarkdownPath(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".md" || ext == ".markdown" || ext == ".mdown" || ext == ".mkd"
}

// wrapDefaultForPath 判定默认折行口径：Markdown 与纯文本折行，代码不折行。
func wrapDefaultForPath(path string) bool {
	if isMarkdownPath(path) {
		return true
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".txt", ".log", ".rst", ".adoc":
		return true
	default:
		return false
	}
}

// textLooksBinary 报告内容是否像二进制文件（前 8000 字节含 NUL 或非 UTF-8 比例过高）。
func textLooksBinary(b []byte) bool {
	probe := b
	if len(probe) > 8000 {
		probe = probe[:8000]
	}
	if bytes.IndexByte(probe, 0) >= 0 {
		return true
	}
	return !utf8.Valid(probe)
}

// parseFileLinkFocus 解析路径末尾的行号后缀，支持 :42、:42:5、:30-35、#L42、#L30-L35
// 以及逗号多段（取第一段作为区间，支持多段时返回首段与全段）。
// 返回去掉后缀后的路径与高亮行区间列表。
func parseFileLinkFocus(raw string) (string, [][2]int) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.Contains(s, "://") {
		return raw, nil
	}
	// #L42 / #L30-L35 / #L30-35 形式。
	if i := strings.LastIndexByte(s, '#'); i >= 0 {
		frag := s[i+1:]
		if len(frag) > 0 && (frag[0] == 'L' || frag[0] == 'l') {
			if ranges, ok := parseLineRanges(frag[1:], false); ok {
				return s[:i], ranges
			}
		}
	}
	colon := strings.LastIndexByte(s, ':')
	if colon <= 1 || colon+1 >= len(s) {
		return raw, nil
	}
	cand := s[colon+1:]
	ranges, ok := parseLineRanges(cand, true)
	if !ok {
		return raw, nil
	}
	prefix := s[:colon]
	// `path:42:5` 的列号：倒数第二段是纯数字时，把它当作行号、末段当作列号。
	if pcolon := strings.LastIndexByte(prefix, ':'); pcolon > 1 {
		if line, isNum := parsePositiveInt(prefix[pcolon+1:]); isNum {
			return prefix[:pcolon], [][2]int{{line, line}}
		}
	}
	return prefix, ranges
}

func parseLineRanges(s string, allowComma bool) ([][2]int, bool) {
	parts := strings.Split(s, ",")
	if !allowComma && len(parts) > 1 {
		return nil, false
	}
	out := make([][2]int, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		lo, hi := 0, 0
		if dash := strings.IndexByte(p, '-'); dash >= 0 {
			var ok1, ok2 bool
			lo, ok1 = parsePositiveInt(trimLinePrefix(p[:dash]))
			hi, ok2 = parsePositiveInt(trimLinePrefix(p[dash+1:]))
			if !ok1 || !ok2 {
				return nil, false
			}
			if hi < lo {
				hi = lo
			}
		} else {
			var ok bool
			lo, ok = parsePositiveInt(trimLinePrefix(p))
			if !ok {
				return nil, false
			}
			hi = lo
		}
		out = append(out, [2]int{lo, hi})
	}
	return out, len(out) > 0
}

// trimLinePrefix 去掉行号前的 L/l 前缀（#L30-L35 的第二段）。
func trimLinePrefix(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 0 && (s[0] == 'L' || s[0] == 'l') {
		return s[1:]
	}
	return s
}

func parsePositiveInt(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
		if n > 10_000_000 {
			return 0, false
		}
	}
	return n, n > 0
}

// truncateTextToCompleteLines 将文本截到不超过 limit 字节的最后一个换行符之前。
// 若前 limit 字节内没有任何换行（单行超大文件），返回空串与 false。
func truncateTextToCompleteLines(src []byte, limit int) (string, int, bool) {
	if len(src) <= limit {
		return string(src), len(strings.Split(string(src), "\n")), false
	}
	slice := src[:limit]
	idx := bytes.LastIndexByte(slice, '\n')
	if idx < 0 {
		return string(slice), 1, true
	}
	out := string(slice[:idx])
	return out, len(strings.Split(out, "\n")), true
}

// findTabByData 在应用当前打开的页签中查找仍持有该 data 的页签（仅 UI 线程调用）。
func (app *ChatApp) findTabWithFileManager(data *FileManagerTabData) *SidePaneTab {
	for _, t := range app.SidePaneTabs {
		if t.Data == data {
			return t
		}
	}
	return nil
}

// deliverFM 把后台读盘结果排入该页签的待执行队列，并请求一帧重绘。
// 后台 goroutine 只入队，不触碰任何 UI 状态；渲染帧首 drainPending 在 UI 线程执行。
func (app *ChatApp) deliverFM(data *FileManagerTabData, fn func()) {
	if data == nil {
		return
	}
	data.pendingMu.Lock()
	data.pending = append(data.pending, fn)
	data.pendingMu.Unlock()
	if app.WebViewWindow != nil {
		app.WebViewWindow.Invalidate()
	}
}

// drainPending 在 UI 线程执行所有已排队的后台回包（渲染帧首调用）。
func (data *FileManagerTabData) drainPending() {
	data.pendingMu.Lock()
	pending := data.pending
	data.pending = nil
	data.pendingMu.Unlock()
	for _, fn := range pending {
		fn()
	}
}

// OpenFileManager 打开（或聚焦）当前工作区的文件目录页签。
// 草稿态（无 CurrentSession）同样可用，因为工作区根目录来自当前选中项目。
func (app *ChatApp) OpenFileManager() {
	root := strings.TrimSpace(app.composerWorkspaceRoot())
	if root == "" {
		return
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return
	}

	id := "file-manager:" + root
	// 偏好读取内部会加 app.mu，必须在进入临界区之前完成，避免重入死锁。
	navOpen, navWidth := app.loadFileManagerNavPref(root)
	app.mu.Lock()
	for _, existing := range app.SidePaneTabs {
		if existing.ID == id {
			if data, ok := existing.Data.(*FileManagerTabData); ok && data != nil {
				app.mu.Unlock()
				app.ActivateSidePaneTab(id)
				return
			}
		}
	}
	data := newFileManagerTabData(root)
	data.NavOpen = navOpen
	if navWidth > 0 {
		data.NavWidth = navWidth
	}
	tab := &SidePaneTab{
		ID:       id,
		Kind:     SidePaneTabFileManager,
		Title:    locales.SidePaneSurfaceFile(),
		Subtitle: root,
		Closable: true,
		Data:     data,
	}
	app.mu.Unlock()

	app.OpenSidePaneTab(tab)
	// 立即在后台加载根目录与 Git 状态。
	data.ensureRootLoaded(app)
	data.refreshGitStatus(app)
}

// OpenFileInManager 在文件目录页签中选中并预览指定文件（不新开 file 页签）。
func (app *ChatApp) OpenFileInManager(path string) {
	cleanPath, lineRanges := parseFileLinkFocus(path)
	abs, ok := app.resolveFileManagerAbsPath(cleanPath)
	if !ok {
		return
	}
	root := strings.TrimSpace(app.composerWorkspaceRoot())
	if root == "" || !strings.HasPrefix(abs, root+string(filepath.Separator)) && abs != root {
		// 文件不在当前工作区内：退回独立只读预览页签，避免目录树无法定位。
		app.OpenFileTab(abs, "")
		return
	}

	id := "file-manager:" + root
	navOpen, navWidth := app.loadFileManagerNavPref(root)
	var data *FileManagerTabData
	app.mu.Lock()
	for _, existing := range app.SidePaneTabs {
		if existing.ID == id {
			data, _ = existing.Data.(*FileManagerTabData)
		}
	}
	if data == nil {
		data = newFileManagerTabData(root)
		data.NavOpen = navOpen
		if navWidth > 0 {
			data.NavWidth = navWidth
		}
		tab := &SidePaneTab{
			ID: id, Kind: SidePaneTabFileManager, Title: sidePaneTabTitle(abs),
			Subtitle: root, Closable: true, Data: data,
		}
		app.mu.Unlock()
		app.OpenSidePaneTab(tab)
	} else {
		app.mu.Unlock()
		app.OpenSidePaneTab(&SidePaneTab{
			ID: id, Kind: SidePaneTabFileManager, Title: sidePaneTabTitle(abs),
			Subtitle: root, Data: data,
		})
	}

	rel, err := filepath.Rel(root, abs)
	if err == nil {
		data.selectTreeFile(rel)
		// 确保祖先目录已展开且已加载（后台补齐缓存后也会保持展开态）。
		for _, dir := range fileTreeRevealDirs(root, rel) {
			data.tree.expanded[dir] = true
		}
		data.requestMissingExpandedDirs(app)
	}
	data.loadPreviewFile(app, abs, lineRanges, nil)
	data.revealHighlightScroll(app)
}

func (app *ChatApp) resolveFileManagerAbsPath(path string) (string, bool) {
	p := strings.TrimSpace(path)
	if p == "" {
		return "", false
	}
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, p[2:])
		}
	}
	if !filepath.IsAbs(p) {
		if root := app.composerWorkspaceRoot(); root != "" {
			p = filepath.Join(root, p)
		}
	}
	p = filepath.Clean(p)
	if _, err := os.Stat(p); err != nil {
		return "", false
	}
	return p, true
}

// selectTreeFile 在树模型中标记选中文件并展开祖先目录。
func (data *FileManagerTabData) selectTreeFile(rel string) {
	data.tree.selectedPath = filepath.Join(data.Root, filepath.FromSlash(rel))
	data.tree.expanded[data.Root] = true
}

// ensureRootLoaded 首次打开时加载根目录（不重复读取已缓存目录）。
func (data *FileManagerTabData) ensureRootLoaded(app *ChatApp) {
	data.tree.expanded[data.Root] = true
	data.requestLoadDirs(app, []string{data.Root})
}

// requestLoadDirs 为尚未加载或正在加载中的目录发起后台读取。
func (data *FileManagerTabData) requestLoadDirs(app *ChatApp, dirs []string) {
	if data.loadingDirs == nil {
		data.loadingDirs = make(map[string]int)
	}
	var todo []string
	data.dirGen++
	gen := data.dirGen
	for _, d := range dirs {
		if _, loaded := data.tree.entries[d]; loaded {
			continue
		}
		if _, busy := data.loadingDirs[d]; busy {
			continue
		}
		data.loadingDirs[d] = gen
		todo = append(todo, d)
	}
	if len(todo) == 0 {
		return
	}
	go func() {
		type result struct {
			dir   string
			nodes []fileTreeNode
			err   error
		}
		results := make([]result, 0, len(todo))
		for _, d := range todo {
			nodes, _, err := readFileTreeDir(d)
			results = append(results, result{dir: d, nodes: nodes, err: err})
		}
		app.deliverFM(data, func() {
			if app.findTabWithFileManager(data) == nil {
				return
			}
			for _, r := range results {
				if activeGen, ok := data.loadingDirs[r.dir]; !ok || activeGen != gen {
					continue
				}
				delete(data.loadingDirs, r.dir)
				if r.err != nil {
					data.tree.errs[r.dir] = r.err.Error()
					continue
				}
				delete(data.tree.errs, r.dir)
				data.tree.entries[r.dir] = r.nodes
				if st, err := os.Stat(r.dir); err == nil {
					data.dirModTimes[r.dir] = st.ModTime()
				}
			}
		})
	}()
}

// refreshTree 重读根目录与所有已加载目录，并刷新 Git 状态。
func (data *FileManagerTabData) refreshTree(app *ChatApp) {
	dirs := []string{data.Root}
	for d := range data.tree.entries {
		if d != data.Root {
			dirs = append(dirs, d)
		}
	}
	data.dirGen++
	gen := data.dirGen
	// 强刷时允许覆盖未完成的懒加载，因此更新 loadingDirs 的代次为当前代次。
	for _, d := range dirs {
		data.loadingDirs[d] = gen
	}
	go func() {
		type result struct {
			dir   string
			nodes []fileTreeNode
			err   error
		}
		results := make([]result, 0, len(dirs))
		for _, d := range dirs {
			nodes, _, err := readFileTreeDir(d)
			results = append(results, result{dir: d, nodes: nodes, err: err})
		}
		gitSt := loadFileTreeGitStatus(data.Root)
		app.deliverFM(data, func() {
			if app.findTabWithFileManager(data) == nil {
				return
			}
			for _, r := range results {
				if activeGen, ok := data.loadingDirs[r.dir]; !ok || activeGen != gen {
					continue
				}
				delete(data.loadingDirs, r.dir)
				if r.err != nil {
					// 目录已消失：清掉过期缓存和展开标记。
					delete(data.tree.entries, r.dir)
					delete(data.tree.expanded, r.dir)
					data.tree.errs[r.dir] = r.err.Error()
					continue
				}
				delete(data.tree.errs, r.dir)
				data.tree.entries[r.dir] = r.nodes
				if st, err := os.Stat(r.dir); err == nil {
					data.dirModTimes[r.dir] = st.ModTime()
				}
			}
			data.tree.git = gitSt
			data.gitLoading = false
			if data.SearchQuery != "" {
				data.refreshSearchIndex(app, true)
			}
		})
	}()
}

// refreshGitStatus 后台重算 Git 变更与忽略集。
func (data *FileManagerTabData) refreshGitStatus(app *ChatApp) {
	if data.gitLoading {
		return
	}
	data.gitLoading = true
	data.gitGen++
	gen := data.gitGen
	go func() {
		gitSt := loadFileTreeGitStatus(data.Root)
		app.deliverFM(data, func() {
			if app.findTabWithFileManager(data) == nil || data.gitGen != gen {
				return
			}
			data.gitLoading = false
			data.tree.git = gitSt
		})
	}()
}

// requestMissingExpandedDirs 为已展开但尚未加载的目录补发懒加载请求。
func (data *FileManagerTabData) requestMissingExpandedDirs(app *ChatApp) {
	var missing []string
	for dir, ok := range data.tree.expanded {
		if !ok {
			continue
		}
		if _, loaded := data.tree.entries[dir]; !loaded {
			missing = append(missing, dir)
		}
	}
	if len(missing) > 0 {
		data.requestLoadDirs(app, missing)
	}
}

// openPreviewEntry 处理目录树里单击一个节点。
func (data *FileManagerTabData) openPreviewEntry(app *ChatApp, absPath string, isDir bool, narrow bool) {
	if isDir {
		rel, err := filepath.Rel(data.Root, absPath)
		if err != nil {
			return
		}
		// 找到该节点所在的（可能压缩过的）目录行做展开切换。
		for _, row := range flattenFileTreeRows(data.tree) {
			if !row.IsDir {
				continue
			}
			match := false
			for _, p := range row.paths {
				if p == absPath {
					match = true
					break
				}
			}
			if match {
				toLoad := toggleFileTreeRowExpanded(data.tree, row)
				// 链内所有已加载子目录路径也同步保持/取消展开，防止下次压缩/展开抖动。
				if data.tree.expanded[row.paths[len(row.paths)-1]] {
					for _, p := range row.paths {
						data.tree.expanded[p] = true
					}
				}
				data.requestLoadDirs(app, toLoad)
				return
			}
		}
		// 搜索结果里的目录：逐级展开祖先并标记该目录展开。
		dirs := append(fileTreeRevealDirs(data.Root, filepath.ToSlash(rel)), absPath)
		for _, d := range dirs {
			data.tree.expanded[d] = true
		}
		data.requestLoadDirs(app, dirs)
		return
	}

	// 普通文件：在原位置更新当前预览，不改变页签 ID，也不关闭其他页签。
	// 搜索结果中点击文件也不改写搜索框，方便连续试看多个结果。
	data.tree.selectedPath = absPath
	rel, _ := filepath.Rel(data.Root, absPath)
	if rel != "." && !strings.HasPrefix(rel, "..") {
		for _, dir := range fileTreeRevealDirs(data.Root, filepath.ToSlash(rel)) {
			data.tree.expanded[dir] = true
		}
	}
	// 非窄屏时记住选中文件，并同步页签标题为当前文件名。
	if t := app.findTabWithFileManager(data); t != nil {
		t.Title = sidePaneTabTitle(absPath)
	}
	if narrow {
		f := false
		data.navOverride = &f
	} else {
		data.navOverride = nil
	}
	data.loadPreviewFile(app, absPath, nil, nil)
}

// loadPreviewFile 后台读取指定文件并生成预览载荷。
// lines 非空时表示带行号定位（打开后高亮指定行并滚动到第一段）。
func (data *FileManagerTabData) loadPreviewFile(app *ChatApp, absPath string, lines [][2]int, fallbackContent *string) {
	data.previewGen++
	gen := data.previewGen
	data.PreviewErr = ""
	data.PreviewBinary = false
	data.PreviewTrunc = false
	data.MarkdownSource = nil
	data.WrapLines = nil

	data.Preview = &FileTabData{
		Path:      absPath,
		LineCount: 0,
	}
	data.PreviewScroll = ui.ScrollState{}

	go func() {
		raw, err := os.ReadFile(absPath)
		if err != nil && fallbackContent != nil {
			raw = []byte(*fallbackContent)
			err = nil
		}
		var img *Attachment
		imgErr := ""
		isImg := isRasterImagePath(absPath)
		if isImg && err == nil {
			if a, aerr := loadAttachment(absPath); aerr == nil && a != nil && a.Kind == AttachmentImage {
				img = a
			} else {
				imgErr = locales.SidePaneNotPreviewableImage()
			}
		}
		app.deliverFM(data, func() {
			if app.findTabWithFileManager(data) == nil || data.previewGen != gen {
				return
			}
			if err != nil {
				data.PreviewErr = err.Error()
				data.Preview = &FileTabData{Path: absPath, LineCount: 0}
				return
			}
			if isImg {
				data.Preview = &FileTabData{Path: absPath, Image: img, ImageError: imgErr, LineCount: 1}
				if img != nil && img.Name != "" && app.findTabWithFileManager(data) != nil {
					app.findTabWithFileManager(data).Title = img.Name
				}
				return
			}
			if textLooksBinary(raw) {
				data.PreviewBinary = true
				data.Preview = &FileTabData{Path: absPath}
				return
			}
			text, lineCount, truncated := truncateTextToCompleteLines(raw, previewMaxTextBytes)
			data.Preview = &FileTabData{Path: absPath, Content: text, LineCount: lineCount}
			data.PreviewTrunc = truncated
			if isSVGPath(absPath) {
				if svg, perr := parseSidePaneSVG(absPath, text); perr == nil {
					data.Preview.SVG = svg
				} else {
					data.Preview.SVGError = perr.Error()
					data.Preview.SVGSource = true
				}
			}
			if len(lines) > 0 {
				data.HighlightStart = lines[0][0]
				data.HighlightEnd = lines[0][1]
				data.HighlightApplied = false
				// 带行号定位默认进源码视图，保证行号与高亮可见。
				t := true
				data.MarkdownSource = &t
				data.requestPreviewScrollToLine(lines[0][0])
			}
			if st, serr := os.Stat(absPath); serr == nil {
				data.dirModTimes["\x00file:"+absPath] = st.ModTime()
			}
		})
	}()
}

func (data *FileManagerTabData) requestPreviewScrollToLine(line int) {
	if line < 1 {
		return
	}
	// mygo ScrollState 无按行号 API；预览区自建滚动时按行高估算，在渲染帧执行一次后清掉。
	data.pendingScrollLine = line
}

// refreshSearchIndex 建立或刷新文件名搜索索引。
func (data *FileManagerTabData) refreshSearchIndex(app *ChatApp, force bool) {
	if data.searchLoading {
		return
	}
	if !force && len(data.SearchIndex) > 0 && time.Since(data.SearchIndexAt) < fileManagerSearchIndexTTL {
		return
	}
	data.searchLoading = true
	data.searchGen++
	gen := data.searchGen
	root := data.Root
	go func() {
		entries, err := scanFileTreeSearchIndex(root, nil)
		app.deliverFM(data, func() {
			if app.findTabWithFileManager(data) == nil || data.searchGen != gen {
				return
			}
			data.searchLoading = false
			data.SearchIndexAt = time.Now()
			if err != nil {
				data.searchErr = err.Error()
				return
			}
			data.searchErr = ""
			data.SearchIndex = entries
		})
	}()
}

// visibleSearchHits 返回当前查询过滤后的搜索结果。
func (data *FileManagerTabData) visibleSearchHits() []fileTreeSearchEntry {
	q := strings.TrimSpace(data.SearchQuery)
	if q == "" {
		return nil
	}
	hits := filterFileTreeSearch(data.SearchIndex, q, 500)
	if data.tree.onlyGit || data.tree.git != nil {
		// 非 Git 仓库不套忽略过滤（git 为 nil 时不做过滤）。
		if data.tree.git != nil && data.tree.git.IsRepo {
			filtered := hits[:0]
			for _, h := range hits {
				if data.tree.git.IsIgnored(h.Path) {
					continue
				}
				filtered = append(filtered, h)
			}
			hits = filtered
		}
	}
	return hits
}

// watchTick 周期性轻量检查展开目录与当前预览文件的 mtime，发生变化时自动重读。
func (data *FileManagerTabData) watchTick(app *ChatApp) {
	if data.watchRunning || time.Since(data.lastWatchAt) < fileManagerWatchInterval {
		return
	}
	data.lastWatchAt = time.Now()
	data.watchRunning = true
	root := data.Root
	dirs := make([]string, 0, len(data.expandedDirsSnapshot()))
	for _, d := range data.expandedDirsSnapshot() {
		dirs = append(dirs, d)
	}
	previewPath := data.PreviewPath()
	knownMod := make(map[string]time.Time, len(data.dirModTimes))
	for k, v := range data.dirModTimes {
		knownMod[k] = v
	}
	go func() {
		defer func() {
			app.deliverFM(data, func() { data.watchRunning = false })
		}()
		var changedDirs []string
		changedMod := make(map[string]time.Time)
		for _, d := range dirs {
			st, err := os.Stat(d)
			if err != nil {
				continue
			}
			if prev, ok := knownMod[d]; !ok || !prev.Equal(st.ModTime()) {
				changedDirs = append(changedDirs, d)
			}
			changedMod[d] = st.ModTime()
		}
		previewChanged := false
		previewMod := time.Time{}
		if previewPath != "" {
			if st, err := os.Stat(previewPath); err == nil {
				previewMod = st.ModTime()
				if prev, ok := knownMod["\x00file:"+previewPath]; ok && !prev.Equal(st.ModTime()) {
					previewChanged = true
				}
			}
		}
		if len(changedDirs) == 0 && !previewChanged {
			// 仍需更新 dirModTimes 中首次出现的目录。
			if len(dirs) == 0 {
				return
			}
			app.deliverFM(data, func() {
				if app.findTabWithFileManager(data) == nil {
					return
				}
				for d, m := range changedMod {
					data.dirModTimes[d] = m
				}
			})
			return
		}
		type result struct {
			dir   string
			nodes []fileTreeNode
			err   error
		}
		var results []result
		for _, d := range changedDirs {
			nodes, _, err := readFileTreeDir(d)
			results = append(results, result{dir: d, nodes: nodes, err: err})
		}
		var rawPreview []byte
		previewOK := false
		if previewChanged {
			if b, err := os.ReadFile(previewPath); err == nil && !textLooksBinary(b) {
				rawPreview = b
				previewOK = true
			}
		}
		app.deliverFM(data, func() {
			if app.findTabWithFileManager(data) == nil {
				return
			}
			for _, r := range results {
				data.dirModTimes[r.dir] = changedMod[r.dir]
				if r.err != nil {
					delete(data.tree.entries, r.dir)
					delete(data.tree.expanded, r.dir)
					continue
				}
				data.tree.entries[r.dir] = r.nodes
			}
			if previewOK && data.Preview != nil && data.Preview.Path == previewPath {
				text, lc, trunc := truncateTextToCompleteLines(rawPreview, previewMaxTextBytes)
				data.Preview.Content = text
				data.Preview.LineCount = lc
				data.PreviewTrunc = trunc
				data.dirModTimes["\x00file:"+previewPath] = previewMod
				if isSVGPath(previewPath) {
					if svg, err := parseSidePaneSVG(previewPath, text); err == nil {
						data.Preview.SVG = svg
						data.Preview.SVGError = ""
					}
				}
			}
		})
	}()
	_ = root
}

func (data *FileManagerTabData) expandedDirsSnapshot() []string {
	out := []string{data.Root}
	for d, ok := range data.tree.expanded {
		if ok && d != data.Root {
			out = append(out, d)
		}
	}
	return out
}

// revealHighlightScroll 在行号定位模式下确保预览区按目标行滚动。
func (data *FileManagerTabData) revealHighlightScroll(app *ChatApp) {
	if data.HighlightStart > 0 && !data.HighlightApplied {
		data.pendingScrollLine = data.HighlightStart
	}
}

// isRegularReadableFile 检查路径是否为普通文件。
func isRegularReadableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// fileManagerPrefsPath 保存各工作区文件目录栏的显隐与宽度偏好。
func fileManagerPrefsPath() string {
	return filepath.Join(config.AppHome(), "file-manager-prefs.json")
}

type fileManagerPrefEntry struct {
	NavOpen  bool    `json:"navOpen"`
	NavWidth float32 `json:"navWidth,omitempty"`
}

// loadFileManagerNavPref 读取指定工作区的目录栏显隐偏好（未记录时默认 true）。
func (app *ChatApp) loadFileManagerNavPref(root string) (bool, float32) {
	app.mu.Lock()
	cached, ok := app.fileManagerNavPrefs[root]
	loadedAll := app.fileManagerNavPrefsLoaded
	app.mu.Unlock()
	if loadedAll {
		if ok {
			return cached.NavOpen, cached.NavWidth
		}
		return true, fileManagerDefaultNavWidth
	}
	prefs := make(map[string]fileManagerPrefEntry)
	if raw, err := os.ReadFile(fileManagerPrefsPath()); err == nil {
		_ = json.Unmarshal(raw, &prefs)
	}
	app.mu.Lock()
	if app.fileManagerNavPrefs == nil {
		app.fileManagerNavPrefs = make(map[string]fileManagerPrefEntry)
	}
	for k, v := range prefs {
		app.fileManagerNavPrefs[k] = v
	}
	app.fileManagerNavPrefsLoaded = true
	got, has := app.fileManagerNavPrefs[root]
	app.mu.Unlock()
	if !has {
		return true, fileManagerDefaultNavWidth
	}
	return got.NavOpen, got.NavWidth
}

// saveFileManagerNavPref 更新内存偏好并后台原子写盘。
func (app *ChatApp) saveFileManagerNavPref(root string, navOpen bool, navWidth float32) {
	app.mu.Lock()
	if app.fileManagerNavPrefs == nil {
		app.fileManagerNavPrefs = make(map[string]fileManagerPrefEntry)
	}
	app.fileManagerNavPrefs[root] = fileManagerPrefEntry{NavOpen: navOpen, NavWidth: navWidth}
	prefs := make(map[string]fileManagerPrefEntry, len(app.fileManagerNavPrefs))
	for k, v := range app.fileManagerNavPrefs {
		prefs[k] = v
	}
	app.mu.Unlock()

	backgroundWriteWG.Add(1)
	go func() {
		defer backgroundWriteWG.Done()
		_ = config.GuardedWrite("file-manager-prefs.json", func() error {
			raw, err := json.Marshal(prefs)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(fileManagerPrefsPath()), 0o755); err != nil {
				return err
			}
			tmp, err := os.CreateTemp(filepath.Dir(fileManagerPrefsPath()), ".fm-prefs-*")
			if err != nil {
				return err
			}
			defer os.Remove(tmp.Name())
			if _, err := tmp.Write(raw); err != nil {
				_ = tmp.Close()
				return err
			}
			_ = tmp.Close()
			return os.Rename(tmp.Name(), fileManagerPrefsPath())
		})
	}()
}
