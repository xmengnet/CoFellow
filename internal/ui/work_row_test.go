package ui

import "testing"

func TestCompactDirPath(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"dot", ".", ""},
		{"single", "ui", "ui/"},
		{"two segments", "internal/ui", "internal/ui/"},
		{"absolute deep", "/home/dev/.cofellow/worktrees/94b8/CoFellow/internal/ui", "…/internal/ui/"},
		{"trailing slash", "/home/dev/repo/internal/ui/", "…/internal/ui/"},
		{"relative deep", "a/b/c/d", "…/c/d/"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := compactDirPath(tc.in); got != tc.want {
				t.Fatalf("compactDirPath(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
