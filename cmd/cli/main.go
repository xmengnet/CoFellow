package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"liyp.cc/cofellow/internal/agent"
	"liyp.cc/cofellow/internal/agent/service"
	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/automation"
	"liyp.cc/cofellow/internal/command"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/machine"
	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/core/plan"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/importer/zcode"
	"liyp.cc/cofellow/internal/logging"
	"liyp.cc/cofellow/internal/project"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/skills"
	"liyp.cc/cofellow/internal/tui"

	"golang.org/x/term"
)

// printWrappedList 按终端宽度打印逗号分隔的列表，续行缩进对齐前缀。
//
// 为什么不能直接一行打完：技能/工具动辄几十个，一行远超终端宽度，
// 终端会在任意位置硬折行，把 "source-command-zcf-git-commit" 劈成
// "source-comma" + "nd-zcf-git-commit"，看起来像乱码。
func printWrappedList(prefix string, items []string) {
	width := terminalColumns()
	indent := strings.Repeat(" ", tui.StringWidth(prefix))
	line := prefix
	lineWidth := tui.StringWidth(prefix)
	first := true
	for _, item := range items {
		piece := item
		if !first {
			piece = ", " + item
		}
		pw := tui.StringWidth(piece)
		if lineWidth+pw > width && !first {
			fmt.Fprintln(stdout, line)
			line = indent + item
			lineWidth = tui.StringWidth(indent) + tui.StringWidth(item)
			first = false
			continue
		}
		line += piece
		lineWidth += pw
		first = false
	}
	fmt.Fprintln(stdout, line)
}

// terminalColumns 返回终端列数；拿不到时回落到 80。
func terminalColumns() int {
	if w, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil && w > 0 {
		return w
	}
	return 80
}

// ANSI 彩色终端输出辅助
const (
	colorReset  = "\033[0m"
	colorBold   = "\033[1m"
	colorDim    = "\033[2m"
	colorCyan   = "\033[36m"
	colorGreen  = "\033[32m"
	colorYellow = "\033[33m"
	colorGray   = "\033[90m"
)

func main() {
	// 先解析参数：--help / --version / 本地子命令都不该付出初始化运行时的代价
	// （原来任何参数都会被拼成提示词发给模型，连 --help 都会消耗一次 API 调用）。
	inv, sub, err := parseInvocation(os.Args[1:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "cofellow-cli: %v\n", err)
		os.Exit(2)
	}

	// ACP 子命令必须在任何输出之前分派：它要把 stdout 独占给协议帧，
	// 晚一步（哪怕只是打一行横幅）就会污染 JSON-RPC 流。
	if sub != nil && sub.Name == "acp" {
		os.Exit(runACPSubcommand(sub.Args))
	}

	// 重定向/管道时关闭颜色：否则输出重定向到文件会带着转义序列。
	if !shouldUseColor(inv, stdoutIsTerminal()) {
		disableColor()
	}

	switch {
	case inv.ShowHelp:
		printHelp()
		return
	case inv.ShowVersion:
		printVersion()
		return
	}
	// 不依赖 Runtime 的子命令先处理。
	if sub != nil && (sub.Name == "version" || sub.Name == "commands" || sub.Name == "browser") {
		os.Exit(runSubcommand(sub, nil))
	}

	closeLog := logging.Init(logging.Options{Dir: filepath.Join(config.AppHome(), "logs")})
	defer closeLog()
	// CLI 的终端观感不变；错误另落一份文件，便于事后与桌面端日志对照。
	log.SetOutput(io.MultiWriter(logging.StdLogWriter(), os.Stderr))

	ctx, cancelAll := context.WithCancel(context.Background())
	defer cancelAll()

	// 中断：Ctrl+C 只停止当前轮次，不退出程序（与原版 CLI 的 app.interrupt 语义一致）。
	// 真正的退出靠 Ctrl+D / /exit / EOF。
	stopSignals := make(chan os.Signal, 1)
	signal.Notify(stopSignals, os.Interrupt)
	defer signal.Stop(stopSignals)

	os.Exit(runApp(ctx, cancelAll, inv, sub, stopSignals))
}

