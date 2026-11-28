package webstatic

import (
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// EnvDir 是「外部产物目录」的环境变量名。
//
// 优先于内嵌产物：构建机上把 dist 放到别处时不必重新编译二进制。
const EnvDir = "COFELLOW_STATIC_DIR"

// Options 控制 [Handler] 的取数顺序与提示文案。
type Options struct {
	// Dir 是外部产物目录。为空时读环境变量 [EnvDir]；仍为空则用内嵌产物。
	Dir string
	// NotFoundBody 是「产物不存在」时返回的 HTML。
	// 为空用 [DefaultNotBuiltHTML]。
	NotFoundBody string
}

// Handler 返回托管前端产物的处理器：外部目录 → 内嵌产物，都没有时给出可读提示。
//
// 行为约定（原先分散在 internal/web 与 cmd/mobile 两处，现统一到这里）：
//
//   - 外部目录存在且带 index.html 时用它，否则用内嵌产物；
//   - 路径没有扩展名且文件不存在 → 返回 index.html（SPA 的 history 路由需要）；
//     带扩展名的缺失文件不回落，否则一个 404 的脚本会拿到 HTML，
//     浏览器只会报 "Unexpected token '<'"，比直接 404 更难排查；
//   - index.html 不缓存（热更后必须拿到新的资源引用），
//     assets/ 下带内容哈希的产物长缓存。
//
// 永远返回非 nil：调用方把它挂到 "/" 上即可，不需要判空。
func Handler(opts Options) http.Handler {
	dir := opts.Dir
	if dir == "" {
		dir = os.Getenv(EnvDir)
	}
	body := opts.NotFoundBody
	if body == "" {
		body = DefaultNotBuiltHTML
	}

	if h := dirHandler(dir); h != nil {
		return h
	}
	if HasIndex() {
		if sub, err := FS(); err == nil {
			return spaFileServer(sub, body)
		}
	}
	return notBuilt(body)
}

// dirHandler 为磁盘目录构造带 SPA 回退的处理器；目录不可用或为空时返回 nil。
func dirHandler(dir string) http.Handler {
	if dir == "" {
		return nil
	}
	fi, err := os.Stat(dir)
	if err != nil || !fi.IsDir() {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) == 0 {
		return nil
	}
	// 没有 index.html 的目录不是可用产物：只有静态资源却没有入口，
	// 结果是白屏，比明确报「未构建」更难查。
	if _, err := os.Stat(filepath.Join(dir, "index.html")); err != nil {
		return nil
	}
	return spaFileServer(os.DirFS(dir), DefaultNotBuiltHTML)
}

// notBuilt 返回「前端尚未构建」的提示页。
//
// 用 200 而不是 5xx：这不是服务故障，是部署时少了一个构建步骤，
// 页面里写清怎么做即可。浏览器与 curl 都能直接看懂。
func notBuilt(body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(body))
	})
}

// spaFileServer 是带 SPA 回退的文件服务器。
func spaFileServer(fsys fs.FS, notBuiltBody string) http.Handler {
	fileServer := http.FileServerFS(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(pathClean(r.URL.Path), "/")
		if name == "" {
			name = "."
		}
		if _, err := fs.Stat(fsys, name); err != nil {
			if strings.Contains(baseName(name), ".") {
				// 带扩展名：如实 404，不回落到 index.html（见 [Handler] 的约定）。
				http.NotFound(w, r)
				return
			}
			index, readErr := fs.ReadFile(fsys, "index.html")
			if readErr != nil {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(notBuiltBody))
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			// 不缓存 index.html：热更后必须拿到新的资源引用。
			w.Header().Set("Cache-Control", "no-cache")
			_, _ = w.Write(index)
			return
		}
		// 带内容哈希的资源可以长缓存（Vite 产物名里含 hash）。
		if strings.HasPrefix(name, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		fileServer.ServeHTTP(w, r)
	})
}

// pathClean 归一化 URL 路径（去掉 .. 与重复斜杠）。
func pathClean(p string) string {
	if p == "" {
		return "/"
	}
	parts := strings.Split(p, "/")
	out := make([]string, 0, len(parts))
	for _, seg := range parts {
		switch seg {
		case "", ".":
			continue
		case "..":
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
		default:
			out = append(out, seg)
		}
	}
	return "/" + strings.Join(out, "/")
}

// baseName 取路径最后一段。
func baseName(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}

// DefaultNotBuiltHTML 是产物缺失时的提示页（中文，面向本仓库的开发者）。
const DefaultNotBuiltHTML = `<!doctype html><html><head><meta charset="utf-8">` +
	`<title>CoFellow 前端尚未构建</title></head>` +
	`<body style="font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,sans-serif;padding:60px 20px;text-align:center;color:#333;">` +
	`<h2 style="margin-bottom:12px;">CoFellow 前端尚未构建</h2>` +
	`<p style="color:#666;line-height:1.6;">请在仓库根目录运行 <code>pnpm --dir web build</code>，` +
	`或在开发期间启动 Vite 开发服务器 (<code>pnpm --dir web dev</code>)。</p>` +
	`</body></html>`
