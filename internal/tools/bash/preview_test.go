package bash

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBuildOutputPreview 覆盖 5/100 行切分、整文件读取与尾窗估算。
func TestBuildOutputPreview(t *testing.T) {
	// 整文件：12 行，短预览取最后 5 行，长预览取全部 12 行。
	var lines []string
	for i := 1; i <= 12; i++ {
		lines = append(lines, "line"+string(rune('0'+i%10)))
	}
	text := strings.Join(lines, "\n")
	short, full, total, estimated := buildOutputPreview(text, int64(len(text)), int64(len(text)), 0)
	if estimated {
		t.Fatal("full-file read must not be estimated")
	}
	if total != 12 {
		t.Fatalf("total = %d, want 12", total)
	}
	if got := strings.Split(short, "\n"); len(got) != 5 || got[4] != "line2" {
		t.Fatalf("short preview = %q", short)
	}
	if full != text {
		t.Fatalf("full preview should keep all 12 lines: %q", full)
	}

	// 超过 100 行：长预览只保留最后 100 行。
	lines = lines[:0]
	for i := 0; i < 150; i++ {
		lines = append(lines, "row")
	}
	text = strings.Join(lines, "\n")
	_, full, total, _ = buildOutputPreview(text, int64(len(text)), int64(len(text)), 0)
	if total != 150 {
		t.Fatalf("total = %d, want 150", total)
	}
	if got := strings.Split(full, "\n"); len(got) != 100 {
		t.Fatalf("full preview lines = %d, want 100", len(got))
	}

	// 尾窗只覆盖部分文件：按比例估算，且不回退到更小的历史值。
	// "a\nb" 计 2 行；100/1000 的尾窗按比例估出 20 行。
	estimatedTotal := 20
	_, _, total, estimated = buildOutputPreview("a\nb", 100, 1000, 0)
	if !estimated {
		t.Fatal("partial tail must be estimated")
	}
	if total != estimatedTotal {
		t.Fatalf("estimated total = %d, want %d", total, estimatedTotal)
	}
	if _, _, total, _ = buildOutputPreview("a\nb", 100, 1000, total+50); total != estimatedTotal+50 {
		t.Fatalf("estimate must not go backwards, got %d", total)
	}

	// 空输出：总行数沿用历史值。
	if _, _, total, _ = buildOutputPreview("", 0, 0, 7); total != 7 {
		t.Fatalf("empty preview total = %d, want previous 7", total)
	}
}

// TestRunningOutputPreview 覆盖按调用 ID 的登记、增量读取与注销。
func TestRunningOutputPreview(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fg.log")
	if err := os.WriteFile(path, []byte("hello\nworld\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	unregister := registerForegroundPreview("call_live", path)
	defer unregister()

	preview, ok := RunningOutputPreview("call_live")
	if !ok || !strings.Contains(preview.Text, "world") {
		t.Fatalf("preview = %+v ok=%v", preview, ok)
	}
	if preview.TotalBytes != int64(len("hello\nworld\n")) {
		t.Fatalf("total bytes = %d", preview.TotalBytes)
	}

	// 追加后大小变化必须重读。
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("third\n")
	_ = f.Close()
	preview, ok = RunningOutputPreview("call_live")
	if !ok || !strings.Contains(preview.Text, "third") {
		t.Fatalf("preview did not refresh: %+v", preview)
	}

	if _, ok := RunningOutputPreview("missing"); ok {
		t.Fatal("unregistered call must return false")
	}
	if _, ok := RunningOutputPreview(""); ok {
		t.Fatal("empty call id must return false")
	}
}

// TestRegisterForegroundPreviewEmptyCallID 验证无调用 ID 时不登记、注销安全。
func TestRegisterForegroundPreviewEmptyCallID(t *testing.T) {
	unregister := registerForegroundPreview("", "/tmp/none")
	unregister() // 不应 panic
}
