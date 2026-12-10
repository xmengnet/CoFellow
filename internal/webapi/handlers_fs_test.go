package webapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// fsDirs 是测试侧解析 /api/fs/dirs 响应的结构。
type fsDirs struct {
	Path      string       `json:"path"`
	Parent    string       `json:"parent"`
	Home      string       `json:"home"`
	Entries   []fsDirEntry `json:"entries"`
	Truncated bool         `json:"truncated"`
}

func callFSDirs(t *testing.T, rawQuery string) (*httptest.ResponseRecorder, fsDirs) {
	t.Helper()
	s := &Server{}
	req := httptest.NewRequest(http.MethodGet, "/api/fs/dirs"+rawQuery, nil)
	rec := httptest.NewRecorder()
	s.handleFSDirs(rec, req)
	var body fsDirs
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("解析响应: %v", err)
		}
	}
	return rec, body
}

// 只返回子目录，文件被过滤掉；parent 指向上一级。
func TestHandleFSDirs_ListsDirectoriesOnly(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "alpha"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "beta"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	rec, body := callFSDirs(t, "?path="+root)
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 %d，期望 200，body=%s", rec.Code, rec.Body.String())
	}
	if body.Path != root {
		t.Fatalf("path=%q，期望 %q", body.Path, root)
	}
	if body.Parent != filepath.Dir(root) {
		t.Fatalf("parent=%q，期望 %q", body.Parent, filepath.Dir(root))
	}
	names := make([]string, 0, len(body.Entries))
	for _, e := range body.Entries {
		names = append(names, e.Name)
		if e.Path != filepath.Join(root, e.Name) {
			t.Fatalf("entry.Path=%q 不是绝对路径", e.Path)
		}
	}
	if len(names) != 2 || names[0] != "alpha" || names[1] != "beta" {
		t.Fatalf("子目录应只有 [alpha beta]，得到 %v", names)
	}
}

// 默认不返回隐藏目录，hidden=1 才带出。
func TestHandleFSDirs_HiddenToggle(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}

	_, hiddenOff := callFSDirs(t, "?path="+root)
	if len(hiddenOff.Entries) != 1 || hiddenOff.Entries[0].Name != "src" {
		t.Fatalf("默认应隐藏 .git，得到 %+v", hiddenOff.Entries)
	}

	_, hiddenOn := callFSDirs(t, "?path="+root+"&hidden=1")
	if len(hiddenOn.Entries) != 2 {
		t.Fatalf("hidden=1 应返回 2 个，得到 %+v", hiddenOn.Entries)
	}
}

// 目录不存在回 404，传文件路径回 400。
func TestHandleFSDirs_Errors(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "a.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	if rec, _ := callFSDirs(t, "?path="+filepath.Join(root, "nope")); rec.Code != http.StatusNotFound {
		t.Fatalf("不存在目录状态码 %d，期望 404", rec.Code)
	}
	if rec, _ := callFSDirs(t, "?path="+file); rec.Code != http.StatusBadRequest {
		t.Fatalf("传文件状态码 %d，期望 400", rec.Code)
	}
}

// path 留空时从家目录起步，且 ~ 前缀会被展开。
func TestHandleFSDirs_DefaultsToHome(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("当前环境取不到家目录")
	}

	rec, body := callFSDirs(t, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 %d，期望 200，body=%s", rec.Code, rec.Body.String())
	}
	if body.Path != home {
		t.Fatalf("默认 path=%q，期望家目录 %q", body.Path, home)
	}
	if body.Home != home {
		t.Fatalf("home=%q，期望 %q", body.Home, home)
	}

	_, tilde := callFSDirs(t, "?path=~")
	if tilde.Path != home {
		t.Fatalf("~ 应展开为家目录，得到 %q", tilde.Path)
	}
}

// 根目录没有上一级，Parent 必须为空串（否则手机端会画一个点了会 404 的「上一级」）。
func TestHandleFSDirs_RootHasNoParent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("windows 盘符根路径语义不同，本次不做跨平台断言")
	}
	rec, body := callFSDirs(t, "?path=/")
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 %d，期望 200，body=%s", rec.Code, rec.Body.String())
	}
	if body.Path != "/" {
		t.Fatalf("path=%q，期望 /", body.Path)
	}
	if body.Parent != "" {
		t.Fatalf("根目录 parent 应为空，得到 %q", body.Parent)
	}
}
