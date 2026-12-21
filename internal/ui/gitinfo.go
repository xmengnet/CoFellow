package ui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/locales"
	"liyp.cc/cofellow/pkg/sysproc"
)

// gitOutputQuiet 执行只读 git 命令并取 stdout。
//
// 统一走这里的理由：Composer 的状态胶囊每秒可能读一次 diff 统计，
// Windows 桌面的宿主没有控制台，不加 CREATE_NO_WINDOW 就会持续闪黑窗。
// 同时固定 C locale：git 的报错文案随系统语言变化，分支切换的失败分类
// （parseGitBranchIssue）依赖稳定的英文 stderr。
func gitOutputQuiet(args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	sysproc.HideConsole(cmd)
	sysproc.ForceCLocale(cmd)
	return cmd.Output()
}

// 本文件提供只读的 Git 仓库信息读取，用于草稿态 Composer 的分支展示。
// 不依赖 CGO，也不调用 git 可执行文件：直接解析 .git/HEAD 与 refs，
// 因此即便用户机器上没有 git，也能显示已有仓库的当前分支。

type gitCacheEntry struct {
	branch   string
	detached bool
	headMod  time.Time
	headSize int64
	checked  time.Time
}

var (
	gitCacheMu sync.Mutex
	gitCache   = map[string]gitCacheEntry{}
)

// workspaceRepoBranch 返回工作区当前 Git 分支（detached HEAD 时返回短提交号）。
// 非 Git 仓库返回空字符串；读取失败也返回空，不影响 UI 渲染。
func workspaceRepoBranch(workspacePath string) string {
	branch, _, ok := workspaceHead(workspacePath)
	if !ok {
		return ""
	}
	return branch
}

// workspaceHeadLabel 返回悬停卡片里 HEAD 的展示文案：
// 命名分支返回分支名，游离 HEAD 返回「游离 HEAD」，非 Git 仓库返回空串。
// 口径对齐原版 resolveGitBranchTriggerLabel 的 detachedLabel。
func workspaceHeadLabel(workspacePath string) string {
	branch, detached, ok := workspaceHead(workspacePath)
	if !ok {
		return ""
	}
	if detached {
		return locales.GitInfoDetachedHead()
	}
	return branch
}

// workspaceHead 读取工作区 HEAD。branch 在游离态是短提交号（Composer 的既有口径），
// detached 单独标出游离态，供悬停卡片展示「游离 HEAD」而不是裸哈希。
func workspaceHead(workspacePath string) (branch string, detached, ok bool) {
	dir := workspacePath
	if dir == "" || dir == "." {
		if cwd, err := os.Getwd(); err == nil {
			dir = cwd
		}
	}
	if dir == "" {
		return "", false, false
	}

	gitDir, err := resolveGitDir(dir)
	if err != nil || gitDir == "" {
		return "", false, false
	}

	headPath := filepath.Join(gitDir, "HEAD")
	st, err := os.Stat(headPath)
	if err != nil {
		return "", false, false
	}

	// 每帧都读 HEAD 是廉价的小文件读取；用 mtime+size 缓存避免重复解析。
	gitCacheMu.Lock()
	if entry, ok := gitCache[headPath]; ok && entry.headMod.Equal(st.ModTime()) && entry.headSize == st.Size() {
		gitCacheMu.Unlock()
		return entry.branch, entry.detached, entry.branch != ""
	}
	gitCacheMu.Unlock()

	data, err := os.ReadFile(headPath)
	if err != nil {
		return "", false, false
	}
	raw := strings.TrimSpace(string(data))
	branch = ""
	detached = false
	if rest, ok := strings.CutPrefix(raw, "ref: "); ok {
		branch = strings.TrimPrefix(rest, "refs/heads/")
		branch = strings.TrimPrefix(branch, "refs/tags/")
	} else if len(raw) >= 7 {
		// detached HEAD：保留短提交号（Composer 分支 chip 依赖这个展示）。
		branch = raw[:7]
		detached = true
	}

	gitCacheMu.Lock()
	gitCache[headPath] = gitCacheEntry{
		branch: branch, detached: detached, headMod: st.ModTime(), headSize: st.Size(), checked: time.Now(),
	}
	gitCacheMu.Unlock()
	return branch, detached, branch != ""
}

