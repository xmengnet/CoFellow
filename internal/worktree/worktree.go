package worktree

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"liyp.cc/cofellow/pkg/sysproc"
)

// 本包是受管 Git worktree 的最小封装。
//
// 核心心智（对齐原版 ZCode docs/git/worktree.md §1.1）：
// **worktree 不是新项目，它只是某个会话的 cwd。** 项目身份、记忆、权限规则
// 仍挂在源仓库；这里只负责在磁盘上准备好那个目录。
//
// 刻意不做的事（避免过度设计）：
//   - 不缓存任何状态：worktree 是否存在一律以 `git worktree list --porcelain` 为准；
//   - 不做 setup/cleanup 脚本、不处理依赖目录；
//   - 不做自动清理。

// Layout 描述受管 worktree 的目录布局：
//
//	<root>/<bucket>/<repo>    bucket 是 4 位小写十六进制，用 mkdir 原子占用
//
// bucket 只有 4 位是用来控制路径长度的（原版同为 4 位）。
type Layout struct {
	// Root 是受管根目录（例如 ~/.cofellow/worktrees）。
	Root string
}

// RepoName 从源仓库路径推导 worktree 目录名（仓库文件夹名）。
func RepoName(repoRoot string) string {
	cleaned := filepath.Clean(strings.TrimSpace(repoRoot))
	base := filepath.Base(cleaned)
	if base == "" || base == "." || base == string(filepath.Separator) {
		return "repo"
	}
	return base
}

// ManagedRoot 返回某个源仓库下受管 worktree 的根目录（受管根 + 项目子目录）。
// 按项目分目录，避免不同仓库的 bucket 混在一起难以辨认。
func (l Layout) ManagedRoot(repoHash string) string {
	return filepath.Join(l.Root, repoHash)
}

// Allocate 在 destRoot 下原子占用一个 bucket 目录并返回 worktree 目标路径。
//
// 用非递归 mkdir 保证并发创建时不会撞到同一个 bucket；冲突就换一个。
func Allocate(ctx context.Context, destRoot, repoName string) (string, error) {
	if err := os.MkdirAll(destRoot, 0o755); err != nil {
		return "", fmt.Errorf("create worktree root %s: %w", destRoot, err)
	}
	for attempt := 0; attempt < 64; attempt++ {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		bucket, err := randomBucket()
		if err != nil {
			return "", err
		}
		dir := filepath.Join(destRoot, bucket, repoName)
		if err := os.Mkdir(filepath.Join(destRoot, bucket), 0o755); err != nil {
			if os.IsExist(err) {
				continue // bucket 已被占用，换一个
			}
			return "", fmt.Errorf("allocate bucket %s: %w", bucket, err)
		}
		return dir, nil
	}
	return "", fmt.Errorf("cannot allocate a worktree bucket under %s", destRoot)
}

// randomBucket 生成 4 位小写十六进制。
func randomBucket() (string, error) {
	n := rand.Intn(0x10000)
	// 用固定宽度格式化，避免出现 3 位或更短的名字。
	return fmt.Sprintf("%04x", n), nil
}

// CreateOptions 是创建 worktree 的参数。
type CreateOptions struct {
	// RepoRoot 是源仓库（执行 git 命令的位置与文件拷贝来源）。
	RepoRoot string
	// Target 是新建 worktree 的绝对路径（由 Allocate 给出）。
	Target string
	// Ref 是检出的起点（分支名/Tag/Commit）；空表示当前 HEAD。
	Ref string
	// CopyIncluded 为真时按源仓库的 .worktreeinclude 拷贝被忽略的文件
	// （.env 这类不随 git 检出的本地配置）。
	CopyIncluded bool
	// CarryChanges 为真时把源目录的未提交改动（已暂存 + 未暂存 + 未跟踪）
	// 复制到新 worktree（「在新 worktree 中分叉」）。与 CopyIncluded 互斥：
	// CarryChanges 内部已按 .worktreeinclude 拷贝被忽略文件，调用方不要再置 CopyIncluded。
	CarryChanges bool
	// OnOutput 接收 git 的进度输出（可为 nil）。
	OnOutput func(string)
}

