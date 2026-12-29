// Package host 是 ACP 入口的装配层：把 Runtime、服务层与适配层接起来，
// 跑一条 stdio 上的 JSON-RPC 连接。
//
// 为什么单独成包：ACP 既可以从 `cofellow-cli acp` 进入，也可以被别的宿主
// 复用。装配逻辑（Runtime + service + adapter + 权限桥）只写一份，
// 入口只负责「解析参数 + 保证 stdout 独占」。
//
// 铁律：**stdout 只写协议帧**。调用方必须在调用 Run 之前把 os.Stdout 指向
// stderr，并把真正的 stdout 作为 Options.Out 传进来。
// 规格见 docs/kernel/acp-adapter-spec.md。
package host

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"liyp.cc/cofellow/internal/acp"
	"liyp.cc/cofellow/internal/acp/adapter"
	"liyp.cc/cofellow/internal/agent"
	"liyp.cc/cofellow/internal/agent/service"
	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/core/plan"
	"liyp.cc/cofellow/internal/filecheckpoint"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/sessiontitle"
	"liyp.cc/cofellow/internal/tools"
)

// Options 是 Run 的输入。
type Options struct {
	// Workspace 是工作目录；空表示进程当前目录。
	Workspace string
	// Version 是 agentInfo.version。
	Version string
	// In 是协议输入（通常是 stdin）。关闭它可以让读循环退出。
	In io.ReadCloser
	// Out 是协议输出（必须是真正的 stdout，不能是 stderr）。
	Out io.Writer
	// Logf 是诊断日志出口，必须写 stderr。
	Logf func(format string, args ...any)
}

// Run 装配运行时并跑 ACP 连接，直到对端关闭或 ctx 取消。
//
// 返回 nil 表示正常结束（对端关管道或收到退出信号）。
func Run(ctx context.Context, opts Options) error {
	logf := opts.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}

	workspace, err := resolveWorkspace(opts.Workspace)
	if err != nil {
		return err
	}

	rt, err := agent.NewRuntime(ctx, agent.RuntimeConfig{WorkspacePath: workspace})
	if err != nil {
		return fmt.Errorf("初始化运行时失败：%w", err)
	}
	defer rt.Close()

	svc := newService(rt)
	conn := acp.NewConn(opts.In, opts.Out, acp.WithLogf(logf))

	agentAdapter := adapter.New(conn, adapterConfig(rt, svc, opts.Version, logf))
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
			return fmt.Errorf("连接结束：%w", err)
		}
		return nil
	case <-ctx.Done():
		logf("收到退出信号，正在收尾")
		// 关 stdin 让读循环退出；同时关连接，让在等的出站请求立刻失败，
		// 而不是等对端回包。
		if opts.In != nil {
			_ = opts.In.Close()
		}
		_ = conn.Close()
		select {
		case <-serveErr:
		case <-time.After(2 * time.Second):
			// stdin 是普通文件/fifo 时 Close 不一定能打断阻塞读，
			// 这里不无限等：进程退出后 OS 会回收，rt.Close 仍会执行。
			logf("读循环未在 2s 内退出，直接收尾")
		}
		return nil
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
		// 每轮起跑前把 runner 切到会话自己记录的模型/档位。
		//
		// 不接这一步时，ACP 会话永远用全局 selection 的模型：新会话界面显示
		// 列表第一项、实际跑全局模型；加载的会话显示会话模型、实际跑全局模型。
		PrepareRunner: prepareRunner(rt),
	})
}

