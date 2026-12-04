package plugin

import (
	"embed"
	"strings"
)

// 本文件提供内置插件在「随应用分发」场景下的品牌图标。
//
// 为什么图标不放进插件包：
//   - 插件包按内容算 SHA256 并登记在目录里；往包里加一张图会改变哈希却
//     不动版本号，已安装用户既拿不到「有更新」，又与目录登记值不一致；
//   - 图标属于商店展示元数据（和 displayName/category 同类），不是插件能力，
//     本来就不该由插件自己携带。
//
// 内嵌进二进制还能保证离线可用：首次打开商店就有图标，不必等 CDN。

// BuiltinIconScheme 标记「图标来自二进制内嵌资源」的伪 URL 前缀。
//
// 目录条目的 Icon 因此有两种形式：
//   - builtin:<name>  内置插件，客户端直接读内嵌 PNG，不走网络；
//   - https://…       第三方 / 云端条目，客户端异步下载并缓存。
//
// 客户端只需按前缀分流（见 HasBuiltinIcon），不必知道条目的来源类型。
const BuiltinIconScheme = "builtin:"

//go:embed builtinicons/*.png
var builtinIconFS embed.FS

// BuiltinIconRef 返回内置插件的图标引用；该插件没有图标时返回空串。
func BuiltinIconRef(name string) string {
	if _, ok := BuiltinIconBytes(name); !ok {
		return ""
	}
	return BuiltinIconScheme + name
}

// BuiltinIconBytes 读取内置图标的 PNG 字节。
func BuiltinIconBytes(name string) ([]byte, bool) {
	if name == "" {
		return nil, false
	}
	data, err := builtinIconFS.ReadFile("builtinicons/" + name + ".png")
	if err != nil || len(data) == 0 {
		return nil, false
	}
	return data, true
}

// HasBuiltinIcon 判断图标引用是否指向内嵌资源。
func HasBuiltinIcon(ref string) bool {
	return strings.HasPrefix(strings.TrimSpace(ref), BuiltinIconScheme)
}

// BuiltinIconName 从 builtin:<name> 引用里取出插件名；非内嵌引用返回空串。
func BuiltinIconName(ref string) string {
	ref = strings.TrimSpace(ref)
	if !HasBuiltinIcon(ref) {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(ref, BuiltinIconScheme))
}
