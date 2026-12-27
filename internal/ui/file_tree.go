package ui

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/tools/search"
	"liyp.cc/cofellow/pkg/sysproc"
)

// 本文件是侧栏「文件」目录树的纯数据模型：
// 懒加载目录缓存、压缩目录链扁平化、搜索索引过滤与 Git 状态/忽略解析。
// 不碰任何 UI 控件，便于在单测里直接验证层级与状态语义。

// FileGitStatus 是目录树里展示的文件级 Git 状态。
type FileGitStatus string

const (
	FileGitModified  FileGitStatus = "M"
	FileGitAdded     FileGitStatus = "A"
	FileGitDeleted   FileGitStatus = "D"
	FileGitRenamed   FileGitStatus = "R"
	FileGitUntracked FileGitStatus = "U"
	FileGitIgnored   FileGitStatus = "I"
)

// fileGitStatusRank 决定同一文件同时有多条变更记录时保留哪一个（数值大者胜）。
var fileGitStatusRank = map[FileGitStatus]int{
	FileGitDeleted:   1,
	FileGitRenamed:   2,
	FileGitModified:  3,
	FileGitUntracked: 4,
	FileGitAdded:     5,
}

// fileTreeDirAggregateRank 决定父目录聚合圆点显示的优先级（已跟踪修改优先于未跟踪）。
var fileTreeDirAggregateRank = map[FileGitStatus]int{
	FileGitAdded:     1,
	FileGitDeleted:   1,
	FileGitRenamed:   1,
	FileGitUntracked: 1,
	FileGitModified:  2,
}

// fileTreeGitStatus 是一份工作区快照的 Git 变更与忽略集。
type fileTreeGitStatus struct {
	IsRepo        bool
	changes       map[string]FileGitStatus
	ignoredDirs   []string // 已清理末尾斜杠的相对路径
	ignoredExact  map[string]bool
	dirChanges    map[string]FileGitStatus // dirRel -> 聚合状态
	dirHasChanges map[string]bool
}

func newFileTreeGitStatus(isRepo bool, changes map[string]FileGitStatus, ignored []string) *fileTreeGitStatus {
	st := &fileTreeGitStatus{
		IsRepo:        isRepo,
		changes:       make(map[string]FileGitStatus),
		ignoredExact:  make(map[string]bool),
		dirChanges:    make(map[string]FileGitStatus),
		dirHasChanges: make(map[string]bool),
	}
	for p, s := range changes {
		rel := cleanFileTreeRel(p)
		if rel == "" {
			continue
		}
		if prev, ok := st.changes[rel]; !ok || fileGitStatusRank[s] > fileGitStatusRank[prev] {
			st.changes[rel] = s
		}
	}
	ignored = append(ignored, ".git")
	for _, p := range ignored {
		rel := cleanFileTreeRel(strings.TrimRight(p, "/"))
		if rel == "" {
			continue
		}
		st.ignoredExact[rel] = true
		st.ignoredDirs = append(st.ignoredDirs, rel)
	}
	// 预聚合目录变更：任意深度祖先都能 O(1) 判断有无变更及聚合状态。
	for rel, s := range st.changes {
		for dir := parentSlashPath(rel); dir != ""; dir = parentSlashPath(dir) {
			st.dirHasChanges[dir] = true
			if prev, ok := st.dirChanges[dir]; !ok || fileTreeDirAggregateRank[s] > fileTreeDirAggregateRank[prev] {
				st.dirChanges[dir] = s
			}
		}
	}
	sort.Strings(st.ignoredDirs)
	return st
}

func cleanFileTreeRel(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	p = strings.TrimPrefix(p, "./")
	return strings.Trim(p, "/")
}

func parentSlashPath(rel string) string {
	i := strings.LastIndexByte(rel, '/')
	if i <= 0 {
		return ""
	}
	return rel[:i]
}

// FileStatus 返回某个文件（或目录本身）的状态；目录聚合请用 DirStatus。
func (st *fileTreeGitStatus) FileStatus(rel string) (FileGitStatus, bool) {
	if st == nil {
		return "", false
	}
	rel = cleanFileTreeRel(rel)
	if st.ignoredExact[rel] {
		return FileGitIgnored, true
	}
	for _, ig := range st.ignoredDirs {
		if strings.HasPrefix(rel, ig+"/") {
			return FileGitIgnored, true
		}
	}
	s, ok := st.changes[rel]
	return s, ok
}

