package ui

// 文件类型图标的选图逻辑，语义照搬原版 ZCode：
// packages/ui/src/lib/fileDisplayHelpers.ts 的 resolveIconName。
//
// 原版是「文件名别名 → 多段 stem 逐级回退 → 扩展名别名 → 扩展名直通 →
// document 兜底」五步，工具卡、变更列表、侧栏标签页共用同一份判定。
// CoFellow 之前按扩展名粗分类成 12 类再配 lucide 线条图标 + 主题色，
// 观感与原版「每个类型一个品牌色图标」差距明显，这里整体替换。

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

// fileIconSize 是各处绘制文件图标的边长（DIP）。尺寸对齐原版：
// 工具卡 FileDisplayIcon size={16}，侧栏标签页与预览页顶栏 size={14}。
const (
	fileIconSizeCard   = 16
	fileIconSizeTab    = 14
	fileIconSizeNotice = 24
)

// fileNameIconAliases 是文件名（或其去扩展名的 stem）到图标名的映射。
// 键一律小写，与原版 FILE_NAME_ICON_ALIASES 保持一致。
var fileNameIconAliases = map[string]string{
	".editorconfig":  "editorconfig",
	".env":           "settings",
	".gitattributes": "git",
	".gitignore":     "git",
	".npmrc":         "npm",
	".nvmrc":         "nodejs_alt",
	".prettierrc":    "prettier",
	".yarnrc":        "yarn",
	"babel.config":   "babel",
	"bun":            "lock",
	"bun.lock":       "lock",
	"cargo":          "rust",
	"cargo.lock":     "lock",
	"dockerfile":     "docker",
	"eslint":         "eslint",
	"eslint.config":  "eslint",
	"gemfile":        "gemfile",
	"jest":           "jest",
	"jest.config":    "jest",
	"makefile":       "makefile",
	"package-lock":   "lock",
	"pnpm-lock":      "lock",
	"readme":         "readme",
	"tsconfig":       "tsconfig",
	"vitest":         "vitest",
	"vitest.config":  "vitest",
	"yarn":           "yarn",
}

// extensionIconAliases 把扩展名收敛到素材里实际存在的图标名。
//
// material-icons 的图标名与扩展名并不总一一对应：tsx 的素材叫 react_ts、
// sh 叫 console、xlsx 叫 table、docx 叫 word，直接拿扩展名查会落空。
// 原版 EXTENSION_ICON_ALIASES 的同名表是唯一依据，不要自行发明新映射。
var extensionIconAliases = map[string]string{
	"backup":    "document",
	"bash":      "console",
	"cjs":       "javascript",
	"cts":       "typescript",
	"css":       "css",
	"doc":       "word",
	"docx":      "word",
	"go":        "go",
	"html":      "html",
	"java":      "java",
	"jpeg":      "image",
	"jpg":       "image",
	"js":        "javascript",
	"jsx":       "react",
	"json":      "json",
	"jsonl":     "json",
	"mjs":       "javascript",
	"md":        "markdown",
	"m4a":       "audio",
	"m4v":       "video",
	"flac":      "audio",
	"mov":       "video",
	"mp3":       "audio",
	"mp4":       "video",
	"ogg":       "audio",
	"opus":      "audio",
	"mts":       "typescript",
	"pdf":       "pdf",
	"php":       "php",
	"png":       "image",
	"pptx":      "powerpoint",
	"py":        "python",
	"responses": "json",
	"rs":        "rust",
	"sb":        "storybook",
	"sql":       "database",
	"sh":        "console",
	"snap":      "snapcraft",
	"svg":       "svg",
	"toml":      "toml",
	"ts":        "typescript",
	"tsx":       "react_ts",
	"txt":       "document",
	"wav":       "audio",
	"weba":      "audio",
	"webm":      "video",
	"xlsx":      "table",
	"yaml":      "yaml",
	"yml":       "yaml",
	"zsh":       "console",
}

// resolveFileIconName 返回路径对应的 material-icons 图标名（不带 .svg）。
//
// 与原版 resolveIconName 完全同序：
//  1. 完整文件名命中别名（.gitignore、makefile）；
//  2. 去掉最后一段扩展名后的 stem 命中别名（dockerfile.dev、jest.config）；
//  3. 多段 stem 逐段回退（vitest.config.ts → vitest.config → vitest，
//     tsconfig.base.json → tsconfig.base → tsconfig，.env.local → .env）；
//  4. 扩展名别名；
//  5. 扩展名直通（extends 里就有 c/cpp/zip/sqlite 这类同名素材，查不到
//     图标时由 materialIcon 兜底到 document）；
//  6. 无扩展名 → document。
func resolveFileIconName(path string) string {
	leaf := path
	if i := strings.LastIndexAny(leaf, `/\`); i >= 0 {
		leaf = leaf[i+1:]
	}
	lowerLeaf := strings.ToLower(leaf)
	lastDot := strings.LastIndex(lowerLeaf, ".")
	stem := lowerLeaf
	if lastDot >= 0 {
		stem = lowerLeaf[:lastDot]
	}

	// 逐级回退 stem：先整名，再 stem，再把 stem 从右往左截断。
	if name, ok := fileNameIconAliases[lowerLeaf]; ok {
		return name
	}
	for candidate := stem; candidate != ""; {
		if name, ok := fileNameIconAliases[candidate]; ok {
			return name
		}
		dot := strings.LastIndex(candidate, ".")
		if dot < 0 {
			break
		}
		candidate = candidate[:dot]
	}

	if lastDot < 0 {
		return fallbackIconName
	}
	ext := lowerLeaf[lastDot+1:]
	if name, ok := extensionIconAliases[ext]; ok {
		return name
	}
	if ext == "" {
		return fallbackIconName
	}
	return ext
}

// fileIconNameFor 解析路径的图标名，并保证返回的名字在素材表里可用。
//
// 原版靠浏览器 onError 两级兜底（document.svg → 内联 SVG）；这里素材全内嵌，
// 启动时就能知道有哪些图标，直接在校验阶段收敛到 document，界面上不会出现
// 破图或空白。
func fileIconNameFor(path string) string {
	name := resolveFileIconName(path)
	if _, ok := lookupMaterialIcon(name); ok {
		return name
	}
	return fallbackIconName
}

// fileTypeIcon 返回路径对应的图标（彩色、原色渲染，不按主题染色）。
func fileTypeIcon(path string) *ui.SVG {
	return materialIcon(fileIconNameFor(path))
}

// renderFileTypeIcon 画一个原色的文件类型图标。
//
// size 用 fileIconSizeCard（工具卡 16）或 fileIconSizeTab（侧栏 14），
// 与原版一致；图标是固定大小的装饰，不参与文字缩放，所以不走 display.Icon
// （那条路会按 IconSize 换算 14/20/24 并继承文字颜色）。
func renderFileTypeIcon(c *ui.Context, path string, size float32) {
	icon := fileTypeIcon(path)
	if icon == nil {
		return
	}
	ui.Image(c, icon).Size(size, size).Shrink(0)
}

// isRasterImagePath 报告路径是否是位图格式（SVG 走矢量预览，不在此列）。
func isRasterImagePath(path string) bool {
	return strings.HasPrefix(mediaTypeByExt(path), "image/")
}