// runApp 装配运行时并进入对应模式，返回进程退出码。
func runApp(ctx context.Context, cancelAll context.CancelFunc, inv invocation, sub *parsedSubcommand, stopSignals <-chan os.Signal) int {
	defer cancelAll()

	// 非交互模式不打横幅：单次执行与子命令的输出要保持干净（可被管道消费）。
	// 只有「交互 REPL」才打横幅与清单；子命令与单次执行的输出必须保持干净，
	// 才能被脚本与管道直接消费。
	interactive := inv.Mode == modeREPL && sub == nil
	// TUI 模式下 stdout 归渲染器独占：任何 fmt.Fprintf(stdout, ...) 都会
	// 插进画面中间（实测表现为「[AgentPhase: ...]」出现在对话区、光标错位）。
	// 需要给用户看的进度由 TUI 的状态栏承担。
	tuiMode := shouldUseTUI(inv, sub)
	if interactive {
		fmt.Fprintf(stdout, "%s%s==================================================%s\n", colorBold, colorCyan, colorReset)
		fmt.Fprintf(stdout, "%s🚀 %s - AI Coding Partner (Pure Go Native)%s\n", colorBold, config.AppName, colorReset)
		fmt.Fprintf(stdout, "   Platform: Linux | CGO_ENABLED=0 | Zero C Dependency\n")
		fmt.Fprintf(stdout, "%s==================================================%s\n", colorCyan, colorReset)
	}

	// CLI 的正文渲染走 TurnSink（每轮在 runTurn 里装到 ctx 上），
	// 不再经 StreamCallbacks.OnText/OnReasoning——那是 P0 之前的父轮通道。
	// Callbacks 只剩子代理/工具事件：CLI 目前不渲染这两类，保持 nil。
	rt, err := agent.NewRuntime(ctx, agent.RuntimeConfig{
		WorkspacePath: ".",
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "运行时初始化失败: %v\n", err)
		return 1
	}
	defer rt.Close()

	// 定时任务的项目归属：CLI 没有伙伴，但项目解析与桌面/Web 保持一致，
	// CronCreate 的 project_path 才能落到已登记项目。
	targetByPath, targetByID := agent.NewProjectTargetResolvers(project.NewStore(), func() string {
		if rt.Config != nil {
			return rt.Config.Permission.Mode
		}
		return ""
	})
	rt.SetAutomationProjectResolvers(targetByPath, targetByID)

	if interactive {
		fmt.Fprintf(stdout, "%s[Config]%s AppHome: %s | Model: %s%s%s | BaseURL: %s\n",
			colorDim, colorReset, config.AppHome(), colorBold, rt.Config.Model.ModelName, colorReset, rt.Config.Model.BaseURL)
	}

	// 外部改写 ~/.cofellow/config.json 后自动生效（与桌面/Web 同一行为）。
	// CLI 没有 UI 投影：模型胶囊之类都是每轮现读的，回调里只打一行提示，
	// 让用户在终端里能看到「刚刚的改动被热加载了」，而不是以为要重启。
	rt.WatchConfig(ctx, 0, func(next *config.AppConfig) {
		if tuiMode {
			// TUI 正在接管屏幕：这里写一行就会把画面打乱。
			// 模型名在状态栏里，下一轮起生效。
			return
		}
		fmt.Fprintf(stdout, "%s[Config]%s 检测到配置文件变化，已热加载: %s%s%s @ %s\n",
			colorDim, colorReset, colorBold, next.Model.ModelName, colorReset, next.Model.BaseURL)
	})

	if interactive {
		skillsList := rt.SkillRegistry().List()
		if len(skillsList) > 0 {
			names := make([]string, len(skillsList))
			for i, sk := range skillsList {
				names[i] = sk.Name
			}
			printWrappedList(fmt.Sprintf("✨ 已发现并加载技能 (%d 个): ", len(skillsList)), names)
		}

		toolNames := make([]string, 0, len(rt.Registry.List()))
		for _, tool := range rt.Registry.List() {
			toolNames = append(toolNames, tool.Name)
		}
		printWrappedList(fmt.Sprintf("🛠️  已就绪核心工具 (%d 个): ", len(toolNames)), toolNames)
		fmt.Fprintf(stdout, "\n%s--------------------------------------------------%s\n", colorDim, colorReset)
	}

	currentSession, _ := rt.EnsureDefaultSession(".")

	// planCtrlFor 解析会话的计划控制器，必须与工具执行期解析到同一对象。
	//
	// 工具经 tools.ContextWithSession 拿到会话 ID 后走 rt.PlanReg.For(sessionID)；
	// 直接读 rt.PlanCtrl 会落到兜底实例上，导致交互答复发给了另一个对象。
	planCtrlFor := func(sessionID string) *plan.Controller {
		if rt.PlanReg != nil {
			return rt.PlanReg.For(sessionID)
		}
		return rt.PlanCtrl
	}

	// 内核服务层（kernel-ui-decoupling-spec.md §10.3）：CLI 是第一个非 GUI adapter，
	// 轮次编排、准入排队、落盘与错误分类全部走 service，不再自写一套。
	//
	// runner 必须走 NewSessionRunner：插件/MCP 工具只注入每会话注册表（不进
	// 全局 Registry），返回共享的 rt.TurnLoop 会让 CLI 完全看不到 mcp__*/插件
	// 工具，热更新也不生效。与桌面/Web/手机同一入口。
	var phaseMu sync.Mutex
	phaseAttached := make(map[*loop.TurnLoop]bool)
	attachPhaseListener := func(tl *loop.TurnLoop) {
		if !interactive || tl == nil {
			return
		}
		phaseMu.Lock()
		defer phaseMu.Unlock()
		if phaseAttached[tl] {
			return
		}
		phaseAttached[tl] = true
		tl.Machine().AddListener(func(from, to machine.TurnPhase) {
			if to == machine.PhaseStreaming || to == machine.PhaseAwaitingModelResponse {
				return
			}
			if tuiMode {
				// TUI 正在接管屏幕，这里写一行就会把画面打乱。
				return
			}
			fmt.Fprintf(stdout, "\n%s[AgentPhase: %s -> %s]%s\n", colorDim, from, to, colorReset)
		})
	}
	runners := func(sessionID, workspacePath string) agentsession.TurnRunner {
		runner := rt.NewSessionRunner(sessionID, workspacePath)
		if runner == nil {
			// 运行时未就绪（极简测试/异常装配）时保持旧回退，不让 CLI 直接崩。
			return rt.TurnLoop
		}
		if tl, ok := runner.(*loop.TurnLoop); ok {
			attachPhaseListener(tl)
		}
		return runner
	}
	reqBroker := permission.NewRequestBroker()
	svc := service.New(service.Deps{
		Seats:   agentsession.NewRegistry(0),
		Runners: runners,
		Store:   rt.SessStore,
		Broker:  reqBroker,
		Plans:   planCtrlFor,
	})
	// 审批策略（无交互兜底）：stdin 不是终端时一律拒绝，绝不静默放行；
	// ZCODE_CLI_ALLOW_TOOLS 逗号名单是预批白名单，命中直接放行（脚本模式用）。
	// 交互式终端走事件流：permission.asked / question.asked / plan.approval.asked
	// 到达时在终端提问，按 RequestID 回答（svc.Respond*）。
	rt.SetPermissionBroker(reqBroker)
	rt.SetActiveSessionIDProvider(func() string { return currentSession.ID })

	// 自动化/闲时任务复用同一套轮次编排与事件流；调度循环在装配完成后才启动。
	rt.SetTurnService(svc)
	rt.StartAutomation(ctx)

	// 状态机流转监听已随 runner 在 attachPhaseListener 里挂载：
	// 每会话一个 TurnLoop，不能只监听 rt.TurnLoop（那已不是执行实例）。

	// stdin 归属串行：REPL 空闲时主线程读；轮次执行期间事件协程读（审批/提问应答）。
	// 两个阶段用同一个 reader，避免多层缓冲抢走对方的字节。
	reader := bufio.NewReader(os.Stdin)

	// 恢复会话：-c 取当前目录最近的一个，--resume 取指定 ID。
	// 找不到时明确报错退出，不静默新建——用户要求恢复却拿到一个空会话
	// 会以为历史丢了。
	if inv.Continue || inv.ResumeID != "" {
		restored, rerr := restoreSession(rt, inv, currentSession)
		if rerr != nil {
			fmt.Fprintf(os.Stderr, "%v\n", rerr)
			return 1
		}
		currentSession = restored
		if interactive {
			fmt.Fprintf(stdout, "↩️  已恢复会话 %s\n", currentSession.ID)
		}
	}

	// 需要运行时的子命令（doctor / skills）。
	if sub != nil {
		return runSubcommand(sub, rt)
	}

	// 单次执行：一条提示词、打印结果、退出。
	if inv.Mode == modePrompt {
		if strings.TrimSpace(inv.Prompt) == "" {
			fmt.Fprintln(os.Stderr, "cofellow-cli: 提示词为空")
			return 2
		}
		runTurn(svc, reader, currentSession, inv.Prompt, inv.Prompt, stopSignals)
		return 0
	}

	// TUI 优先：stdin/stdout 都是终端时走内联差量渲染。
	// 管道、CI、--no-tui（COFELLOW_NO_TUI）时自动回落到行式 REPL，
	// 保证 `echo "问题" | cofellow-cli` 这类用法不受影响。
	if tuiMode {
		info := resolveTUIInfo(currentSession, rt.Config.Model.ModelName)
		if code, ok := runTUI(svc, currentSession, rt, info, stopSignals); ok {
			return code
		}
		// raw mode 不可用：静默回落，不要在这里报错打断用户。
	}

	// 交互式多轮 REPL（TUI 的回落路径）
	fmt.Fprintf(stdout, "\n✨ 输入你的编程任务或问题 (输入 %s/help%s 查看指令，%s/exit%s 退出)\n", colorBold, colorReset, colorBold, colorReset)

	for {
		fmt.Fprintf(stdout, "\n%s%s>>>%s ", colorBold, colorGreen, colorReset)
		line, rerr := reader.ReadString('\n')
		if rerr != nil && line == "" {
			break
		}
		input := strings.TrimSpace(line)
		if input == "" {
			continue
		}

		switch {
		case input == "/exit" || input == "/quit":
			fmt.Fprintln(stdout, "👋 感谢使用 CoFellow，再见！")
			return 0
		case input == "/new":
			currentSession, _ = rt.SessStore.CreateSession(".", "New CLI Session")
			fmt.Fprintf(stdout, "✨ 已创建新会话: %s\n", currentSession.ID)
			continue
		case input == "/skills":
			listSkills(rt)
			continue
		case input == "/agents":
			insts := rt.SubagentMgr.List()
			fmt.Fprintf(stdout, "🤖 子智能体运行实例 (%d 个):\n", len(insts))
			if len(insts) == 0 {
				fmt.Fprintln(stdout, "  (暂无活动的子智能体)")
			}
			for _, inst := range insts {
				fmt.Fprintf(stdout, "  • [%s] 类型: %s | 状态: %s | 描述: %s\n", inst.ID, inst.Type, inst.GetStatus(), inst.Description)
			}
			continue
		case strings.HasPrefix(input, "/cron"):
			// /cron             列出当前工作区任务
			// /cron run <id>    立即运行
			// /cron pause <id>  暂停 / 恢复
			// /cron del <id>    删除
			// /cron history [id] 运行历史
			args := strings.Fields(input)
			sub := ""
			if len(args) > 1 {
				sub = args[1]
			}
			target := ""
			if len(args) > 2 {
				target = args[2]
			}
			switch sub {
			case "":
				res, _ := automation.NewCronListTool(rt.Scheduler).Execute(ctx, nil)
				fmt.Fprintf(stdout, "⏰ 自动化调度列表:\n%s\n", res)
			case "run":
				if target == "" {
					fmt.Fprintln(stdout, "用法: /cron run <id>")
					break
				}
				if err := rt.Scheduler.Trigger(ctx, target); err != nil {
					fmt.Fprintf(stdout, "⚠️ 立即运行失败: %v\n", err)
				} else {
					fmt.Fprintln(stdout, "✅ 已立即运行（不改变原定时计划）")
				}
			case "pause", "resume":
				if target == "" {
					fmt.Fprintln(stdout, "用法: /cron pause <id>")
					break
				}
				status, err := rt.Scheduler.TogglePause(target)
				if err != nil {
					fmt.Fprintf(stdout, "⚠️ 切换失败: %v\n", err)
				} else {
					fmt.Fprintf(stdout, "✅ 任务状态已切换为 %s\n", status)
				}
			case "del":
				if target == "" {
					fmt.Fprintln(stdout, "用法: /cron del <id>")
					break
				}
				if err := rt.Scheduler.DeleteTask(target); err != nil {
					fmt.Fprintf(stdout, "⚠️ 删除失败: %v\n", err)
				} else {
					fmt.Fprintf(stdout, "✅ 已删除任务 %s\n", target)
				}
			case "history":
				if target == "" {
					fmt.Fprintln(stdout, "用法: /cron history <id>")
					break
				}
				runs, err := rt.Scheduler.Store().ListRuns(target, 20)
				if err != nil {
					fmt.Fprintf(stdout, "⚠️ 查询失败: %v\n", err)
					break
				}
				if len(runs) == 0 {
					fmt.Fprintln(stdout, "(暂无运行记录)")
					break
				}
				for _, r := range runs {
					sched := "—"
					if r.ScheduledAt != nil {
						sched = r.ScheduledAt.Format("01-02 15:04")
					}
					fmt.Fprintf(stdout, "  • %s | %s | %s | %s | 会话 %s\n",
						sched, r.Trigger, r.DispatchStatus, r.Outcome, r.SessionID)
					if r.Error != "" {
						fmt.Fprintf(stdout, "    错误: %s\n", r.Error)
					}
				}
			default:
				fmt.Fprintln(stdout, "用法: /cron [run|pause|del|history] [id]")
			}
			continue
		case strings.HasPrefix(input, "/offpeak"):
			args := strings.Fields(input)
			sub := ""
			if len(args) > 1 {
				sub = args[1]
			}
			target := ""
			if len(args) > 2 {
				target = args[2]
			}
			switch sub {
			case "":
				res, _ := automation.NewOffPeakListTool(rt.OffPeakQueue).Execute(ctx, nil)
				fmt.Fprintf(stdout, "🌙 闲时/低峰任务队列:\n%s\n", res)
			case "run":
				task, err := rt.RunNextOffPeak(ctx)
				if err != nil {
					fmt.Fprintf(stdout, "⚠️ 消费失败: %v\n", err)
				} else if task == nil {
					fmt.Fprintln(stdout, "(队列为空)")
				} else {
					fmt.Fprintf(stdout, "✅ 已执行 %s，状态 %s\n", task.ID, task.Status)
				}
			case "cancel":
				if target == "" {
					fmt.Fprintln(stdout, "用法: /offpeak cancel <id>")
					break
				}
				if !rt.OffPeakQueue.Cancel(target) {
					fmt.Fprintln(stdout, "⚠️ 该任务已在执行或已结束，无法取消")
				} else {
					fmt.Fprintf(stdout, "✅ 已取消 %s\n", target)
				}
			default:
				fmt.Fprintln(stdout, "用法: /offpeak [run|cancel] [id]")
			}
			continue
		case input == "/plan":
			content, prompts, status := planCtrlFor(currentSession.ID).GetPlan()
			fmt.Fprintf(stdout, "📋 规划状态: %s\n", status)
			if content != "" {
				fmt.Fprintf(stdout, "--- 方案正文 ---\n%s\n----------------\n", content)
			}
			if len(prompts) > 0 {
				fmt.Fprintf(stdout, "申请权限 (%d 项):\n", len(prompts))
				for _, p := range prompts {
					fmt.Fprintf(stdout, "  • [%s] %s\n", p.Tool, p.Prompt)
				}
			}
			continue
		case input == "/approve":
			if err := planCtrlFor(currentSession.ID).ApprovePlan(); err != nil {
				fmt.Fprintf(stdout, "⚠️ 审批失败: %v\n", err)
			} else {
				fmt.Fprintln(stdout, "✅ 方案已批准！模型可开始执行修改操作。")
			}
			continue
		case input == "/import":
			importer := zcode.NewZCodeImporter("")
			if !importer.DetectZCodeInstallation() {
				fmt.Fprintln(stdout, "⚠️ 未检测到本地原生 ZCode 目录 (~/.zcode)")
				continue
			}
			det, err := importer.Detect()
			if err != nil {
				fmt.Fprintf(stdout, "❌ 检测失败: %v\n", err)
				continue
			}
			fmt.Fprintf(stdout, "📦 可导入：%d 条记忆、%d 个任务，分布在 %d 个项目\n",
				det.MemoryCount, det.SessionCount, len(det.Projects))
			// CLI 保持「全量导入」语义：逐项勾选只在图形界面提供。
			res, err := importer.Import(zcode.ImportOptions{
				Selection: zcode.ImportSelection{Memories: true, Sessions: true},
			}, rt.SessStore)
			if err != nil {
				fmt.Fprintf(stdout, "❌ 导入错误: %v\n", err)
				continue
			}
			fmt.Fprintf(stdout, "✅ 成功无损导入 %d 条记忆、%d 个任务 (Zero mutation)\n",
				res.MemoriesImported, res.SessionsImported)
			if len(res.Errors) > 0 {
				fmt.Fprintf(stdout, "⚠️ %d 项失败，首个错误: %s\n", len(res.Errors), res.Errors[0])
			}
			continue
		case strings.HasPrefix(input, "/help"):
			// 帮助文案唯一来源是 internal/command：桌面端与 CLI 输出同一份目录。
			fmt.Fprintln(stdout, command.Help(strings.TrimSpace(strings.TrimPrefix(input, "/help")), command.Gate{}))
			continue
		case strings.HasPrefix(input, "/"):
			cmdName := strings.TrimPrefix(strings.Fields(input)[0], "/")
			args := strings.TrimSpace(strings.TrimPrefix(input, strings.Fields(input)[0]))

			// 1) 别名归一：/continue → resume、/btw → side 等。
			if inv, ok := command.Parse(input); ok && inv.Known && inv.Name != cmdName {
				switch inv.Name {
				case "skills":
					fmt.Fprintln(stdout, "（/skills 已由上面的分支处理）")
					continue
				case "side":
					fmt.Fprintln(stdout, "⚠️ 辅助对话（/side、/btw）目前只在桌面端提供")
					continue
				}
				cmdName = inv.Name
			}

			// 2) 技能：`/ + 技能名` 与 `/skill <name>` 是同一语义。
			if sk, ok := rt.SkillRegistry().Get(cmdName); ok {
				fmt.Fprintf(stdout, "📖 装载技能 [%s]...\n", sk.Name)
				prompt := skillPrompt(sk, args)
				runTurn(svc, reader, currentSession, prompt, input, stopSignals)
				continue
			}

			// 3) 自定义命令（.cofellow/commands/*.md）：展开模板发给模型。
			if custom, ok := findCustomCommand(cmdName); ok {
				runTurn(svc, reader, currentSession, command.ExpandCustom(custom, args), input, stopSignals)
				continue
			}

			// 4) 会话/上下文类命令在本endix有直接实现的分支在上面；其余在这里统一给出
			//    明确提示或直接执行，避免「目录里有、敲下去变成普通消息」。
			switch cmdName {
			case "stop":
				if svc.StopTurn(currentSession.ID, false) {
					fmt.Fprintln(stdout, "⏹️ 已请求停止当前轮次")
				} else {
					fmt.Fprintln(stdout, "（当前没有正在执行的轮次）")
				}
				continue
			case "clear":
				if err := svc.ClearSession(context.Background(), currentSession.ID); err != nil {
					fmt.Fprintf(stdout, "⚠️ 清空失败: %v\n", err)
				} else {
					fmt.Fprintln(stdout, "🧹 已清空当前会话上下文")
				}
				continue
			case "compact":
				// /compact 后面的文字是本次摘要的自定义要求（可为空）。
				res, err := svc.CompactSession(context.Background(), currentSession.ID, args)
				if err != nil {
					fmt.Fprintf(stdout, "⚠️ 压缩失败: %v\n", err)
				} else {
					fmt.Fprintf(stdout, "📦 已压缩：%d → %d tokens\n", res.PreTokens, res.PostTokens)
				}
				continue
			case "resume":
				fmt.Fprintln(stdout, "⚠️ /resume 目前只在桌面端提供：请用 -c 或 --resume <sessionId> 启动")
				continue
			}

			// 5) 目录里声明但 CLI 未实现的命令：明确告知，而不是当成普通消息。
			if entry, ok := command.Lookup(cmdName); ok {
				switch entry.Name {
				case "init":
					runTurn(svc, reader, currentSession, initWorkspacePrompt(), input, stopSignals)
					continue
				case "skill":
					if name, task := splitSkillCommandArgs(args); name != "" {
						if sk, ok := rt.SkillRegistry().Get(name); ok {
							runTurn(svc, reader, currentSession, skillPrompt(sk, task), input, stopSignals)
						} else {
							fmt.Fprintf(stdout, "⚠️ 未找到技能 %q\n", name)
						}
						continue
					}
					// 裸 /skill 落到下面的技能清单分支（与 /skills 同义）。
					listSkills(rt)
					continue
				}
				switch entry.Kind {
				case command.KindPanel:
					fmt.Fprintf(stdout, "⚠️ /%s 目前在桌面端提供：%s\n", entry.Name, entry.Summary)
					continue
				case command.KindSession:
					fmt.Fprintf(stdout, "⚠️ /%s 目前在桌面端提供：%s\n", entry.Name, entry.Summary)
					continue
				}
			}
		}

		runTurn(svc, reader, currentSession, input, input, stopSignals)
	}
	return 0
}

