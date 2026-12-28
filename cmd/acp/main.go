// Command cofellow-acp 是 CoFellow 的 ACP（Agent Client Protocol）入口。
//
// 编辑器（Zed / JetBrains / neovim 插件等）把它当子进程启动，通过 stdio 上的
// JSON-RPC 2.0 驱动 CoFellow 的会话、工具与权限。
//
// 铁律：**stdout 只写协议帧**。本文件在启动时把 os.Stdout 指向 stderr，
// 只把真正的 stdout 交给协议层——这样任何误用 fmt.Print 的代码都不会污染帧。
// 规格见 docs/kernel/acp-adapter-spec.md。
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"liyp.cc/cofellow/internal/acp"
	"liyp.cc/cofellow/internal/acp/adapter"
	"liyp.cc/cofellow/internal/agent"
	"liyp.cc/cofellow/internal/agent/service"
	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/buildinfo"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/core/plan"
	"liyp.cc/cofellow/internal/filecheckpoint"
	"liyp.cc/cofellow/internal/session"
)

func main() {
	os.Exit(run())
}

func run() int {
	fs := flag.NewFlagSet("cofellow-acp", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cwd := fs.String("cwd", "", "工作目录（默认进程当前目录）")
	showVersion := fs.Bool("version", false, "打印版本后退出")
	login := fs.Bool("login", false, "在终端里配置模型供应商与 API Key 后退出")
	if err := fs.Parse(os.Args[1:]); err != nil {
		return 2
	}

	// 这两个模式是给人看的，需要真 stdout，必须在协议重定向之前处理。
	if *showVersion {
		fmt.Fprintf(os.Stdout, "cofellow-acp %s\n", buildinfo.DisplayVersion())
		return 0
	}
	if *login {
		if err := runLogin(newLoginIO(os.Stdin, os.Stdout, readSecretFromTerminal)); err != nil {
			fmt.Fprintf(os.Stderr, "cofellow-acp: 登录失败：%v\n", err)
			return 1
		}
		return 0
	}

	// 协议模式：先把真正的 stdout 留给协议，再把 os.Stdout 指向 stderr。
	// 顺序不能反：反了就拿不到协议出口了。
	protoOut := os.Stdout
	os.Stdout = os.Stderr

	logf := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, "cofellow-acp: "+format+"\n", args...)
	}

	workspace, err := resolveWorkspace(*cwd)
	if err != nil {
		logf("%v", err)
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	rt, err := agent.NewRuntime(ctx, agent.RuntimeConfig{WorkspacePath: workspace})
	if err != nil {
		logf("初始化运行时失败：%v", err)
		return 1
	}
	defer rt.Close()

	svc := newService(rt)
	conn := acp.NewConn(os.Stdin, protoOut, acp.WithLogf(logf))

	agentAdapter := adapter.New(conn, adapterConfig(rt, svc, logf))
	agentAdapter.Register()
	// 权限审批走 ACP 反向请求：必须在 Serve 之前接上，
	// 否则第一轮的工具调用会因为「没有审批器」被降级为拒绝。
	rt.SetPermissionBroker(agentAdapter.Broker())

	logf("已就绪（cwd=%s，协议 v%d）", workspace, acp.ProtocolVersion)

	// Serve 阻塞在 stdin 的读上，ctx 取消不会让它返回。
	// 收到信号时必须主动关掉 stdin，否则进程会一直挂着等编辑器关管道。
	serveErr := make(chan error, 1)
	go func() { serveErr <- conn.Serve(ctx) }()

	select {
	case err := <-serveErr:
		if err != nil {
			logf("连接结束：%v", err)
			return 1
		}
		return 0
	case <-ctx.Done():
		logf("收到退出信号，正在收尾")
		// 关 stdin 让读循环退出；同时关连接，让在等的出站请求立刻失败，
		// 而不是等对端回包。
		_ = os.Stdin.Close()
		_ = conn.Close()
		select {
		case <-serveErr:
		case <-time.After(2 * time.Second):
			// stdin 是普通文件/fifo 时 Close 不一定能打断阻塞读，
			// 这里不无限等：进程退出后 OS 会回收，rt.Close 仍会执行。
			logf("读循环未在 2s 内退出，直接收尾")
		}
		return 0
	}
}

// resolveWorkspace 归一化工作目录。
func resolveWorkspace(cwd string) (string, error) {
	path := strings.TrimSpace(cwd)
	if path == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("无法获取当前目录：%w", err)
		}
		path = wd
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("工作目录非法（%s）：%w", path, err)
	}
	return abs, nil
}

