package search

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMatchGlob(t *testing.T) {
	tests := []struct {
		pattern string
		path    string
		want    bool
	}{
		{"*.go", "main.go", true},
		{"*.go", "pkg/util.go", true},
		{"**/*.go", "pkg/sub/tool.go", true},
		{"**/*.go", "main.go", true},
		{"src/**/*.ts", "src/views/app.ts", true},
		{"src/**/*.ts", "lib/app.ts", false},
		{"test?.go", "test1.go", true},
		{"test?.go", "test12.go", false},
	}

	for _, tt := range tests {
		got := MatchGlob(tt.pattern, tt.path)
		if got != tt.want {
			t.Errorf("MatchGlob(%q, %q) = %v; want %v", tt.pattern, tt.path, got, tt.want)
		}
	}
}

func TestGlobTool_Execute(t *testing.T) {
	tempDir := t.TempDir()

	// 准备文件结构
	_ = os.WriteFile(filepath.Join(tempDir, "root.go"), []byte("package main"), 0644)
	subDir := filepath.Join(tempDir, "pkg", "core")
	_ = os.MkdirAll(subDir, 0755)
	_ = os.WriteFile(filepath.Join(subDir, "core.go"), []byte("package core"), 0644)

	// 忽略的目录
	ignoredDir := filepath.Join(tempDir, "node_modules", "sub")
	_ = os.MkdirAll(ignoredDir, 0755)
	_ = os.WriteFile(filepath.Join(ignoredDir, "ignored.go"), []byte("package ignored"), 0644)

	tool := &GlobTool{}
	input, _ := json.Marshal(GlobInput{
		Pattern: "**/*.go",
		Path:    tempDir,
	})

	out, err := tool.Execute(context.Background(), input)
	if err != nil {
		t.Fatalf("glob failed: %v", err)
	}

	if !strings.Contains(out, "root.go") || !strings.Contains(out, "pkg/core/core.go") {
		t.Errorf("expected matching files in output, got: %s", out)
	}
	if strings.Contains(out, "node_modules") {
		t.Errorf("node_modules should have been skipped, got: %s", out)
	}
}

func TestGrepTool_Execute(t *testing.T) {
	tempDir := t.TempDir()

	file1 := filepath.Join(tempDir, "service.go")
	content1 := `package service

func HandleRequest() error {
	// target line
	return nil
}
`
	_ = os.WriteFile(file1, []byte(content1), 0644)

	file2 := filepath.Join(tempDir, "readme.txt")
	content2 := "hello HandleRequest documentation"
	_ = os.WriteFile(file2, []byte(content2), 0644)

	// 二进制假文件 (含 0x00)
	binFile := filepath.Join(tempDir, "binary.dat")
	_ = os.WriteFile(binFile, []byte("HandleRequest\x00\x01\x02"), 0644)

	tool := &GrepTool{}

	// 1. 带 include 过滤仅搜索 .go 文件
	input, _ := json.Marshal(GrepInput{
		Pattern: "HandleRequest",
		Path:    tempDir,
		Include: "*.go",
	})

	out, err := tool.Execute(context.Background(), input)
	if err != nil {
		t.Fatalf("grep failed: %v", err)
	}

	if !strings.Contains(out, "service.go:3: func HandleRequest() error {") {
		t.Errorf("expected exact match in service.go, got: %s", out)
	}
	if strings.Contains(out, "readme.txt") {
		t.Errorf("readme.txt should be filtered out by include=*.go: %s", out)
	}
	if strings.Contains(out, "binary.dat") {
		t.Errorf("binary file should be skipped: %s", out)
	}

	// 2. 正则表达式模式
	regexInput, _ := json.Marshal(GrepInput{
		Pattern: `func\s+[A-Z]\w+`,
		Path:    tempDir,
	})
	outRegex, err := tool.Execute(context.Background(), regexInput)
	if err != nil {
		t.Fatalf("regex grep failed: %v", err)
	}
	if !strings.Contains(outRegex, "func HandleRequest()") {
		t.Errorf("expected regex match, got: %s", outRegex)
	}
}
