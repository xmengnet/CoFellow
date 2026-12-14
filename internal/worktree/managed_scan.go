package worktree

// managed_scan.go：受管 worktree 的「设备级」只读视图与删除。
//
// 与原版一致（ZCode docs/git/worktree.md §3.10 / §3.11）：
//   - 管理面按设备统一扫描受管根，而不是只扫某个项目的仓库；
//   - 归属项目已不存在的 worktree 仍然可见（遗留 worktree）；
//   - 删除允许有任务使用，任务保留但变为只读；是否丢弃未提交改动由调用方确认。
//
// 目录布局：<root>/<projectHash>/<bucket>/<repo>。扫描只读目录与 .git 文件，
// 不依赖项目表；repoRoots 只用于把「目录已缺失、但源仓库里仍有登记」的条目并进来。

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// scanWorkers 限制并发 git 进程数：设备上可能有几十个 worktree，
// 串行跑 git log 会把管理弹窗的首屏拖到数秒级。
const scanWorkers = 8

// Managed 描述受管根下的一个 worktree（设备级扫描结果）。
type Managed struct {
	Path        string
	ProjectHash string
	Bucket      string
	RepoName    string

	// SourceRepo 是源仓库根目录；SourceMissing 表示它已被删除或无法解析。
	SourceRepo    string
	SourceMissing bool

	// Missing 表示目录已被删除，但源仓库里仍留着 worktree 登记（原版称「目录缺失」）。
	Missing bool
	// Incomplete 表示目录还在，但连 .git 都没有：上次删除没删干净
	// （原版称「删除未完成」）。仍然允许删除剩余目录。
	Incomplete bool

	Head     string
	Subject  string
	Branch   string
	Detached bool

	// Dirty / DirtyCount 是未提交改动（含未跟踪文件）；原版列表的「有改动」标签。
	Dirty      bool
	DirtyCount int
	// Size 是目录占用估算（lstat 求和，不跟随符号链接，硬链接会重复计算）。
	Size int64

	// CreatedAt 取 worktree 根 .git 文件的 mtime（git worktree add 写入后不变）。
	CreatedAt time.Time
}

// ScanManaged 扫描受管根并合并源仓库的 worktree 登记。
//
// repoRoots 是当前项目的主 checkout 路径；目录缺失的条目只能从这些仓库的
// `git worktree list` 里发现。非 Git 目录会被静默跳过。
func ScanManaged(ctx context.Context, root string, repoRoots []string) ([]Managed, error) {
	root = filepath.Clean(strings.TrimSpace(root))
	if root == "" || root == "." {
		return nil, fmt.Errorf("worktree 受管根为空")
	}

	byPath := make(map[string]*Managed)
	hashDirs, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("读取 worktree 受管根: %w", err)
	}
	for _, hashDir := range hashDirs {
		if !hashDir.IsDir() {
			continue
		}
		projectHash := hashDir.Name()
		bucketDirs, err := os.ReadDir(filepath.Join(root, projectHash))
		if err != nil {
			continue
		}
		for _, bucketDir := range bucketDirs {
			if !bucketDir.IsDir() {
				continue
			}
			bucket := bucketDir.Name()
			repoDirs, err := os.ReadDir(filepath.Join(root, projectHash, bucket))
			if err != nil {
				continue
			}
			for _, repoDir := range repoDirs {
				if !repoDir.IsDir() {
					continue
				}
				path := filepath.Join(root, projectHash, bucket, repoDir.Name())
				entry := inspectManaged(path, projectHash, bucket, repoDir.Name())
				if entry != nil {
					byPath[filepath.Clean(path)] = entry
				}
			}
		}
	}

	// 目录缺失的条目：源仓库的 worktree 登记还在，但目录没了。
	seenRepo := make(map[string]bool)
	for _, repoRoot := range repoRoots {
		repoRoot = filepath.Clean(strings.TrimSpace(repoRoot))
		if repoRoot == "" || seenRepo[repoRoot] {
			continue
		}
		seenRepo[repoRoot] = true
		listCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		list, err := List(listCtx, repoRoot)
		cancel()
		if err != nil {
			continue
		}
		for _, wt := range list {
			path := filepath.Clean(wt.Path)
			if path == repoRoot || !isUnderManagedRoot(root, path) {
				continue
			}
			if entry, ok := byPath[path]; ok {
				// 目录扫描时 .git 文件可能已被 git 自己删掉，登记仍能补上源仓库。
				if entry.SourceRepo == "" {
					entry.SourceRepo = repoRoot
					entry.SourceMissing = !pathExists(repoRoot)
				}
				continue
			}
			byPath[path] = &Managed{
				Path:          path,
				SourceRepo:    repoRoot,
				SourceMissing: !pathExists(repoRoot),
				Missing:       !pathExists(path),
				Head:          shortSHA(wt.Head),
				Branch:        wt.Branch,
				Detached:      wt.Detached,
			}
		}
	}

	out := make([]Managed, 0, len(byPath))
	for _, entry := range byPath {
		out = append(out, *entry)
	}

	// HEAD 短号、提交说明、未提交改动与占用空间。
	fillDetails(ctx, out)

	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// inspectManaged 读取一个受管目录的只读事实。