// adapterConfig 把 Runtime 的能力接到适配层。
func adapterConfig(rt *agent.Runtime, svc *service.Service, version string, logf func(string, ...any)) adapter.Config {
	return adapter.Config{
		Service: svc,
		Store:   rt.SessStore,
		Version: version,
		Logf:    logf,

		Models:          func() []adapter.ModelChoice { return modelChoices() },
		SessionModel:    func(sessionID string) (string, string, string) { return sessionModel(rt, sessionID) },
		DefaultModel:    defaultModel,
		ReasoningLevels: func(sessionID string) []string { return reasoningLevels(rt, sessionID) },
		ContextWindow:   func(sessionID string) int { return contextWindow(rt, sessionID) },
		GenerateTitle:   func(sessionID, seed string) string { return generateTitle(rt, sessionID, seed) },
		SetModel: func(sessionID, providerID, modelID, reasoning string) {
			rt.SetModelForSession(sessionID, providerID, modelID, reasoning)
		},

		SessionMode: func(sessionID string) string { return sessionMode(rt, sessionID) },
		SetMode: func(sessionID, mode string) {
			rt.SetPermissionModeFor(sessionID, permission.ParseMode(mode))
			// 持久化到会话记录：session/load 重开时要恢复档位。
			// 与桌面端 selectPermissionModeForTarget 同一口径。
			if sess := loadSession(rt, sessionID); sess != nil {
				sess.PermissionMode = mode
				_ = rt.SessStore.SaveSession(sess)
			}
		},
		SessionPlanEnabled: func(sessionID string) bool { return sessionPlanEnabled(rt, sessionID) },
		SetPlanEnabled:     func(sessionID string, enabled bool) { setSessionPlanEnabled(rt, sessionID, enabled) },

		PlanEntries: func(sessionID string) []acp.PlanEntry { return planEntries(rt, sessionID) },
		Diff:        diffForCall,
		PreviewDiff: previewDiff,

		// 会话级 MCP：编辑器（Zed 等）在 session/new 里带自己的 MCP 配置，
		// 只对该会话生效，不污染本机全局配置。
		SetSessionMCPServers:   rt.SetSessionMCPServers,
		ClearSessionMCPServers: rt.ClearSessionMCPServers,

		Commands:   acpCommands,
		RunCommand: runACPCommand(rt, svc),
	}
}

// configCacheTTL 是 LoadConfig 结果的缓存窗口。
//
// LoadConfig 单次约 2.8ms（读盘 + 供应商补齐 + 思考档位补全）。usage_update
// 每个 model.step 都要读一次上下文窗口，一轮几十步就是几十毫秒的纯浪费。
// 1 秒窗口对「模型列表/窗口大小」这类展示信息足够新，配置热更最多晚 1 秒生效。
const configCacheTTL = time.Second

var configCache struct {
	mu  sync.Mutex
	at  time.Time
	cfg *config.AppConfig
}

// loadConfigCached 返回短时缓存的配置（只读用途）。
//
// 调用方**不得修改**返回值：它是共享指针。需要改 Selection/Model 的路径
// （prepareRunner）必须自己 LoadConfig 拿独立副本。
func loadConfigCached() *config.AppConfig {
	configCache.mu.Lock()
	defer configCache.mu.Unlock()
	if configCache.cfg != nil && time.Since(configCache.at) < configCacheTTL {
		return configCache.cfg
	}
	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		return configCache.cfg
	}
	configCache.cfg = cfg
	configCache.at = time.Now()
	return cfg
}

// defaultModel 返回全局默认模型（会话没有显式选择时用它）。
func defaultModel() (providerID, modelID, reasoning string) {
	cfg := loadConfigCached()
	if cfg == nil {
		return "", "", ""
	}
	return cfg.Selection.ProviderID, cfg.Selection.ModelID, cfg.Selection.ReasoningLevel
}

