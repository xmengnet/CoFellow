package search

import (
	"os"
	"path/filepath"
	"testing"
)

func TestListWorkspaceFilesSkipsIgnoredAndHidden(t *testing.T) {
	root := t.TempDir()
	mustWrite := func(rel string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("main.go")
	mustWrite("pkg/util.go")
	mustWrite("node_modules/dep/index.js")
	mustWrite(".git/config")
	mustWrite(".hidden.txt")

	files := ListWorkspaceFiles(root, 100)
	joined := ""
	for _, f := range files {
		joined += f + "\n"
	}
	for _, want := range []string{"main.go", "pkg/util.go"} {
		found := false
		for _, f := range files {
			if f == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected %q in %v", want, files)
		}
	}
	for _, unwanted := range []string{"node_modules/dep/index.js", ".git/config", ".hidden.txt"} {
		for _, f := range files {
			if f == unwanted {
				t.Fatalf("unexpected %q in %v", unwanted, joined)
			}
		}
	}
}

func TestFilterFilePathsPrefersBasename(t *testing.T) {
	files := []string{"src/deep/main.go", "docs/main.md", "other.go"}
	got := FilterFilePaths(files, "main", 10)
	if len(got) < 2 {
		t.Fatalf("expected matches, got %v", got)
	}
	if got[0] != "docs/main.md" && got[0] != "src/deep/main.go" {
		t.Fatalf("unexpected ranking: %v", got)
	}
	if out := FilterFilePaths(files, "zzz", 10); len(out) != 0 {
		t.Fatalf("expected no matches, got %v", out)
	}
}

// TestFilterFilePathsChineseQuerySkipsSubsequence 中文 query 只认连续子串，
// 否则「型置」这类非连续输入会命中「模型设置」，候选列表显得不可控。
func TestFilterFilePathsChineseQuerySkipsSubsequence(t *testing.T) {
	files := []string{"docs/模型设置.md", "docs/设置模型.md"}
	if got := FilterFilePaths(files, "型置", 10); len(got) != 0 {
		t.Fatalf("subsequence should not match Chinese query, got %v", got)
	}
	if got := FilterFilePaths(files, "模型设", 10); len(got) != 1 || got[0] != "docs/模型设置.md" {
		t.Fatalf("contiguous substring should match, got %v", got)
	}
}

func TestListWorkspaceEntriesIncludesFolders(t *testing.T) {
	root := t.TempDir()
	mustWrite := func(rel string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("main.go")
	mustWrite("src/ui/view.go")
	mustWrite("node_modules/dep/index.js")

	entries := ListWorkspaceEntries(root, 100)
	got := map[string]bool{}
	for _, e := range entries {
		got[e.Path] = e.IsDir
	}
	if isDir, ok := got["src"]; !ok || !isDir {
		t.Fatalf("expected src folder, got %+v", entries)
	}
	if isDir, ok := got["src/ui"]; !ok || !isDir {
		t.Fatalf("expected src/ui folder, got %+v", entries)
	}
	if isDir, ok := got["main.go"]; !ok || isDir {
		t.Fatalf("expected main.go file, got %+v", entries)
	}
	if _, ok := got["node_modules"]; ok {
		t.Fatalf("ignored folder leaked into entries: %+v", entries)
	}
}

func TestFilterWorkspaceEntriesPrefersFilesOnEmptyQuery(t *testing.T) {
	entries := []WorkspaceEntry{
		{Path: "src", IsDir: true},
		{Path: "README.md"},
		{Path: "src/main.go"},
	}
	got := FilterWorkspaceEntries(entries, "", 10)
	if len(got) != 3 {
		t.Fatalf("unexpected entries: %+v", got)
	}
	if got[0].IsDir || got[1].IsDir {
		t.Fatalf("files should come first on empty query: %+v", got)
	}
	if got[2].Path != "src" || !got[2].IsDir {
		t.Fatalf("folder should be last: %+v", got)
	}

	matched := FilterWorkspaceEntries(entries, "src", 10)
	if len(matched) == 0 {
		t.Fatal("expected folder/file matches for src")
	}
	if matched[0].Path != "src" || !matched[0].IsDir {
		t.Fatalf("exact folder match should rank first: %+v", matched)
	}
}
