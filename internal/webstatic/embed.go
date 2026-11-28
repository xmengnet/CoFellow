// Package webstatic 提供内嵌的前端构建产物与静态文件托管，只依赖标准库。
//
// # 为什么单独成包
//
// 前端产物（`web/` 目录 `pnpm build` 的输出）原先嵌在 internal/web 里。
// 但 internal/web 是 HTTP API 服务：server.go 导入 agent、agent/service、
// agent/session、core/permission、core/plan、project、session——整套 Agent 内核。
// 于是仅为了读一个 embed.FS，像 cmd/mobile 这样的纯前端宿主
// 也被迫把整个内核链进二进制（APK 里白多出几十 MB）。
//
// 把「产物 + 静态托管」拆成零业务依赖的包之后：
//   - HTTP API（internal/webapi）继续对内嵌产物做兜底托管；
//   - WebView 宿主（internal/legacy/webview）只导入本包，不再碰内核。
//
// # 谁写这些产物
//
// web/vite.config.ts 的 build.outDir 指向本包的 static/。
// 目录里除 .gitkeep 外全部是构建产物，不进版本库（见根 .gitignore）。
package webstatic

import (
	"embed"
	"io/fs"
)

//go:embed all:static
var staticFS embed.FS

// FS 返回内嵌的前端构建产物，站点根的 FS（内部 "static" 前缀已剥掉）。
//
// 用法与 http.FileServer 一致，调用方需要自行补 SPA 回退——
// 大多数调用方应当直接用 [Handler]，它已经把回退做好了。
func FS() (fs.FS, error) {
	return fs.Sub(staticFS, "static")
}

// HasIndex 报告内嵌产物里是否真有 index.html。
//
// 产物目录在版本库里只有一个 .gitkeep，即「未构建」是一种正常状态
// （刚 clone、只跑 Go 测试、CI 不构建前端）。调用方据此给出可读提示，
// 而不是把一个空目录当成功。
func HasIndex() bool {
	sub, err := FS()
	if err != nil {
		return false
	}
	f, err := sub.Open("index.html")
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}