// DirStatus 返回目录后代变更聚合出的最高优先级状态（目录本身不返回 ignored）。
func (st *fileTreeGitStatus) DirStatus(rel string) (FileGitStatus, bool) {
	if st == nil {
		return "", false
	}
	s, ok := st.dirChanges[cleanFileTreeRel(rel)]
	return s, ok
}

// IsIgnored 报告路径自身或祖先是否被 Git 忽略。
func (st *fileTreeGitStatus) IsIgnored(rel string) bool {
	_, ok := st.FileStatus(rel)
	return ok
}

// HasChanges 报告目录下是否有直接/间接变更文件。
func (st *fileTreeGitStatus) HasChanges(rel string) bool {
	if st == nil {
		return false
	}
	return st.dirHasChanges[cleanFileTreeRel(rel)]
}

// parseFileTreeGitStatus 解析 `git status --porcelain=v1 -z --ignored=matching` 输出。
// 重命名在 -z 模式下占用两个以 NUL 分隔的字段：先目标路径，后源路径。
func parseFileTreeGitStatus(raw []byte) (map[string]FileGitStatus, []string) {
	changes := make(map[string]FileGitStatus)
	var ignored []string
	fields := strings.Split(string(raw), "\x00")
	for i := 0; i < len(fields); i++ {
		entry := fields[i]
		if len(entry) < 4 {
			continue
		}
		xy := entry[:2]
		path := cleanFileTreeRel(entry[3:])
		if path == "" {
			continue
		}
		switch xy {
		case "??":
			setRankedFileGitStatus(changes, path, FileGitUntracked)
		case "!!":
			ignored = append(ignored, path)
		default:
			if xy[0] == 'R' || xy[1] == 'R' {
				// 跳过源路径字段。
				i++
				setRankedFileGitStatus(changes, path, FileGitRenamed)
				continue
			}
			if xy[1] == 'M' || xy[0] == 'M' {
				setRankedFileGitStatus(changes, path, FileGitModified)
			} else if xy[0] == 'A' || xy[1] == 'A' {
				setRankedFileGitStatus(changes, path, FileGitAdded)
			} else if xy[0] == 'D' || xy[1] == 'D' {
				setRankedFileGitStatus(changes, path, FileGitDeleted)
			}
		}
	}
	return changes, ignored
}

func setRankedFileGitStatus(m map[string]FileGitStatus, rel string, next FileGitStatus) {
	if prev, ok := m[rel]; !ok || fileGitStatusRank[next] > fileGitStatusRank[prev] {
		m[rel] = next
	}
}

// loadFileTreeGitStatus 同步读取一次工作区的 Git 状态（调用方须放在后台 goroutine）。
// 非 Git 目录或没有 git 可执行文件时返回 IsRepo=false 的状态对象。
func loadFileTreeGitStatus(root string) *fileTreeGitStatus {
	empty := newFileTreeGitStatus(false, nil, nil)
	if strings.TrimSpace(root) == "" {
		return empty
	}
	if _, err := exec.LookPath("git"); err != nil {
		return empty
	}

	run := func(timeout time.Duration, args ...string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", root}, args...)...)
		sysproc.HideConsole(cmd)
		sysproc.ForceCLocale(cmd)
		return cmd.Output()
	}

	if _, err := run(3*time.Second, "rev-parse", "--is-inside-work-tree"); err != nil {
		return empty
	}
	out, err := run(8*time.Second, "status", "--porcelain=v1", "-z", "--ignored=matching", "--untracked-files=all")
	if err != nil {
		return newFileTreeGitStatus(true, nil, nil)
	}
	changes, ignored := parseFileTreeGitStatus(out)
	return newFileTreeGitStatus(true, changes, ignored)
}

// fileTreeNode 是单层目录里的一个条目。
type fileTreeNode struct {
	Name  string
	Path  string // 绝对路径
	IsDir bool
}

// fileTreeRow 是扁平化后供列表绘制的一行。
type fileTreeRow struct {
	Label    string   // 展示名（压缩目录链用 " / " 连接）
	Path     string   // 主路径（用于选中、打开、右键菜单）
	paths    []string // 压缩链包含的所有目录路径（仅 IsDir 时非空）
	RelPath  string   // 相对工作区根的路径（斜杠分隔）
	Depth    int      // 展示层级深度（已扣除压缩 offset）
	IsDir    bool
	Children []fileTreeNode // 仅展开时有效：该行展开后展示的子节点所在目录
}

// isExpanded 报告该行当前是否展开。
func (r fileTreeRow) isExpanded(m *fileTreeModel) bool {
	if !r.IsDir {
		return false
	}
	for _, p := range r.paths {
		if m.expanded[p] {
			return true
		}
	}
	return false
}