// CreateResult 描述创建结果。
type CreateResult struct {
	// Path 是 worktree 路径。
	Path string
	// Head 是检出后的 HEAD SHA。
	Head string
	// CopiedFiles 是按 .worktreeinclude 复制的文件数。
	CopiedFiles int
	// Output 是 git 的完整输出（用于会话历史里的「已创建 worktree」）。
	Output string
}

// Create 创建一个 detached 的 linked worktree。
//
// 取 detached 而不是新建分支：第一版不需要自动命名分支，用户在 worktree 里
// 主动新建分支即可（原版 §3.8 同为 detached）。
func Create(ctx context.Context, opts CreateOptions) (*CreateResult, error) {
	repoRoot := strings.TrimSpace(opts.RepoRoot)
	if repoRoot == "" {
		return nil, fmt.Errorf("worktree repo root is empty")
	}
	if _, err := os.Stat(repoRoot); err != nil {
		return nil, fmt.Errorf("worktree repo root %q is not accessible: %w", repoRoot, err)
	}
	if err := requireGitRepo(ctx, repoRoot); err != nil {
		return nil, err
	}
	ref := strings.TrimSpace(opts.Ref)
	if ref == "" {
		ref = "HEAD"
	}

	// 起点先解析成 SHA：git worktree add --detach 接受 ref，但先把 SHA 记下来
	// 才能在会话历史里精确展示「从哪个提交检出」。
	// 必须 TrimSpace：git 的 stdout 带结尾换行，直接当参数会变成「无效引用」。
	headSHA, err := gitOutput(ctx, repoRoot, "rev-parse", ref)
	if err != nil {
		return nil, fmt.Errorf("resolve start ref %q: %w", ref, err)
	}
	headSHA = strings.TrimSpace(headSHA)
	if headSHA == "" {
		return nil, fmt.Errorf("resolve start ref %q: empty commit id", ref)
	}

	output := &strings.Builder{}
	emit := func(text string) {
		output.WriteString(text)
		if opts.OnOutput != nil {
			opts.OnOutput(text)
		}
	}

	args := []string{"worktree", "add", "--detach", opts.Target, headSHA}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = repoRoot
	sysproc.HideConsole(cmd)
	var combined bytes.Buffer
	cmd.Stdout = &combined
	cmd.Stderr = &combined
	if err := cmd.Run(); err != nil {
		emit(combined.String())
		return nil, fmt.Errorf("git worktree add failed: %s", summarizeGitFailure(err, combined.String()))
	}
	emit(combined.String())

	copied := 0
	switch {
	case opts.CarryChanges:
		// 「在新 worktree 中分叉」：子任务从父任务当前磁盘状态继续，而不是从
		// 最后一次提交开始。CarryChanges 内部已按 .worktreeinclude 拷贝被忽略文件，
		// 这里不再重复 CopyIncluded。
		n, carryErr := CarryChanges(ctx, repoRoot, opts.Target, emit)
		if carryErr != nil {
			_ = os.RemoveAll(opts.Target)
			return nil, carryErr
		}
		copied = n
	case opts.CopyIncluded:
		n, copyErr := CopyIncludedFiles(ctx, repoRoot, opts.Target, emit)
		if copyErr != nil {
			// 拷贝失败必须整体失败（原版 §3.4 同一语义）：半套被忽略文件
			// 会让 worktree 里的项目跑不起来，却看起来「已创建成功」。
			_ = os.RemoveAll(opts.Target)
			return nil, copyErr
		}
		copied = n
	}

	return &CreateResult{
		Path:        opts.Target,
		Head:        headSHA,
		CopiedFiles: copied,
		Output:      output.String(),
	}, nil
}

