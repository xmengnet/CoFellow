package webapi

import (
	"os"
	"runtime"
	"strings"
)

// os_info.go：把「桌面是什么系统」暴露给手机端。
//
// runtime.GOOS 只能区分 linux/darwin/windows，手机端想要的是更具体的
// 发行版（CachyOS / Arch / Ubuntu…）来选图标。Linux 上读 /etc/os-release，
// 其它平台直接按 GOOS 映射；读不到时回落到通用 Linux，不影响接口成功。

// detectOSIdentity 返回 (osId, osName, platform)。
//
// osId 用 os-release 的 ID 原值（如 cachyos、ubuntu、opensuse-tumbleweed），
// 由手机端做别名收敛；osName 用 PRETTY_NAME，设置页的「系统」行直接展示。
func detectOSIdentity() (string, string, string) {
	platform := runtime.GOOS
	switch platform {
	case "windows":
		return "windows", "Windows", platform
	case "darwin":
		return "macos", "macOS", platform
	case "linux":
		if id, name := detectLinuxIdentity(); id != "" {
			return id, name, platform
		}
		return "linux", "Linux", platform
	default:
		return platform, platform, platform
	}
}

// detectLinuxIdentity 读 /etc/os-release（或 /usr/lib/os-release）。
func detectLinuxIdentity() (string, string) {
	for _, path := range []string{"/etc/os-release", "/usr/lib/os-release"} {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if id, name := linuxIdentityFromOSRelease(string(data)); id != "" {
			return id, name
		}
	}
	return "", ""
}

// linuxIdentityFromOSRelease 解析 os-release 内容；纯函数便于表驱动测试。
//
// ID 为空时用 ID_LIKE 的第一个词（例如 CachyOS 的 ID_LIKE=arch）；
// 仍然为空时返回 linux。name 优先 PRETTY_NAME，其次 NAME。
func linuxIdentityFromOSRelease(raw string) (string, string) {
	values := parseOSRelease(raw)
	id := strings.ToLower(strings.TrimSpace(values["ID"]))
	if id == "" {
		like := strings.Fields(strings.ToLower(values["ID_LIKE"]))
		if len(like) > 0 {
			id = like[0]
		}
	}
	if id == "" {
		id = "linux"
	}
	name := firstNonEmpty(values["PRETTY_NAME"], values["NAME"], "Linux")
	return id, name
}

// parseOSRelease 解析 KEY="VALUE" 形式的行；忽略注释与空行。
func parseOSRelease(raw string) map[string]string {
	out := make(map[string]string, 8)
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		if key != "" {
			out[key] = value
		}
	}
	return out
}