// newService 装配 Agent 服务层。
func newService(rt *agent.Runtime) *service.Service {
	return service.New(service.Deps{
		Seats: agentsession.NewRegistry(0),
		Runners: func(sessionID, wsPath string) agentsession.TurnRunner {
			return rt.NewSessionRunner(sessionID, wsPath)
		},
		Store: rt.SessStore,
		Plans: func(sessionID string) *plan.Controller {
			if rt.PlanReg != nil {
				return rt.PlanReg.For(sessionID)
			}
			return rt.PlanCtrl
		},
		SetModeFor: func(sessionID, mode string) {
			rt.SetPermissionModeFor(sessionID, permission.ParseMode(mode))
		},
		SetModelFor: func(sessionID, providerID, modelID, reasoning string) {
			rt.SetModelForSession(sessionID, providerID, modelID, reasoning)
		},
	})
}

// adapterConfig 把 Runtime 的能力接到适配层。
func adapterConfig(rt *agent.Runtime, svc *service.Service, logf func(string, ...any)) adapter.Config {
	return adapter.Config{
		Service: svc,
		Store:   rt.SessStore,
		Version: buildinfo.DisplayVersion(),
		Logf:    logf,

		Models:       func() []adapter.ModelChoice { return modelChoices() },
		SessionModel: func(sessionID string) (string, string, string) { return sessionModel(rt, sessionID) },
		SetModel: func(sessionID, providerID, modelID, reasoning string) {
			rt.SetModelForSession(sessionID, providerID, modelID, reasoning)
		},

		SessionMode: func(sessionID string) string { return sessionMode(rt, sessionID) },
		SetMode: func(sessionID, mode string) {
			rt.SetPermissionModeFor(sessionID, permission.ParseMode(mode))
		},
		SessionPlanEnabled: func(sessionID string) bool { return sessionPlanEnabled(rt, sessionID) },
		SetPlanEnabled:     func(sessionID string, enabled bool) { setSessionPlanEnabled(rt, sessionID, enabled) },

		PlanEntries: func(sessionID string) []acp.PlanEntry { return planEntries(rt, sessionID) },
		Diff:        diffForCall,

		// 会话级 MCP：编辑器（Zed 等）在 session/new 里带自己的 MCP 配置，
		// 只对该会话生效，不污染本机全局配置。
		SetSessionMCPServers:   rt.SetSessionMCPServers,
		ClearSessionMCPServers: rt.ClearSessionMCPServers,

		Commands:   acpCommands,
		RunCommand: runACPCommand(rt, svc),
	}
}

// acpCommands 是 ACP 端支持的斜杠命令。
//
// 只广告真正能跑的命令：客户端会把它们画成菜单，点了没反应比没有更糟。
// 桌面/CLI 的完整目录见 internal/command/catalog.go。
func acpCommands() []acp.AvailableCommand {
	return []acp.AvailableCommand{
		{Name: "compact", Description: "压缩当前会话上下文", Input: &acp.AvailableCommandInput{Hint: "可选：摘要指令"}},
		{Name: "clear", Description: "清空当前会话上下文"},
		{Name: "stop", Description: "停止当前响应"},
		{Name: "plan", Description: "开关计划模式", Input: &acp.AvailableCommandInput{Hint: "on | off"}},
		{Name: "help", Description: "列出可用命令"},
	}
}

// runACPCommand 本地执行斜杠命令。ok=false 表示不是命令，按普通文本发给模型。
func runACPCommand(rt *agent.Runtime, svc *service.Service) func(ctx context.Context, sessionID, line string) (string, bool, error) {
	return func(ctx context.Context, sessionID, line string) (string, bool, error) {
		fields := strings.Fields(strings.TrimPrefix(strings.TrimSpace(line), "/"))
		if len(fields) == 0 {
			return "", false, nil
		}
		name := fields[0]
		args := fields[1:]

		switch name {
		case "help":
			return commandHelp(), true, nil

		case "stop":
			svc.StopTurn(sessionID, false)
			return "已请求停止当前响应。", true, nil

		case "clear":
			if err := svc.ClearSession(ctx, sessionID); err != nil {
				return "", true, err
			}
			return "已清空当前会话上下文。", true, nil

		case "compact":
			res, err := svc.CompactSession(ctx, sessionID, strings.Join(args, " "))
			if err != nil {
				return "", true, err
			}
			return fmt.Sprintf("已压缩上下文（%d → %d tokens）。", res.PreTokens, res.PostTokens), true, nil

		case "plan":
			enabled := !sessionPlanEnabled(rt, sessionID)
			if len(args) > 0 {
				switch strings.ToLower(args[0]) {
				case "on", "true", "1":
					enabled = true
				case "off", "false", "0":
					enabled = false
				default:
					return "用法：/plan [on|off]", true, nil
				}
			}
			setSessionPlanEnabled(rt, sessionID, enabled)
			if enabled {
				return "已进入计划模式：先只读探索并给出方案。", true, nil
			}
			return "已退出计划模式。", true, nil
		}
		return "", false, nil
	}
}