// CopyIncludedFiles 按源仓库的 .worktreeinclude 把被忽略的文件复制到 worktree。
//
// 取舍（对齐原版 §3.4）：只有源仓库根存在 .worktreeinclude 时才拷贝；
// 只拷贝「被 git 忽略 + 匹配清单」的普通文件，已被跟踪的文件由检出提供。
func CopyIncludedFiles(ctx context.Context, repoRoot, target string, emit func(string)) (int, error) {
	includeFile := filepath.Join(repoRoot, WorktreeIncludeFile)
	if _, err := os.Stat(includeFile); err != nil {
		return 0, nil // 没有清单：不拷贝任何东西
	}

	// 候选集：被 .worktreeinclude 匹配到的被忽略文件。
	out, err := gitOutputWithArgs(ctx, repoRoot, "ls-files", "--others", "--ignored",
		"--exclude-from="+WorktreeIncludeFile, "-z")
	if err != nil {
		return 0, fmt.Errorf("list worktree include candidates: %w", err)
	}
	paths := splitNulPaths(out)
	if len(paths) == 0 {
		return 0, nil
	}

	// 再过滤一次：必须同时被标准规则忽略（防止清单写出已跟踪路径时误拷贝）。
	// git 的 -z 必须与 --stdin 同用，路径从 stdin 以 NUL 分隔传入。
	ignored, err := gitOutputStdin(ctx, repoRoot, strings.Join(paths, "\x00")+"\x00",
		"check-ignore", "-z", "--stdin")
	if err != nil {
		if isExitCode(err, 1) {
			// exit 1 表示「这批都没被忽略」，是正常结果不是错误。
			return 0, nil
		}
		return 0, fmt.Errorf("check-ignore: %w", err)
	}
	ignoredPaths := splitNulPaths(ignored)
	if len(ignoredPaths) == 0 {
		return 0, nil
	}

	copied := 0
	for _, rel := range ignoredPaths {
		if err := copyFilePreservingMode(filepath.Join(repoRoot, rel), filepath.Join(target, rel)); err != nil {
			return copied, fmt.Errorf("copy %s: %w", rel, err)
		}
		copied++
	}
	if emit != nil && copied > 0 {
		emit(fmt.Sprintf("Copied %d file(s) from %s\n", copied, WorktreeIncludeFile))
	}
	return copied, nil
}

// WorktreeIncludeFile 是声明「新 worktree 需要复制哪些被忽略文件」的清单文件名。
const WorktreeIncludeFile = ".worktreeinclude"

// Worktree 是一个 worktree 的只读描述。
type Worktree struct {
	Path string
	// Head 是当前 HEAD（可能为空：prunable 或 bare）
	Head string
	// Branch 是非空时表示该 worktree 检出了某个分支
	Branch string
	// Prunable 表示目录已被用户手动删除，可用 Prune 清理记录
	Prunable bool
	// Detached 表示当前是游离 HEAD（受管 worktree 的常态）
	Detached bool
}

// List 解析 `git worktree list --porcelain`，返回源仓库的全部 worktree。
// 第一项是主 checkout（源仓库自己）。
func List(ctx context.Context, repoRoot string) ([]Worktree, error) {
	out, err := gitOutput(ctx, repoRoot, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, fmt.Errorf("git worktree list: %w", err)
	}

	var list []Worktree
	var current *Worktree
	flush := func() {
		if current != nil && current.Path != "" {
			list = append(list, *current)
		}
		current = nil
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			flush()
			continue
		}
		key, value, _ := strings.Cut(line, " ")
		switch key {
		case "worktree":
			flush()
			current = &Worktree{Path: value}
		case "HEAD":
			if current != nil {
				current.Head = value
			}
		case "branch":
			if current != nil {
				current.Branch = strings.TrimPrefix(value, "refs/heads/")
			}
		case "detached":
			if current != nil {
				current.Detached = true
			}
		case "prunable":
			if current != nil {
				current.Prunable = true
			}
		}
	}
	flush()
	return list, nil
}

