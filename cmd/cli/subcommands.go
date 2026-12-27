package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/agent"
	"liyp.cc/cofellow/internal/buildinfo"
	"liyp.cc/cofellow/internal/command"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/session"
)

// 本地子命令的实现。它们不进入 REPL，用完即退。
//
// 分成「不依赖 Runtime」的一类（version/commands）与「需要 Runtime」
// 的一类（doctor/skills）：后者复用已装配好的运行时，避免为了打印
// 一份技能清单再初始化一遍内核。

// runSubcommand 执行子命令并返回退出码。
func runSubcommand(spec *parsedSubcommand, rt *agent.Runtime) int {
	switch spec.Name {
	case "version":
		printVersion()
		return 0
	case "commands":
		return runCommandsSubcommand(spec.Args)
	case "browser":
		return runBrowserSubcommand(spec.Args)
	case "doctor":
		return runDoctorSubcommand(rt)
	case "skills":
		return runSkillsSubcommand(rt, spec.Args)
	default:
		fmt.Fprintf(os.Stderr, "未知子命令 %q（用 --help 查看用法）\n", spec.Name)
		return 1
	}
}

// runCommandsSubcommand 列出当前可用的斜杠命令。
//
// 默认只列可见命令；`--all` 连隐藏命令一起列，`--json` 输出机器可读格式。
func runCommandsSubcommand(args []string) int {
	all := false
	for _, a := range args {
		switch a {
		case "--all":
			all = true
		case "--json":
			return printCommandsJSON()
		default:
			fmt.Fprintf(os.Stderr, "未知参数 %q（用 --help 查看用法）\n", a)
			return 1
		}
	}

	gate := command.Gate{Surface: command.SurfaceCLI}
	entries := command.Available(gate)
	if all {
		entries = command.Catalog()
	}
	fmt.Fprintf(stdout, "可用斜杠命令（%s）：\n", surfaceLabel(command.SurfaceCLI))
	for _, e := range entries {
		surfaces := ""
		if len(e.Surfaces) > 0 {
			names := make([]string, len(e.Surfaces))
			for i, s := range e.Surfaces {
				names[i] = string(s)
			}
			surfaces = " [" + strings.Join(names, ",") + "]"
		}
		fmt.Fprintf(stdout, "  %-34s %s%s\n", e.Usage, e.Summary, surfaces)
	}
	fmt.Fprintln(stdout, "\n另可从这些目录加载自定义命令：")
	for _, dir := range command.CustomDirs(".", ".", config.AppHome()) {
		fmt.Fprintf(stdout, "  %s（%s）\n", dir.Path, dir.Source)
	}
	return 0
}

