package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/agent"
	"liyp.cc/cofellow/internal/agent/service"
	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/automation"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/machine"
	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/core/plan"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/importer/zcode"
	"liyp.cc/cofellow/internal/logging"
	"liyp.cc/cofellow/internal/project"
	"liyp.cc/cofellow/internal/session"
)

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
	// CLI 的终端输出是给人看的；内核结算（轮次/模型/工具）另落一份
	// ~/.cofellow/logs，与桌面/Web 用同一套字段，事后可跨端 grep。
	closeLog := logging.Init(logging.Options{Dir: filepath.Join(config.AppHome(), "logs")})
	defer closeLog()
	// CLI 的终端观感不变；错误另落一份文件，便于事后与桌面端日志对照。
	log.SetOutput(io.MultiWriter(logging.StdLogWriter(), os.Stderr))

	fmt.Printf("%s%s==================================================%s\n", colorBold, colorCyan, colorReset)
	fmt.Printf("%s🚀 %s - AI Coding Partner (Pure Go Native)%s\n", colorBold, config.AppName, colorReset)
	fmt.Printf("   Platform: Linux | CGO_ENABLED=0 | Zero C Dependency\n")
	fmt.Printf("%s==================================================%s\n", colorCyan, colorReset)

	ctx, cancelAll := context.WithCancel(context.Background())
	defer cancelAll()

	// CLI 的正文渲染走 TurnSink（每轮在 runTurn 里装到 ctx 上），
	// 不再经 StreamCallbacks.OnText/OnReasoning——那是 P0 之前的父轮通道。
	// Callbacks 只剩子代理/工具事件：CLI 目前不渲染这两类，保持 nil。
	rt, err := agent.NewRuntime(ctx, agent.RuntimeConfig{
		WorkspacePath: ".",
	})
	if err != nil {
		fmt.Printf("⚠️ 运行时初始化失败: %v\n", err)
		return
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

	fmt.Printf("%s[Config]%s AppHome: %s | Model: %s%s%s | BaseURL: %s\n",
		colorDim, colorReset, config.AppHome(), colorBold, rt.Config.Model.ModelName, colorReset, rt.Config.Model.BaseURL)

	// 外部改写 ~/.cofellow/config.json 后自动生效（与桌面/Web 同一行为）。
	// CLI 没有 UI 投影：模型胶囊之类都是每轮现读的，回调里只打一行提示，
	// 让用户在终端里能看到「刚刚的改动被热加载了」，而不是以为要重启。
	rt.WatchConfig(ctx, 0, func(next *config.AppConfig) {
		fmt.Printf("%s[Config]%s 检测到配置文件变化，已热加载: %s%s%s @ %s\n",
			colorDim, colorReset, colorBold, next.Model.ModelName, colorReset, next.Model.BaseURL)
	})

	skillsList := rt.SkillRegistry().List()
	if len(skillsList) > 0 {
		fmt.Printf("✨ 已发现并加载技能 (%d 个): ", len(skillsList))
		for i, s := range skillsList {
			if i > 0 {
				fmt.Print(", ")
			}
			fmt.Print(s.Name)
		}
		fmt.Println()
	}

	fmt.Printf("🛠️  已就绪核心工具 (%d 个): ", len(rt.Registry.List()))
	for i, t := range rt.Registry.List() {
		if i > 0 {
			fmt.Print(", ")
		}
		fmt.Print(t.Name)
	}
	fmt.Printf("\n%s--------------------------------------------------%s\n", colorDim, colorReset)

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
	reqBroker := permission.NewRequestBroker()
	svc := service.New(service.Deps{
		Seats:   agentsession.NewRegistry(0),
		Runners: func(sessionID, workspacePath string) agentsession.TurnRunner { return rt.TurnLoop },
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

	// 状态机流转监听
	rt.TurnLoop.Machine().AddListener(func(from, to machine.TurnPhase) {
		if to == machine.PhaseStreaming || to == machine.PhaseAwaitingModelResponse {
			return
		}
		fmt.Printf("\n%s[AgentPhase: %s -> %s]%s\n", colorDim, from, to, colorReset)
	})

	// stdin 归属串行：REPL 空闲时主线程读；轮次执行期间事件协程读（审批/提问应答）。
	// 两个阶段用同一个 reader，避免多层缓冲抢走对方的字节。
	reader := bufio.NewReader(os.Stdin)

	// 处理单次直接命令行执行模式
	if len(os.Args) > 1 {
		oneShotPrompt := strings.Join(os.Args[1:], " ")
		runTurn(svc, reader, currentSession, oneShotPrompt, oneShotPrompt)
		return
	}

	// 交互式多轮 REPL
	fmt.Printf("\n✨ 输入你的编程任务或问题 (输入 %s/help%s 查看指令，%s/exit%s 退出):\n", colorBold, colorReset, colorBold, colorReset)

	for {
		fmt.Printf("\n%s%s>>>%s ", colorBold, colorGreen, colorReset)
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
			fmt.Println("👋 感谢使用 CoFellow，再见！")
			return
		case input == "/new":
			currentSession, _ = rt.SessStore.CreateSession(".", "New CLI Session")
			fmt.Printf("✨ 已创建新会话: %s\n", currentSession.ID)
			continue
		case input == "/skills":
			list := rt.SkillRegistry().List()
			fmt.Printf("📚 当前可用技能 (%d 个):\n", len(list))
			for _, s := range list {
				fmt.Printf("  • %s%s%s: %s\n", colorBold, s.Name, colorReset, s.Description)
			}
			continue
		case input == "/agents":
			insts := rt.SubagentMgr.List()
			fmt.Printf("🤖 子智能体运行实例 (%d 个):\n", len(insts))
			if len(insts) == 0 {
				fmt.Println("  (暂无活动的子智能体)")
			}
			for _, inst := range insts {
				fmt.Printf("  • [%s] 类型: %s | 状态: %s | 描述: %s\n", inst.ID, inst.Type, inst.GetStatus(), inst.Description)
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
				fmt.Printf("⏰ 自动化调度列表:\n%s\n", res)
			case "run":
				if target == "" {
					fmt.Println("用法: /cron run <id>")
					break
				}
				if err := rt.Scheduler.Trigger(ctx, target); err != nil {
					fmt.Printf("⚠️ 立即运行失败: %v\n", err)
				} else {
					fmt.Println("✅ 已立即运行（不改变原定时计划）")
				}
			case "pause", "resume":
				if target == "" {
					fmt.Println("用法: /cron pause <id>")
					break
				}
				status, err := rt.Scheduler.TogglePause(target)
				if err != nil {
					fmt.Printf("⚠️ 切换失败: %v\n", err)
				} else {
					fmt.Printf("✅ 任务状态已切换为 %s\n", status)
				}
			case "del":
				if target == "" {
					fmt.Println("用法: /cron del <id>")
					break
				}
				if err := rt.Scheduler.DeleteTask(target); err != nil {
					fmt.Printf("⚠️ 删除失败: %v\n", err)
				} else {
					fmt.Printf("✅ 已删除任务 %s\n", target)
				}
			case "history":
				if target == "" {
					fmt.Println("用法: /cron history <id>")
					break
				}
				runs, err := rt.Scheduler.Store().ListRuns(target, 20)
				if err != nil {
					fmt.Printf("⚠️ 查询失败: %v\n", err)
					break
				}
				if len(runs) == 0 {
					fmt.Println("(暂无运行记录)")
					break
				}
				for _, r := range runs {
					sched := "—"
					if r.ScheduledAt != nil {
						sched = r.ScheduledAt.Format("01-02 15:04")
					}
					fmt.Printf("  • %s | %s | %s | %s | 会话 %s\n",
						sched, r.Trigger, r.DispatchStatus, r.Outcome, r.SessionID)
					if r.Error != "" {
						fmt.Printf("    错误: %s\n", r.Error)
					}
				}
			default:
				fmt.Println("用法: /cron [run|pause|del|history] [id]")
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
				fmt.Printf("🌙 闲时/低峰任务队列:\n%s\n", res)
			case "run":
				task, err := rt.RunNextOffPeak(ctx)
				if err != nil {
					fmt.Printf("⚠️ 消费失败: %v\n", err)
				} else if task == nil {
					fmt.Println("(队列为空)")
				} else {
					fmt.Printf("✅ 已执行 %s，状态 %s\n", task.ID, task.Status)
				}
			case "cancel":
				if target == "" {
					fmt.Println("用法: /offpeak cancel <id>")
					break
				}
				if !rt.OffPeakQueue.Cancel(target) {
					fmt.Println("⚠️ 该任务已在执行或已结束，无法取消")
				} else {
					fmt.Printf("✅ 已取消 %s\n", target)
				}
			default:
				fmt.Println("用法: /offpeak [run|cancel] [id]")
			}
			continue
		case input == "/plan":
			content, prompts, status := planCtrlFor(currentSession.ID).GetPlan()
			fmt.Printf("📋 规划状态: %s\n", status)
			if content != "" {
				fmt.Printf("--- 方案正文 ---\n%s\n----------------\n", content)
			}
			if len(prompts) > 0 {
				fmt.Printf("申请权限 (%d 项):\n", len(prompts))
				for _, p := range prompts {
					fmt.Printf("  • [%s] %s\n", p.Tool, p.Prompt)
				}
			}
			continue
		case input == "/approve":
			if err := planCtrlFor(currentSession.ID).ApprovePlan(); err != nil {
				fmt.Printf("⚠️ 审批失败: %v\n", err)
			} else {
				fmt.Println("✅ 方案已批准！模型可开始执行修改操作。")
			}
			continue
		case input == "/import":
			importer := zcode.NewZCodeImporter("")
			if !importer.DetectZCodeInstallation() {
				fmt.Println("⚠️ 未检测到本地原生 ZCode 目录 (~/.zcode)")
				continue
			}
			det, err := importer.Detect()
			if err != nil {
				fmt.Printf("❌ 检测失败: %v\n", err)
				continue
			}
			fmt.Printf("📦 可导入：%d 条记忆、%d 个任务，分布在 %d 个项目\n",
				det.MemoryCount, det.SessionCount, len(det.Projects))
			// CLI 保持「全量导入」语义：逐项勾选只在图形界面提供。
			res, err := importer.Import(zcode.ImportOptions{
				Selection: zcode.ImportSelection{Memories: true, Sessions: true},
			}, rt.SessStore)
			if err != nil {
				fmt.Printf("❌ 导入错误: %v\n", err)
				continue
			}
			fmt.Printf("✅ 成功无损导入 %d 条记忆、%d 个任务 (Zero mutation)\n",
				res.MemoriesImported, res.SessionsImported)
			if len(res.Errors) > 0 {
				fmt.Printf("⚠️ %d 项失败，首个错误: %s\n", len(res.Errors), res.Errors[0])
			}
			continue
		case input == "/help":
			fmt.Println("CoFellow CLI 快捷指令:")
			fmt.Println("  /skills        - 列出所有已加载的技能 (Skills)")
			fmt.Println("  /agents        - 查看所有活跃或已完成的子智能体 (Subagents)")
			fmt.Println("  /plan          - 查看当前实施方案状态与权限申请")
			fmt.Println("  /approve       - 审批通过当前的实施方案")
			fmt.Println("  /cron          - 查看当前已持久化的定时/延迟任务")
			fmt.Println("  /offpeak       - 查看闲时/低峰计算队列")
			fmt.Println("  /new           - 开始新的独立会话")
			fmt.Println("  /import        - 从原生 ZCode 目录安全导入记忆 (纯只读)")
			fmt.Println("  /exit          - 退出终端")
			continue
		case strings.HasPrefix(input, "/"):
			cmdName := strings.TrimPrefix(strings.Fields(input)[0], "/")
			if sk, ok := rt.SkillRegistry().Get(cmdName); ok {
				fmt.Printf("📖 装载技能 [%s]...\n", sk.Name)
				args := strings.TrimSpace(strings.TrimPrefix(input, "/"+cmdName))
				prompt := fmt.Sprintf("Load and execute skill %q (path: %s).\nArguments: %s\n\nInstructions:\n%s",
					sk.Name, sk.Path, args, sk.Content)
				runTurn(svc, reader, currentSession, prompt, input)
				continue
			}
		}

		runTurn(svc, reader, currentSession, input, input)
	}
}

// runTurn 通过内核服务层执行一轮：CLI 只做「事件 → 终端渲染」与「输入 → Submission」。
// 轮次编排、准入排队、落盘、用量与错误分类全部在 service（§10.3），
// 与桌面 / Bot / 手机走同一条路径。
func runTurn(svc *service.Service, reader *bufio.Reader, sess *session.Session, prompt, display string) {
	if sess == nil {
		fmt.Println("⚠️ 没有可用会话")
		return
	}
	if strings.TrimSpace(display) == "" {
		display = prompt
	}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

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
					fmt.Printf("%s%s%s", colorGray, p.Text, colorReset)
				}
			case types.EventText:
				var p types.DeltaPayload
				if ev.DecodePayload(&p) == nil {
					fmt.Print(p.Text)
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
					fmt.Printf("\n❌ %s: %s\n", title, p.ErrDetail)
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

	if err != nil {
		fmt.Printf("\n❌ 提交失败: %v\n", err)
		return
	}
	if done.Err != nil {
		fmt.Printf("\n❌ 执行异常: %v\n", done.Err)
		return
	}

	usage := done.Outcome.Detail.Totals()
	fmt.Printf("\n%s⏱️  本次轮次耗时: %v%s\n", colorDim, elapsed.Round(time.Millisecond), colorReset)
	if !usage.IsZero() {
		fmt.Printf("%s🔢 Tokens: 输入 %d · 输出 %d · 总计 %d%s\n",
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
		fmt.Printf("\n✅ [白名单放行] %s\n", p.ToolName)
		return
	}
	if !interactive {
		// 无交互兜底：显式拒绝，绝不静默放行（无 broker 一律 Deny 的既有默认）。
		_ = svc.RespondPermission(p.RequestID, permission.Decision{
			Kind:   permission.Deny,
			Reason: "non-interactive CLI denied the tool call (set ZCODE_CLI_ALLOW_TOOLS to pre-approve)",
		})
		fmt.Printf("\n🚫 [已拒绝] 工具 %s（无交互模式）\n", p.ToolName)
		return
	}
	fmt.Printf("\n%s🔐 权限确认%s 工具 %s（风险 %s）\n  输入: %s\n", colorBold, colorReset, p.ToolName, p.Risk, p.Input)
	fmt.Print("  1. 允许一次   2. 本会诈权重   3. 拒绝 > ")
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
		fmt.Printf("\n❓ %s\n", q.Question)
		for i, o := range q.Options {
			fmt.Printf("  %d. %s\n", i+1, o.Label)
		}
		fmt.Print("> ")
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
		fmt.Println("\n📋 方案待审批（非交互模式已驳回，可在桌面端审批）")
		return
	}
	fmt.Printf("\n%s📋 方案待审批%s\n%s\n", colorBold, colorReset, p.Plan)
	if len(p.AllowedPrompts) > 0 {
		fmt.Println("申请权限:")
		for _, ap := range p.AllowedPrompts {
			fmt.Printf("  • [%s] %s\n", ap.Tool, ap.Prompt)
		}
	}
	fmt.Print("  1. 批准   2. 驳回 > ")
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
