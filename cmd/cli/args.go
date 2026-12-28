package main

import (
	"fmt"
	"runtime"
	"strings"

	"liyp.cc/cofellow/internal/buildinfo"
	"liyp.cc/cofellow/internal/command"
)

// 命令行参数与子命令解析。
//
// 原版 ZCode 的 CLI 是子命令结构（run.ts 里 switch positionals[0]），
// 且「不传 command 时打开 TUI」。CoFellow 此前只有一个 main()：
// 任何参数都被拼成提示词发给模型——包括 --help，导致用户敲 --help
// 会消耗一次 API 调用并得到模型编造的帮助文本。本文件把参数解析
// 与子命令分发单独拆出来，main() 只负责装配运行时。

// invocation 是一次调用的解析结果。
type invocation struct {
	// Mode 是本次运行的模式。
	Mode runMode
	// Prompt 是单次模式要发送的提示词（Mode == modePrompt 时有效）。
	Prompt string
	// ResumeID 是要恢复的会话 ID（-c/--continue 为空串表示最近会话）。
	ResumeID string
	// Continue 表示恢复当前目录最近的会话。
	Continue bool
	// NoColor 关闭 ANSI 颜色（重定向到文件/管道时应自动关闭）。
	NoColor bool
	// ShowHelp/ShowVersion 是本地动作，不启动运行时。
	ShowHelp    bool
	ShowVersion bool
}

// runMode 是 CLI 的运行方式。
type runMode int

const (
	// modeREPL 是交互式行式 REPL（TUI 落地前的默认交互方式）。
	modeREPL runMode = iota
	// modePrompt 是单次执行：发一条提示词，打印结果，退出。
	modePrompt
	// modeSubcommand 是本地子命令（doctor/skills/plugins/commands），用完即退。
	modeSubcommand
)

// parsedSubcommand 是本地子命令的名字与参数。
type parsedSubcommand struct {
	Name string
	Args []string
}

// parseInvocation 解析命令行参数。
//
// 规则与原版 ZCode 对齐：
//   - 无参数 → 交互模式；
//   - `-p/--prompt <text>` → 单次执行；
//   - 首个非选项参数恰好是已知子命令 → 子命令；
//   - 其余非选项参数 → 拼成单次执行的提示词（兼容 `cofellow-cli "问题"`）；
//   - 未知选项 → 报错，绝不当作提示词发给模型。
func parseInvocation(args []string) (invocation, *parsedSubcommand, error) {
	inv := invocation{Mode: modeREPL}
	var positional []string

	// 首个参数是已知子命令时，后续参数原样交给子命令解析：
	// 子命令有自己的选项（如 browser 的 --session / --launch-arg），
	// 不能被全局选项解析器当成未知选项拒绝。
	if len(args) > 0 && isSubcommand(args[0]) {
		return inv, &parsedSubcommand{Name: args[0], Args: args[1:]}, nil
	}

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			inv.ShowHelp = true
			return inv, nil, nil
		case arg == "-v" || arg == "--version":
			inv.ShowVersion = true
			return inv, nil, nil
		case arg == "-p" || arg == "--prompt":
			if i+1 >= len(args) {
				return inv, nil, fmt.Errorf("%s 需要一个参数", arg)
			}
			i++
			inv.Prompt = args[i]
			inv.Mode = modePrompt
		case strings.HasPrefix(arg, "--prompt="):
			inv.Prompt = strings.TrimPrefix(arg, "--prompt=")
			inv.Mode = modePrompt
		case arg == "-c" || arg == "--continue":
			inv.Continue = true
		case arg == "--resume":
			if i+1 >= len(args) {
				return inv, nil, fmt.Errorf("%s 需要一个会话 ID", arg)
			}
			i++
			inv.ResumeID = args[i]
		case strings.HasPrefix(arg, "--resume="):
			inv.ResumeID = strings.TrimPrefix(arg, "--resume=")
		case arg == "--no-color":
			inv.NoColor = true
		case arg == "--":
			// 之后的全部按位置参数处理，不再解析选项。
			positional = append(positional, args[i+1:]...)
			i = len(args)
		case strings.HasPrefix(arg, "-"):
			return inv, nil, fmt.Errorf("未知选项 %q（用 --help 查看用法）", arg)
		default:
			// 全局选项之后遇到已知子命令：剩余参数原样交给子命令，
			// 避免子命令自己的选项（--session / --launch-arg）被当成未知选项。
			if len(positional) == 0 && isSubcommand(arg) {
				return inv, &parsedSubcommand{Name: arg, Args: args[i+1:]}, nil
			}
			positional = append(positional, arg)
		}
	}

	// 首个位置参数是已知子命令时走子命令分支。
	if len(positional) > 0 {
		if isSubcommand(positional[0]) {
			return inv, &parsedSubcommand{Name: positional[0], Args: positional[1:]}, nil
		}
		// 不是子命令：整串当作提示词，兼容 `cofellow-cli "帮我看看这个 bug"`。
		inv.Prompt = strings.Join(positional, " ")
		inv.Mode = modePrompt
	}

	// -p 与位置参数同时给出时，位置参数视为多余的输入（保持 -p 优先）。
	if inv.Mode == modePrompt && inv.Prompt == "" && len(positional) > 0 {
		inv.Prompt = strings.Join(positional, " ")
	}
	return inv, nil, nil
}

