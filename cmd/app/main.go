package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"zcode-go/internal/agent"
	"zcode-go/internal/config"
	"zcode-go/internal/core/permission"
	"zcode-go/internal/core/subagent"
	"zcode-go/internal/memory/store"
	internalui "zcode-go/internal/ui"
)

func main() {
	var win *mygo.Window
	var chatApp *internalui.ChatApp

	dispatcher := func(fn func()) {
		if win != nil {
			win.Update(fn)
		} else {
			fn()
		}
	}

	// 父轮正文、思考与工具事件统一走 ctx 里的 TurnSink（TurnEvent）按 SessionID 精准路由。
	// 宿主 StreamCallbacks 只保留子代理等非父轮通道，避免无 SessionID 的旧回调在多会话切换/并行时串台。
	callbacks := &agent.StreamCallbacks{
		// 子代理执行过程：状态/步数/最近工具/正文增量都经这里进「子代理卡」。
		// 不能塞进 OnText——那是父对话的正文通道，会把子代理内容混进主回答。
		OnSubagentEvent: func(ev subagent.SubagentEvent) {
			if chatApp != nil {
				chatApp.ApplySubagentEvent(ev)
			}
		},
	}

	ctx := context.Background()
	defaultWs := config.EnsureDefaultWorkspaceDir()
	rt, err := agent.NewRuntime(ctx, agent.RuntimeConfig{
		WorkspacePath: defaultWs,
		Callbacks:     callbacks,
	})
	if err != nil {
		log.Fatalf("Failed to initialize CoFellow agent runtime: %v", err)
	}
	defer rt.Close()

	chatApp = internalui.NewChatApp(rt.TurnLoop, rt.SessStore, rt.MemStore, dispatcher)
	// 每会话一个 TurnRunner：共用一个实例时第二个会话会阻塞在 TurnLoop.turnMu 上，
	// 界面停在 Thinking... 且无任何提示。按工作区取实例后，不同工作区的会话可并行，
	// 同工作区的会话仍共用（turnMu 让它们排队，这是安全且符合直觉的）。
	chatApp.RunnerFactory = rt.NewSessionRunner
	// 删除会话时回收它的会话级授权与专属 runner：
	// 授权语义是「本次会话本次运行」，不清理会让同 workspace 重建的会话继承旧授权。
	chatApp.RevokeSessionGrants = func(sessionID string) {
		if rt.Permission != nil {
			rt.Permission.RevokeSession(sessionID)
		}
		if rt.PlanReg != nil {
			rt.PlanReg.Close(sessionID)
		}
	}
	chatApp.ReleaseRunner = rt.ReleaseSessionRunner
	chatApp.PlanCtrl = rt.PlanCtrl
	chatApp.PlanReg = rt.PlanReg
	chatApp.Scheduler = rt.Scheduler
	chatApp.HooksRunner = rt.HooksRunner
	// 首启引导只由真实应用开启：它会全屏覆盖主界面，headless 测试不能默认遇到。
	chatApp.EnableOnboarding()
	// 导入完成后刷新侧栏，让刚导入的 ZCode 会话立刻出现在任务列表里。
	chatApp.OnImportFinished = func() { chatApp.ReloadWorkspaceSessions() }
	// 权限审批接线：Broker 是内核请求表（permission.RequestBroker），
	// Ask 登记请求 + 发 permission.asked 事件 + 阻塞等 Respond；UI 经
	// OnAsked/OnSettled 只做展示投影，Bot/手机等远端 adapter 无需实现 Broker。
	// 这是权限层进入执行链的唯一开关——不接的话 guarded 档位、Plan 只读闸门、
	// 方案批准后的 allowed_prompts 授权三条语义全部空转（模型在计划模式下照样写文件）。
	rt.SetPermissionBroker(chatApp.Requests)
	// 审批卡上的风险等级复用内核同一套 bash AST 分级，保证卡片与判定口径一致。
	chatApp.PermissionRisk = agent.ToolRiskLevel
	// 新建项目时可调起系统文件夹选择器（原生对话框，走 mygo Dialog 模块）。
	chatApp.OnPickFolder = func() (string, error) {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Title:     "选择源文件夹",
			Directory: true,
		})
		if err != nil {
			return "", err
		}
		if len(paths) == 0 {
			return "", nil
		}
		return paths[0], nil
	}
	// 附件：多选文件；是否内联由文件大小/类型决定（见 internal/ui/attachments.go）。
	chatApp.OnPickFiles = func() ([]string, error) {
		return mygo.Dialog.Open(mygo.OpenDialogOptions{
			Title:    "添加附件",
			Multiple: true,
		})
	}
	// 剪贴板图片（PNG）；没有图片时返回空。
	chatApp.OnPasteImage = func() ([]byte, error) {
		data := mygo.Clipboard.ReadImage()
		if len(data) == 0 {
			return nil, nil
		}
		return data, nil
	}
	// / 菜单技能快照：UI 只读副本，不持有 skills.Registry 指针。
	chatApp.SkillCatalog = func() []internalui.SkillItem {
		if rt.SkillReg == nil {
			return nil
		}
		list := rt.SkillReg.List()
		out := make([]internalui.SkillItem, 0, len(list))
		for _, s := range list {
			out = append(out, internalui.SkillItem{
				Name:        s.Name,
				Description: s.Description,
				Path:        s.Path,
				Content:     s.Content,
			})
		}
		return out
	}
	// 内置工具快照：从 Runtime.Tools() (Registry) 动态反射元数据，UI 零硬编码
	chatApp.BuiltinToolCatalog = rt.Tools
	chatApp.OnSkillsReload = func() {
		rt.ReloadSkills()
		chatApp.InvalidateSkillsCache()
	}
	chatApp.OffPeakQueue = rt.OffPeakQueue
	// 启动时套用已保存的外观偏好（主题/字号），避免每次打开都回到默认值。
	if rt.Config != nil {
		chatApp.Appearance = rt.Config.Appearance
	}
	// 提问与方案审批工具现在会阻塞等待用户决策：挂起/撤销时通知 UI 重绘卡片。
	if rt.PlanReg != nil {
		rt.PlanReg.SetNotify(func() {
			if chatApp != nil {
				chatApp.RefreshFromAgent()
			}
		})
	}
	if rt.PlanCtrl != nil {
		rt.PlanCtrl.SetNotify(func() {
			if chatApp != nil {
				chatApp.RefreshFromAgent()
			}
		})
	}
	chatApp.ModelClientFactory = rt.NewModelClient
	chatApp.SubagentReload = func() {
		if rt.SubagentMgr != nil {
			rt.SubagentMgr.Reload()
		}
	}
	chatApp.OnModelConfigUpdated = func(modelCfg config.ModelConfig) {
		_ = rt.UpdateModelConfig(modelCfg)
	}
	// 外部改写 ~/.cofellow/config.json 后自动生效（2026-11-26 需求）。
	// 典型使用者是 Magpie 风格的插件：它直接改盘上的 baseUrl/apiKey/model，
	// 不该要求用户重启应用。监听在 Runtime 内部进行：
	//   1. ApplyConfig 按 diff 热更新（模型客户端/预算/权限/记忆/搜索）；
	//   2. 回调里把新配置投影到界面（模型胶囊/外观/档位）。
	// 进程内写盘的路径（设置页保存等）已在 Runtime 里同步过指纹，
	// 监听器不会把自写当成外部修改，因此这里不需要额外处理。
	rt.WatchConfig(ctx, 0, func(next *config.AppConfig) {
		chatApp.ApplyExternalConfig(next)
	})
	chatApp.OnWebSearchConfigUpdated = rt.SetWebSearchConfig
	// 个性化指令保存后重读 AGENTS.md，让之后新建会话立即使用新提示词；
	// 已存在会话历史里的 system message 保持不变。
	chatApp.OnUserInstructionsChanged = rt.ReloadUserInstructions
	// 记忆总开关：初始状态来自磁盘配置（Runtime 已 Normalize，缺失字段按开启），
	// 用户在设置里切换时由 UI 先写盘，再回调这里热应用召回/提炼。
	chatApp.MemoryEnabled = rt.MemoryEnabled()
	chatApp.OnMemoryEnabledChanged = func(enabled bool) {
		rt.SetMemoryEnabled(enabled)
	}
	// 执行档位：初始状态同样来自磁盘配置（NewChatApp 已读盘投影），
	// 用户切换档位时 UI 先写盘、再回调这里把权限服务切到新档位。
	chatApp.OnPermissionModeChanged = func(mode string) {
		if err := rt.SetPermissionMode(permission.Mode(mode)); err != nil {
			log.Printf("set permission mode %q: %v", mode, err)
		}
		if chatApp.CurrentSession != nil && chatApp.CurrentSession.ID != "" {
			rt.SetPermissionModeFor(chatApp.CurrentSession.ID, permission.Mode(mode))
		}
	}
	chatApp.OnSessionPermissionModeChanged = func(sessionID, mode string) {
		rt.SetPermissionModeFor(sessionID, permission.Mode(mode))
	}
	// 计划模式开关：独立于档位，只切换 plan.Controller 的运行态，不改权限档位。
	chatApp.OnPlanEnabledChanged = func(enabled bool) {
		rt.SetPlanEnabled(enabled)
	}
	// PlanCtrl 已在上面注入；补一次初始运行态，让界面与控制器保持一致。
	// 构造期 app.PlanCtrl 还是 nil，syncPermissionModeFromConfig 无法进入计划态。
	chatApp.ApplyInitialPlanState()
	// 会话/项目切换：把运行时的工具根、提示词与记忆库绑到新工作区。
	chatApp.OnWorkspaceChanged = func(path string) *store.MemoryStore {
		if err := rt.SetWorkspace(path); err != nil {
			log.Printf("set workspace %q: %v", path, err)
			return nil
		}
		return rt.MemStore
	}
	// 插件安装/启停后重建 skills 与 MCP 投影，保证开关立刻生效。
	chatApp.OnPluginsChanged = func() {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			if err := rt.ReprojectPlugins(ctx); err != nil {
				log.Printf("reproject plugins: %v", err)
			}
		}()
	}
	// 插件投影诊断：详情页/管理页据此显示 MCP 启动失败、缺依赖、缺配置等真实原因。
	chatApp.PluginDiagnostics = rt.PluginDiagnostics
	// 退出时结束所有 PTY 会话，避免遗留 shell 进程。
	defer chatApp.CloseAllTerminals()

	mygo.App.WhenReady(func() {
		win = mygo.NewWindow(mygo.WindowOptions{
			Title:     fmt.Sprintf("%s - AI Work Partner (Pure Go Native)", config.AppName),
			Width:     1180,
			Height:    800,
			MinWidth:  960,
			MinHeight: 600,
			// 无边框一体化：去掉系统标题栏与边框，由自绘顶栏承担窗口拖拽、
			// 侧栏开关、底部终端与右侧面板控制（对齐原版 ZCode 的窗口观感，
			// 同时避开 KWin 在边框上放窗口菜单导致的空间浪费）。
			Frameless:            true,
			HideWindowButtons:    true,
			TrafficLightPosition: &mygo.Point{X: 12, Y: 12},
			// 关闭系统阴影并使用透明窗口：圆角外不保留额外命中区域，
			// Linux 也不会再让 GTK 以 CSD 阴影包住整个页面。
			DisableShadow:   true,
			Transparent:     true,
			CornerRadius:    10,
			Vibrancy:        mygo.VibrancySidebar,
			BackgroundColor: "light-dark(#f8f8f8, #161616)",
			StateKey:        "main-window",
			Content:         ui.View(chatApp.View),
		})

		// 外壳圆角由 UI 绘制，窗口管理器的最大化/全屏状态必须同步给它。
		chatApp.WindowMaximized = win.IsMaximized()
		chatApp.WindowFullScreen = win.IsFullScreen()
		win.OnMaximize(func() {
			win.Update(func() { chatApp.WindowMaximized = true })
		})
		win.OnUnmaximize(func() {
			win.Update(func() { chatApp.WindowMaximized = false })
		})
		win.OnEnterFullScreen(func() {
			win.Update(func() { chatApp.WindowFullScreen = true })
		})
		win.OnLeaveFullScreen(func() {
			win.Update(func() { chatApp.WindowFullScreen = false })
		})

		// 把原生窗口控制能力注入 UI 层：自绘顶栏的 — ▢ ✕ 直接驱动窗口。
		chatApp.OnMinimize = func() {
			win.Minimize()
		}
		chatApp.OnMaximize = func() {
			win.ToggleMaximize()
		}
		chatApp.OnClose = func() {
			// 按会话草稿：自绘关闭按钮退出前落盘，下次启动恢复每个会话自己的输入。
			chatApp.SaveDrafts()
			win.Close()
		}
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatalf("MyGo App runtime error: %v", err)
	}
}
