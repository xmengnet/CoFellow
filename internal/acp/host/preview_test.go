package host

import (
	"os"
	"path/filepath"
	"testing"
)

// TestPreviewDiff_Write 验证 write 的预览：新建文件 oldText 为 nil，
// 覆盖已有文件时 oldText 是当前内容。
func TestPreviewDiff_Write(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")

	// 新建：oldText 为 nil。
	gotPath, oldText, newText, ok := previewDiff(dir, "write", `{"file_path":"a.txt","content":"hello"}`)
	if !ok || gotPath != path || oldText != nil || newText != "hello" {
		t.Fatalf("新建预览错误：path=%q old=%v new=%q ok=%v", gotPath, oldText, newText, ok)
	}

	// 覆盖：oldText 是当前内容。
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, oldText, newText, ok = previewDiff(dir, "write", `{"file_path":"a.txt","content":"new"}`)
	if !ok || oldText == nil || *oldText != "old" || newText != "new" {
		t.Fatalf("覆盖预览错误：old=%v new=%q ok=%v", oldText, newText, ok)
	}
}

// TestPreviewDiff_Edit 验证 edit 的预览：唯一匹配才给 diff，
// 非唯一匹配按工具同一口径拒绝（ok=false）。
func TestPreviewDiff_Edit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(path, []byte("foo bar baz"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, oldText, newText, ok := previewDiff(dir, "edit", `{"file_path":"a.txt","old_string":"bar","new_string":"qux"}`)
	if !ok || oldText == nil || *oldText != "foo bar baz" || newText != "foo qux baz" {
		t.Fatalf("edit 预览错误：old=%v new=%q ok=%v", oldText, newText, ok)
	}

	// 非唯一匹配：工具会拒绝，预览也不该给出一个不会发生的 diff。
	if err := os.WriteFile(path, []byte("x x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, _, ok := previewDiff(dir, "edit", `{"file_path":"a.txt","old_string":"x","new_string":"y"}`); ok {
		t.Fatalf("非唯一匹配不应给出预览")
	}

	// replace_all：全部替换。
	_, _, newText, ok = previewDiff(dir, "edit", `{"file_path":"a.txt","old_string":"x","new_string":"y","replace_all":true}`)
	if !ok || newText != "y y" {
		t.Fatalf("replace_all 预览错误：new=%q ok=%v", newText, ok)
	}
}

// TestPreviewDiff_IgnoresNonEditTools 验证只读工具不产生预览。
func TestPreviewDiff_IgnoresNonEditTools(t *testing.T) {
	if _, _, _, ok := previewDiff(t.TempDir(), "read", `{"file_path":"a.txt"}`); ok {
		t.Fatalf("read 不应产生 diff 预览")
	}
}
