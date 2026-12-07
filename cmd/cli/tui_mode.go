package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"liyp.cc/cofellow/internal/agent"
	"liyp.cc/cofellow/internal/agent/service"
	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/tui"
)

// TUI 运行模式：raw mode + 内联差量渲染。
//
// 与行式 REPL 的关系：这是**增量替换**，不是二选一。stdin 不是终端
// （管道、CI）时自动回落到行式 REPL，保证 `echo "问题" | cofellow-cli`
// 这类用法不受影响。

// runTUI 启动 TUI 会话，返回进程退出码。
//
// stdin 不是终端、或 raw mode 不可用时返回 ok=false，由调用方回落。
func runTUI(svc *service.Service, sess *session.Session, agentRT *agent.Runtime, rt tuiRuntimeInfo, stopSignals <-chan os.Signal) (code int, ok bool) {
	term, err := tui.NewTTYSession()
	if err != nil {
		return 0, false
	}
	defer term.Close()

	screen := tui.NewScreen(term)
	app := tui.NewApp(screen)
	app.SetModel(rt.modelName)
	app.SetWorkspace(rt.workspace)

	// 补全：`/` 命令（读 internal/command 权威目录）、`$` 技能、`@` 文件。
	app.SetCompleter(newTUICompleter(agentRT))

	bridge := newTurnBridge(app)
	quit := make(chan struct{})
	var quitOnce bool

	// 提交：起一个 goroutine 跑轮次，事件经 bridge 进 UI。
	app.SetOnSubmit(func(text string) {
		app.SetState(tui.StateStreaming)
		go runTUITurn(svc, sess, text, bridge, app)
	})
	// Ctrl+C：停止当前轮次，不退出。
	app.SetOnStop(func() {
		svc.StopTurnWithReason(sess.ID, false, agentsession.InterruptReasonCLIStop)
	})
	// 浮层作答：把结果翻译成内核的 Respond* 调用。
	app.SetOnDecide(func(d tui.Decision) {
		respondDecision(svc, sess.ID, d)
	})
	// 事件桥接需要把审批/提问事件转成浮层。
	bridge.onInteraction = func(kind tui.OverlayKind, payload any) {
		switch kind {
		case tui.OverlayPermission:
			if v, ok := payload.(*tui.PermissionAskedView); ok {
				app.ShowPermission(v)
			}
		case tui.OverlayQuestion:
			if v, ok := payload.(*tui.QuestionAskedView); ok {
				app.ShowQuestion(v)
			}
		case tui.OverlayPlanApproval:
			if v, ok := payload.(*tui.PlanApprovalView); ok {
				app.ShowPlanApproval(v)
			}
		}
	}

	// 信号：SIGINT 在 raw mode 下不会自动生成，Ctrl+C 是被当作字节
	// 送进输入流的（0x03），由 App 处理。这里只处理 SIGTERM 之类
	// 需要真正退出的信号。
	go func() {
		for range stopSignals {
			// 第二次 Ctrl+C 或 SIGTERM：真正退出。
			if !quitOnce {
				quitOnce = true
				term.Close()
				os.Exit(130)
			}
		}
	}()

	// 主循环在 App 里；退出后补一个换行让 shell 提示符回到新行。
	app.Run(term.Input(), quit)
	screen.Finish()
	return 0, true
}

// tuiRuntimeInfo 是 TUI 需要展示的运行时信息快照。
type tuiRuntimeInfo struct {
	modelName string
	workspace string
}

// runTUITurn 执行一轮并把事件接到 UI。
//
// 与行式 REPL 的 runTurn 是同一套 submission 参数，只是渲染目标不同：
// 这里不往 stdout 打印，而是喂给 bridge。
func runTUITurn(svc *service.Service, sess *session.Session, prompt string, bridge *turnBridge, app *tui.App) {
	ctx := context.Background()

	// 先订阅再提交：反过来会丢掉轮次最开始的事件。
	sub := svc.Subscribe(sess.ID, 0)
	defer sub.Close()

	renderDone := make(chan struct{})
	go func() {
		defer close(renderDone)
		for ev := range sub.C() {
			bridge.Handle(ev)
			app.RequestRender()
		}
	}()

	bridge.Reset()
	done, err := svc.Execute(ctx, service.Submission{
		SessionID:   sess.ID,
		Content:     types.NewTextContent(prompt),
		DisplayText: prompt,
		Channel:     "cli",
		Delivery:    agentsession.DeliveryQueue,
	})

	sub.Close()
	<-renderDone

	// 无论成功失败都要回到空闲态，否则输入框会一直拒绝提交。
	app.SetState(tui.StateIdle)
	if err != nil && !errors.Is(err, context.Canceled) {
		app.AppendAssistant("\n" + tui.FgRed + "提交失败: " + err.Error() + tui.Reset)
	}
	if done.Err != nil && !errors.Is(done.Err, context.Canceled) {
		app.AppendAssistant("\n" + tui.FgRed + "执行异常: " + done.Err.Error() + tui.Reset)
	}
	// 展示本轮用量。
	if usage := done.Outcome.Detail.Totals(); !usage.IsZero() {
		app.SetStatus(fmt.Sprintf("本轮 %d tokens", usage.TotalTokens))
	}
	app.RequestRender()
}

// shouldUseTUI 判断是否应进入 TUI 模式。
//
// 条件：交互模式（不是单次执行/子命令）+ stdin 是终端 + stdout 是终端。
// 重定向到文件时不能进 TUI：raw mode 与光标控制在非终端上毫无意义，
// 而且会污染输出。
func shouldUseTUI(inv invocation, sub *parsedSubcommand) bool {
	if sub != nil || inv.Mode != modeREPL {
		return false
	}
	if !stdinIsTerminal() || !stdoutIsTerminal() {
		return false
	}
	return os.Getenv("COFELLOW_NO_TUI") == ""
}

// resolveTUIInfo 收集状态栏要显示的运行时信息。
func resolveTUIInfo(sess *session.Session, modelName string) tuiRuntimeInfo {
	info := tuiRuntimeInfo{modelName: modelName, workspace: ""}
	if cwd, err := os.Getwd(); err == nil {
		// 工作区显示成 ~/xxx 形式，省得撑满整行。
		info.workspace = shortenHome(cwd)
	}
	return info
}

// shortenHome 把家目录前缀换成 ~。
func shortenHome(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if strings.HasPrefix(path, home) {
		return "~" + strings.TrimPrefix(path, home)
	}
	return path
}
