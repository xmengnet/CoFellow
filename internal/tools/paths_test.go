package tools

import (
	"path/filepath"
	"testing"
)

// TestResolvePath 锁定"相对路径按工作区根解析"的规则：
// 绝对路径必须原样保留（模型显式指定时尊重意图），空 root 保持历史行为（进程 cwd）。
func TestResolvePath(t *testing.T) {
	root := "/workspace/project"

	cases := []struct {
		name string
		root string
		p    string
		want string
	}{
		{"relative joined", root, "main.go", filepath.Join(root, "main.go")},
		{"nested relative", root, "src/app.go", filepath.Join(root, "src/app.go")},
		{"absolute kept", root, "/etc/hosts", "/etc/hosts"},
		{"empty path", root, "", ""},
		{"no root keeps relative", "", "main.go", "main.go"},
		{"no root keeps absolute", "", "/etc/hosts", "/etc/hosts"},
	}

	for _, c := range cases {
		if got := ResolvePath(c.root, c.p); got != c.want {
			t.Errorf("%s: ResolvePath(%q, %q) = %q, want %q", c.name, c.root, c.p, got, c.want)
		}
	}
}