// resolveGitDir 找到工作区对应的 git 目录。
// 支持两种情况：普通仓库（.git 是目录）与 worktree/submodule（.git 是文本文件，指向真实 gitdir）。
func resolveGitDir(workspacePath string) (string, error) {
	gitPath := filepath.Join(workspacePath, ".git")
	info, err := os.Stat(gitPath)
	if err != nil {
		// 向上找一层：草稿可能挂在子目录，但通常 workspacePath 已是仓库根。
		parent := filepath.Dir(workspacePath)
		if parent == workspacePath || parent == "" {
			return "", err
		}
		return resolveGitDir(parent)
	}

	if info.IsDir() {
		return gitPath, nil
	}

	// .git 文件：内容形如 "gitdir: /path/to/.git/worktrees/xxx"
	data, err := os.ReadFile(gitPath)
	if err != nil {
		return "", err
	}
	line := strings.TrimSpace(string(data))
	rest, ok := strings.CutPrefix(line, "gitdir: ")
	if !ok {
		return "", nil
	}
	rest = strings.TrimSpace(rest)
	if !filepath.IsAbs(rest) {
		rest = filepath.Join(workspacePath, rest)
	}
	return filepath.Clean(rest), nil
}

// refsGitDir 返回存放分支引用（refs/heads、packed-refs）的 git 目录。
//
// 普通仓库与 resolveGitDir 相同；worktree（以及 .git 是指向
// `.git/worktrees/<name>` 的文本文件的情况）里真正的 refs 在共用仓库里，
// 由 gitdir 下的 commondir 文件指出来（内容通常就是 "../.."）。
//
// 只翻 refs 时用它；读 HEAD 仍必须用 resolveGitDir——每个 worktree 的
// HEAD 是各自独立的，共用仓库的 HEAD 属于主工作区。
func refsGitDir(workspacePath string) (string, error) {
	gitDir, err := resolveGitDir(workspacePath)
	if err != nil || gitDir == "" {
		return gitDir, err
	}

	data, err := os.ReadFile(filepath.Join(gitDir, "commondir"))
	if err != nil {
		// 没有 commondir 说明这不是 worktree，gitDir 自己就是 refs 所在。
		return gitDir, nil
	}
	common := strings.TrimSpace(string(data))
	if common == "" {
		return gitDir, nil
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(gitDir, common)
	}
	return filepath.Clean(common), nil
}

// workspaceDisplayName 工作区在 Composer 项目 chip 上的展示名。
func workspaceDisplayName(workspacePath string) string {
	dir := strings.TrimSpace(workspacePath)
	if dir == "" || dir == "." {
		dir = config.DefaultWorkspaceDir()
	}
	defaultWs := config.DefaultWorkspaceDir()
	if filepath.Clean(dir) == filepath.Clean(defaultWs) {
		return locales.GitInfoDefaultWorkspace()
	}
	base := filepath.Base(dir)
	if base == "" || base == "." || base == "/" {
		return locales.GitInfoDefaultWorkspace()
	}
	return base
}

// workspaceBranches 列出工作区所有本地分支（refs/heads 目录 + packed-refs）。
// 只读实现，不依赖 git 可执行文件；仓库不存在或读取失败时返回 nil。
//
// refs 要按 refsGitDir 的目录读：worktree 的 HEAD 在各自的 gitdir 里，
// 但分支引用全在共用仓库（commondir）里。直接读 worktree 的 gitdir 会
// 永远得到空列表——这正是「worktree 里分支菜单显示未检测到本地分支」的原因。
func workspaceBranches(workspacePath string) []string {
	gitDir, err := refsGitDir(workspacePath)
	if err != nil || gitDir == "" {
		return nil
	}

	seen := map[string]bool{}
	var branches []string
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		branches = append(branches, name)
	}

	// 1. 松散引用：refs/heads/<name>，支持 feature/a/b 这种多级目录
	headsDir := filepath.Join(gitDir, "refs", "heads")
	_ = filepath.WalkDir(headsDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(headsDir, path)
		if err != nil {
			return nil
		}
		add(filepath.ToSlash(rel))
		return nil
	})

	// 2. packed-refs：形如 "<sha> refs/heads/<name>"
	if data, err := os.ReadFile(filepath.Join(gitDir, "packed-refs")); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "^") {
				continue
			}
			fields := strings.Fields(line)
			if len(fields) != 2 {
				continue
			}
			if ref, ok := strings.CutPrefix(fields[1], "refs/heads/"); ok {
				add(ref)
			}
		}
	}

	// 当前分支排在最前，便于在菜单里标记。
	if current := workspaceRepoBranch(workspacePath); current != "" {
		for i, b := range branches {
			if b == current {
				branches = append([]string{current}, append(branches[:i], branches[i+1:]...)...)
				break
			}
		}
	}
	return branches
}

// diffStatsCache 缓存工作区 diff 统计 1 秒：状态胶囊行每帧都读它，
// 直接跑 git status/diff 会在每次重绘执行两条 git 进程，大仓库上明显卡顿。
// TTL 取 1 秒，兼顾「工具写完文件后胶囊尽快更新」与「不在每帧起进程」。
type diffStatsCacheEntry struct {
	add, del, files int
	fetchedAt       time.Time
}

