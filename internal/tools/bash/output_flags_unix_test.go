//go:build !windows

package bash

import (
	"os"
	"path/filepath"
	"testing"
)

// TestCreateOutputFileRejectsSymlink 验证 O_NOFOLLOW：输出路径被替换成
// 符号链接时拒绝打开，避免向任意目标文件追加命令输出。
func TestCreateOutputFileRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	m := NewBackgroundManager(dir)

	sessionDir := filepath.Join(dir, safeTaskSegment("sess_link"))
	if err := os.MkdirAll(sessionDir, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "target.txt")
	if err := os.WriteFile(target, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(sessionDir, "fg_link.log")); err != nil {
		t.Skipf("symlink not supported: %v", err)
	}

	if _, _, err := m.createOutputFile("sess_link", "fg_link"); err == nil {
		t.Fatal("createOutputFile must refuse to follow a symlink")
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "original" {
		t.Fatalf("target file was modified: %q, %v", data, err)
	}
}
