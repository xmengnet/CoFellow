package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestLoadProjectInstructions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ProjectInstructionsFileName)
	if err := os.WriteFile(path, []byte("\n  # Rules\n\nUse tabs.\n  "), 0644); err != nil {
		t.Fatal(err)
	}

	body, gotPath := LoadProjectInstructions(dir)
	if body != "# Rules\n\nUse tabs." {
		t.Fatalf("body = %q", body)
	}
	if gotPath != path {
		t.Fatalf("path = %q, want %q", gotPath, path)
	}

	emptyDir := t.TempDir()
	if body, _ := LoadProjectInstructions(emptyDir); body != "" {
		t.Fatalf("missing AGENTS.md should load empty body, got %q", body)
	}
}

func TestLoadProjectInstructions_TruncatesOnUTF8Boundary(t *testing.T) {
	dir := t.TempDir()
	// 用中文填满上限，确保截断点大概率落在多字节字符中间。
	body := strings.Repeat("记住这条规则。", ProjectInstructionsMaxBytes/6+100)
	if err := os.WriteFile(filepath.Join(dir, ProjectInstructionsFileName), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}

	got, _ := LoadProjectInstructions(dir)
	if !utf8.ValidString(got) {
		t.Fatal("truncated instructions must remain valid UTF-8")
	}
	if !strings.HasSuffix(got, "[File truncated: AGENTS.md]") {
		t.Fatalf("truncation notice missing: %q", got[len(got)-40:])
	}
}