// IsManaged 判断路径是否位于本 Layout 的受管根下（布局校验）。
//
// 只用于「这可能是我们创建的 worktree」的初筛；真正是否受管还要看它是否
// 出现在 List 结果里（唯一事实源是 git）。
func (l Layout) IsManaged(path string) bool {
	clean := filepath.Clean(strings.TrimSpace(path))
	root := filepath.Clean(l.Root)
	if clean == "" || root == "" {
		return false
	}
	rel, err := filepath.Rel(root, clean)
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	// 期望两级：<root>/<projectHash>/<bucket>/<repo> 中 commits 之外的部分至少两级，
	// 这里只要求 ≥2 级（projectHash + bucket），避免把受管根本身当成 worktree。
	parts := strings.Split(rel, string(filepath.Separator))
	return len(parts) >= 2
}

// Remove 删除一个 worktree 目录。
//
// force=true 时允许丢弃未提交改动（仅在「没有任务使用」的残留上使用）。
func Remove(ctx context.Context, repoRoot, target string, force bool) error {
	args := []string{"worktree", "remove", target}
	if force {
		args = append(args, "--force")
	}
	if out, err := gitOutput(ctx, repoRoot, args...); err != nil {
		return fmt.Errorf("git worktree remove: %w (%s)", err, strings.TrimSpace(out))
	}
	// 顺手清空 bucket 目录（git 只删 worktree 自身，bucket 会留下空壳）。
	parent := filepath.Dir(filepath.Clean(target))
	if stat, err := os.Stat(parent); err == nil && stat.IsDir() {
		if entries, err := os.ReadDir(parent); err == nil && len(entries) == 0 {
			_ = os.Remove(parent)
		}
	}
	return nil
}

// Prune 清理「目录已被手动删除」的 worktree 记录。
func Prune(ctx context.Context, repoRoot string) error {
	if _, err := gitOutput(ctx, repoRoot, "worktree", "prune"); err != nil {
		return fmt.Errorf("git worktree prune: %w", err)
	}
	return nil
}

// CarryChanges 把 fromDir 的未提交改动（已暂存 + 未暂存 + 未跟踪）复制到 toDir。
//
// 用于「在新 worktree 中分叉」：子任务应当从父任务当前磁盘状态继续，
// 而不是从最后一次提交开始。父目录本身完全不被修改（只读 git 命令）。
func CarryChanges(ctx context.Context, fromDir, toDir string, emit func(string)) (int, error) {
	if _, err := os.Stat(fromDir); err != nil {
		return 0, fmt.Errorf("carry source %q is not accessible: %w", fromDir, err)
	}

	copied := 0
	// 1. 已暂存与未暂存的改动：导出二进制安全补丁，在目标目录应用。
	//    --binary 防止二进制文件被压成文本 diff 后损坏。
	for _, patchArgs := range [][]string{
		{"diff", "--cached", "--binary"},
		{"diff", "--binary"},
	} {
		patch, err := gitOutputWithArgs(ctx, fromDir, patchArgs...)
		if err != nil {
			return copied, fmt.Errorf("export patch (%v): %w", patchArgs, err)
		}
		if strings.TrimSpace(patch) == "" {
			continue
		}
		applyArgs := []string{"apply", "--binary", "--whitespace=nowarn"}
		if patchArgs[1] == "--cached" {
			applyArgs = append(applyArgs, "--index")
		}
		if out, err := gitOutputStdin(ctx, toDir, patch, applyArgs...); err != nil {
			return copied, fmt.Errorf("apply patch to worktree: %w (%s)", err, strings.TrimSpace(out))
		}
		// 计数用补丁里出现的目标文件数（不是 hunk 数），便于汇报「带过来几个文件」。
		copied += countPatchTargets(patch)
	}

	// 2. 未被忽略的未跟踪文件：直接复制（git apply 不包含它们）。
	out, err := gitOutputWithArgs(ctx, fromDir, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return copied, fmt.Errorf("list untracked files: %w", err)
	}
	for _, rel := range splitNulPaths(out) {
		if rel == "" || strings.HasPrefix(rel, WorktreeIncludeFile) {
			continue
		}
		if err := copyFilePreservingMode(filepath.Join(fromDir, rel), filepath.Join(toDir, rel)); err != nil {
			return copied, fmt.Errorf("carry untracked %s: %w", rel, err)
		}
		copied++
	}

	// 3. 被忽略的文件按 .worktreeinclude 从源仓库主 checkout 复制，
	//    与新建任务同一规则（见 CopyIncludedFiles 注释）。
	included, err := CopyIncludedFiles(ctx, fromDir, toDir, nil)
	if err != nil {
		return copied, err
	}
	copied += included

	if emit != nil && copied > 0 {
		emit(fmt.Sprintf("Carried %d changed file(s) from %s\n", copied, fromDir))
	}
	return copied, nil
}

