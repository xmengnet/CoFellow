package worktree

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// createManagedForTest 在受管布局下创建一个 detached worktree。
func createManagedForTest(t *testing.T, root, repo string) *Managed {
	t.Helper()
	layout := Layout{Root: filepath.Join(root, "hash1")}
	result, err := CreateManaged(context.Background(), layout, repo, "")
	if err != nil {
		t.Fatalf("CreateManaged: %v", err)
	}
	entries, err := ScanManaged(context.Background(), root, nil)
	if err != nil {
		t.Fatalf("ScanManaged: %v", err)
	}
	for i := range entries {
		if filepath.Clean(entries[i].Path) == filepath.Clean(result.Path) {
			return &entries[i]
		}
	}
	t.Fatalf("created worktree %s not found in scan: %+v", result.Path, entries)
	return nil
}

// TestScanManagedFindsWorktrees 覆盖设备级扫描：受管根下的 linked worktree
// 都能被发现，并带出源仓库、游离 HEAD、短 SHA 与提交说明。
func TestScanManagedFindsWorktrees(t *testing.T) {
	requireGit(t)
	repo := initRepo(t)
	root := t.TempDir()

	first := createManagedForTest(t, root, repo)
	second := createManagedForTest(t, root, repo)
	if first.Path == second.Path {
		t.Fatalf("two worktrees share the same path %q", first.Path)
	}
	for _, entry := range []*Managed{first, second} {
		if !entry.Detached {
			t.Errorf("managed worktree should be detached: %+v", entry)
		}
		if entry.SourceRepo != repo {
			t.Errorf("SourceRepo = %q, want %q", entry.SourceRepo, repo)
		}
		if entry.SourceMissing || entry.Missing {
			t.Errorf("worktree should be complete: %+v", entry)
		}
		if entry.Head == "" || entry.Subject != "init" {
			t.Errorf("Head/Subject = %q/%q, want short sha/init", entry.Head, entry.Subject)
		}
		if entry.Size <= 0 {
			t.Errorf("Size = %d, want > 0", entry.Size)
		}
		if entry.Dirty || entry.DirtyCount != 0 {
			t.Errorf("fresh worktree should be clean: %+v", entry)
		}
	}

	// 有未提交改动时 ChangeCount 应计数，扫描也要带上「有改动」状态。
	if err := os.WriteFile(filepath.Join(second.Path, "draft.txt"), []byte("wip\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	count, err := ChangeCount(context.Background(), second.Path)
	if err != nil {
		t.Fatalf("ChangeCount: %v", err)
	}
	if count != 1 {
		t.Errorf("ChangeCount = %d, want 1", count)
	}
	entries, err := ScanManaged(context.Background(), root, nil)
	if err != nil {
		t.Fatalf("ScanManaged: %v", err)
	}
	var dirty *Managed
	for i := range entries {
		if filepath.Clean(entries[i].Path) == filepath.Clean(second.Path) {
			dirty = &entries[i]
		}
	}
	if dirty == nil || !dirty.Dirty || dirty.DirtyCount != 1 {
		t.Errorf("dirty worktree not marked: %+v", dirty)
	}
}

// TestScanManagedMarksMissingDirectory 覆盖「目录已删、登记还在」：
// 只能借源仓库的 worktree 登记发现，并标记 Missing。
func TestScanManagedMarksMissingDirectory(t *testing.T) {
	requireGit(t)
	repo := initRepo(t)
	root := t.TempDir()

	entry := createManagedForTest(t, root, repo)
	if err := os.RemoveAll(entry.Path); err != nil {
		t.Fatal(err)
	}

	entries, err := ScanManaged(context.Background(), root, []string{repo})
	if err != nil {
		t.Fatalf("ScanManaged: %v", err)
	}
	var found *Managed
	for i := range entries {
		if filepath.Clean(entries[i].Path) == filepath.Clean(entry.Path) {
			found = &entries[i]
		}
	}
	if found == nil {
		t.Fatalf("missing worktree not discovered from repo registration: %+v", entries)
	}
	if !found.Missing {
		t.Errorf("Missing = false, want true: %+v", found)
	}
	if found.Head == "" {
		t.Errorf("Head should come from git worktree list, got empty: %+v", found)
	}
}

// TestScanManagedMarksMissingSource 覆盖「源仓库已删除」：
// 目录仍在，.git 文件仍指向一个不存在的源仓库，必须标 SourceMissing 而不是报错。
func TestScanManagedMarksMissingSource(t *testing.T) {
	requireGit(t)
	repo := initRepo(t)
	root := t.TempDir()

	createManagedForTest(t, root, repo)
	if err := os.RemoveAll(repo); err != nil {
		t.Fatal(err)
	}

	entries, err := ScanManaged(context.Background(), root, nil)
	if err != nil {
		t.Fatalf("ScanManaged: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 worktree, got %+v", entries)
	}
	got := entries[0]
	if !got.SourceMissing {
		t.Errorf("SourceMissing = false, want true: %+v", got)
	}
	if got.Missing {
		t.Errorf("directory still exists, Missing should be false: %+v", got)
	}
}

// TestRemoveManagedHandlesMissingSource 覆盖源仓库不存在时的删除：
// git 登记已随仓库消失，直接删目录并清掉空 bucket。
func TestRemoveManagedHandlesMissingSource(t *testing.T) {
	requireGit(t)
	repo := initRepo(t)
	root := t.TempDir()

	entry := createManagedForTest(t, root, repo)
	if err := os.RemoveAll(repo); err != nil {
		t.Fatal(err)
	}
	entries, err := ScanManaged(context.Background(), root, nil)
	if err != nil {
		t.Fatalf("ScanManaged: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 worktree, got %+v", entries)
	}
	if err := RemoveManaged(context.Background(), entries[0]); err != nil {
		t.Fatalf("RemoveManaged: %v", err)
	}
	if _, err := os.Stat(entry.Path); !os.IsNotExist(err) {
		t.Errorf("worktree directory still exists: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(entry.Path)); !os.IsNotExist(err) {
		t.Errorf("empty bucket should be removed: %v", err)
	}
}

// TestRemoveManagedPrunesMissingDirectory 覆盖目录已缺失时的删除：
// 只需清掉源仓库里的登记，不应报错。
func TestRemoveManagedPrunesMissingDirectory(t *testing.T) {
	requireGit(t)
	repo := initRepo(t)
	root := t.TempDir()

	entry := createManagedForTest(t, root, repo)
	if err := os.RemoveAll(entry.Path); err != nil {
		t.Fatal(err)
	}
	entries, err := ScanManaged(context.Background(), root, []string{repo})
	if err != nil {
		t.Fatalf("ScanManaged: %v", err)
	}
	var missing Managed
	for _, candidate := range entries {
		if candidate.Missing {
			missing = candidate
		}
	}
	if missing.Path == "" {
		t.Fatalf("missing worktree not found: %+v", entries)
	}
	if err := RemoveManaged(context.Background(), missing); err != nil {
		t.Fatalf("RemoveManaged: %v", err)
	}
	list, err := List(context.Background(), repo)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, wt := range list {
		if filepath.Clean(wt.Path) == filepath.Clean(missing.Path) {
			t.Errorf("registration should be pruned: %+v", list)
		}
	}
}

// TestScanManagedMarksIncomplete 覆盖「上次删除没删干净」：
// 目录还在但 .git 已经没了，扫描仍要列出它，并允许删除剩余目录。
func TestScanManagedMarksIncomplete(t *testing.T) {
	requireGit(t)
	repo := initRepo(t)
	root := t.TempDir()

	entry := createManagedForTest(t, root, repo)
	if err := os.Remove(filepath.Join(entry.Path, ".git")); err != nil {
		t.Fatal(err)
	}

	entries, err := ScanManaged(context.Background(), root, []string{repo})
	if err != nil {
		t.Fatalf("ScanManaged: %v", err)
	}
	var incomplete Managed
	for _, candidate := range entries {
		if filepath.Clean(candidate.Path) == filepath.Clean(entry.Path) {
			incomplete = candidate
		}
	}
	if incomplete.Path == "" || !incomplete.Incomplete {
		t.Fatalf("incomplete worktree not discovered: %+v", entries)
	}
	if err := RemoveManaged(context.Background(), incomplete); err != nil {
		t.Fatalf("RemoveManaged: %v", err)
	}
	if _, err := os.Stat(entry.Path); !os.IsNotExist(err) {
		t.Errorf("remaining directory should be removed: %v", err)
	}
}