var (
	diffStatsCacheMu sync.Mutex
	diffStatsCache   = map[string]diffStatsCacheEntry{}
)

const diffStatsCacheTTL = time.Second

// workspaceDiffStats 统计工作区的未提交改动（add / del 行数与变更文件数）。
//
// 实现方式是只读解析：先读 .git/index 拿已跟踪文件，再逐个与 HEAD 版本比对
// ——那样要写一个 Git 对象库解析器。这里改用 git 可执行文件（`git diff --numstat`
// 与 `git status --porcelain`），只在被调用时（打开详情浮层）执行一次，不在每帧。
// 机器上没有 git 时返回全 0，调用方据此隐藏数字。
func workspaceDiffStats(workspacePath string) (add, del, files int) {
	dir := strings.TrimSpace(workspacePath)
	if dir == "" || dir == "." {
		if cwd, err := os.Getwd(); err == nil {
			dir = cwd
		}
	}
	if dir == "" {
		return 0, 0, 0
	}
	if _, err := resolveGitDir(dir); err != nil {
		return 0, 0, 0
	}

	// 每帧调用者先查 1 秒缓存，避免每次重绘起两条 git 进程。
	diffStatsCacheMu.Lock()
	if entry, ok := diffStatsCache[dir]; ok && time.Since(entry.fetchedAt) < diffStatsCacheTTL {
		diffStatsCacheMu.Unlock()
		return entry.add, entry.del, entry.files
	}
	diffStatsCacheMu.Unlock()

	// 1. 变更文件数：status --porcelain 的条目行数（含未跟踪文件）。
	if out, err := gitOutputQuiet("-C", dir, "status", "--porcelain"); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			if strings.TrimSpace(line) != "" {
				files++
			}
		}
	}

	// 2. 行数统计：diff --numstat 对未跟踪文件不计入，符合原版「更改」口径。
	if out, err := gitOutputQuiet("-C", dir, "diff", "--numstat", "HEAD"); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 3 {
				continue
			}
			a, errA := strconv.Atoi(fields[0])
			d, errD := strconv.Atoi(fields[1])
			if errA != nil || errD != nil {
				continue // 二进制文件显示为 "-"，不是行数
			}
			add += a
			del += d
		}
	}

	diffStatsCacheMu.Lock()
	diffStatsCache[dir] = diffStatsCacheEntry{add: add, del: del, files: files, fetchedAt: time.Now()}
	diffStatsCacheMu.Unlock()
	return add, del, files
}

// workspaceFileChange 是一枚变更文件的摘要（文件变更胶囊的详情列表用）。
type workspaceFileChange struct {
	Path string // 工作区相对路径
	Add  int
	Del  int
}

// diffFilesCache 缓存逐文件明细 1 秒：文件变更胶囊的详情浮层打开时每帧调用，
// 与 diffStatsCache 同一理由（见 workspaceDiffStats）。
type diffFilesCacheEntry struct {
	changes   []workspaceFileChange
	fetchedAt time.Time
}

var (
	diffFilesCacheMu sync.Mutex
	diffFilesCache   = map[string]diffFilesCacheEntry{}
)

// workspaceDiffFiles 列出工作区每个变更文件的 +/- 行数（git diff --numstat 口径）。
// 机器上没有 git 时返回 nil。
func workspaceDiffFiles(workspacePath string) []workspaceFileChange {
	dir := strings.TrimSpace(workspacePath)
	if dir == "" || dir == "." {
		if cwd, err := os.Getwd(); err == nil {
			dir = cwd
		}
	}
	if _, err := resolveGitDir(dir); err != nil {
		return nil
	}

	diffFilesCacheMu.Lock()
	if entry, ok := diffFilesCache[dir]; ok && time.Since(entry.fetchedAt) < diffStatsCacheTTL {
		diffFilesCacheMu.Unlock()
		return entry.changes
	}
	diffFilesCacheMu.Unlock()

	var changes []workspaceFileChange
	// core.quotepath=false：中文/空格路径保持原文，不再输出 "\346\226\207"
	// 形式的转义串——这些路径要直接显示，也要原样回传给 git diff 取单文件差异。
	if out, err := gitOutputQuiet("-C", dir, "-c", "core.quotepath=false", "diff", "--numstat", "HEAD"); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			// 字段以 TAB 分隔（路径允许含空格），不能用 Fields 按空白切。
			fields := strings.SplitN(line, "\t", 3)
			if len(fields) < 3 {
				continue
			}
			a, errA := strconv.Atoi(fields[0])
			d, errD := strconv.Atoi(fields[1])
			if errA != nil || errD != nil {
				continue // 二进制文件显示为 "-"，不是行数
			}
			changes = append(changes, workspaceFileChange{Path: numstatPath(fields[2]), Add: a, Del: d})
		}
	}
	diffFilesCacheMu.Lock()
	diffFilesCache[dir] = diffFilesCacheEntry{changes: changes, fetchedAt: time.Now()}
	diffFilesCacheMu.Unlock()
	return changes
}

