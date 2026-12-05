// Package gitgraph 读取并布局 Git 提交图谱，对齐原版 ZCode 的 Git Graph。
//
// 本包不知道 HTTP，也不知道窗口：只负责「跑 git log → 解析 → 算泳道坐标」，
// 由表现层（桌面 UI / Web / 手机）各自渲染。数据来源与原版完全一致：
// `git log HEAD --branches --tags --remotes --date-order --topo-order`，
// 不用 `--all`——那会把 refs/zcode/checkpoints 之类内部 ref 拉进图里。
package gitgraph

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"liyp.cc/cofellow/pkg/sysproc"
)

// RefKind 是提交上附着的引用类型。
type RefKind string

const (
	RefBranch RefKind = "branch"
	RefRemote RefKind = "remote"
	RefTag    RefKind = "tag"
	RefHead   RefKind = "head"
)

// Ref 是一个引用（分支 / 远端分支 / 标签 / HEAD）。
type Ref struct {
	Name string
	Kind RefKind
}

// Commit 是图谱里的一行提交。
type Commit struct {
	Hash       string
	Parents    []string
	Refs       []Ref
	Subject    string
	AuthorName string
	AuthoredAt time.Time
}

// ShortHash 返回 7 位短哈希。
func (c Commit) ShortHash() string { return ShortHash(c.Hash) }

// ShortHash 返回任意哈希的 7 位短形式。
func ShortHash(hash string) string {
	if len(hash) <= 7 {
		return hash
	}
	return hash[:7]
}

// Result 是一页图谱。
type Result struct {
	// IsRepo 表示目标目录在 Git 工作区内。
	IsRepo bool
	// Commits 是本页提交，按 git log 的时间顺序。
	Commits []Commit
	// HasMore 表示还有下一页。
	HasMore bool
}

const (
	recordSeparator = "\x1e"
	fieldSeparator  = "\x00"

	// defaultPageSize 与原版一致：一页 50 条，滚动到底再取下一页。
	defaultPageSize = 50
	// logTimeout 兜住异常仓库（超大仓库、NFS 上的 .git）导致的长时间阻塞。
	logTimeout = 15 * time.Second
)

// Load 读取一页提交图谱。dir 可以是仓库内任意子目录（git -C 自己会找根）。
//
// skip/max 对应 git log 的 --skip/--max-count；max <= 0 时用默认分页大小。
// 非 Git 目录返回 IsRepo=false 与空列表，不当作错误——表现层据此隐藏入口。
func Load(ctx context.Context, dir string, skip, max int) (Result, error) {
	if strings.TrimSpace(dir) == "" {
		dir = "."
	}
	if max <= 0 {
		max = defaultPageSize
	}
	if skip < 0 {
		skip = 0
	}

	if !IsRepo(dir) {
		return Result{IsRepo: false}, nil
	}

	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, logTimeout)
		defer cancel()
	}

	// 取 max+1 条：多出的一条只用来判断 hasMore，不返回给表现层。
	args := []string{
		"-C", dir, "log",
		// 只展示用户可见历史：HEAD、本地分支、标签、远端分支。
		"HEAD", "--branches", "--tags", "--remotes",
		"--date-order", "--topo-order",
		fmt.Sprintf("--skip=%d", skip),
		fmt.Sprintf("--max-count=%d", max+1),
		"--format=%H%x00%P%x00%an%x00%at%x00%s%x00%D%x1e",
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	sysproc.HideConsole(cmd)
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if isNoCommitsError(stderr.String()) {
			return Result{IsRepo: true}, nil
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return Result{IsRepo: true}, fmt.Errorf("读取 Git 图谱失败：%s", msg)
	}

	commits := ParseLog(stdout.String())
	hasMore := len(commits) > max
	if hasMore {
		commits = commits[:max]
	}
	return Result{IsRepo: true, Commits: commits, HasMore: hasMore}, nil
}

