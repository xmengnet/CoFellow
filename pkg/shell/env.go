package shell

import (
	"runtime"
	"strings"
)

// SanitizeEnv 清洗传给子进程的环境，修正 Windows 上从 Git Bash / WSL
// 继承来的 POSIX 化变量。
//
// 背景（对齐原版 ZCode 的同一修复）：从 Git Bash 或 WSL 的终端里启动
// Windows 版 CoFellow 时，环境里会带上 `SHELL=/usr/bin/bash` 这类在
// Windows 上根本不存在的 POSIX 路径，以及被改写成 `/c/...` 形式的 PATH。
// MCP 子进程与 Hook 子进程继承这些变量后：
//   - 用 SHELL 决定解释器的工具会拿到无效路径，直接启动失败；
//   - PATH 里的 `/c/Program Files/...` 在 Windows 上不可解析，子进程
//     找不到 npx、node、git。
//
// 不在 Windows 上运行时不改动任何变量（POSIX 下这些值完全正常）。
func SanitizeEnv(env []string) []string {
	return SanitizeEnvFor("", env)
}

// SanitizeEnvFor 是 SanitizeEnv 的可注入版本：goos 为空时取 runtime.GOOS，
// getenv 用于读取 ComSpec（测试可构造 Windows 场景）。
func SanitizeEnvFor(goos string, env []string) []string {
	if goos == "" {
		goos = runtime.GOOS
	}
	if goos != "windows" {
		return env
	}
	out := make([]string, 0, len(env))
	for _, kv := range env {
		key, value, ok := strings.Cut(kv, "=")
		if !ok {
			out = append(out, kv)
			continue
		}
		switch strings.ToUpper(key) {
		case "SHELL":
			// 只放行 Windows 上真实存在的解释器；POSIX 路径一律替换为
			// 本机的原生 shell（优先 ComSpec，回退 cmd.exe）。
			if isWindowsShellPath(value) {
				out = append(out, kv)
				continue
			}
			out = append(out, "SHELL="+windowsNativeShell(env))
		case "PATH":
			out = append(out, key+"="+sanitizePathValue(value))
		default:
			out = append(out, kv)
		}
	}
	return out
}

// windowsNativeShell 返回 Windows 上给子进程用的原生 shell：
// 优先 ComSpec，回退 cmd.exe（与 resolveWindows 的兜底一致）。
func windowsNativeShell(env []string) string {
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if ok && strings.EqualFold(k, "ComSpec") {
			if v = strings.TrimSpace(v); v != "" {
				return v
			}
		}
	}
	return "cmd.exe"
}

// isWindowsShellPath 判断环境里的 SHELL 是否是 Windows 上可用的解释器。
//
// 判定只看形状：POSIX 路径（以 / 开头）一律不认——`/usr/bin/bash` 与
// `/bin/zsh` 在 Windows 上都不存在；`C:\...` 与裸文件名（cmd.exe）放行。
func isWindowsShellPath(value string) bool {
	v := strings.TrimSpace(strings.Trim(value, `"`))
	if v == "" {
		return false
	}
	if strings.HasPrefix(v, "/") {
		return false
	}
	// Git Bash 会把它自己写成 /usr/bin/bash；WSL 常写成 /bin/bash。
	// 以盘符开头的绝对路径或裸文件名才算 Windows 路径。
	if len(v) >= 2 && v[1] == ':' {
		return true
	}
	if strings.HasPrefix(v, `\\`) {
		return true
	}
	return !strings.ContainsAny(v, `/\`)
}

// sanitizePathValue 把 Git Bash 风格的 PATH 条目还原成 Windows 路径。
//
// 只处理形状明确的两类，其它条目原样保留（宁可留着也不猜）：
//   - `/c/Users/x` → `C:\Users\x`（MSYS 的盘符前缀）；
//   - `/cygdrive/c/Users/x` → `C:\Users\x`（Cygwin 写法）。
//
// 含 `/usr/...`、`/bin` 这类压根不存在于 Windows 的条目直接丢弃：
// 留着只会让 `exec.LookPath` 多探几个必然失败的目录。
func sanitizePathValue(value string) string {
	sep := ";"
	// Git Bash / WSL 导出的 PATH 用 ':' 分隔（POSIX 习惯），原生 Windows 用 ';'。
	// 两种都要认：只认 ';' 会把一整串 `/c/...:/usr/bin:...` 当成单个条目。
	parts := splitWindowsPathList(value)
	out := make([]string, 0, len(parts))
	for _, raw := range parts {
		entry := strings.TrimSpace(strings.Trim(raw, `"`))
		if entry == "" {
			continue
		}
		if converted, ok := msysPathToWindows(entry); ok {
			out = append(out, converted)
			continue
		}
		if strings.HasPrefix(entry, "/") {
			// 纯 POSIX 目录（/usr/bin、/bin、/mingw64/bin…）在 Windows 上无效。
			continue
		}
		out = append(out, entry)
	}
	return strings.Join(out, sep)
}

// splitWindowsPathList 按 Windows 的 PATH 语义切分条目。
//
// 优先用 ';'（原生 Windows）；没有 ';' 时按 ':' 切，但盘符 `C:\` 里的
// 冒号不能被当成分隔符——判断依据是「冒号前恰好是一个字母」。
func splitWindowsPathList(value string) []string {
	if strings.Contains(value, ";") {
		return strings.Split(value, ";")
	}
	var parts []string
	start := 0
	for i := 0; i < len(value); i++ {
		if value[i] != ':' {
			continue
		}
		seg := value[start:i]
		if len(seg) == 1 && isASCIILetter(seg[0]) {
			continue // 盘符，不是分隔符
		}
		parts = append(parts, seg)
		start = i + 1
	}
	return append(parts, value[start:])
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// msysPathToWindows 识别 MSYS/Cygwin 的路径前缀并转换成 Windows 路径。
func msysPathToWindows(p string) (string, bool) {
	rest, ok := strings.CutPrefix(p, "/cygdrive/")
	if !ok {
		rest, ok = strings.CutPrefix(p, "/")
		if !ok {
			return "", false
		}
	}
	if len(rest) < 2 || rest[1] != '/' {
		return "", false
	}
	drive := rest[0]
	if (drive < 'a' || drive > 'z') && (drive < 'A' || drive > 'Z') {
		return "", false
	}
	segments := strings.Split(rest[2:], "/")
	return strings.ToUpper(string(drive)) + ":\\" + strings.Join(segments, "\\"), true
}