// subcommands 是本地子命令清单，按字母序。
//
// 与 `--help` 的输出共用同一份声明，避免「文档里有、实现里没有」。
var subcommands = []subcommandSpec{
	{Name: "acp", Summary: "以 ACP（Agent Client Protocol）模式运行，供编辑器驱动"},
	{Name: "browser", Summary: "用持久化浏览器打开/操作网页（默认 headless + 静音）"},
	{Name: "commands", Summary: "列出当前可用的斜杠命令"},
	{Name: "doctor", Summary: "检查运行时环境与配置"},
	{Name: "skills", Summary: "列出已加载的技能"},
	{Name: "version", Summary: "打印版本信息"},
}

type subcommandSpec struct {
	Name    string
	Summary string
}

func isSubcommand(name string) bool {
	for _, s := range subcommands {
		if s.Name == name {
			return true
		}
	}
	return false
}

// printHelp 打印帮助。斜杠命令部分直接读 internal/command 目录，
// 与桌面端、Web 端共用同一份权威数据，不另写一份文案。
func printHelp() {
	fmt.Fprintf(stdout, "CoFellow CLI %s — 终端 AI 编程助手\n\n", buildinfo.EffectiveVersion())
	fmt.Fprintln(stdout, "用法:")
	fmt.Fprintln(stdout, "  cofellow-cli                  进入交互模式")
	fmt.Fprintln(stdout, "  cofellow-cli -p <提示词>      单次执行后退出")
	fmt.Fprintln(stdout, "  cofellow-cli <提示词>         同上（位置参数形式）")
	fmt.Fprintln(stdout, "  cofellow-cli <命令> [参数]    执行本地子命令")
	fmt.Fprintln(stdout)

	fmt.Fprintln(stdout, "选项:")
	fmt.Fprintln(stdout, "  -p, --prompt <text>   单次执行一条提示词")
	fmt.Fprintln(stdout, "  -c, --continue        恢复当前目录最近的会话")
	fmt.Fprintln(stdout, "      --resume <id>     恢复指定会话")
	fmt.Fprintln(stdout, "      --no-color        禁用 ANSI 颜色")
	fmt.Fprintln(stdout, "  -h, --help            显示本帮助")
	fmt.Fprintln(stdout, "  -v, --version         显示版本")
	fmt.Fprintln(stdout)

	fmt.Fprintln(stdout, "子命令:")
	for _, s := range subcommands {
		fmt.Fprintf(stdout, "  %-10s %s\n", s.Name, s.Summary)
	}
	fmt.Fprintln(stdout)

	fmt.Fprintln(stdout, "斜杠命令（交互模式内使用）:")
	gate := command.Gate{Surface: command.SurfaceCLI}
	for _, e := range command.Available(gate) {
		fmt.Fprintf(stdout, "  %-34s %s\n", e.Usage, e.Summary)
	}
	fmt.Fprintln(stdout)
	fmt.Fprintln(stdout, "用 /help <command> 查看某条斜杠命令的详细说明。")
}

// shouldUseColor 判断是否应该输出 ANSI 颜色。
//
// 规则：显式 --no-color 一律关闭；stdout 不是终端（重定向/管道）时也关闭，
// 否则 `cofellow-cli -p ... > out.txt` 会在文件里留下一堆转义序列。
func shouldUseColor(inv invocation, stdoutIsTerminal bool) bool {
	if inv.NoColor {
		return false
	}
	return stdoutIsTerminal
}

// printVersion 打印版本与平台信息。
func printVersion() {
	fmt.Fprintf(stdout, "CoFellow CLI %s\n", buildinfo.EffectiveVersion())
	fmt.Fprintf(stdout, "  Go:       %s\n", runtime.Version())
	fmt.Fprintf(stdout, "  Platform: %s/%s\n", runtime.GOOS, runtime.GOARCH)
	fmt.Fprintf(stdout, "  CGO:      0（纯 Go 静态二进制）\n")
}