//
// 没有 .git 的目录不丢弃：它可能是上次删除没删干净的残留（原版「删除未完成」），
// 仍然要出现在管理列表里让用户清掉。.git 是目录的才是主 checkout，不属于受管项。
func inspectManaged(path, projectHash, bucket, repoName string) *Managed {
	entry := &Managed{
		Path:        path,
		ProjectHash: projectHash,
		Bucket:      bucket,
		RepoName:    repoName,
	}
	dotGit := filepath.Join(path, ".git")
	info, err := os.Stat(dotGit)
	if err != nil {
		entry.Incomplete = true
		return entry
	}
	if info.IsDir() {
		// 主 checkout：不是 linked worktree。
		return nil
	}
	entry.CreatedAt = info.ModTime()
	if source, ok := sourceRepoFor(path); ok && source != "" {
		entry.SourceRepo = source
		entry.SourceMissing = !pathExists(source)
	}
	state := ReadState(path)
	entry.Branch, entry.Head, entry.Detached = state.Branch, state.Head, state.Detached
	return entry
}

// sourceRepoFor 从 linked worktree 的 .git 文件解析源仓库根。
//
// 标准形态是 `gitdir: <repo>/.git/worktrees/<name>`；解析失败时返回 false，
// 调用方按「无法检查源仓库」处理，不会把它误判成源仓库不存在。
func sourceRepoFor(worktreePath string) (string, bool) {
	gitDir, ok := gitDirFor(worktreePath)
	if !ok {
		return "", false
	}
	slash := strings.ReplaceAll(gitDir, "\\", "/")
	if idx := strings.Index(slash, "/.git/worktrees/"); idx > 0 {
		return filepath.FromSlash(slash[:idx]), true
	}
	// 非标准布局兜底：gitdir 通常是 <repo>/.git/worktrees/<name>。
	if idx := strings.Index(slash, "/.git/"); idx > 0 {
		return filepath.FromSlash(slash[:idx]), true
	}
	return "", false
}

// fillDetails 并发补齐 HEAD、提交说明、未提交改动与占用空间。
//
// 这些信息原版都在列表里展示，但都要扫描工作区或启动 git，不能放在渲染路径上。
// 目录缺失的条目没有可读内容；删除未完成/源仓库不存在的条目只算占用空间。
func fillDetails(ctx context.Context, entries []Managed) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, scanWorkers)
	for i := range entries {
		entry := &entries[i]
		if entry.Missing {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			if ctx.Err() != nil {
				return
			}
			entry.Size = dirSize(ctx, entry.Path)
			if entry.Incomplete || entry.SourceMissing {
				return
			}
			if out, err := gitOutput(ctx, entry.Path, "log", "-1", "--format=%h%x00%s"); err == nil {
				sha, subject, _ := strings.Cut(strings.TrimSpace(out), "\x00")
				if sha != "" {
					entry.Head = sha
				}
				entry.Subject = strings.TrimSpace(subject)
			}
			if count, err := ChangeCount(ctx, entry.Path); err == nil {
				entry.DirtyCount = count
				entry.Dirty = count > 0
			}
		}()
	}
	wg.Wait()
}