// printCommandsJSON 输出 JSON 形式的命令目录（供脚本消费）。
func printCommandsJSON() int {
	gate := command.Gate{Surface: command.SurfaceCLI}
	entries := command.Available(gate)
	var b strings.Builder
	b.WriteString("[\n")
	for i, e := range entries {
		aliases := "[]"
		if len(e.Aliases) > 0 {
			quoted := make([]string, len(e.Aliases))
			for j, a := range e.Aliases {
				quoted[j] = `"` + a + `"`
			}
			aliases = "[" + strings.Join(quoted, ",") + "]"
		}
		fmt.Fprintf(&b, `  {"name":%q,"usage":%q,"summary":%q,"kind":%q,"aliases":%s}`,
			e.Name, e.Usage, e.Summary, string(e.Kind), aliases)
		if i < len(entries)-1 {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	b.WriteString("]")
	fmt.Fprintln(stdout, b.String())
	return 0
}

// runDoctorSubcommand 检查运行时环境。
//
// 输出「可以直接复制去报 bug」的诊断信息：版本、平台、配置路径、
// 模型来源、技能与工具数量、关键目录是否存在、配置是否可读。
func runDoctorSubcommand(rt *agent.Runtime) int {
	fmt.Fprintln(stdout, "CoFellow CLI 环境检查")
	fmt.Fprintln(stdout, "─────────────────────")
	fmt.Fprintf(stdout, "版本          %s\n", buildinfo.EffectiveVersion())
	fmt.Fprintf(stdout, "Go / 平台     %s / %s-%s\n", runtime.Version(), runtime.GOOS, runtime.GOARCH)
	fmt.Fprintf(stdout, "AppHome       %s\n", config.AppHome())
	fmt.Fprintf(stdout, "工作目录      %s\n", cwdOrDot())

	if rt == nil {
		fmt.Fprintln(stdout, "\n⚠️ 运行时未初始化，后续检查跳过")
		return 1
	}

	if rt.Config != nil {
		fmt.Fprintf(stdout, "模型          %s\n", rt.Config.Model.ModelName)
		fmt.Fprintf(stdout, "BaseURL       %s\n", rt.Config.Model.BaseURL)
		fmt.Fprintf(stdout, "权限模式      %s\n", rt.Config.Permission.Mode)
	} else {
		fmt.Fprintln(stdout, "配置          未加载")
	}

	skills := rt.SkillRegistry().List()
	fmt.Fprintf(stdout, "技能          %d 个\n", len(skills))
	tools := rt.Registry.List()
	fmt.Fprintf(stdout, "工具          %d 个\n", len(tools))

	// 关键目录：只报存在与否，不擅自创建——doctor 应是只读的。
	fmt.Fprintln(stdout, "\n目录:")
	for _, dir := range []struct{ label, path string }{
		{"配置", config.AppHome()},
		{"日志", filepath.Join(config.AppHome(), "logs")},
		{"会话", filepath.Join(config.AppHome(), "sessions")},
		{"用户技能", filepath.Join(config.AppHome(), "skills")},
		{"用户命令", filepath.Join(config.AppHome(), "commands")},
	} {
		if _, err := os.Stat(dir.path); err == nil {
			fmt.Fprintf(stdout, "  ✓ %-8s %s\n", dir.label, dir.path)
		} else {
			fmt.Fprintf(stdout, "  ✗ %-8s %s（不存在）\n", dir.label, dir.path)
		}
	}

	// 自定义命令：数量与来源，帮用户确认「我放的文件有没有被认出来」。
	custom := command.LoadCustom(command.CustomDirs(".", ".", config.AppHome()))
	fmt.Fprintf(stdout, "\n自定义命令    %d 个\n", len(custom))
	if len(custom) > 0 {
		names := make([]string, len(custom))
		for i, c := range custom {
			names[i] = "/" + c.Name
		}
		sort.Strings(names)
		fmt.Fprintf(stdout, "              %s\n", strings.Join(names, " "))
	}
	return 0
}

// runSkillsSubcommand 列出已加载技能。
func runSkillsSubcommand(rt *agent.Runtime, args []string) int {
	if rt == nil {
		fmt.Fprintln(os.Stderr, "运行时未初始化")
		return 1
	}
	list := rt.SkillRegistry().List()
	fmt.Fprintf(stdout, "已加载技能（%d 个）：\n", len(list))
	for _, s := range list {
		src := ""
		if s.Source != "" {
			src = "（" + string(s.Source) + "）"
		}
		fmt.Fprintf(stdout, "  %-32s %s%s\n", s.Name, s.Description, src)
	}
	if len(args) > 0 {
		// 带参数时按名字过滤，方便脚本里 `skills | grep`。
		filter := strings.ToLower(args[0])
		var matched []string
		for _, s := range list {
			if strings.Contains(strings.ToLower(s.Name), filter) {
				matched = append(matched, s.Name)
			}
		}
		if len(matched) == 0 {
			fmt.Fprintf(stdout, "\n没有名字包含 %q 的技能\n", args[0])
			return 1
		}
	}
	return 0
}

// restoreSession 按 -c / --resume 的意图恢复会话。
//
// 两者都找不到时返回错误而不是静默新建：用户要求恢复却拿到一个空会话，
// 第一反应会是「历史丢了」，比直接报错更难排查。
func restoreSession(rt *agent.Runtime, inv invocation, fallback *session.Session) (*session.Session, error) {
	if rt == nil || rt.SessStore == nil {
		return nil, fmt.Errorf("会话存储不可用")
	}
	if inv.ResumeID != "" {
		sess, err := rt.SessStore.LoadSession(inv.ResumeID)
		if err != nil {
			return nil, fmt.Errorf("找不到会话 %s: %w", inv.ResumeID, err)
		}
		return sess, nil
	}
	// -c：当前工作区最近的会话（按更新时间）。
	metas, err := rt.SessStore.ListSessions()
	if err != nil {
		return nil, fmt.Errorf("读取会话列表失败: %w", err)
	}
	cwd := cwdOrDot()
	var best *session.Session
	var bestAt time.Time
	for _, m := range metas {
		if m.WorkspacePath != cwd && m.WorkspacePath != "." {
			continue
		}
		sess, lerr := rt.SessStore.LoadSession(m.ID)
		if lerr != nil {
			continue
		}
		if best == nil || m.UpdatedAt.After(bestAt) {
			best, bestAt = sess, m.UpdatedAt
		}
	}
	if best == nil {
		return nil, fmt.Errorf("当前目录没有可恢复的会话（%s）", cwd)
	}
	return best, nil
}

// surfaceLabel 把端标识转成用户可读的中文标签。
func surfaceLabel(s command.Surface) string {
	switch s {
	case command.SurfaceDesktop:
		return "桌面端"
	case command.SurfaceCLI:
		return "CLI"
	case command.SurfaceWeb:
		return "Web"
	default:
		return string(s)
	}
}

func cwdOrDot() string {
	if wd, err := os.Getwd(); err == nil {
		return wd
	}
	return "."
}
