package worktree

import (
	"os"
	"path/filepath"
	"strings"
)

// State 是 worktree 当前检出物的只读描述。
//
// 侧栏悬停面板需要「分支 / 提交」这类信息，但那时界面在主线程上，
// 不能为此启动 git 进程。linked worktree 的 .git 是一个指向
// `<main>/.git/worktrees/<name>` 的文件，分支/HEAD 就在里面，
// 直接读两个小文件即可（见 ReadState）。
type State struct {
	// Branch 是当前检出的分支名（如 feat/x）；detached 时为空。
	Branch string
	// Head 是 detached 状态下的短提交号（7 位）；有分支时为空。
	Head string
	// Detached 表示当前是游离 HEAD（受管 worktree 的常态）。
	Detached bool
}

// ReadState 读取 worktreePath 当前的分支 / 提交。
//
// 读取失败（目录被删、.git 文件损坏、非 worktree）一律返回零值，
// 调用方据此隐藏对应行，而不是把错误抛给渲染路径。
func ReadState(worktreePath string) State {
	gitDir, ok := gitDirFor(worktreePath)
	if !ok {
		return State{}
	}
	data, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return State{}
	}
	line := strings.TrimSpace(string(data))
	if ref, ok := strings.CutPrefix(line, "ref: "); ok {
		if branch, ok := strings.CutPrefix(strings.TrimSpace(ref), "refs/heads/"); ok && branch != "" {
			return State{Branch: branch}
		}
		return State{}
	}
	if !isHexSHA(line) {
		return State{}
	}
	if len(line) > 7 {
		line = line[:7]
	}
	return State{Head: line, Detached: true}
}

// gitDirFor 返回 worktreePath 的真实 git 目录。
//
// 主 checkout 的 .git 是目录；linked worktree 的 .git 是
// 内容为 `gitdir: <path>` 的文件（路径可能是相对路径）。
func gitDirFor(worktreePath string) (string, bool) {
	dotGit := filepath.Join(worktreePath, ".git")
	info, err := os.Stat(dotGit)
	if err != nil {
		return "", false
	}
	if info.IsDir() {
		return dotGit, true
	}
	data, err := os.ReadFile(dotGit)
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		after, ok := strings.CutPrefix(line, "gitdir:")
		if !ok {
			continue
		}
		dir := strings.TrimSpace(after)
		if dir == "" {
			return "", false
		}
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(worktreePath, dir)
		}
		return filepath.Clean(dir), true
	}
	return "", false
}

// isHexSHA 判断一行是否是 git 对象 ID（允许 SHA-1 与 SHA-256 的长度）。
func isHexSHA(s string) bool {
	if len(s) < 7 || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}
