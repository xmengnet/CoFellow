package model

import "runtime"

// 本文件放「正文里的路径」共用的小工具。链接点击（internal/ui）与
// 预览卡片反推（preview_refs.go）解析的是同一份 Markdown 目标，
// 归一化规则必须只有一份。

// StripWindowsDriveRoot 去掉盘符路径前多出来的根分隔符：
// `/C:/Users/x`、`\C:\Users\x` → `C:/Users/x`。
//
// 模型常把 file:///C:/x 去掉 scheme 后写成 /C:/x（Markdown 链接与正文引用都见过），
// 但 Windows 的 filepath 不认这个形状：IsAbs 为 false，会被当成工作区相对路径
// 拼到项目目录后面，点击/预览必然找不到文件。只在 Windows 上还原；POSIX 下
// `/C:/x` 仍是（虽然少见的）合法绝对路径，不能动。
func StripWindowsDriveRoot(path string) string {
	return stripWindowsDriveRoot(path, runtime.GOOS == "windows")
}

// stripWindowsDriveRoot 是可测试的内核：windows 由调用方给出，
// 让 Linux CI 也能覆盖 Windows 分支。
func stripWindowsDriveRoot(path string, windows bool) string {
	if !windows || len(path) < 4 {
		return path
	}
	if path[0] != '/' && path[0] != '\\' {
		return path
	}
	c := path[1]
	if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
		return path
	}
	if path[2] != ':' || (path[3] != '/' && path[3] != '\\') {
		return path
	}
	return path[1:]
}
