package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// waitFileManager 轮询等待条件成立：每轮先 drain 后台回包（模拟渲染帧首执行）。
func waitFileManager(t *testing.T, data *FileManagerTabData, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if data != nil {
			data.drainPending()
		}
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func newDraftAppWithWorkspace(t *testing.T, root string) *ChatApp {
	t.Helper()
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	app.DraftWorkspacePath = root
	return app
}

func TestOpenFileManager_DraftStateCreatesTab(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("# hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app := newDraftAppWithWorkspace(t, root)

	app.OpenFileManager()

	if !app.SidePaneOpen {
		t.Fatal("file manager should open the side pane")
	}
	var tab *SidePaneTab
	for _, tb := range app.SidePaneTabs {
		if tb.Kind == SidePaneTabFileManager {
			tab = tb
		}
	}
	if tab == nil {
		t.Fatalf("expected a file-manager tab, got %d tabs", len(app.SidePaneTabs))
	}
	data, ok := tab.Data.(*FileManagerTabData)
	if !ok || data == nil {
		t.Fatal("file-manager tab missing data")
	}
	if data.Root != root {
		t.Fatalf("root = %q, want %q", data.Root, root)
	}
	// 根目录应被懒加载出来。
	waitFileManager(t, data, "root dir loaded", func() bool {
		_, ok := data.tree.entries[root]
		return ok
	})
	// 再次打开应复用同一页签，不新增。
	app.OpenFileManager()
	count := 0
	for _, tb := range app.SidePaneTabs {
		if tb.Kind == SidePaneTabFileManager {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("file-manager tabs = %d, want 1 (reuse)", count)
	}
}

func TestFileManagerLauncherEntryEnabledInDraft(t *testing.T) {
	root := t.TempDir()
	app := newDraftAppWithWorkspace(t, root)
	if app.resolveCurrentWorkspaceRoot() == "" {
		t.Fatal("draft workspace root should resolve")
	}
	// 启动页「文件」的禁用条件只看工作区根目录，草稿态应可用。
	if app.CurrentSession != nil {
		t.Fatal("expected draft state without session")
	}
	app.OpenFileManager()
	if len(app.SidePaneTabs) == 0 {
		t.Fatal("draft state should be able to open the file manager")
	}
}

func TestFileManagerSelectFileUpdatesPreviewInPlace(t *testing.T) {
	root := t.TempDir()
	mdPath := filepath.Join(root, "notes.md")
	if err := os.WriteFile(mdPath, []byte("# Title\n\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app := newDraftAppWithWorkspace(t, root)
	app.OpenFileManager()

	var data *FileManagerTabData
	for _, tb := range app.SidePaneTabs {
		if d, ok := tb.Data.(*FileManagerTabData); ok {
			data = d
		}
	}
	if data == nil {
		t.Fatal("no file manager data")
	}
	waitFileManager(t, data, "root loaded", func() bool { _, ok := data.tree.entries[root]; return ok })

	before := len(app.SidePaneTabs)
	data.openPreviewEntry(app, mdPath, false, false)
	waitFileManager(t, data, "preview loaded", func() bool {
		return data.Preview != nil && data.Preview.Path == mdPath && data.Preview.Content != ""
	})

	if len(app.SidePaneTabs) != before {
		t.Fatalf("selecting a file must not open a new tab: %d -> %d", before, len(app.SidePaneTabs))
	}
	if !data.markdownPreviewActive() {
		t.Fatal(".md should default to Markdown preview")
	}
	// 页签标题应更新为当前文件名。
	for _, tb := range app.SidePaneTabs {
		if tb.Kind == SidePaneTabFileManager && tb.Title != "notes.md" {
			t.Fatalf("tab title = %q, want notes.md", tb.Title)
		}
	}
}

func TestFileManagerMarkdownSourceToggle(t *testing.T) {
	root := t.TempDir()
	mdPath := filepath.Join(root, "a.md")
	if err := os.WriteFile(mdPath, []byte("# A\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	data := newFileManagerTabData(root)
	data.Preview = &FileTabData{Path: mdPath, Content: "# A\n", LineCount: 1}
	if !data.markdownPreviewActive() {
		t.Fatal("default should be preview")
	}
	src := true
	data.MarkdownSource = &src
	if data.markdownPreviewActive() {
		t.Fatal("MarkdownSource=true should disable preview")
	}
	// 非 Markdown 文件永远不是 Markdown 预览。
	data.Preview = &FileTabData{Path: filepath.Join(root, "a.go")}
	if data.markdownPreviewActive() {
		t.Fatal(".go must not be Markdown preview")
	}
}

func TestParseFileLinkFocus(t *testing.T) {
	cases := []struct {
		in       string
		wantPath string
		wantLo   int
		wantHi   int
	}{
		{"a.go:42", "a.go", 42, 42},
		{"a.go:42:5", "a.go", 42, 42},
		{"a.go#L42", "a.go", 42, 42},
		{"a.go:30-35", "a.go", 30, 35},
		{"a.go#L30-L35", "a.go", 30, 35},
		{"a.go:30,40", "a.go", 30, 30},
		{"a.go", "a.go", 0, 0},
		{"C:/repo/a.go", "C:/repo/a.go", 0, 0},
		{"https://x/y.go:42", "https://x/y.go:42", 0, 0},
	}
	for _, tc := range cases {
		gotPath, ranges := parseFileLinkFocus(tc.in)
		if gotPath != tc.wantPath {
			t.Errorf("%q: path = %q, want %q", tc.in, gotPath, tc.wantPath)
			continue
		}
		if tc.wantLo == 0 {
			if len(ranges) != 0 {
				t.Errorf("%q: expected no ranges, got %v", tc.in, ranges)
			}
			continue
		}
		if len(ranges) == 0 || ranges[0][0] != tc.wantLo || ranges[0][1] != tc.wantHi {
			t.Errorf("%q: ranges = %v, want [%d,%d]", tc.in, ranges, tc.wantLo, tc.wantHi)
		}
	}
}

func TestFileManagerRenderSmoke(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("# Readme\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app := newDraftAppWithWorkspace(t, root)
	app.SidePaneWidth = 520
	app.OpenFileManager()

	var data *FileManagerTabData
	for _, tb := range app.SidePaneTabs {
		if d, ok := tb.Data.(*FileManagerTabData); ok {
			data = d
		}
	}
	waitFileManager(t, data, "root loaded", func() bool { _, ok := data.tree.entries[root]; return ok })

	tt := ui.NewTesterWith(app.View, 1400, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	// 目录树应渲染出根目录名与文件项。
	if _, ok := tt.Find("README.md"); !ok {
		t.Fatal("README.md not rendered in tree")
	}
	if _, ok := tt.Find("src"); !ok {
		t.Fatal("src dir not rendered in tree")
	}
}
