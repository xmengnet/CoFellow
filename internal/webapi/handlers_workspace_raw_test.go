package webapi

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// raw=1 必须直接回原始字节与正确的 Content-Type，
// 而不是 JSON 包装（<img src> 没法解析 JSON）。
func TestHandleWorkspaceFile_RawServesBytes(t *testing.T) {
	dir := t.TempDir()
	// 1x1 PNG 的最小字节序列，足够验证内容逐字节一致。
	png := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x01, 0x02}
	if err := os.WriteFile(filepath.Join(dir, "a.png"), png, 0o644); err != nil {
		t.Fatalf("写文件: %v", err)
	}

	s := &Server{cfg: ServerConfig{WorkspacePath: dir}}
	req := httptest.NewRequest(http.MethodGet, "/api/workspace/file?raw=1&path=a.png", nil)
	rec := httptest.NewRecorder()
	s.handleWorkspaceFile(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 %d，期望 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != "image/png" {
		t.Fatalf("Content-Type %q，期望 image/png", got)
	}
	if got := rec.Body.Bytes(); string(got) != string(png) {
		t.Fatalf("字节内容不一致：%v", got)
	}
}

// 不带 raw 时仍走 JSON（既有行为不能变）。
func TestHandleWorkspaceFile_DefaultStillJSON(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatalf("写文件: %v", err)
	}

	s := &Server{cfg: ServerConfig{WorkspacePath: dir}}
	req := httptest.NewRequest(http.MethodGet, "/api/workspace/file?path=a.txt", nil)
	rec := httptest.NewRecorder()
	s.handleWorkspaceFile(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct == "image/png" {
		t.Fatal("默认路径不该按二进制返回")
	}
	if body := rec.Body.String(); body == "hello" {
		t.Fatal("默认路径应返回 JSON 而不是裸文本")
	}
}

// 路径穿越必须仍然被挡住（raw 模式不能成为绕过校验的后门）。
func TestHandleWorkspaceFile_RawStillGuardsTraversal(t *testing.T) {
	dir := t.TempDir()
	s := &Server{cfg: ServerConfig{WorkspacePath: dir}}
	req := httptest.NewRequest(
		http.MethodGet, "/api/workspace/file?raw=1&path=../../etc/passwd", nil,
	)
	rec := httptest.NewRecorder()
	s.handleWorkspaceFile(rec, req)

	if rec.Code == http.StatusOK {
		t.Fatal("路径穿越必须被拒绝")
	}
}

func TestMimeByExtension(t *testing.T) {
	cases := map[string]string{
		"a.png":  "image/png",
		"a.JPG":  "image/jpeg",
		"a.svg":  "image/svg+xml",
		"a.webp": "image/webp",
		"a.go":   "application/octet-stream",
		"a":      "application/octet-stream",
	}
	for path, want := range cases {
		if got := mimeByExtension(path); got != want {
			t.Errorf("mimeByExtension(%q) = %q，期望 %q", path, got, want)
		}
	}
}
