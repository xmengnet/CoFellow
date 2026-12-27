package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

func TestParseFileTreeGitStatus_PorcelainV1Z(t *testing.T) {
	entries := []string{
		" M internal/a.go",
		"R  internal/new.go", "internal/old.go",
		"?? docs/guide.md",
		"!! build/",
		"!! .env",
		"!! node_modules/",
		"A  added.go",
	}
	raw := []byte{}
	for _, e := range entries {
		raw = append(raw, []byte(e)...)
		raw = append(raw, 0)
	}
	changes, ignored := parseFileTreeGitStatus(raw)

	wantChanges := map[string]FileGitStatus{
		"internal/a.go":   FileGitModified,
		"internal/new.go": FileGitRenamed,
		"docs/guide.md":   FileGitUntracked,
		"added.go":        FileGitAdded,
	}
	if !reflect.DeepEqual(changes, wantChanges) {
		t.Fatalf("changes = %#v, want %#v", changes, wantChanges)
	}
	sort.Strings(ignored)
	if want := []string{".env", "build", "node_modules"}; !reflect.DeepEqual(ignored, want) {
		t.Fatalf("ignored = %#v, want %#v", ignored, want)
	}
}

func TestFileTreeGitStatus_DirAggregateAndIgnoredPrefix(t *testing.T) {
	st := newFileTreeGitStatus(true, map[string]FileGitStatus{
		"internal/ui/a.go": FileGitModified,
		"internal/ui/b.go": FileGitAdded,
		"docs/guide.md":    FileGitUntracked,
	}, []string{"build", ".env"})

	if got, ok := st.FileStatus("internal/ui/a.go"); !ok || got != FileGitModified {
		t.Fatalf("a.go status = %q, %v", got, ok)
	}
	// 目录聚合：modified 高于 added/deleted/renamed/untracked（优先提示“有已跟踪修改”）。
	if got, ok := st.DirStatus("internal"); !ok || got != FileGitModified {
		t.Fatalf("internal dir status = %q, %v, want modified", got, ok)
	}
	if got, ok := st.FileStatus(".env"); !ok || got != FileGitIgnored {
		t.Fatalf(".env status = %q, want ignored", got)
	}
	if got, ok := st.FileStatus("build/sub/out"); !ok || got != FileGitIgnored {
		t.Fatalf("build descendant status = %q, want ignored", got)
	}
	if st.HasChanges("docs") != true || st.HasChanges("clean") != false {
		t.Fatalf("HasChanges mismatch")
	}
}