// fileTreeModel 保存一个文件管理器实例的目录树状态。
type fileTreeModel struct {
	Root        string
	entries     map[string][]fileTreeNode
	expanded    map[string]bool
	errs        map[string]string
	loading     map[string]bool
	ignoreCache map[string]bool
	onlyGit     bool
	git         *fileTreeGitStatus
	// selectedPath 是当前在右侧预览的文件绝对路径。
	selectedPath string
}

func newFileTreeModel(root string) *fileTreeModel {
	return &fileTreeModel{
		Root:     root,
		entries:  make(map[string][]fileTreeNode),
		expanded: make(map[string]bool),
		errs:     make(map[string]string),
		loading:  make(map[string]bool),
		git:      newFileTreeGitStatus(false, nil, nil),
	}
}

// readFileTreeDir 读取一层目录：目录在前、文件在后，各自按名称字典序；显示 dotfiles。
func readFileTreeDir(dir string) ([]fileTreeNode, []os.FileInfo, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	nodes := make([]fileTreeNode, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		// .git 不隐藏而是交给 gitStatus 标 ignored 灰显；点击也可展开浏览。
		info, _ := e.Info()
		isDir := e.IsDir() || (e.Type()&os.ModeSymlink != 0 && dirEntryPointsToDir(dir, name))
		nodes = append(nodes, fileTreeNode{
			Name:  name,
			Path:  filepath.Join(dir, name),
			IsDir: isDir,
		})
		_ = info
	}
	sort.SliceStable(nodes, func(i, j int) bool {
		if nodes[i].IsDir != nodes[j].IsDir {
			return nodes[i].IsDir
		}
		return strings.ToLower(nodes[i].Name) < strings.ToLower(nodes[j].Name)
	})
	return nodes, nil, nil
}

func dirEntryPointsToDir(dir, name string) bool {
	st, err := os.Stat(filepath.Join(dir, name))
	return err == nil && st.IsDir()
}

// visibleFileTreeNodes 按 onlyGit 过滤某目录的子项。
func visibleFileTreeNodes(m *fileTreeModel, dir string, nodes []fileTreeNode) []fileTreeNode {
	if !m.onlyGit || m.git == nil || !m.git.IsRepo {
		return nodes
	}
	out := make([]fileTreeNode, 0, len(nodes))
	for _, n := range nodes {
		rel, err := filepath.Rel(m.Root, n.Path)
		if err != nil {
			continue
		}
		rel = filepath.ToSlash(rel)
		if n.IsDir {
			if m.git.HasChanges(rel) {
				out = append(out, n)
			}
			continue
		}
		if _, ok := m.git.FileStatus(rel); ok && !m.git.IsIgnored(rel) {
			out = append(out, n)
		}
	}
	return out
}

// flattenFileTreeRows 把当前已加载且展开的目录树压成可见行，并合并单子目录链。
func flattenFileTreeRows(m *fileTreeModel) []fileTreeRow {
	var rows []fileTreeRow
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		nodes, loaded := m.entries[dir]
		if !loaded {
			return
		}
		nodes = visibleFileTreeNodes(m, dir, nodes)
		for _, n := range nodes {
			if !n.IsDir {
				rel, _ := filepath.Rel(m.Root, n.Path)
				rows = append(rows, fileTreeRow{
					Label:   n.Name,
					Path:    n.Path,
					RelPath: filepath.ToSlash(rel),
					Depth:   depth,
					IsDir:   false,
				})
				continue
			}
			chainPaths := []string{n.Path}
			labels := []string{n.Name}
			curDir := n.Path
			// 沿已加载的单子目录链合并（且被合并子目录也无可见过滤排除）。
			for {
				subNodes, subLoaded := m.entries[curDir]
				if !subLoaded {
					break
				}
				subNodes = visibleFileTreeNodes(m, curDir, subNodes)
				if len(subNodes) != 1 || !subNodes[0].IsDir {
					break
				}
				// 只有当当前链首展开时才把已展开的链继续压下去；未展开的目录保留自身一行。
				curDir = subNodes[0].Path
				chainPaths = append(chainPaths, curDir)
				labels = append(labels, subNodes[0].Name)
			}
			lastPath := chainPaths[len(chainPaths)-1]
			rel, _ := filepath.Rel(m.Root, lastPath)
			rows = append(rows, fileTreeRow{
				Label:   strings.Join(labels, " / "),
				Path:    n.Path,
				paths:   chainPaths,
				RelPath: filepath.ToSlash(rel),
				Depth:   depth,
				IsDir:   true,
			})
			// 展开判定：链上任意段已展开即展开（仅展开末段也能展示其子项）。
			expanded := false
			for _, p := range chainPaths {
				if m.expanded[p] {
					expanded = true
					break
				}
			}
			if expanded {
				walk(lastPath, depth+1)
			}
		}
	}
	walk(m.Root, 0)
	return rows
}