// cliHandledCommands 是 CLI REPL 里有显式执行分支的命令名。
//
// 与 main.go 的 switch 必须同步：新增命令时先在 REPL 里加分支，
// 再把名字登记到这里；main_test.go 会用它对目录做「每条命令都有去处」的检查。
// 目录声明了但这里没有的命令，会走「本端暂不支持」的兜底提示，同样不算退化。
var cliHandledCommands = map[string]bool{
	"new": true, "skills": true, "agents": true, "plan": true, "approve": true,
	"cron": true, "offpeak": true, "import": true, "help": true, "skill": true,
	"init": true, "model": true, "effort": true, "mode": true,
	"stop": true, "clear": true, "compact": true, "resume": true,
}

// runTurn 通过内核服务层执行一轮：CLI 只做「事件 → 终端渲染」与「输入 → Submission」。
// 轮次编排、准入排队、落盘、用量与错误分类全部在 service（§10.3），
// 与桌面 / Bot / 手机走同一条路径。
func runTurn(svc *service.Service, reader *bufio.Reader, sess *session.Session, prompt, display string, stopSignals <-chan os.Signal) {
	if sess == nil {
		fmt.Fprintln(stdout, "⚠️ 没有可用会话")
		return
	}
	if strings.TrimSpace(display) == "" {
		display = prompt
	}
	// 不再给整轮设硬超时：原来固定 180 秒，一次仓库级重构必然被腰斩，
	// 且失败文案是内核的「执行异常」，用户很难联想到是 CLI 自己设的限。
	// 长任务的保护改由「空闲超时」在内核里负责（模型流无数据时才会触发），
	// 用户手动停止走 Ctrl+C → StopTurn。
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Ctrl+C 只停当前轮次，不退出程序：与桌面端的停止按钮语义一致。
	//
	// 两条路一起走：StopTurnWithReason 走会话座位的取消链路（能落盘
	// interruptReason），cancel 兜底取消本次 Execute 的 ctx。只发前者时，
	// 若本轮还没走到建立座位/登记执行器那一步，信号会丢。
	if stopSignals != nil {
		done := make(chan struct{})
		defer close(done)
		go func() {
			select {
			case <-stopSignals:
				fmt.Fprintf(stdout, "\n%s⏹️  正在停止当前轮次…%s\n", colorDim, colorReset)
				svc.StopTurnWithReason(sess.ID, false, agentsession.InterruptReasonCLIStop)
				cancel()
			case <-done:
			}
		}()
	}

	// 订阅事件流（O4 adapter）：渲染正文/思考，处理交互卡片。
	// 执行期间主线程阻塞在 Execute，stdin 归事件协程独占，不会与 REPL 抢输入。
	sub := svc.Subscribe(sess.ID, 0)
	interactive := stdinIsTerminal()
	allow := parseAllowTools(os.Getenv("ZCODE_CLI_ALLOW_TOOLS"))

	renderDone := make(chan struct{})
	go func() {
		defer close(renderDone)
		for ev := range sub.C() {
			switch ev.Kind {
			case types.EventReasoning:
				var p types.DeltaPayload
				if ev.DecodePayload(&p) == nil {
					fmt.Fprintf(stdout, "%s%s%s", colorGray, p.Text, colorReset)
				}
			case types.EventText:
				var p types.DeltaPayload
				if ev.DecodePayload(&p) == nil {
					fmt.Fprint(stdout, p.Text)
				}
			case types.EventPermissionAsked:
				handlePermissionAsk(svc, reader, ev, interactive, allow)
			case types.EventQuestionAsked:
				handleQuestionAsk(svc, reader, ev, interactive)
			case types.EventPlanApprovalAsked:
				handlePlanApproval(svc, reader, ev, interactive)
			case types.EventTurnFinished:
				// 错误分类随事件走（ErrorClassifier 注入）：CLI 不再自己实现文案。
				var p types.TurnFinishedPayload
				if ev.DecodePayload(&p) == nil && p.ErrMessage != "" {
					title := p.ErrTitle
					if title == "" {
						title = "执行异常"
					}
					fmt.Fprintf(stdout, "\n❌ %s: %s\n", title, p.ErrDetail)
				}
			}
		}
	}()

	start := time.Now()
	done, err := svc.Execute(ctx, service.Submission{
		SessionID:   sess.ID,
		Content:     types.NewTextContent(prompt),
		DisplayText: display,
		Channel:     "cli",
		Delivery:    agentsession.DeliveryQueue,
	})
	elapsed := time.Since(start)
	sub.Close()
	<-renderDone

	// 被 Ctrl+C 停下时 ctx 会以 context.Canceled 结束：这是正常中断，
	// 不是错误。按「提交失败」打印会让用户以为 CLI 出故障了。
	if errors.Is(err, context.Canceled) || errors.Is(done.Err, context.Canceled) {
		fmt.Fprintf(stdout, "\n%s⏹️  本轮已中断%s\n", colorDim, colorReset)
		return
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "\n提交失败: %v\n", err)
		return
	}
	if done.Err != nil {
		fmt.Fprintf(os.Stderr, "\n执行异常: %v\n", done.Err)
		return
	}

	usage := done.Outcome.Detail.Totals()
	fmt.Fprintf(stdout, "\n%s⏱️  本次轮次耗时: %v%s\n", colorDim, elapsed.Round(time.Millisecond), colorReset)
	if !usage.IsZero() {
		fmt.Fprintf(stdout, "%s🔢 Tokens: 输入 %d · 输出 %d · 总计 %d%s\n",
			colorDim, usage.PromptTokens, usage.CompletionTokens, usage.TotalTokens, colorReset)
	}
}