func TestCompactFileTreeRows_SingleChildChainAndExpandSemantics(t *testing.T) {
	root := t.TempDir()
	mk := func(rel string) string { return filepath.Join(root, filepath.FromSlash(rel)) }
	for _, d := range []string{".cofellow/plans/deep", "src/features/auth", "src/other"} {
		if err := os.MkdirAll(mk(d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeEmpty := func(rel string) {
		if err := os.WriteFile(mk(rel), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeEmpty(".cofellow/plans/plan-1.md")
	writeEmpty("src/features/auth/login.go")
	writeEmpty("README.md")

	m := newFileTreeModel(root)
	// 预置已加载的缓存（模拟懒加载已完成）。
	m.entries[mk("")] = mustReadDirNodes(t, root)
	m.entries[mk(".cofellow")] = mustReadDirNodes(t, mk(".cofellow"))
	m.entries[mk(".cofellow/plans")] = mustReadDirNodes(t, mk(".cofellow/plans"))
	m.entries[mk(".cofellow/plans/deep")] = mustReadDirNodes(t, mk(".cofellow/plans/deep"))
	m.entries[mk("src")] = mustReadDirNodes(t, mk("src"))
	m.entries[mk("src/features")] = mustReadDirNodes(t, mk("src/features"))

	// 未展开时：已加载的单子目录链也会合并显示（compact folders 语义）。
	rows := flattenFileTreeRows(m)
	names := fileTreeLabels(rows)
	if !reflect.DeepEqual(names, []string{".cofellow / plans", "src", "README.md"}) {
		t.Fatalf("collapsed labels = %#v", names)
	}

	// 展开根层目录后：.cofellow/plans/deep 是连续单子目录链（deep 下有文件 plan-1.md），压缩成一行。
	m.expanded[mk(".cofellow")] = true
	m.expanded[mk("src")] = true
	m.expanded[mk(".cofellow/plans")] = true
	m.expanded[mk(".cofellow/plans/deep")] = true
	m.expanded[mk("src/features")] = true
	rows = flattenFileTreeRows(m)

	var compactRow *fileTreeRow
	for i := range rows {
		if rows[i].IsDir && rows[i].Label == ".cofellow / plans" {
			compactRow = &rows[i]
		}
	}
	if compactRow == nil {
		t.Fatalf("expected compact chain row, got %#v", fileTreeLabels(rows))
	}
	if len(compactRow.paths) != 2 {
		t.Fatalf("compact chain paths = %d, want 3", len(compactRow.paths))
	}
	// 链上任一目录在 expanded 中即视为展开；收起时清除整条链的展开标记。
	m.expanded[mk(".cofellow/plans")] = true
	if !compactRow.isExpanded(m) {
		t.Fatal("compact row should be expanded when one segment is expanded")
	}
	toggleFileTreeRowExpanded(m, *compactRow)
	for _, p := range compactRow.paths {
		if m.expanded[p] {
			t.Fatalf("path %s still expanded after toggle", p)
		}
	}
	// 再次展开时只展开链末端目录，由懒加载补齐中间层。
	toggleFileTreeRowExpanded(m, *compactRow)
	if !m.expanded[compactRow.paths[len(compactRow.paths)-1]] {
		t.Fatal("last segment should be expanded after re-open")
	}
}

func TestSearchFileTreeEntries_MatchesDotfilesAndRanks(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{".cofellow/plans", ".github/workflows", "node_modules/pkg", ".git/objects"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(d)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{".cofellow/plans/plan-sess_1.md", ".github/workflows/ci.yml", "node_modules/pkg/index.js", ".git/config", "internal_file.go"} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(f)), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := scanFileTreeSearchIndex(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Path == ".git/config" || e.Path == "node_modules/pkg/index.js" {
			t.Fatalf("ignored dir leaked into search index: %s", e.Path)
		}
	}
	hits := filterFileTreeSearch(entries, "plans", 50)
	found := false
	for _, h := range hits {
		if h.Path == ".cofellow/plans/plan-sess_1.md" {
			found = true
		}
	}
	if !found {
		t.Fatalf("dotfile search miss, hits = %#v", hits)
	}
}

func TestLoadFileTreeGitStatus_RealGitRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	root := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		cmd.Env = append(os.Environ(), "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "HOME="+root)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-q")
	runGit("config", "user.email", "t@example.com")
	runGit("config", "user.name", "T")
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("ignored.txt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "tracked.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".")
	runGit("commit", "-qm", "init")
	if err := os.WriteFile(filepath.Join(root, "tracked.go"), []byte("package a // mod\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "ignored.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "new.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	st := loadFileTreeGitStatus(root)
	if !st.IsRepo {
		t.Fatal("expected IsRepo")
	}
	if got, _ := st.FileStatus("tracked.go"); got != FileGitModified {
		t.Fatalf("tracked.go = %q, want M", got)
	}
	if got, _ := st.FileStatus("new.go"); got != FileGitUntracked {
		t.Fatalf("new.go = %q, want U", got)
	}
	if got, _ := st.FileStatus("ignored.txt"); got != FileGitIgnored {
		t.Fatalf("ignored.txt = %q, want ignored", got)
	}
}

func mustReadDirNodes(t *testing.T, dir string) []fileTreeNode {
	t.Helper()
	nodes, _, err := readFileTreeDir(dir)
	if err != nil {
		t.Fatalf("readFileTreeDir(%s): %v", dir, err)
	}
	return nodes
}

func rowLabels(rows []fileTreeRow) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Label
	}
	return out
}

func fileTreeLabels(rows []fileTreeRow) []string { return rowLabels(rows) }