// toggleFileTreeRowExpanded 翻转目录行展开态，并返回本次需要懒加载的目录路径（供异步加载）。
func toggleFileTreeRowExpanded(m *fileTreeModel, row fileTreeRow) []string {
	if !row.IsDir {
		return nil
	}
	if row.isExpanded(m) {
		for _, p := range row.paths {
			delete(m.expanded, p)
		}
		return nil
	}
	// 展开链首与末段：保证即便中间目录尚未加载，后续加载完成也能一路展开到底。
	var toLoad []string
	for i, p := range row.paths {
		if i == 0 || i == len(row.paths)-1 {
			m.expanded[p] = true
			if _, ok := m.entries[p]; !ok {
				toLoad = append(toLoad, p)
			}
		}
	}
	// 预加载链上尚未加载的中间段，避免只展开首末而中间目录未读。
	for _, p := range row.paths {
		if _, ok := m.entries[p]; !ok {
			found := false
			for _, l := range toLoad {
				if l == p {
					found = true
					break
				}
			}
			if !found {
				toLoad = append(toLoad, p)
			}
		}
	}
	return toLoad
}

// fileTreeSearchEntry 是搜索索引条目。
type fileTreeSearchEntry struct {
	Path  string // 相对路径（斜杠分隔）
	IsDir bool
}

// fileTreeSearchSkippedDirs 是文件名搜索索引跳过的版本库/依赖/构建目录。
// 注意不排除 .cofellow 等工作区配置目录：其中的计划与说明文件应当能被搜到。
var fileTreeSearchSkippedDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"vendor":       true,
	".cache":       true,
	".next":        true,
	"dist":         true,
	"build":        true,
}

// scanFileTreeSearchIndex 扫描工作区生成文件名搜索索引：
// 显示非忽略 dotfiles，跳过 .git / node_modules 等依赖目录。
func scanFileTreeSearchIndex(root string, gitStatus *fileTreeGitStatus) ([]fileTreeSearchEntry, error) {
	var out []fileTreeSearchEntry
	entries, err := walkFileTreeForSearch(root)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if gitStatus != nil && gitStatus.IsIgnored(e.Path) {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

func walkFileTreeForSearch(root string) ([]fileTreeSearchEntry, error) {
	const maxEntries = 20000
	var out []fileTreeSearchEntry
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if p == root {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if fileTreeSearchSkippedDirs[name] {
				return filepath.SkipDir
			}
			rel, relErr := filepath.Rel(root, p)
			if relErr == nil {
				out = append(out, fileTreeSearchEntry{Path: filepath.ToSlash(rel), IsDir: true})
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, relErr := filepath.Rel(root, p)
		if relErr == nil {
			out = append(out, fileTreeSearchEntry{Path: filepath.ToSlash(rel), IsDir: false})
		}
		if len(out) >= maxEntries {
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	return out, nil
}

// filterFileTreeSearch 复用 @ 文件候选的模糊匹配打分与排序规则。
func filterFileTreeSearch(entries []fileTreeSearchEntry, query string, limit int) []fileTreeSearchEntry {
	if strings.TrimSpace(query) == "" {
		return nil
	}
	in := make([]search.WorkspaceEntry, len(entries))
	for i, e := range entries {
		in[i] = search.WorkspaceEntry{Path: e.Path, IsDir: e.IsDir}
	}
	hits := search.FilterWorkspaceEntries(in, query, limit)
	out := make([]fileTreeSearchEntry, len(hits))
	for i, h := range hits {
		out[i] = fileTreeSearchEntry{Path: h.Path, IsDir: h.IsDir}
	}
	return out
}

// fileTreeRevealDirs 返回让指定相对文件路径可见所需展开的祖先目录绝对路径列表（浅 → 深）。
func fileTreeRevealDirs(root, rel string) []string {
	parts := strings.Split(cleanFileTreeRel(rel), "/")
	var dirs []string
	cur := root
	for i := 0; i < len(parts)-1; i++ {
		cur = filepath.Join(cur, parts[i])
		dirs = append(dirs, cur)
	}
	return dirs
}