// modelChoices 列出可切换的模型（provider/model）。
func modelChoices() []adapter.ModelChoice {
	cfg := loadConfigCached()
	if cfg == nil {
		return nil
	}
	// 先统计显示名：同一供应商下不同 ID 可能同名（实测 magpie 有 19 组），
	// 列表里会出现多条一模一样的项，用户没法区分。重名的补上 ID。
	counts := make(map[string]int)
	for _, p := range cfg.Providers {
		if p.Disabled {
			continue
		}
		for _, m := range p.EnabledModels() {
			counts[modelDisplayName(m)]++
		}
	}

	var out []adapter.ModelChoice
	for _, p := range cfg.Providers {
		if p.Disabled {
			continue
		}
		for _, m := range p.EnabledModels() {
			name := modelDisplayName(m)
			if counts[name] > 1 {
				name = name + " (" + m.ID + ")"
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

// modelDisplayName 返回模型的展示名（没有 name 时回落到 ID）。
func modelDisplayName(m config.ModelSpec) string {
	if m.Name != "" {
		return m.Name
	}
	return m.ID
}

func sessionModel(rt *agent.Runtime, sessionID string) (providerID, modelID, reasoning string) {
	sess := loadSession(rt, sessionID)
	if sess == nil {
		return "", "", ""
	}
	return sess.ProviderID, sess.ModelID, sess.ReasoningLevel
}

// reasoningLevels 返回会话当前模型支持的思考档位。
//
// 档位来自供应商声明或 models.dev 目录（LoadConfig 里的 EnrichReasoning
// 会补齐）。空表示该模型不可调档——此时不暴露 thought_level 配置项。
func reasoningLevels(rt *agent.Runtime, sessionID string) []string {
	cfg := loadConfigCached()
	if cfg == nil {
		return nil
	}
	providerID, modelID, _ := sessionModel(rt, sessionID)
	if providerID == "" || modelID == "" {
		providerID, modelID = cfg.Selection.ProviderID, cfg.Selection.ModelID
	}
	p, ok := cfg.FindProvider(providerID)
	if !ok {
		return nil
	}
	m, ok := p.ModelByID(modelID)
	if !ok {
		return nil
	}
	return m.ReasoningLevels
}

// contextWindow 返回会话当前模型的上下文窗口（usage_update 的 size）。
func contextWindow(rt *agent.Runtime, sessionID string) int {
	cfg := loadConfigCached()
	if cfg == nil {
		return 0
	}
	providerID, modelID, _ := sessionModel(rt, sessionID)
	if providerID == "" || modelID == "" {
		providerID, modelID = cfg.Selection.ProviderID, cfg.Selection.ModelID
	}
	p, ok := cfg.FindProvider(providerID)
	if !ok {
		return 0
	}
	m, ok := p.ModelByID(modelID)
	if !ok {
		return 0
	}
	return m.ContextWindow
}

// generateTitle 为会话生成标题（首轮结束后调用一次）。
//
// 与桌面端同一入口：sessiontitle.Generate 走一次轻量模型调用。
// 返回空串表示不生成（种子太短、模型不可用等）。
func generateTitle(rt *agent.Runtime, sessionID, seed string) string {
	sess := loadSession(rt, sessionID)
	if sess == nil {
		return ""
	}
	if !sessiontitle.ShouldGenerate(seed) {
		return ""
	}
	return sessiontitle.Generate(sess.ProviderID, sess.ModelID, sess.ReasoningLevel,
		sessiontitle.NormalizeSeed(seed))
}

func sessionMode(rt *agent.Runtime, sessionID string) string {
	// 先读实时权限服务：SetMode 只改内存态，会话记录要等下一次落盘。
	// 只读会话记录的话，客户端刚切完档位、下一次 configOptions 又报回旧值，
	// 表现为「改了没反应」。
	if rt != nil && rt.Permission != nil {
		if m := rt.Permission.ModeFor(sessionID); m != "" {
			return string(m)
		}
	}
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

// previewDiff 在工具执行前，用「入参 + 当前文件」算出将要产生的 diff。
//
// 与 diffForCall 互补：写前镜像要等工具真正执行才存在，审批时拿不到；
// 这里直接读当前文件 + 入参推导，让编辑器在批准前就能展示 proposed change。
func previewDiff(cwd, toolName, input string) (path string, oldText *string, newText string, ok bool) {
	var in struct {
		FilePath   string `json:"file_path"`
		Content    string `json:"content"`
		OldString  string `json:"old_string"`
		NewString  string `json:"new_string"`
		ReplaceAll bool   `json:"replace_all"`
	}
	if err := json.Unmarshal([]byte(input), &in); err != nil || strings.TrimSpace(in.FilePath) == "" {
		return "", nil, "", false
	}
	p := tools.ResolvePath(cwd, in.FilePath)
	switch toolName {
	case "write":
		old, existed := readFileIfExists(p)
		if existed {
			s := string(old)
			oldText = &s
		}
		return p, oldText, in.Content, true
	case "edit":
		old, existed := readFileIfExists(p)
		if !existed || in.OldString == "" {
			return "", nil, "", false
		}
		s := string(old)
		if in.ReplaceAll {
			if !strings.Contains(s, in.OldString) {
				return "", nil, "", false
			}
			oldText = &s
			return p, oldText, strings.ReplaceAll(s, in.OldString, in.NewString), true
		}
		// 非 replace_all 时 old_string 必须唯一，否则工具本身会拒绝；
		// 这里按同一口径，避免预览出一个不会发生的 diff。
		if strings.Count(s, in.OldString) != 1 {
			return "", nil, "", false
		}
		oldText = &s
		return p, oldText, strings.Replace(s, in.OldString, in.NewString, 1), true
	}
	return "", nil, "", false
}

// readFileIfExists 读文件；不存在返回 existed=false（新建文件场景）。
func readFileIfExists(path string) ([]byte, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	return data, true
}

// prepareRunner 在每轮起跑前把 runner 切到会话自己记录的模型/档位。
//
// 与桌面端 app.prepareRunner 同一口径（ACP 没有 UI 层，这里只做模型与权限同步）：
//   - 会话记录里有模型 → 按它重建客户端（模型被删除/停用时回落全局默认并同步记录）；
//   - 会话记录里有权限档位 → 落到运行时（sessionMode 先读运行时模式）。
func prepareRunner(rt *agent.Runtime) func(sess *session.Session, runner agentsession.TurnRunner) {
	return func(sess *session.Session, runner agentsession.TurnRunner) {
		if sess == nil || runner == nil {
			return
		}
		if sess.ProviderID != "" && sess.ModelID != "" {
			cfg, err := config.LoadConfig()
			if err == nil && cfg != nil {
				cfg.Selection = config.Selection{
					ProviderID:     sess.ProviderID,
					ModelID:        sess.ModelID,
					ReasoningLevel: sess.ReasoningLevel,
				}
				resolved, ok := cfg.ResolveSelection()
				if !ok {
					// 会话记录的模型已被删除/停用：回落到盘上的全局默认，
					// 并同步会话记录，避免下一轮又按失效模型重建。
					def, derr := config.LoadConfig()
					if derr != nil || def == nil {
						return
					}
					cfg.Selection = def.Selection
					resolved, ok = cfg.ResolveSelection()
					if !ok {
						return
					}
					sess.ProviderID = resolved.ProviderID
					sess.ModelID = resolved.ModelName
					sess.ReasoningLevel = resolved.ReasoningLevel
					if rt.SessStore != nil {
						_ = rt.SessStore.SaveSession(sess)
					}
				}
				cfg.Model = resolved
				curProv, curMod := runner.ModelIdentity()
				// 指纹包含思考档位/协议/Key 等「会影响一次请求」的事实：只比
				// provider/model 会漏掉「同一模型换了思考档位」，runner 会继续
				// 用旧档位发请求。与桌面端 app.prepareRunner 同一判定。
				want := config.ModelFingerprint(resolved)
				curFingerprint := ""
				if fp, ok := runner.(interface{ ModelFingerprint() string }); ok {
					curFingerprint = fp.ModelFingerprint()
				}
				if curProv != sess.ProviderID || curMod != sess.ModelID || curFingerprint != want {
					if client := rt.NewModelClient(resolved); client != nil {
						runner.SetModel(client)
						runner.SetModelInfo(sess.ProviderID, sess.ModelID)
						if fp, ok := runner.(interface{ SetModelFingerprint(string) }); ok {
							fp.SetModelFingerprint(want)
						}
					}
				}
				// 预算必须跟着本轮真正要用的模型走：只换客户端不换预算时，
				// 界面是 1M 窗口的模型，压缩阈值却还停在全局回落的 64000。
				agentsession.SetBudgetForModel(runner, cfg, cfg.Model)
			}
		}
		if mode := strings.TrimSpace(sess.PermissionMode); mode != "" {
			rt.SetPermissionModeFor(sess.ID, permission.ParseMode(mode))
		}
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
