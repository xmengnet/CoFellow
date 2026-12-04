package shell

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Option 是本机可选的 shell，用于设置页的「集成终端 Shell」下拉。
type Option struct {
	// ID 是持久化的稳定标识，不是路径：
	//   - "auto" 表示自动选择；
	//   - Windows 上是 "git-bash" / "pwsh" / "powershell" / "cmd"；
	//   - 其它平台是 shell 名（"zsh" / "bash" / "fish" …）。
	//
	// 用 ID 而不是绝对路径，是因为路径会随升级/重装变化（Git 换盘、
	// Homebrew 换前缀），按路径存会让一个有效选择在升级后变成失效选择。
	ID string
	// Label 是展示名。
	Label string
	// Path 是当前机器上解析到的可执行文件，空表示这个选项在本机不可用。
	Path string
	// Supported 报告该选项是否可以在本机使用。
	Supported bool
}

// AutoID 是「自动选择」的稳定标识。
const AutoID = "auto"

// ResolvePreference 按用户偏好解析交互终端的 shell。
//
// preferred 来自配置（见 config.TerminalConfig.Shell）。
// 规则，与「绝不设启动门槛」这条基线一致：
//
//  1. preferred 为空或 "auto"：自动选择（ResolveTerminal）；
//  2. preferred 是某个 shell 的 ID 且本机可用：用它；
//  3. preferred 是一个存在的绝对路径：用它（兼容手改配置的旧写法）；
//  4. 以上都不成立（shell 被卸载、路径失效、配置写错）：静默回落到自动
//     选择，而不是让终端打不开——用户仍然能用，只是选择没生效。
func ResolvePreference(preferred string) Spec {
	return resolvePreference(preferred, Options{})
}

// Options 是枚举本机 shell 时可注入的环境，测试用它构造 Windows 场景。
type Options struct {
	// GOOS 为空时取 runtime.GOOS。
	GOOS string
	// Env 为空时取 os.Environ()。
	Env []string
	// LookPath 为空时取 exec.LookPath。
	LookPath func(string) (string, error)
	// Stat 为空时取 os.Stat。
	Stat func(string) (os.FileInfo, error)
}

func (o Options) goos() string {
	if o.GOOS != "" {
		return o.GOOS
	}
	return runtime.GOOS
}

func (o Options) lookPath() func(string) (string, error) {
	if o.LookPath != nil {
		return o.LookPath
	}
	return defaultLookPath
}

func (o Options) stat() func(string) (os.FileInfo, error) {
	if o.Stat != nil {
		return o.Stat
	}
	return os.Stat
}

func (o Options) env(key string) string {
	env := o.Env
	if env == nil {
		env = os.Environ()
	}
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if ok && strings.EqualFold(k, key) {
			return v
		}
	}
	return ""
}

// List 返回本机可选的 shell 列表，第一个固定是「自动选择」。
//
// 顺序即建议顺序：Windows 上 Git Bash 排在 PowerShell 之前（工具命令文本
// 是 POSIX 语法），与 Resolve 的选择顺序一致；其它平台按
// zsh / bash / fish / sh 的常见度排列。不可用的选项也会列出（Supported=false），
// 让设置页能解释「这台机器没有 Git Bash」，而不是让这个选项凭空消失。
func List() []Option {
	return ListWithOptions(Options{})
}

// ListWithOptions 是 List 的可注入版本（测试用）。
func ListWithOptions(o Options) []Option {
	opts := []Option{{ID: AutoID, Label: "自动选择", Supported: true}}
	if o.goos() == "windows" {
		if p := gitBashPathWith(o); p != "" {
			opts = append(opts, Option{ID: "git-bash", Label: "Git Bash", Path: p, Supported: true})
		} else {
			opts = append(opts, Option{ID: "git-bash", Label: "Git Bash（未安装）"})
		}
		for _, cand := range []struct{ id, label, exe string }{
			{"pwsh", "PowerShell 7", "pwsh.exe"},
			{"powershell", "Windows PowerShell", "powershell.exe"},
		} {
			p, err := o.lookPath()(cand.exe)
			opts = append(opts, Option{ID: cand.id, Label: cand.label, Path: p, Supported: err == nil && p != ""})
		}
		cmdPath := o.env("ComSpec")
		if cmdPath == "" {
			cmdPath = "cmd.exe"
		}
		p, err := o.lookPath()(cmdPath)
		opts = append(opts, Option{ID: "cmd", Label: "命令提示符 (cmd)", Path: p, Supported: err == nil && p != ""})
		return opts
	}

	names := []string{"zsh", "bash", "fish", "sh"}
	found := make(map[string]bool, len(names))
	for _, name := range names {
		if p, err := o.lookPath()(name); err == nil && p != "" {
			opts = append(opts, Option{ID: name, Label: name, Path: p, Supported: true})
			found[name] = true
		}
	}
	// 用户配置的 $SHELL 不在常见名单里（如 nu、elvish、ksh）时也列出来。
	if sh := o.env("SHELL"); sh != "" {
		base := strings.TrimSpace(filepath.Base(sh))
		if base != "" && base != "." && base != "/" && !found[base] && !strings.HasPrefix(base, ".") {
			if info, err := o.stat()(sh); err == nil && !info.IsDir() {
				opts = append(opts, Option{ID: base, Label: base, Path: sh, Supported: true})
			}
		}
	}
	return opts
}

