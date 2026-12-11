//go:build windows

package model

import (
	"path/filepath"
	"testing"
)

// Windows 上模型常见的两种盘符写法都必须落到带盘符的绝对路径，
// 否则预览卡片会被拼到工作区后面、os.Stat 失败而不出卡。
func TestResolvePreviewPath_WindowsDriveRoot(t *testing.T) {
	want := filepath.FromSlash("C:/Users/me/GL MT3600BE/AGENTS.md")
	for _, raw := range []string{
		"/C:/Users/me/GL MT3600BE/AGENTS.md",
		"file:///C:/Users/me/GL MT3600BE/AGENTS.md",
	} {
		if got := resolvePreviewPath(`C:\ws`, raw, ""); got != want {
			t.Fatalf("resolvePreviewPath(%q) = %q, want %q", raw, got, want)
		}
	}
}
