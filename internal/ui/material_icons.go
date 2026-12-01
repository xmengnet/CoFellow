package ui

// 文件类型图标素材：Material Icon Theme（MIT）的子集。
//
// 原版 ZCode 的工具卡、变更列表与侧栏标签页用彩色文件类型图标（每个类型一个
// 品牌色），比统一灰线图标好认得多。这里把同一套素材内嵌进二进制：单文件分发
// 下没有可存放静态资源的目录，运行时读盘也不成立。
//
// 只搬需要的子集：按原版 packages/ui/src/lib/fileDisplayHelpers.ts 的两张别名表
// 反查图标名，再加上常见扩展名直通（原版对未知扩展名会直接把扩展名当图标名），
// 共 102 个、65 KB。素材来源、版本与许可见
// LICENSES/MaterialIconTheme-MIT.txt 与 docs/ui/file-type-icons-spec.md。

import (
	"embed"
	"sync"

	"github.com/egoist/mygo/ui"
)

//go:embed assets/material-icons/*.svg
var materialIconsFS embed.FS

const (
	// materialIconDir 是素材在二进制里的目录前缀。注意不带尾斜杠：
	// fs.ValidPath 不接受尾斜杠，embed.FS.ReadDir 会直接报「file does not exist」。
	materialIconDir = "assets/material-icons"
	// materialIconExt 是素材后缀，注册表里存的是去掉后缀的图标名。
	materialIconExt = ".svg"
	// fallbackIconName 是缺图时的兜底图标名，与原版 DEFAULT_FILE_ICON_NAME 一致。
	fallbackIconName = "document"
)

var (
	materialIconOnce sync.Once
	// materialIcons 按图标名缓存解析结果。启动时一次性填满，之后只读。
	materialIcons map[string]*ui.SVG
)

// loadMaterialIcons 一次性把嵌入的 SVG 全部解析进缓存。
//
// mygo 明确要求 SVG 只解析一次、不要在 view 里 Parse：每帧解析既慢又制造垃圾。
// 子集总量只有几十 KB，启动时全解一遍最省心，也避免并发首用时的锁竞争。
func loadMaterialIcons() {
	entries, err := materialIconsFS.ReadDir(materialIconDir)
	if err != nil {
		materialIcons = map[string]*ui.SVG{}
		return
	}
	icons := make(map[string]*ui.SVG, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || len(name) <= len(materialIconExt) {
			continue
		}
		data, err := materialIconsFS.ReadFile(materialIconDir + "/" + name)
		if err != nil {
			continue
		}
		svg, err := ui.ParseSVG(data)
		if err != nil {
			// 个别素材若用了 mygo 不支持的 SVG 特性，不要拖垮整张表：
			// 跳过它，调用方会退回 document 图标。单测会保证别名表
			// 覆盖的图标名都能解析。
			continue
		}
		icons[name[:len(name)-len(materialIconExt)]] = svg
	}
	materialIcons = icons
}

// lookupMaterialIcon 按名字精确查表，ok 为 false 表示没有这个素材。
func lookupMaterialIcon(name string) (*ui.SVG, bool) {
	materialIconOnce.Do(loadMaterialIcons)
	svg, ok := materialIcons[name]
	return svg, ok && svg != nil
}

// materialIcon 返回图标名对应的 SVG；素材缺失或解析失败时退回 document。
func materialIcon(name string) *ui.SVG {
	if svg, ok := lookupMaterialIcon(name); ok {
		return svg
	}
	return materialIcons[fallbackIconName]
}
