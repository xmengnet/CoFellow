package worktree

// managed_test.go：受管创建入口（桌面与 Web API 共用）的契约。
//
// 这里不重复 git 检出的细节（worktree_test.go 已覆盖），只钉住两层：
//   - 目录落在 Layout 管理的根下；
//   - 失败时 bucket 被清掉，不留下「半套目录」。

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCreateManagedAllocatesUnderLayout(t *testing.T) {
	requireGit(t)
	repo := initRepo(t)
	layout := Layout{Root: t.TempDir()}

	result, err := CreateManaged(context.Background(), layout, repo, "")
	if err != nil {
		t.Fatalf("CreateManaged: %v", err)
	}
	if !strings.HasPrefix(result.Path, layout.ManagedRoot("")+string(filepath.Separator)) {
		t.Fatalf("worktree path %q not under managed root %q", result.Path, layout.ManagedRoot(""))
	}
	if _, err := os.Stat(filepath.Join(result.Path, "README.md")); err != nil {
		t.Fatalf("worktree checkout missing README: %v", err)
	}
	if _, err := os.Stat(filepath.Join(result.Path, ".git")); err != nil {
		t.Fatalf("worktree missing .git file: %v", err)
	}

	logText := CreationLog(result)
	if !strings.Contains(logText, "Starting worktree creation") ||
		!strings.Contains(logText, "Worktree created at "+result.Path) {
		t.Fatalf("unexpected creation log:\n%s", logText)
	}
}

func TestCreateManagedCleansBucketOnFailure(t *testing.T) {
	requireGit(t)
	root := t.TempDir()
	layout := Layout{Root: root}

	// 普通目录不是 Git 仓库：Create 会失败，受管目录不应残留。
	if _, err := CreateManaged(context.Background(), layout, t.TempDir(), ""); err == nil {
		t.Fatal("expected error for non-repo directory")
	}
	entries, err := os.ReadDir(layout.ManagedRoot(""))
	if err != nil {
		if os.IsNotExist(err) {
			return // 连根目录都没建：同样算清理干净
		}
		t.Fatalf("read managed root: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("managed root should be empty after failure, got %d entries", len(entries))
	}
}

func TestCreationLogNil(t *testing.T) {
	if got := CreationLog(nil); got != "" {
		t.Fatalf("CreationLog(nil) = %q, want empty", got)
	}
}