// resolvePreference 的实现，接受可注入的 Options（测试用）。
func resolvePreference(preferred string, o Options) Spec {
	preferred = strings.TrimSpace(preferred)
	if preferred == "" || preferred == AutoID {
		return resolveTerminalWith(o)
	}

	// 绝对路径：旧配置或手写配置的形态，只要文件还在就用它。
	// 判定要按目标平台而不是运行平台：o.GOOS 可注入（测试构造 Windows 场景），
	// 而 filepath.IsAbs 只认运行平台的分隔符。
	if isAbsPathFor(preferred, o.goos()) {
		if info, err := o.stat()(preferred); err == nil && info != nil && !info.IsDir() {
			return specForPath(preferred, o.goos())
		}
		return resolveTerminalWith(o)
	}

	// ID：只有当前平台认识它时才生效，否则回落。
	if spec, ok := specForID(preferred, o); ok {
		return spec
	}
	return resolveTerminalWith(o)
}

// specForID 把稳定 ID 解析成启动参数；第二返回值表示它在本机是否可用。
func specForID(id string, o Options) (Spec, bool) {
	if o.goos() == "windows" {
		switch id {
		case "git-bash":
			if p := gitBashPathWith(o); p != "" {
				return Spec{Path: p, Args: []string{"-c"}}, true
			}
			return Spec{}, false
		case "pwsh":
			if p, err := o.lookPath()("pwsh.exe"); err == nil && p != "" {
				return Spec{Path: p, Args: []string{"-NoLogo", "-NoProfile"}}, true
			}
			return Spec{}, false
		case "powershell":
			if p, err := o.lookPath()("powershell.exe"); err == nil && p != "" {
				return Spec{Path: p, Args: []string{"-NoLogo", "-NoProfile"}}, true
			}
			return Spec{}, false
		case "cmd":
			path := o.env("ComSpec")
			if path == "" {
				path = "cmd.exe"
			}
			if p, err := o.lookPath()(path); err == nil && p != "" {
				return Spec{Path: p}, true
			}
			return Spec{}, false
		}
		return Spec{}, false
	}

	// 非 Windows：ID 就是 shell 名，必须在 PATH 上找得到。
	switch id {
	case "zsh", "bash", "fish", "sh", "ksh", "dash", "nu", "elvish":
		if p, err := o.lookPath()(id); err == nil && p != "" {
			return Spec{Path: p, Args: []string{"-l"}}, true
		}
		return Spec{}, false
	}
	// 其它名字也允许，只要真的存在（用户可能装了自定义 shell）。
	if p, err := o.lookPath()(id); err == nil && p != "" {
		return Spec{Path: p, Args: []string{"-l"}}, true
	}
	return Spec{}, false
}

// specForPath 为一个绝对路径挑启动参数：PowerShell 家族用 -NoLogo，
// 其余按登录 shell 处理。
func specForPath(path, goos string) Spec {
	base := strings.ToLower(filepath.Base(path))
	switch {
	case strings.HasPrefix(base, "pwsh"), strings.HasPrefix(base, "powershell"):
		return Spec{Path: path, Args: []string{"-NoLogo", "-NoProfile"}}
	case strings.EqualFold(base, "cmd.exe"), base == "cmd":
		return Spec{Path: path}
	}
	if goos == "windows" {
		if strings.Contains(base, "bash") {
			return Spec{Path: path, Args: []string{"-c"}}
		}
		return Spec{Path: path}
	}
	return Spec{Path: path, Args: []string{"-l"}}
}

// resolveTerminalWith 是可注入版本的 ResolveTerminal。
func resolveTerminalWith(o Options) Spec {
	if o.goos() == "windows" {
		// 与桌面终端（mygo 插件）顺序一致：pwsh → powershell → ComSpec → cmd。
		if p, err := o.lookPath()("pwsh.exe"); err == nil && p != "" {
			return Spec{Path: p, Args: []string{"-NoLogo", "-NoProfile"}}
		}
		if p, err := o.lookPath()("powershell.exe"); err == nil && p != "" {
			return Spec{Path: p, Args: []string{"-NoLogo", "-NoProfile"}}
		}
		return specForIDOrFallback("cmd", o)
	}
	return resolvePOSIXLoginWith(o)
}

// specForIDOrFallback 返回 ID 对应的 spec，不可用时给出一个保守值。
func specForIDOrFallback(id string, o Options) Spec {
	if spec, ok := specForID(id, o); ok {
		return spec
	}
	return Spec{Path: "cmd.exe"}
}


// resolvePOSIXLoginWith 是 resolvePOSIXLogin 的可注入版本。
func resolvePOSIXLoginWith(o Options) Spec {
	if sh := strings.TrimSpace(o.env("SHELL")); sh != "" {
		if info, err := o.stat()(sh); err == nil && info != nil && !info.IsDir() {
			return Spec{Path: sh, Args: []string{"-l"}}
		}
	}
	for _, name := range []string{"/bin/zsh", "zsh", "/bin/bash", "bash", "sh", "/bin/sh"} {
		if p, err := o.lookPath()(name); err == nil && p != "" {
			return Spec{Path: p, Args: []string{"-l"}}
		}
	}
	return Spec{Path: "sh", Args: []string{"-l"}}
}

// isAbsPathFor 判断路径在目标平台上是否是绝对路径。
//
// 单独实现而不是直接用 filepath.IsAbs：后者按**运行平台**判断分隔符，
// 测试在 Linux 上构造 Windows 场景时会把 `C:\...` 当成相对路径；
// 生产路径下 goos 就是 runtime.GOOS，行为与 filepath.IsAbs 一致。
func isAbsPathFor(p, goos string) bool {
	if goos == "windows" {
		if len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') {
			return true
		}
		return strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, `//`)
	}
	return filepath.IsAbs(p)
}
