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