// isNoCommitsError 识别「仓库还没有任何提交」这类正常空态。
// 空仓库上 git log 会以非 0 退出，这不是错误，表现层要显示空态而不是报错。
func isNoCommitsError(stderr string) bool {
	lower := strings.ToLower(stderr)
	for _, marker := range []string{
		"does not have any commits yet",
		"your current branch",
		"bad default revision",
		"ambiguous argument 'head'",
		"unknown revision or path not in the working tree",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// ParseLog 解析 `git log --format=%H%x00%P%x00%an%x00%at%x00%s%x00%D%x1e` 的输出。
//
// 字段顺序：hash、空格分隔的 parents、作者名、作者时间（秒）、主题、装饰引用。
// 单条记录解析失败时跳过该条，不让一条脏数据毁掉整页。
func ParseLog(stdout string) []Commit {
	records := strings.Split(stdout, recordSeparator)
	commits := make([]Commit, 0, len(records))
	for _, record := range records {
		fields := strings.Split(strings.TrimSpace(record), fieldSeparator)
		if len(fields) < 1 {
			continue
		}
		hash := strings.TrimSpace(fields[0])
		if hash == "" {
			continue
		}
		field := func(i int) string {
			if i < len(fields) {
				return strings.TrimSpace(fields[i])
			}
			return ""
		}

		commit := Commit{
			Hash:       hash,
			Parents:    strings.Fields(field(1)),
			AuthorName: field(2),
			Subject:    field(4),
			Refs:       parseDecorations(field(5)),
		}
		if seconds, err := strconv.ParseInt(field(3), 10, 64); err == nil {
			commit.AuthoredAt = time.Unix(seconds, 0)
		}
		commits = append(commits, commit)
	}
	return commits
}

// parseDecorations 解析 `%D` 输出，例如：
//
//	HEAD -> main, origin/main, tag: v1.0.0, refs/remotes/origin/feat
func parseDecorations(raw string) []Ref {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	refs := make([]Ref, 0, 4)
	add := func(ref Ref) {
		if ref.Name == "" {
			return
		}
		for _, existing := range refs {
			if existing.Kind == ref.Kind && existing.Name == ref.Name {
				return
			}
		}
		refs = append(refs, ref)
	}

	for _, part := range strings.Split(raw, ",") {
		decoration := strings.TrimSpace(part)
		if decoration == "" {
			continue
		}
		if rest, ok := strings.CutPrefix(decoration, "HEAD -> "); ok {
			add(Ref{Name: "HEAD", Kind: RefHead})
			if ref, ok := parseDecorationRef(rest); ok {
				add(ref)
			}
			continue
		}
		if ref, ok := parseDecorationRef(decoration); ok {
			add(ref)
		}
	}
	return refs
}

func parseDecorationRef(raw string) (Ref, bool) {
	ref := strings.TrimSpace(raw)
	if ref == "" {
		return Ref{}, false
	}
	if ref == "HEAD" {
		return Ref{Name: "HEAD", Kind: RefHead}, true
	}
	if rest, ok := strings.CutPrefix(ref, "tag: "); ok {
		name := strings.TrimPrefix(strings.TrimSpace(rest), "refs/tags/")
		return Ref{Name: name, Kind: RefTag}, name != ""
	}
	if name, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
		return Ref{Name: name, Kind: RefBranch}, name != ""
	}
	if name, ok := strings.CutPrefix(ref, "refs/remotes/"); ok {
		return Ref{Name: name, Kind: RefRemote}, name != ""
	}
	if name, ok := strings.CutPrefix(ref, "refs/tags/"); ok {
		return Ref{Name: name, Kind: RefTag}, name != ""
	}
	// 没有前缀的裸名字：带斜杠的按远端分支处理，与原版一致。
	kind := RefBranch
	if strings.Contains(ref, "/") {
		kind = RefRemote
	}
	return Ref{Name: ref, Kind: kind}, true
}

// IsRepo 判断 dir 是否在 Git 工作区内（纯文件探测，不启动 git 进程）。
func IsRepo(dir string) bool {
	root, err := FindRepoRoot(dir)
	return err == nil && root != ""
}

// FindRepoRoot 从 dir 向上找到包含 .git 的工作区根目录。
//
// 与 ui/gitinfo.go 的 resolveGitDir 同样的语义，但这里返回的是工作区根
// （可以直接交给 git -C 或执行工具），而不是 .git 目录本身。
func FindRepoRoot(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(abs, ".git")); err == nil {
			return abs, nil
		}
		parent := filepath.Dir(abs)
		if parent == abs {
			return "", errors.New("不是 Git 仓库")
		}
		abs = parent
	}
}