// countPatchTargets 统计补丁里涉及的目标文件数（`diff --git a/X b/Y` 行数）。
func countPatchTargets(patch string) int {
	count := 0
	for _, line := range strings.Split(patch, "\n") {
		if strings.HasPrefix(line, "diff --git ") {
			count++
		}
	}
	return count
}

// IsGitRepo 报告目录是否位于某个 git 工作区内。
// 用 `git rev-parse --git-dir` 判断：它同时能识别 worktree 的 .git 文件形态。
func IsGitRepo(ctx context.Context, dir string) bool {
	_, err := gitOutput(ctx, dir, "rev-parse", "--git-dir")
	return err == nil
}

// RepoTopLevel 返回目录所在仓库的工作区根（git worktree 的 toplevel）。
func RepoTopLevel(ctx context.Context, dir string) (string, error) {
	out, err := gitOutput(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("resolve repo root for %q: %w", dir, err)
	}
	return strings.TrimSpace(out), nil
}

// --- git 执行辅助 ---

// --- git 执行辅助 ---
//
// 超时策略由调用方通过 ctx 控制（检出/删除可能很慢，大仓库几十秒是正常的）。
// 这里不设额外默认超时：挂死场景由上层 ctx 兜住，避免「慢仓库被误判失败」。

func gitOutput(ctx context.Context, dir string, args ...string) (string, error) {
	return gitOutputWithArgs(ctx, dir, args...)
}

func gitOutputWithArgs(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	sysproc.HideConsole(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

func gitOutputStdin(ctx context.Context, dir, stdin string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(stdin)
	sysproc.HideConsole(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return stderr.String(), fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// requireGitRepo 校验目录是 git 工作区，返回可直接展示的错误。
func requireGitRepo(ctx context.Context, dir string) error {
	if IsGitRepo(ctx, dir) {
		return nil
	}
	return fmt.Errorf("%s 不是 Git 仓库，无法创建 worktree", dir)
}

// isExitCode 判断错误是否是 git 的特定退出码（check-ignore 用 1 表示「未忽略」）。
func isExitCode(err error, code int) bool {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return false
	}
	return exitErr.ExitCode() == code
}

// splitNulPaths 拆分 -z 输出（路径可能含空格，不能用 Fields）。
func splitNulPaths(out string) []string {
	parts := strings.Split(out, "\x00")
	paths := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			paths = append(paths, p)
		}
	}
	sort.SliceStable(paths, func(i, j int) bool { return paths[i] < paths[j] })
	return paths
}

// summarizeGitFailure 把 git 失败压成一行可展示的原因（保留 stderr 尾部）。
func summarizeGitFailure(err error, combined string) string {
	trimmed := strings.TrimSpace(combined)
	if trimmed == "" {
		return err.Error()
	}
	lines := strings.Split(trimmed, "\n")
	if len(lines) > 6 {
		lines = lines[len(lines)-6:]
	}
	return err.Error() + ": " + strings.Join(lines, " | ")
}

// copyFilePreservingMode 复制单文件并在目标已存在时覆盖。
//
// 与原版的差别：这里允许覆盖。新建 worktree 的检出内容与源仓库一致，
// 覆盖同名文件是预期行为；父目录完全不受影响（拷贝是单向的）。
func copyFilePreservingMode(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		// 符号链接与目录不在拷贝范围（清单只列普通文件）。
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, info.Mode().Perm())
}