// handlePermissionAsk 处理工具审批卡片（事件驱动，任何前端同构）。
func handlePermissionAsk(svc *service.Service, reader *bufio.Reader, ev types.TurnEvent, interactive bool, allow map[string]bool) {
	var p types.PermissionAskedPayload
	if ev.DecodePayload(&p) != nil {
		return
	}
	if allow[strings.ToLower(p.ToolName)] {
		// 预批白名单（脚本模式）：命中直接放行，会话级生效。
		_ = svc.RespondPermission(p.RequestID, permission.Decision{
			Kind: permission.Allow, Scope: permission.ScopeSession,
			Reason: "pre-approved by ZCODE_CLI_ALLOW_TOOLS",
		})
		fmt.Fprintf(stdout, "\n✅ [白名单放行] %s\n", p.ToolName)
		return
	}
	if !interactive {
		// 无交互兜底：显式拒绝，绝不静默放行（无 broker 一律 Deny 的既有默认）。
		_ = svc.RespondPermission(p.RequestID, permission.Decision{
			Kind:   permission.Deny,
			Reason: "non-interactive CLI denied the tool call (set ZCODE_CLI_ALLOW_TOOLS to pre-approve)",
		})
		fmt.Fprintf(stdout, "\n🚫 [已拒绝] 工具 %s（无交互模式）\n", p.ToolName)
		return
	}
	fmt.Fprintf(stdout, "\n%s🔐 权限确认%s 工具 %s（风险 %s）\n  输入: %s\n", colorBold, colorReset, p.ToolName, p.Risk, p.Input)
	fmt.Fprint(stdout, "  1. 允许一次   2. 本会诈权重   3. 拒绝 > ")
	switch strings.TrimSpace(readLine(reader)) {
	case "1":
		_ = svc.RespondPermission(p.RequestID, permission.Decision{Kind: permission.Allow, Scope: permission.ScopeOnce, Reason: "user allowed once"})
	case "2":
		_ = svc.RespondPermission(p.RequestID, permission.Decision{Kind: permission.Allow, Scope: permission.ScopeSession, Reason: "user allowed for this session"})
	default:
		_ = svc.RespondPermission(p.RequestID, permission.Decision{Kind: permission.Deny, Reason: "user rejected the tool call"})
	}
}