// numstatPath 把 --numstat 的路径字段还原成可直接点击的工作区路径。
//
// 重命名时 git 输出的是 "old => new" 或 "dir/{old => new}/file" 简写，
// 行级统计属于目标文件，这里取新路径；普通路径原样返回。
func numstatPath(raw string) string {
	raw = strings.TrimSpace(raw)
	const arrow = " => "
	if open := strings.Index(raw, "{"); open >= 0 {
		if rel := strings.Index(raw[open:], arrow); rel >= 0 {
			if close := strings.Index(raw[open+rel:], "}"); close >= 0 {
				close += open + rel
				return raw[:open] + raw[open+rel+len(arrow):close] + raw[close+1:]
			}
		}
	}
	if idx := strings.LastIndex(raw, arrow); idx >= 0 {
		return raw[idx+len(arrow):]
	}
	return raw
}

// workspaceFileDiff 取单个变更文件相对 HEAD 的统一 diff（已暂存 + 未暂存），
// 供文件变更胶囊的逐文件行点击时打开审查使用。
//
// 只在点击时执行一次，不在每帧渲染路径上，因此不做缓存。
// numstat 收录不到的未跟踪文件退回「按磁盘内容生成全新增 diff」；
// 二进制文件由 git 直接给出 "Binary files ... differ"；取不到时返回空串。
func workspaceFileDiff(workspacePath, path string) string {
	rel := strings.TrimSpace(path)
	if rel == "" {
		return ""
	}
	dir := resolveWorkspaceDir(workspacePath)
	if _, err := resolveGitDir(dir); err != nil {
		return ""
	}
	if out, err := gitOutputQuiet("-C", dir, "-c", "core.quotepath=false", "diff", "HEAD", "--", rel); err == nil {
		if text := strings.TrimSpace(string(out)); text != "" {
			return text
		}
	}
	if data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel))); err == nil && len(data) > 0 {
		return buildNewFileDiff(rel, string(data))
	}
	return ""
}

// switchWorkspaceBranch 在指定工作区切换 Git 分支。
// 需要调用系统 git（检出会改工作树与索引，NO 手写 HEAD）；
// 失败时返回 git 的原始报错，便于直接展示给用户。
func switchWorkspaceBranch(workspacePath, branch string) error {
	if strings.TrimSpace(branch) == "" {
		return fmt.Errorf("%s", locales.GitInfoBranchNameEmpty())
	}
	_, err := runGitInWorkspace(workspacePath, "checkout", branch)
	return err
}

// runGitInWorkspace 在工作区里执行一条写操作的 git 命令，返回合并输出。
//
// 与只读的 gitOutputQuiet 共用同样的两个启动约束（隐藏控制台、固定 C locale），
// 并额外把 stdout/stderr 一起取回来：分支切换的失败分类要读 stderr 的原始文案。
func runGitInWorkspace(workspacePath string, args ...string) (string, error) {
	dir := strings.TrimSpace(workspacePath)
	if dir == "" || dir == "." {
		if cwd, err := os.Getwd(); err == nil {
			dir = cwd
		}
	}
	full := append([]string{"-C", dir}, args...)
	cmd := exec.Command("git", full...)
	sysproc.HideConsole(cmd)
	sysproc.ForceCLocale(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return msg, fmt.Errorf("%s", msg)
	}
	return strings.TrimSpace(string(out)), nil
}

// invalidateGitCaches 清空 Git 只读派生缓存（HEAD、diff 统计、逐文件明细）。
//
// 任何会改动工作树或 HEAD 的操作之后都要调用：分支切换、提交。
// 不清理的话，胶囊上的「N 个文件变更」和分支 chip 会继续显示切换前的值，
// 因为这三层缓存都是按 mtime/TTL 命中的。
func invalidateGitCaches() {
	gitCacheMu.Lock()
	gitCache = map[string]gitCacheEntry{}
	gitCacheMu.Unlock()

	diffStatsCacheMu.Lock()
	diffStatsCache = map[string]diffStatsCacheEntry{}
	diffStatsCacheMu.Unlock()

	diffFilesCacheMu.Lock()
	diffFilesCache = map[string]diffFilesCacheEntry{}
	diffFilesCacheMu.Unlock()
}
