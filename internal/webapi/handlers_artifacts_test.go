package webapi

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPathWithinRoot(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "shot.png")
	if err := os.WriteFile(inside, []byte("png"), 0o644); err != nil {
		t.Fatalf("write inside: %v", err)
	}
	if !pathWithinRoot(inside, root) {
		t.Fatal("file inside root must be allowed")
	}

	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatalf("write outside: %v", err)
	}
	if pathWithinRoot(outside, root) {
		t.Fatal("file outside root must be rejected")
	}

	// 软链逃逸：链接本身在 root 内，但目标在 root 外。
	link := filepath.Join(root, "link.txt")
	if err := os.Symlink(outside, link); err == nil {
		if pathWithinRoot(link, root) {
			t.Fatal("symlink escaping root must be rejected")
		}
	}

	if pathWithinRoot(filepath.Join(root, "missing.png"), root) {
		t.Fatal("missing file must be rejected")
	}
	if pathWithinRoot(inside, filepath.Join(root, "nope")) {
		t.Fatal("missing root must be rejected")
	}
}
