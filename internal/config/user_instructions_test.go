package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// withUserInstructionsHome 把 AppHome 指到临时目录；AppHome 有进程级缓存，必须用
// SetCustomAppHome 而不是只改环境变量，并在结束后恢复。
func withUserInstructionsHome(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	prev := AppHome()
	SetCustomAppHome(dir)
	t.Cleanup(func() { SetCustomAppHome(prev) })
	return dir
}

func TestUserInstructionsPathFollowsAppHome(t *testing.T) {
	dir := withUserInstructionsHome(t)
	want := filepath.Join(dir, "AGENTS.md")
	if got := UserInstructionsPath(); got != want {
		t.Fatalf("UserInstructionsPath() = %q, want %q", got, want)
	}
}

func TestLoadUserInstructionsMissingFileIsEmpty(t *testing.T) {
	withUserInstructionsHome(t)

	result, err := LoadUserInstructions()
	if err != nil {
		t.Fatalf("LoadUserInstructions() error = %v", err)
	}
	if result.Content != "" {
		t.Fatalf("missing file should load empty content, got %q", result.Content)
	}
	if result.Truncated {
		t.Fatal("missing file must not be reported as truncated")
	}
	if result.FilePath != UserInstructionsPath() {
		t.Fatalf("FilePath = %q, want %q", result.FilePath, UserInstructionsPath())
	}
}

func TestSaveUserInstructionsRoundTripAndPermission(t *testing.T) {
	withUserInstructionsHome(t)

	content := "# 偏好\n\n- 始终使用中文回复\n"
	if err := SaveUserInstructions(content); err != nil {
		t.Fatalf("SaveUserInstructions() error = %v", err)
	}

	info, err := os.Stat(UserInstructionsPath())
	if err != nil {
		t.Fatalf("stat saved file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("saved file permission = %o, want 600", perm)
	}

	result, err := LoadUserInstructions()
	if err != nil {
		t.Fatalf("LoadUserInstructions() error = %v", err)
	}
	if result.Content != content {
		t.Fatalf("loaded content = %q, want %q", result.Content, content)
	}

	// 清空保存后文件仍在，内容为空（对齐原版「清空即清空文件」语义）。
	if err := SaveUserInstructions(""); err != nil {
		t.Fatalf("save empty content: %v", err)
	}
	if info, err := os.Stat(UserInstructionsPath()); err != nil || info.Size() != 0 {
		t.Fatalf("empty save should leave a zero-byte file, size=%v err=%v", info, err)
	}
}

func TestSaveUserInstructionsRejectsOversize(t *testing.T) {
	withUserInstructionsHome(t)

	if err := SaveUserInstructions("keep me"); err != nil {
		t.Fatalf("seed content: %v", err)
	}

	oversize := strings.Repeat("a", UserInstructionsMaxBytes+1)
	err := SaveUserInstructions(oversize)
	if !errors.Is(err, ErrUserInstructionsTooLarge) {
		t.Fatalf("SaveUserInstructions(oversize) error = %v, want ErrUserInstructionsTooLarge", err)
	}

	result, err := LoadUserInstructions()
	if err != nil {
		t.Fatalf("LoadUserInstructions() error = %v", err)
	}
	if result.Content != "keep me" {
		t.Fatalf("rejected save must not touch the old file, got %q", result.Content)
	}
}

func TestLoadUserInstructionsTruncatesOversizeFileAtRuneBoundary(t *testing.T) {
	dir := withUserInstructionsHome(t)

	// 用 3 字节汉字构造刚好超过上限的文件；外部编辑可以绕过保存侧校验。
	body := strings.Repeat("中", UserInstructionsMaxBytes/3+2)
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(body), 0o600); err != nil {
		t.Fatalf("write oversize file: %v", err)
	}

	result, err := LoadUserInstructions()
	if err != nil {
		t.Fatalf("LoadUserInstructions() error = %v", err)
	}
	if !result.Truncated {
		t.Fatal("oversize file should be reported as truncated")
	}
	if !strings.HasSuffix(result.Content, "\n\n[File truncated: AGENTS.md]") {
		t.Fatalf("truncated content missing marker: %q", result.Content)
	}

	loadedBody := strings.TrimSuffix(result.Content, "\n\n[File truncated: AGENTS.md]")
	if len([]byte(loadedBody)) > UserInstructionsMaxBytes {
		t.Fatalf("truncated body = %d bytes, want <= %d", len([]byte(loadedBody)), UserInstructionsMaxBytes)
	}
	if !utf8.ValidString(loadedBody) {
		t.Fatal("truncated body must stay valid UTF-8")
	}
	if !strings.HasPrefix(body, loadedBody) {
		t.Fatal("truncated body must be a prefix of the original content")
	}
}
