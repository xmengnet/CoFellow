package webstatic

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestHandlerExternalDir 验证外部目录优先于内嵌产物，且带 SPA 回退。
func TestHandlerExternalDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>external</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "assets", "app-abc.js"), []byte("console.log(1)"), 0o644); err != nil {
		t.Fatal(err)
	}

	h := Handler(Options{Dir: dir})

	t.Run("root serves index", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "external") {
			t.Fatalf("root = %d %q", rec.Code, rec.Body.String())
		}
	})

	t.Run("unknown extensionless path falls back to index", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/some/spa/route", nil))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "external") {
			t.Fatalf("spa fallback = %d %q", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
			t.Errorf("index Cache-Control = %q, want no-cache", got)
		}
	})

	t.Run("missing asset 404s instead of returning html", func(t *testing.T) {
		// 带扩展名的缺失文件不能回落：脚本拿到 HTML 只会让浏览器
		// 报 "Unexpected token '<'"，比 404 难查得多。
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/missing.js", nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("missing asset = %d, want 404", rec.Code)
		}
	})

	t.Run("hashed asset is long cached", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/app-abc.js", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("asset = %d", rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, "immutable") {
			t.Errorf("asset Cache-Control = %q, want immutable", got)
		}
	})
}

// TestHandlerNotBuilt 验证产物缺失时给出提示页而不是 404/500。
//
// 注意：本机若构建过前端（internal/webstatic/static/index.html 存在，已被
// .gitignore 忽略），Handler 会命中内嵌产物，因此跳过——断言的是「没有产物」
// 的分支，不是「产物内容」。
func TestHandlerNotBuilt(t *testing.T) {
	if hasBuiltStatic() {
		t.Skip("本机已构建内嵌前端产物；该用例只验证未构建时的提示页")
	}
	// 目录不存在：既没有外部产物，内嵌产物也只有 .gitkeep。
	h := Handler(Options{Dir: filepath.Join(t.TempDir(), "nope")})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("not-built status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "前端尚未构建") {
		t.Fatalf("not-built body = %q", rec.Body.String())
	}
}

// TestHandlerDirWithoutIndexFallsBack 验证「只有资源没有入口」的目录不算可用产物。
//
// 只有 assets/ 而没有 index.html 的目录会白屏，必须回落到内嵌产物或提示页。
func TestHandlerDirWithoutIndexFallsBack(t *testing.T) {
	if hasBuiltStatic() {
		t.Skip("本机已构建内嵌前端产物；该用例只验证未构建时的回落")
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "assets", "a.js"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := Handler(Options{Dir: dir, NotFoundBody: "<html>custom-not-built</html>"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if !strings.Contains(rec.Body.String(), "custom-not-built") {
		t.Fatalf("body = %q, want the not-built page", rec.Body.String())
	}
}

// hasBuiltStatic 报告本机是否构建过内嵌前端产物。
//
// 三个「未构建」用例断言的是产物缺失分支；本机跑过前端构建后
// static/ 里会有真实产物（被 .gitignore 忽略，不进仓库），此时必然走内嵌分支，
// 用例不再成立。CI 与干净 clone 仍然会覆盖这三种情况。
func hasBuiltStatic() bool {
	return HasIndex()
}

// TestHandlerEmptyDirFallsBack 验证空目录不算可用产物。
func TestHandlerEmptyDirFallsBack(t *testing.T) {
	if hasBuiltStatic() {
		t.Skip("本机已构建内嵌前端产物；该用例只验证未构建时的回落")
	}
	h := Handler(Options{Dir: t.TempDir(), NotFoundBody: "<html>custom-not-built</html>"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if !strings.Contains(rec.Body.String(), "custom-not-built") {
		t.Fatalf("body = %q, want the not-built page", rec.Body.String())
	}
}

// TestHandlerEnvDir 验证环境变量作为 Dir 的兜底来源。
func TestHandlerEnvDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>from-env</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvDir, dir)

	rec := httptest.NewRecorder()
	Handler(Options{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if !strings.Contains(rec.Body.String(), "from-env") {
		t.Fatalf("body = %q, want env dir content", rec.Body.String())
	}
}