// handleQuestionAsk 处理澄清提问卡片。
func handleQuestionAsk(svc *service.Service, reader *bufio.Reader, ev types.TurnEvent, interactive bool) {
	var p types.QuestionAskedPayload
	if ev.DecodePayload(&p) != nil {
		return
	}
	if !interactive {
		// 无交互模式不伪造回答：空答案让模型自行收敛（与旧 resolver 驳回语义一致）。
		_ = svc.RespondQuestions(p.SessionID, p.RequestID, map[string]string{})
		return
	}
	answers := make(map[string]string, len(p.Questions))
	for _, q := range p.Questions {
		fmt.Fprintf(stdout, "\n❓ %s\n", q.Question)
		for i, o := range q.Options {
			fmt.Fprintf(stdout, "  %d. %s\n", i+1, o.Label)
		}
		fmt.Fprint(stdout, "> ")
		answers[q.Question] = readLine(reader)
	}
	_ = svc.RespondQuestions(p.SessionID, p.RequestID, answers)
}

// handlePlanApproval 处理方案审批卡片。
func handlePlanApproval(svc *service.Service, reader *bufio.Reader, ev types.TurnEvent, interactive bool) {
	var p types.PlanApprovalAskedPayload
	if ev.DecodePayload(&p) != nil {
		return
	}
	if !interactive {
		// 无交互模式不伪造审批：驳回并说明来源（旧 resolver 的语义）。
		_ = svc.RespondPlanApproval(p.SessionID, p.RequestID, false,
			"CLI 非交互模式无法审批；方案已保存，可在桌面端审批")
		fmt.Fprintln(stdout, "\n📋 方案待审批（非交互模式已驳回，可在桌面端审批）")
		return
	}
	fmt.Fprintf(stdout, "\n%s📋 方案待审批%s\n%s\n", colorBold, colorReset, p.Plan)
	if len(p.AllowedPrompts) > 0 {
		fmt.Fprintln(stdout, "申请权限:")
		for _, ap := range p.AllowedPrompts {
			fmt.Fprintf(stdout, "  • [%s] %s\n", ap.Tool, ap.Prompt)
		}
	}
	fmt.Fprint(stdout, "  1. 批准   2. 驳回 > ")
	approved := strings.TrimSpace(readLine(reader)) == "1"
	reason := ""
	if !approved {
		reason = "user rejected the plan"
	}
	_ = svc.RespondPlanApproval(p.SessionID, p.RequestID, approved, reason)
}

