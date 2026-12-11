package model

import "testing"

func TestStripWindowsDriveRoot(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		windows bool
		want    string
	}{
		// 模型把 file:///C:/x 去掉 scheme 后留下的形状，Windows 上必须还原。
		{"drive with slash", "/C:/Users/me/GL MT3600BE/AGENTS.md", true, "C:/Users/me/GL MT3600BE/AGENTS.md"},
		{"drive with backslash", `\D:\repo\a.go`, true, `D:\repo\a.go`},
		{"lowercase drive", "/c:/x", true, "c:/x"},
		{"drive without extra slash", "C:/repo/a.go", true, "C:/repo/a.go"},
		{"drive relative", "C:a.go", true, "C:a.go"},
		// 其它形状不受影响。
		{"posix untouched", "/home/me/a.go", true, "/home/me/a.go"},
		{"posix drive-like untouched", "/C:/x", false, "/C:/x"},
		{"short path", "/C:", true, "/C:"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := stripWindowsDriveRoot(tt.path, tt.windows); got != tt.want {
				t.Fatalf("stripWindowsDriveRoot(%q, %v) = %q, want %q", tt.path, tt.windows, got, tt.want)
			}
		})
	}
}
