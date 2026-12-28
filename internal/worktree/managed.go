package worktree

// managed.go：受管 worktree 的「一次创建」入口。
//
// 桌面草稿与手机/Web 新建任务都要走同一条流程：
//   分配受管目录 → git worktree add（detached）→ 按 .worktreeinclude 拷贝文件。
// 之前这段只在 internal/ui 里，Web API 想支持就得复制一遍；抽到这里由两端共用，
// 保证产物目录、失败清理与「已创建 worktree」卡片的文案完全一致。

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// CreateManagedOptions 是 CreateManagedWithOptions 的完整参数。
type CreateManagedOptions struct {
	// RepoRoot 是源仓库（git 命令与文件拷贝来源）。
	// fork 到新 worktree 时它是父任务的执行目录（可能本身就是一个 worktree）。
	RepoRoot string
	// Ref 是检出的起点（分支名/Tag/Commit）；空表示当前 HEAD。
	Ref string
	// CarryChanges 为真时带入源目录的未提交改动（「在新 worktree 中分叉」）。
	CarryChanges bool
}

// CreateManagedWithOptions 在受管布局下分配目录并创建 worktree（带完整选项）。
//
// 与 CreateManaged 的差别只有 CarryChanges：fork 到新 worktree 时子任务应当
// 从父任务当前磁盘状态继续（原版 docs/git/worktree.md §3.6 同一语义）。
func CreateManagedWithOptions(ctx context.Context, layout Layout, opts CreateManagedOptions) (*CreateResult, error) {
	repoRoot := strings.TrimSpace(opts.RepoRoot)
	if repoRoot == "" {
		return nil, fmt.Errorf("worktree 需要一个项目目录")
	}
	target, err := Allocate(ctx, layout.ManagedRoot(""), RepoName(repoRoot))
	if err != nil {
		return nil, fmt.Errorf("分配 worktree 目录失败: %w", err)
	}

	result, err := Create(ctx, CreateOptions{
		RepoRoot:     repoRoot,
		Target:       target,
		Ref:          opts.Ref,
		CopyIncluded: !opts.CarryChanges,
		CarryChanges: opts.CarryChanges,
	})
	if err != nil {
		// 失败时把已占用的 bucket 清掉，不留「半套目录」。
		_ = os.RemoveAll(filepath.Dir(target))
		return nil, err
	}
	return result, nil
}

// CreateManaged 在受管布局下分配目录并创建 worktree。
//
// layout 由调用方按「AppHome/worktrees/<项目哈希>」构造（见 internal/ui 与
// internal/webapi）；本包不猜根目录，避免把产品布局钉进纯 Git 封装。
// 失败时清掉已占用的 bucket，不留「半套目录」。
func CreateManaged(ctx context.Context, layout Layout, repoRoot, ref string) (*CreateResult, error) {
	return CreateManagedWithOptions(ctx, layout, CreateManagedOptions{RepoRoot: repoRoot, Ref: ref})
}

// CreationLog 把创建输出整理成会话开头「已创建 worktree」卡片的正文。
//
// 首尾两行由应用补上（git 自己只输出中间两行），与用户看到的执行过程一致：
//
//	[info] Starting worktree creation
//	Preparing worktree (detached HEAD abc1234)
//	HEAD is now at abc1234 <subject>
//	Worktree created at /path/to/worktree
func CreationLog(result *CreateResult) string {
	if result == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("[info] Starting worktree creation\n")
	if out := strings.TrimRight(result.Output, "\n"); out != "" {
		b.WriteString(out)
		b.WriteString("\n")
	}
	b.WriteString("Worktree created at ")
	b.WriteString(result.Path)
	b.WriteString("\n")
	return b.String()
}