// commandHelp 是 /help 的输出。
func commandHelp() string {
	var b strings.Builder
	b.WriteString("可用命令：\n")
	for _, c := range acpCommands() {
		b.WriteString("  /" + c.Name)
		if c.Input != nil && c.Input.Hint != "" {
			b.WriteString(" " + c.Input.Hint)
		}
		b.WriteString(" — " + c.Description + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// diffForCall 取某次写文件调用的「改前 / 改后」全文，供客户端渲染 diff。
//
// 改前内容来自 filecheckpoint 的写前镜像（撤销功能的同一份数据），
// 改后内容直接读磁盘。新建文件时 oldText 为 nil（客户端据此显示「新增」）。
func diffForCall(sessionID, callID string) (path string, oldText *string, newText string, ok bool) {
	store := filecheckpoint.Default()
	path, old, existed, found := store.PreImageFor(sessionID, callID)
	if !found || path == "" {
		return "", nil, "", false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		// 文件被删了（例如工具删除了它）：没有「改后」内容，退化为文本输出。
		return "", nil, "", false
	}
	if existed {
		s := string(old)
		oldText = &s
	}
	return path, oldText, string(data), true
}

// modelChoices 列出可切换的模型（provider/model）。
func modelChoices() []adapter.ModelChoice {
	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		return nil
	}
	var out []adapter.ModelChoice
	for _, p := range cfg.Providers {
		if p.Disabled {
			continue
		}
		for _, m := range p.EnabledModels() {
			name := m.Name
			if name == "" {
				name = m.ID
			}
			out = append(out, adapter.ModelChoice{
				Value: p.ID + "/" + m.ID,
				Name:  name,
				Desc:  p.Name,
			})
		}
	}
	return out
}

func sessionModel(rt *agent.Runtime, sessionID string) (providerID, modelID, reasoning string) {
	sess := loadSession(rt, sessionID)
	if sess == nil {
		return "", "", ""
	}
	return sess.ProviderID, sess.ModelID, sess.ReasoningLevel
}

func sessionMode(rt *agent.Runtime, sessionID string) string {
	sess := loadSession(rt, sessionID)
	if sess == nil || strings.TrimSpace(sess.PermissionMode) == "" {
		return string(permission.ModeGuarded)
	}
	return sess.PermissionMode
}

func sessionPlanEnabled(rt *agent.Runtime, sessionID string) bool {
	if rt.PlanReg != nil && rt.PlanReg.IsInPlanModeFor(sessionID) {
		return true
	}
	sess := loadSession(rt, sessionID)
	return sess != nil && sess.PlanEnabled != nil && *sess.PlanEnabled
}

func setSessionPlanEnabled(rt *agent.Runtime, sessionID string, enabled bool) {
	if rt.PlanReg != nil {
		ctrl := rt.PlanReg.For(sessionID)
		if enabled {
			_ = ctrl.EnterPlanMode()
		} else {
			ctrl.LeavePlanMode()
		}
	}
	sess := loadSession(rt, sessionID)
	if sess == nil {
		return
	}
	v := enabled
	sess.PlanEnabled = &v
	_ = rt.SessStore.SaveSession(sess)
}

// planEntries 把会话待办转成 ACP 计划条目。
func planEntries(rt *agent.Runtime, sessionID string) []acp.PlanEntry {
	store := rt.TodoStore()
	if store == nil {
		return nil
	}
	items := store.ListFor(sessionID)
	if len(items) == 0 {
		return nil
	}
	out := make([]acp.PlanEntry, 0, len(items))
	for _, it := range items {
		priority := it.Priority
		if priority == "" {
			priority = acp.PlanPriorityMedium
		}
		out = append(out, acp.PlanEntry{
			Content:  it.Content,
			Priority: priority,
			Status:   string(it.Status),
		})
	}
	return out
}

func loadSession(rt *agent.Runtime, sessionID string) *session.Session {
	if rt == nil || rt.SessStore == nil || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	sess, err := rt.SessStore.LoadSession(sessionID)
	if err != nil {
		return nil
	}
	return sess
}

// readSecretFromTerminal 读一行不回显的输入（API Key）。
//
// 三种情况都要能跑：
//   - 真终端：term.ReadPassword 关回显；
//   - 管道/脚本：ReadPassword 会失败，退化为普通读取；
//   - 输入已被 bufio 缓冲（粘贴或管道一次写入多行）：直接读缓冲，
//     否则 ReadPassword 会等一个永远不会来的新输入。
func readSecretFromTerminal(prompt string, r *bufio.Reader) (string, error) {
	fmt.Fprint(os.Stdout, prompt)
	if r.Buffered() > 0 {
		line, err := r.ReadString('\n')
		fmt.Fprintln(os.Stdout)
		if err != nil && line == "" {
			return "", err
		}
		return strings.TrimSpace(line), nil
	}
	b, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stdout)
	if err == nil {
		return string(b), nil
	}
	line, rerr := r.ReadString('\n')
	if rerr != nil && line == "" {
		return "", rerr
	}
	return strings.TrimSpace(line), nil
}
