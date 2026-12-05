package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// 本文件锁定「正文里的本地文件链接」行为（2026-11-27 报障）：
// file:/// 开头的链接显示成超链接却点了没反应，既不能看内容，
// 也不能在文件管理器里打开。

func TestMarkdownFileLinkPath(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
		ok   bool
	}{
		{"file url", "file:///home/me/repo/main.go", "/home/me/repo/main.go", true},
		{"file url escaped", "file:///home/me/a%20b.go", "/home/me/a b.go", true},
		{"file url fragment", "file:///home/me/main.go#L12", "/home/me/main.go", true},
		{"file url localhost", "file://localhost/home/me/main.go", "/home/me/main.go", true},
		{"absolute path", "/home/me/main.go", "/home/me/main.go", true},
		{"absolute with line", "/home/me/main.go:12", "/home/me/main.go", true},
		{"line and column", "/home/me/main.go:12:3", "/home/me/main.go", true},
		{"workspace relative", "internal/ui/chat.go#L120", "internal/ui/chat.go", true},
		{"bare file name", "main.go", "main.go", true},
		{"home relative", "~/notes.md", "~/notes.md", true},
		{"windows drive", `C:/repo/main.go`, filepath.FromSlash("C:/repo/main.go"), true},
		{"https", "https://example.com/a", "", false},
		{"mailto", "mailto:me@example.com", "", false},
		{"anchor", "#install", "", false},
		{"bare word", "README", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := markdownFileLinkPath(tt.raw)
			if ok != tt.ok {
				t.Fatalf("ok = %v, want %v (path %q)", ok, tt.ok, got)
			}
			if ok && got != tt.want {
				t.Fatalf("path = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestResolveMarkdownFileLink(t *testing.T) {
	dir := t.TempDir()
	name := "a b.go"
	file := filepath.Join(dir, name)
	if err := os.WriteFile(file, []byte("package demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.CurrentSession = &session.Session{ID: "sess_links", WorkspacePath: dir}

	got, ok := app.resolveMarkdownFileLink("a%20b.go")
	if !ok || got != file {
		t.Fatalf("relative path = %q ok=%v, want %q", got, ok, file)
	}

	got, ok = app.resolveMarkdownFileLink("file://" + strings.ReplaceAll(file, " ", "%20"))
	if !ok || got != file {
		t.Fatalf("file url = %q ok=%v, want %q", got, ok, file)
	}

	if _, ok := app.resolveMarkdownFileLink("missing.go"); ok {
		t.Fatal("nonexistent relative path must not resolve")
	}
}

// 点击正文里的 file:/// 链接应该打开右侧只读预览。
func TestMarkdownFileLinkClickOpensSidePane(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "demo.go")
	if err := os.WriteFile(file, []byte("package demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = false
	app.CurrentSession = &session.Session{ID: "sess_links_click", WorkspacePath: dir}
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "看看文件", Done: true},
		{ID: 2, Role: types.RoleAssistant, Done: true, Text: "见 [demo.go](file://" + file + ")"},
	}

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{})
	tt.Frame()
	if err := tt.Click("demo.go"); err != nil {
		t.Fatalf("click file link: %v", err)
	}
	tt.Frame()

	if !app.SidePaneOpen {
		t.Fatal("clicking a file link must open the side pane")
	}
	found := false
	for _, tab := range app.SidePaneTabs {
		if tab.Kind != SidePaneTabFile {
			continue
		}
		data, ok := tab.Data.(*FileTabData)
		if ok && data.Path == file {
			found = true
		}
	}
	if !found {
		t.Fatalf("file tab for %q not opened: %+v", file, app.SidePaneTabs)
	}
}

// 右键本地文件链接应给出侧栏预览与文件管理器入口。
func TestMarkdownFileLinkContextMenu(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "demo.go")
	if err := os.WriteFile(file, []byte("package demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = false
	app.CurrentSession = &session.Session{ID: "sess_links_menu", WorkspacePath: dir}
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "看看文件", Done: true},
		{ID: 2, Role: types.RoleAssistant, Done: true, Text: "见 [demo.go](file://" + file + ")"},
	}
	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{})
	tt.Frame()
	if err := tt.RightClick("demo.go"); err != nil {
		t.Fatalf("right click file link: %v", err)
	}
	menu := strings.Join(tt.Menu(), "\n")
	for _, want := range []string{"在侧栏中打开", "在文件管理器中打开", "复制路径"} {
		if !strings.Contains(menu, want) {
			t.Fatalf("link menu missing %q: %q", want, menu)
		}
	}
}
