package plugin

import (
	"context"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"liyp.cc/cofellow/pkg/sysproc"
)

// PluginHostCommand 是原版 ZCode 注入的插件宿主隐藏子命令。
// 官方插件的 MCP 声明形如
// args = [<宿主 JS 入口>, "__zcode-plugin-host", <server 入口>, ...附加参数]，
// 其中 args[2] 就是可直接执行的 MCP server 入口（dist/server.mjs 或旧版 dist/mcp/server.js）。
const PluginHostCommand = "__zcode-plugin-host"

// nodeMinMajor 是允许直跑插件 MCP server 的系统 Node 最低主版本。
// 官方四件套实测在 Node 22 上功能完整；低于 20 的版本缺少插件 bundle 使用的基础能力。
const nodeMinMajor = 20

// LaunchMode 决定 stdio MCP 子进程用哪种运行时启动。
type LaunchMode string

const (
	// LaunchAuto 优先系统 Node，其次 Electron-as-node，最后回退原 wrapper。
	LaunchAuto LaunchMode = "auto"
	// LaunchSystemNode 强制用系统 Node 直跑 server 入口。
	LaunchSystemNode LaunchMode = "system-node"
	// LaunchElectron 强制用 manifest 自带的 Electron 二进制以 ELECTRON_RUN_AS_NODE 直跑。
	LaunchElectron LaunchMode = "electron"
	// LaunchWrapper 原样执行 manifest 的 command/args（含 __zcode-plugin-host）。
	LaunchWrapper LaunchMode = "wrapper"
)

// NormalizeLaunchMode 把配置值收敛到已知模式；非法值回退 auto，避免写坏一个字段就全部插件不可用。
func NormalizeLaunchMode(raw string) LaunchMode {
	switch LaunchMode(strings.ToLower(strings.TrimSpace(raw))) {
	case LaunchAuto:
		return LaunchAuto
	case LaunchSystemNode:
		return LaunchSystemNode
	case LaunchElectron:
		return LaunchElectron
	case LaunchWrapper:
		return LaunchWrapper
	}
	return LaunchAuto
}

// cuaPluginIDs 是必须保留 __zcode-plugin-host wrapper 的插件集合。
//
// wrapper 负责从进程内快照恢复 CUA broker 的 socket/authority 凭据，并在 import 前校验
// plugin id 与 node_repl 标志；直跑会跳过这段校验，等于让任意 server 取得 broker 能力。
// 因此这里按插件 ID 精确匹配（大小写不敏感），绝不按名字模糊匹配。
var cuaPluginIDs = map[string]bool{
	"computer-use@zcode-plugins-official":   true,
	"computer-use-linux@computer-use-linux": true,
}

// LaunchSpec 是归一化后的启动参数；命令与 env 都不含未展开的占位符。
type LaunchSpec struct {
	Command string
	Args    []string
	// Env 只保存插件声明的环境变量；宿主环境由 mcp 层与 os.Environ() 合并。
	Env  map[string]string
	Cwd  string
	Mode LaunchMode
	// Fallback 是直跑失败后要用的原始 wrapper 规格（Mode == LaunchWrapper 时为空）。
	// 保留它才能做到「直跑失败不劣于现状」。
	Fallback *LaunchSpec
	// RequiresWrapper 为真表示该插件必须走 wrapper（CUA 等），禁止改写。
	RequiresWrapper bool
}

// ResolveLaunchSpec 把 manifest 里的 command/args 归一化为可直接执行的入口。
//
// 判定顺序不可调换：
//  1. args 里没有 __zcode-plugin-host → 非官方 wrapper 形态，原样执行；
//  2. CUA 插件 → 强制 wrapper；
//  3. 取不到像文件路径的 server 入口 → 原样执行；
//  4. 按 mode 选择运行时；系统 Node 版本不足或缺失时回退 wrapper。
func ResolveLaunchSpec(pluginID, command string, args []string, env map[string]string, cwd string, mode LaunchMode, caps EnvCapabilities) LaunchSpec {
	wrapper := LaunchSpec{
		Command: command,
		Args:    cloneArgs(args),
		Env:     cloneEnv(env),
		Cwd:     cwd,
		Mode:    LaunchWrapper,
	}

	serverEntry, extraArgs, ok := SplitPluginHostArgs(args)
	if !ok {
		// npx/python/独立二进制型插件都走这里，行为与改造前完全一致。
		return wrapper
	}
	if cuaPluginIDs[strings.ToLower(strings.TrimSpace(pluginID))] {
		wrapper.RequiresWrapper = true
		return wrapper
	}

	// 直跑的前提是 server 入口本身就是一个可执行的 JS 文件。
	if !looksLikeServerEntry(serverEntry) {
		return wrapper
	}

	direct := LaunchSpec{
		Args:     append([]string{serverEntry}, extraArgs...),
		Env:      cloneEnv(env),
		Cwd:      cwd,
		Fallback: &wrapper,
	}
	if direct.Env == nil {
		direct.Env = make(map[string]string, 2)
	}

	switch mode {
	case LaunchWrapper:
		return wrapper

	case LaunchSystemNode:
		if !caps.HasNode || nodeMajor(caps.NodeVersion) < nodeMinMajor {
			return wrapper
		}
		direct.Command = caps.NodePath
		direct.Mode = LaunchSystemNode
		// 系统 Node 下 ELECTRON_RUN_AS_NODE 无意义，留着只会让插件误判运行时。
		delete(direct.Env, electronRunAsNodeEnv)
		return direct

	case LaunchElectron:
		if !isElectronCommand(command, env) || strings.TrimSpace(command) == "" {
			return wrapper
		}
		direct.Command = command
		direct.Mode = LaunchElectron
		direct.Env[electronRunAsNodeEnv] = "1"
		return direct

	default: // LaunchAuto
		if caps.HasNode && nodeMajor(caps.NodeVersion) >= nodeMinMajor {
			direct.Command = caps.NodePath
			direct.Mode = LaunchSystemNode
			delete(direct.Env, electronRunAsNodeEnv)
			return direct
		}
		if isElectronCommand(command, env) && strings.TrimSpace(command) != "" {
			direct.Command = command
			direct.Mode = LaunchElectron
			direct.Env[electronRunAsNodeEnv] = "1"
			return direct
		}
		return wrapper
	}
}