// dirSize 估算目录占用：lstat 求和，不跟随符号链接。
//
// 大目录遍历可能持续数秒；ctx 取消（例如用户关掉设置页）后尽快返回。
func dirSize(ctx context.Context, path string) int64 {
	var total int64
	_ = filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			// 目录被并发删除或没有权限：跳过这一项，不中断整次扫描。
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		total += info.Size()
		return nil
	})
	return total
}

// RemoveManaged 删除一个受管 worktree。
//
// 四种形态分开处理（对齐原版 §3.11）：
//   - 目录已缺失：只清源仓库里的登记（prune）；
//   - 删除未完成（目录还在但没有 .git）：清登记后删剩余目录；
//   - 源仓库不存在：直接删目录，登记随仓库一起不存在；
//   - 正常目录：git worktree remove --force（调用方已确认丢弃改动）。
func RemoveManaged(ctx context.Context, entry Managed) error {
	path := filepath.Clean(strings.TrimSpace(entry.Path))
	if path == "" || path == "." {
		return fmt.Errorf("worktree 路径为空")
	}
	if !pathExists(path) {
		if entry.SourceRepo != "" && pathExists(entry.SourceRepo) {
			return Prune(ctx, entry.SourceRepo)
		}
		return nil
	}
	if entry.SourceMissing || entry.SourceRepo == "" || !pathExists(entry.SourceRepo) {
		if err := os.RemoveAll(path); err != nil {
			return fmt.Errorf("删除 worktree 目录: %w", err)
		}
		removeEmptyBucket(path)
		return nil
	}
	if entry.Incomplete {
		// 上次删除只删掉了内容与登记：先 prune 掉可能残留的登记，再删目录。
		// prune 失败也继续删目录：残留登记会在下次扫描时以「目录缺失」出现，
		// 用户可以再删一次（原版 §3.11 的「删除未完成可再次删除」）。
		_ = Prune(ctx, entry.SourceRepo)
		if err := os.RemoveAll(path); err != nil {
			return fmt.Errorf("删除未完成的 worktree 目录: %w", err)
		}
		removeEmptyBucket(path)
		return nil
	}
	if err := Remove(ctx, entry.SourceRepo, path, true); err != nil {
		return err
	}
	return nil
}

// ChangeCount 返回 worktree 中未提交改动的条目数（含未跟踪文件）。
//
// 在删除确认的异步任务里调用：git status 要扫描工作区，不能放在渲染路径上。
func ChangeCount(ctx context.Context, path string) (int, error) {
	out, err := gitOutput(ctx, path, "status", "--porcelain")
	if err != nil {
		return 0, err
	}
	count := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) != "" {
			count++
		}
	}
	return count, nil
}

// removeEmptyBucket 删除 worktree 后顺手清掉空 bucket（git 只删 worktree 自身）。
func removeEmptyBucket(path string) {
	parent := filepath.Dir(filepath.Clean(path))
	stat, err := os.Stat(parent)
	if err != nil || !stat.IsDir() {
		return
	}
	entries, err := os.ReadDir(parent)
	if err == nil && len(entries) == 0 {
		_ = os.Remove(parent)
	}
}

// isUnderManagedRoot 判断 path 是否位于受管根下至少三层（hash/bucket/repo）。
func isUnderManagedRoot(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return len(strings.Split(rel, string(filepath.Separator))) >= 3
}

func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func shortSHA(sha string) string {
	sha = strings.TrimSpace(sha)
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}