// readLine 读一行输入（去掉换行）。
func readLine(reader *bufio.Reader) string {
	line, _ := reader.ReadString('\n')
	return strings.TrimSpace(line)
}

// stdinIsTerminal 判断 stdin 是否为交互终端。
func stdinIsTerminal() bool {
	st, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return st.Mode()&os.ModeCharDevice != 0
}

// parseAllowTools 解析 ZCODE_CLI_ALLOW_TOOLS（逗号分隔的工具名白名单）。
func parseAllowTools(raw string) map[string]bool {
	out := make(map[string]bool)
	for _, t := range strings.Split(raw, ",") {
		t = strings.ToLower(strings.TrimSpace(t))
		if t != "" {
			out[t] = true
		}
	}
	return out
}

// skillPrompt 是技能展开的统一模板（与桌面端 internal/ui 保持一致）。
func skillPrompt(sk *skills.Skill, task string) string {
	return fmt.Sprintf("Load and execute skill %q (path: %s).\nArguments: %s\n\nInstructions:\n%s",
		sk.Name, sk.Path, strings.TrimSpace(task), sk.Content)
}

// findCustomCommand 按名字查找用户/工作区的自定义命令（.cofellow/commands/*.md）。
//
// 每次调用都重新扫描磁盘：CLI 是长期驻留的 REPL，用户很可能在另一个终端里
// 新增命令文件；这里不做缓存，代价只是一次 ReadDir。
func findCustomCommand(name string) (command.Custom, bool) {
	dirs := command.CustomDirs(".", "", config.AppHome())
	for _, c := range command.LoadCustom(dirs) {
		if strings.EqualFold(c.Name, name) {
			return c, true
		}
	}
	return command.Custom{}, false
}