const electronRunAsNodeEnv = "ELECTRON_RUN_AS_NODE"

// SplitPluginHostArgs 从 args 里取出 server 入口与其后的附加参数。
// 只认 "__zcode-plugin-host" 后紧跟的那个参数；其余形态一律视为非 wrapper，不做改写。
//
// 导出供 UI 详情页使用：插件清单里的 command 是原版 Electron 二进制，
// 而运行时我们已经剥掉这层包装，详情页必须借此展示「实际用什么跑」。
func SplitPluginHostArgs(args []string) (serverEntry string, extra []string, ok bool) {
	for i, arg := range args {
		if arg != PluginHostCommand {
			continue
		}
		entryIndex := i + 1
		if entryIndex >= len(args) {
			return "", nil, false
		}
		entry := strings.TrimSpace(args[entryIndex])
		if entry == "" {
			return "", nil, false
		}
		return entry, cloneArgs(args[entryIndex+1:]), true
	}
	return "", nil, false
}

// looksLikeServerEntry 判断参数像不像一个 JS 入口文件。
// 插件也可能在 host 子命令后跟别的东西（例如内置的 subcommand），这类不能直跑。
func looksLikeServerEntry(entry string) bool {
	if strings.HasPrefix(entry, "-") || strings.Contains(entry, "://") {
		return false
	}
	switch strings.ToLower(filepath.Ext(entry)) {
	case ".js", ".mjs", ".cjs":
		return true
	}
	return false
}

// isElectronCommand 判断 manifest 的 command 是否为 Electron/Helper 二进制。
// 最可靠的信号是 manifest 自己声明了 ELECTRON_RUN_AS_NODE：那说明原版宿主就是靠它跑 node。
func isElectronCommand(command string, env map[string]string) bool {
	for k, v := range env {
		if strings.EqualFold(k, electronRunAsNodeEnv) && strings.TrimSpace(v) != "" {
			return true
		}
	}
	base := strings.ToLower(filepath.Base(strings.TrimSpace(command)))
	return strings.Contains(base, "zcode") || strings.Contains(base, "helper")
}

// nodeMajor 解析 `node -v` 输出（形如 v22.23.5）；解析失败按 0 处理，等价于版本不足。
func nodeMajor(version string) int {
	trimmed := strings.TrimSpace(version)
	trimmed = strings.TrimPrefix(trimmed, "v")
	if dot := strings.IndexByte(trimmed, '.'); dot >= 0 {
		trimmed = trimmed[:dot]
	}
	major, err := strconv.Atoi(trimmed)
	if err != nil {
		return 0
	}
	return major
}

// detectNodeVersion 读取 node 主版本；探测失败返回空串（等价于版本不足）。
// 加超时是因为 PATH 里可能指向一个会挂住的包装脚本，不能让它拖慢应用启动。
func detectNodeVersion(nodePath string) string {
	if strings.TrimSpace(nodePath) == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), nodeVersionProbeTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, nodePath, "-v")
	// 探测在应用启动阶段执行；Windows 无控制台宿主会为它弹一次黑窗。
	sysproc.HideConsole(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

const nodeVersionProbeTimeout = 3 * time.Second

func cloneArgs(args []string) []string {
	if len(args) == 0 {
		return nil
	}
	out := make([]string, len(args))
	copy(out, args)
	return out
}

func cloneEnv(env map[string]string) map[string]string {
	if len(env) == 0 {
		return nil
	}
	out := make(map[string]string, len(env))
	for k, v := range env {
		out[k] = v
	}
	return out
}
