package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	agentsession "zcode-go/internal/agent/session"
	"zcode-go/internal/agent"
	"zcode-go/internal/automation"
	"zcode-go/internal/config"
	"zcode-go/internal/core/machine"
	"zcode-go/internal/core/plan"
	"zcode-go/internal/core/types"
	"zcode-go/internal/importer/zcode"
	"zcode-go/internal/session"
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

	fmt.Printf("%s[Config]%s AppHome: %s | Model: %s%s%s | BaseURL: %s\n",
		colorDim, colorReset, config.AppHome(), colorBold, rt.Config.Model.ModelName, colorReset, rt.Config.Model.BaseURL)

	skillsList := rt.SkillReg.List()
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

	// CLI 是同步 REPL：工具阻塞等待审批时无法再读取 /approve，因此默认驳回并提示用户。
	// 方案已经落盘，可在桌面端审批或用 /plan 查看后修改。
	rt.PlanCtrl.SetApprovalResolver(func(_ string, _ []plan.AllowedPrompt) plan.Approval {
		return plan.Approval{
			Approved: false,
			Reason:   "CLI 同步模式无法在方案阻塞期间审批；方案已保存，请在桌面端审批或先修改方案",
		}
	})
	rt.SetActiveSessionIDProvider(func() string { return currentSession.ID })

	// 状态机流转监听
	rt.TurnLoop.Machine().AddListener(func(from, to machine.TurnPhase) {
		if to == machine.PhaseStreaming || to == machine.PhaseAwaitingModelResponse {
			return
		}
		fmt.Printf("\n%s[AgentPhase: %s -> %s]%s\n", colorDim, from, to, colorReset)
	})

	// 处理单次直接命令行执行模式
	if len(os.Args) > 1 {
		oneShotPrompt := strings.Join(os.Args[1:], " ")
		runTurn(rt, currentSession, oneShotPrompt)
		return
	}

	// 交互式多轮 REPL
	fmt.Printf("\n✨ 输入你的编程任务或问题 (输入 %s/help%s 查看指令，%s/exit%s 退出):\n", colorBold, colorReset, colorBold, colorReset)
	scanner := bufio.NewScanner(os.Stdin)

	for {
		fmt.Printf("\n%s%s>>>%s ", colorBold, colorGreen, colorReset)
		if !scanner.Scan() {
			break
		}
		input := strings.TrimSpace(scanner.Text())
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
			list := rt.SkillReg.List()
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
		case input == "/cron":
			res, _ := automation.NewCronListTool(rt.Scheduler).Execute(ctx, nil)
			fmt.Printf("⏰ 自动化调度列表:\n%s\n", res)
			continue
		case input == "/offpeak":
			res, _ := automation.NewOffPeakListTool(rt.OffPeakQueue).Execute(ctx, nil)
			fmt.Printf("🌙 闲时/低峰任务队列:\n%s\n", res)
			continue
		case input == "/plan":
			content, prompts, status := rt.PlanCtrl.GetPlan()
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
			if err := rt.PlanCtrl.ApprovePlan(); err != nil {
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
			if sk, ok := rt.SkillReg.Get(cmdName); ok {
				fmt.Printf("📖 装载技能 [%s]...\n", sk.Name)
				args := strings.TrimSpace(strings.TrimPrefix(input, "/"+cmdName))
				prompt := fmt.Sprintf("Load and execute skill %q (path: %s).\nArguments: %s\n\nInstructions:\n%s",
					sk.Name, sk.Path, args, sk.Content)
				runTurn(rt, currentSession, prompt)
				continue
			}
		}

		runTurn(rt, currentSession, input)
	}
}

func runTurn(rt *agent.Runtime, sess *session.Session, prompt string) {
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	// CLI adapter：把内核事件翻成终端输出（kernel-ui-decoupling-spec.md §3 的 O4）。
	// 只做渲染，不含编排语义；会话 ID 由 sink 盖到每个事件上。
	sink := &types.SeqSink{}
	if sess != nil {
		sink.SessionID = sess.ID
	}
	sink.OnEvent = func(ev types.TurnEvent) {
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
		}
	}
	ctx = types.WithTurnSink(ctx, sink)

	var history []types.ModelMessage
	if sess != nil {
		history = sess.Messages
	}

	start := time.Now()
	newHistory, err := rt.TurnLoop.ExecuteTurn(ctx, prompt, history)
	elapsed := time.Since(start)

	usage := rt.TurnLoop.LastTurnUsage()

	// 收尾走与 UI 相同的 seat 逻辑：落盘顺序（先 Save 再 RecordUsage）、
	// 中断保留半轮 + 追加中断标记、上下文分类落盘。
	// 旧实现自己写了一套：只在成功时保存历史，中断时半轮输出直接丢失，
	// 也从不记录逐轮用量明细（CLI 的统计长期偏低）。
	if sess != nil {
		status := types.TurnUsageCompleted
		if err != nil {
			status = types.TurnUsageError
			if errors.Is(err, context.Canceled) {
				status = types.TurnUsageCancelled
			}
		}
		rec := agentsession.RecordFromSession(sess)
		out := agentsession.TurnOutcome{
			SessionID: sess.ID,
			History:   newHistory,
			Err:       err,
			Detail:    rt.TurnLoop.LastTurnDetail(status),
			Breakdown: rt.TurnLoop.LastContextBreakdown(),
		}
		seat := agentsession.NewSeat(sess.ID)
		seat.FinishTurnWith(out, rec, agentsession.StoreRepo{Store: rt.SessStore})
		rec.ApplyTo(sess)
	}

	if err != nil {
		fmt.Printf("\n❌ 执行异常: %v\n", err)
		return
	}

	fmt.Printf("\n%s⏱️  本次轮次耗时: %v%s\n", colorDim, elapsed.Round(time.Millisecond), colorReset)
	if !usage.IsZero() {
		fmt.Printf("%s🔢 Tokens: 输入 %d · 输出 %d · 总计 %d%s\n",
			colorDim, usage.PromptTokens, usage.CompletionTokens, usage.TotalTokens, colorReset)
	}
}
