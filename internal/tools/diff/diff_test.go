package diff

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiff_Identical(t *testing.T) {
	text := "package main\n\nfunc main() {\n\tprintln(\"hello\")\n}\n"
	diffText, res := ComputeUnified("a.go", "b.go", text, text, 3)

	if res.Added != 0 || res.Deleted != 0 {
		t.Errorf("expected 0 added and 0 deleted, got +%d -%d", res.Added, res.Deleted)
	}
	if !strings.Contains(diffText, "identical") {
		t.Errorf("expected identical notice, got: %s", diffText)
	}
}

func TestDiff_SimpleAdditionAndDeletion(t *testing.T) {
	oldText := "line 1\nline 2\nline 3"
	newText := "line 1\nline 2 (modified)\nline 3\nline 4"

	diffText, res := ComputeUnified("old.txt", "new.txt", oldText, newText, 3)

	if res.Added != 2 || res.Deleted != 1 {
		t.Errorf("expected +2 -1, got +%d -%d", res.Added, res.Deleted)
	}
	if len(res.Hunks) != 1 {
		t.Fatalf("expected 1 hunk, got %d", len(res.Hunks))
	}

	hunk := res.Hunks[0]
	if hunk.OldStart != 1 || hunk.NewStart != 1 {
		t.Errorf("expected hunk starting at 1,1, got %d,%d", hunk.OldStart, hunk.NewStart)
	}

	if !strings.Contains(diffText, "--- old.txt") || !strings.Contains(diffText, "+++ new.txt") {
		t.Errorf("expected header lines in diff: %s", diffText)
	}
	if !strings.Contains(diffText, "-line 2") || !strings.Contains(diffText, "+line 2 (modified)") {
		t.Errorf("expected -line 2 and +line 2 (modified) in diff: %s", diffText)
	}
	if !strings.Contains(diffText, "+line 4") {
		t.Errorf("expected +line 4 in diff: %s", diffText)
	}
}

func TestDiff_Tool_WithNewContent(t *testing.T) {
	tempDir := t.TempDir()
	filePath := filepath.Join(tempDir, "sample.go")
	original := "package sample\n\nconst Version = \"1.0.0\"\n"
	if err := os.WriteFile(filePath, []byte(original), 0644); err != nil {
		t.Fatalf("failed to write original file: %v", err)
	}

	tool := &DiffTool{}
	input, _ := json.Marshal(DiffInput{
		FilePath:   filePath,
		NewContent: "package sample\n\nconst Version = \"1.1.0\"\n",
	})

	out, err := tool.Execute(context.Background(), input)
	if err != nil {
		t.Fatalf("diff tool execution failed: %v", err)
	}

	if !strings.Contains(out, "Summary: +1 / -1 lines changed") {
		t.Errorf("expected summary in output, got: %s", out)
	}
	if !strings.Contains(out, "-const Version = \"1.0.0\"") || !strings.Contains(out, "+const Version = \"1.1.0\"") {
		t.Errorf("expected hunk lines, got: %s", out)
	}
}

func TestDiff_Tool_WithComparePath(t *testing.T) {
	tempDir := t.TempDir()
	fileA := filepath.Join(tempDir, "a.txt")
	fileB := filepath.Join(tempDir, "b.txt")

	_ = os.WriteFile(fileA, []byte("apple\nbanana\n"), 0644)
	_ = os.WriteFile(fileB, []byte("apple\norange\n"), 0644)

	tool := &DiffTool{}
	input, _ := json.Marshal(DiffInput{
		FilePath:    fileA,
		ComparePath: fileB,
	})

	out, err := tool.Execute(context.Background(), input)
	if err != nil {
		t.Fatalf("diff tool execution failed: %v", err)
	}

	if !strings.Contains(out, "-banana") || !strings.Contains(out, "+orange") {
		t.Errorf("expected diff between fileA and fileB, got: %s", out)
	}
}
