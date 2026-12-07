// Package arch 用可执行的规则守护仓库分层。
//
// 这些规则在 AGENTS.md 里有文字版；这里把它变成 `go test ./test/arch/`。
// 改代码时如果“为了省事”反向导入，会在这里立刻失败，而不是等半年后
// 某个无头部署发现二进制里链进了整个桌面 UI。
package arch

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

type rule struct {
	name      string
	applies   func(relDir string) bool
	forbidden []string // import 前缀（不含尾部 /）
	why       string
}

func TestPackageDependencyDirections(t *testing.T) {
	root := repoRoot(t)
	mod := modulePath(t, root)

	rules := []rule{
		{
			name:      "pkg 不依赖 internal",
			applies:   func(rel string) bool { return rel == "pkg" || strings.HasPrefix(rel, "pkg/") },
			forbidden: []string{mod + "/internal"},
			why:       "pkg/ 是纯内核，必须能单独测试、单独开源；反向依赖会把产品代码拖进来。",
		},
		{
			name:      "chat/model 与 chat/view 不依赖 UI",
			applies:   func(rel string) bool { return rel == "internal/chat/model" || rel == "internal/chat/view" },
			forbidden: []string{mod + "/internal/ui"},
			why:       "手机端与 Web 端要复用消息模型与 Markdown 渲染，不能被迫链进 10 万行桌面外壳。",
		},
		{
			name:      "webstatic 只依赖标准库",
			applies:   func(rel string) bool { return rel == "internal/webstatic" },
			forbidden: []string{mod + "/internal"},
			why:       "Web 端只为静态资源付 embed 的代价，不该链进 Agent 内核或 HTTP API。",
		},
		{
			name:      "内核不依赖传输/表现层",
			applies:   func(rel string) bool { return rel == "internal/core" || strings.HasPrefix(rel, "internal/core/") },
			forbidden: []string{mod + "/internal/webapi", mod + "/internal/ui", mod + "/internal/remotehost", mod + "/internal/hostnotify"},
			why:       "内核不知道 HTTP 也不知道窗口；否则 CLI 与无头部署被迫带上 GUI 或 HTTP。",
		},
	}

	scanned := 0
	var violations []string

	for _, top := range []string{"internal", "pkg"} {
		base := filepath.Join(root, top)
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				switch d.Name() {
				case "testdata", "node_modules", "vendor":
					return fs.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") {
				return nil
			}
			relDir, err := filepath.Rel(root, filepath.Dir(path))
			if err != nil {
				return err
			}
			relDir = filepath.ToSlash(relDir)
			relFile, _ := filepath.Rel(root, path)
			relFile = filepath.ToSlash(relFile)
			scanned++

			imports, err := parseImports(path)
			if err != nil {
				return fmt.Errorf("parse %s: %w", relFile, err)
			}
			for _, r := range rules {
				if !r.applies(relDir) {
					continue
				}
				for _, imp := range imports {
					if forbidden(imp, r.forbidden) {
						violations = append(violations, fmt.Sprintf(
							"%s imports %q, violates %q: %s", relFile, imp, r.name, r.why))
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", base, err)
		}
	}

	if scanned == 0 {
		t.Fatal("没有扫描到任何 .go 文件，repoRoot 可能算错了")
	}
	for _, v := range violations {
		t.Error(v)
	}
}

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("repo root %s 下没有 go.mod: %v", root, err)
	}
	return root
}

// modulePath 从 go.mod 读取模块名；改名后规则仍然生效，不会静默漏检。
func modulePath(t *testing.T, root string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "module ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "module "))
		}
	}
	t.Fatal("go.mod has no module line")
	return ""
}

func parseImports(path string) ([]string, error) {
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(f.Imports))
	for _, imp := range f.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			return nil, fmt.Errorf("unquote %s: %w", imp.Path.Value, err)
		}
		out = append(out, p)
	}
	return out, nil
}

func forbidden(imp string, prefixes []string) bool {
	for _, p := range prefixes {
		if imp == p || strings.HasPrefix(imp, p+"/") {
			return true
		}
	}
	return false
}