// listSkills 打印已加载技能清单（/skills 与裸 /skill 共用）。
func listSkills(rt *agent.Runtime) {
	list := rt.SkillRegistry().List()
	fmt.Fprintf(stdout, "📚 当前可用技能 (%d 个):\n", len(list))
	for _, s := range list {
		fmt.Fprintf(stdout, "  • %s%s%s: %s\n", colorBold, s.Name, colorReset, s.Description)
	}
}

// splitSkillCommandArgs 按 `/skill <name> [task]` 切出技能名与任务正文。
func splitSkillCommandArgs(args string) (name, task string) {
	trimmed := strings.TrimSpace(args)
	if trimmed == "" {
		return "", ""
	}
	if i := strings.IndexFunc(trimmed, unicode.IsSpace); i >= 0 {
		return trimmed[:i], strings.TrimSpace(trimmed[i:])
	}
	return trimmed, ""
}

// initWorkspacePrompt 是 /init 展开的提示词（与桌面端同一份语义）。
func initWorkspacePrompt() string {
	return strings.Join([]string{
		"检查当前工作区，并创建或更新工作区根目录的 AGENTS.md（不要改动用户级 AGENTS.md）。",
		"",
		"要求：",
		"1. 先读现有的 AGENTS.md（如果有），保留其中仍然正确的内容，只做必要的修改或补充；",
		"2. 如果不存在，则根据仓库的实际结构、构建命令、测试命令与代码约定新建；",
		"3. 内容应简洁、可执行，重点写清「怎么构建、怎么测试、有哪些必须遵守的约定」；",
		"4. 不要凭空编造命令——每条命令都要能在仓库里找到依据。",
	}, "\n")
}
