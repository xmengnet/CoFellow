package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/agent"
	"liyp.cc/cofellow/internal/buddy"
	"liyp.cc/cofellow/internal/buildinfo"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/core/subagent"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/diag"
	"liyp.cc/cofellow/internal/hostnotify"
	"liyp.cc/cofellow/internal/im"
	"liyp.cc/cofellow/internal/logging"
	"liyp.cc/cofellow/internal/memory/store"
	"liyp.cc/cofellow/internal/notify"
	"liyp.cc/cofellow/internal/powermgr"
	"liyp.cc/cofellow/internal/profiling"
	"liyp.cc/cofellow/internal/remotehost"
	internalui "liyp.cc/cofellow/internal/ui"
	"liyp.cc/cofellow/internal/webapi"
	"liyp.cc/cofellow/locales"
)

func main() {
	// ACP 子命令：不抢单实例锁、不初始化 GUI。
	//
	// 必须放在最前面：ACP 是「每个编辑器窗口一个子进程」，抢 GUI 的单实例锁
	// 会让第二个窗口的 Agent 直接退出；GUI 初始化（窗口/图形后端）在无头
	// 场景下也没有意义。
	if args, ok := acpSubcommandArgs(os.Args); ok {
		os.Exit(runACPSubcommand(args))
	}

	// 单实例锁必须放在最前面，早于 Runtime/数据库初始化。
	//
	// 为什么位置这么关键：第二个实例若先打开了 db.sqlite 才被拦下，
	// 它就已经参与 WAL 读写了。实测两个实例同时写同一个库会让 WAL
	// 无限膨胀（曾到 3.6GB），退出时刷盘把 UI 卡死。
	// 拿不到锁时 mygo 会把命令行与工作目录转发给已在运行的实例，
	// 并由那个实例借 Wayland activation token 把窗口提到前台，
	// 所以这里直接返回即可——用户看到的是「旧窗口被唤起」，符合直觉。
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}

	// 运行日志：从图标启动时 .desktop 是 Terminal=false，stderr 没有接收方，
	// 内核/启动期的 log.Printf 全都会丢。这里统一落到 ~/.cofellow/logs，
	// 顺手把标准库 log 接进同一份 JSONL，让既有调用点不必逐个改写。
	// COFELLOW_LOG_CONSOLE=1 时可同时在终端看到（make dev 排障用）。
	appLog := logging.New("app")
	closeLog := logging.Init(logging.Options{Dir: filepath.Join(config.AppHome(), "logs")})
	defer closeLog()
	log.SetOutput(logging.StdLogWriter())
	appLog.Info("app.started", "CoFellow started", logging.Fields{
		Context: map[string]any{
			"version": buildinfo.EffectiveVersion(),
			"logDir":  logging.Dir(),
			"home":    config.AppHome(),
		},
	})

	// 内存/CPU 排障端点：默认关闭，只有显式设置 COFELLOW_PPROF 才启动，
	// 且只监听回环地址（见 internal/profiling）。发布版保持零开销；环境
	// 变量写错时只记日志，不能阻断应用启动。
	if prof, err := profiling.StartFromEnv(); err != nil {
		log.Printf("pprof: %v", err)
	} else if prof != nil {
		// 帧计数与 pprof 共用一个开关：/api/system 的 frames 字段属于诊断面，
		// 正常运行时既不算帧数也不暴露这个字段。
		diag.Enable()
		log.Printf("pprof: listening on http://%s/debug/pprof/ (heap: go tool pprof -http=:8081 http://%s/debug/pprof/heap)", prof.Addr, prof.Addr)
		defer prof.Close()
	}

	var win *mygo.Window
	var chatApp *internalui.ChatApp
	// tray 在 App.WhenReady 里创建（NewTray 要求应用已就绪）。
	// 平台不支持托盘时为 nil：应用照常可用，只是没有常驻图标。
	var tray *hostnotify.Tray

	// 窗口就绪前可能已经有第二次启动到达（用户连点两下图标、脚本快速重跑）：
	// mygo 的 socket 从拿到锁的那刻就在收，而监听器不缓存已发生的事件，
	// 所以在 WhenReady 里才注册就会漏掉它们。这里先用一个标记接住，
	// 就绪后再补一次唤起动作。
	var (
		secondInstanceMu    sync.Mutex
		secondInstanceEarly bool
	)
	showMainWindow := func() {
		if win == nil {
			return
		}
		if win.IsMinimized() {
			win.Restore()
		}
		if !win.IsVisible() {
			win.Show()
		}
		win.Focus()
	}
	mygo.App.OnSecondInstance(func(_ []string, _ string) {
		secondInstanceMu.Lock()
		if win == nil {
			secondInstanceEarly = true
			secondInstanceMu.Unlock()
			return
		}
		secondInstanceMu.Unlock()
		showMainWindow()
		// 明确告诉用户「这次启动被合并了」，而不是让静默退出的第二实例
		// 看起来像程序打不开。
		if chatApp != nil {
			chatApp.NotifySecondInstance()
		}
	})

	dispatcher := func(fn func()) {
		if win != nil {
			win.Update(fn)
		} else {
			fn()
		}
	}

	// 界面语言：声明应用支持的语言（第一个是回退语言），并注册语言变化
	// 后的重建动作。具体显示哪种由 config.UILanguage 决定（空=跟随系统）。
	mygo.App.SetLanguages(config.UILanguageZhHans, config.UILanguageEn)
	mygo.App.OnLocaleChanged(func(string) {
		if win != nil {
			win.SetTitle(locales.AppWindowTitle(config.AppName))
		}
		if tray != nil {
			tray.Refresh()
		}
	})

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

	// 启动时按磁盘配置选择界面语言；空串表示跟随系统。
	if rt.Config != nil {
		mygo.App.SetLocale(rt.Config.UILanguageValue())
	}

	chatApp = internalui.NewChatApp(rt.TurnLoop, rt.SessStore, rt.MemStore, dispatcher)
	// 设置页切换界面语言后热应用；空串表示跟随系统。
	chatApp.OnUILanguageChanged = func(language string) {
		mygo.App.SetLocale(language)
	}
	// WebView 能力探测：设置页据此决定是否显示 HTML/SVG/浏览器 WebView 开关。
	// WebViewAvailable 可在 App.Run 前调用；窗口在 WhenReady 里再注入。
	chatApp.WebViewAvailable = mygo.WebViewAvailable()
	previewCfg := config.DefaultConfig().Preview
	if cfg, err := config.LoadConfig(); err == nil && cfg != nil {
		previewCfg = cfg.Preview
	}
	chatApp.PreviewHTMLBackend = previewCfg.HTMLBackendValue(chatApp.WebViewAvailable)
	chatApp.PreviewSVGBackend = previewCfg.SVGBackendValue(chatApp.WebViewAvailable)
	// 交互视图引导：只有 WebView 可用且 HTML 预览开启时才向模型宣告目录与
	// ::visualize 指令；关闭/不可用时整段省略（对齐原版 visualize 插件禁用）。
	rt.SetVisualizeGuidance(func(sessionID string) string {
		if !chatApp.WebViewAvailable || chatApp.PreviewHTMLBackend != config.PreviewBackendWebView {
			return ""
		}
		dir, err := config.EnsureVisualizationsDir(sessionID)
		if err != nil {
			return ""
		}
		return "Interactive views are available in this Desktop host.\n" +
			"- Use them only when the user needs to see or explore something in the conversation; use a Markdown table for tables and Mermaid for static structures.\n" +
			"- Write a self-contained HTML fragment (no <!doctype>, <html>, <head> or <body>) to a lowercase-hyphenated .html file in the session visualization directory.\n" +
			"- Emit ::visualize{\"path\":\"<absolute path>\"} on its own line in the final response only; do not wrap it in backticks or a code fence, and do not add a Markdown link.\n" +
			"- Use inline CSS/JS only; do not fetch external resources; keep the fragment under 1 MB.\n" +
			"- Keep the fragment focused on the visual; put explanations in the surrounding prose.\n" +
			"- Use var(--background), var(--foreground), var(--card), var(--border), var(--primary) for theme-aware colors; do not hardcode black/white.\n" +
			"Visualization directory for this session: " + dir
	})
	// 浏览器工具的 WebView 后端：桌面宿主提供右侧 Side Pane 面板；
	// CLI/Web/远控不注入，工具固定走 chromedp。
	rt.SetBrowserViewHost(chatApp)
	// 知识库服务与工具由同一个 Runtime 持有：页面读写与 Agent 检索看到同一份数据。
	chatApp.Knowledge = rt.Knowledge
	// 条目向量索引进度：回调在嵌入协程上跑，内部经 Dispatcher 切回 UI 线程。
	chatApp.SubscribeKnowledgeProgress()
	// 会话级知识库作用域：输入框启用哪些库，kb_search 等工具就只在这些库里查。
	chatApp.OnKnowledgeScopeChanged = func() {
		rt.SetKnowledgeScope(chatApp.KnowledgeScopeForSession)
	}
	rt.SetKnowledgeScope(chatApp.KnowledgeScopeForSession)
	// 嵌入模型热替换：Runtime 按配置重建嵌入器，已建向量按 model_id 隔离。
	chatApp.OnKnowledgeEmbeddingChanged = func() {
		cfg, err := config.LoadConfig()
		if err != nil || cfg == nil {
			return
		}
		rt.SetKnowledgeEmbedding(cfg)
	}
	// 知识库导入只接受纯文本类；文件过滤与 internal/knowledge 的扩展名表保持一致。
	chatApp.OnPickKnowledgeFiles = func() ([]string, error) {
		return mygo.Dialog.Open(mygo.OpenDialogOptions{
			Title:    locales.DialogImportKnowledge(),
			Multiple: true,
			Filters: []mygo.FileFilter{{
				Name: locales.FilterTextAndCode(),
				Extensions: []string{
					"md", "mdx", "markdown", "txt", "text", "docx", "pdf",
					"go", "ts", "tsx", "js", "jsx", "py", "rs", "java", "c", "h", "cc", "cpp",
					"sql", "sh", "bash", "zsh", "json", "yaml", "yml", "toml", "ini", "csv",
					"html", "htm", "xml",
				},
			}},
		})
	}
	// 桌面端开启「首轮标题模型命名」：会话创建先用本地派生标题，首轮后异步用
	// 会话当前模型生成正式标题（用户手动重命名后不再覆盖）。
	chatApp.TitleGenerationEnabled = true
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
	// 定时任务的目标解析：项目路径/ID → ProjectTarget（含项目默认权限与模型）。
	// 必须在开始服务前注入，CronCreate 才能拒绝未登记项目、按目标项目取档位。
	targetByPath, targetByID := agent.NewProjectTargetResolvers(chatApp.ProjectStore, func() string {
		if rt.Config != nil {
			return rt.Config.Permission.Mode
		}
		return ""
	})
	rt.SetAutomationProjectResolvers(targetByPath, targetByID)
	// 伙伴（主助手）：伙伴 = 普通项目 + 主会话 + 受控跨会话工具。
	// 服务装配失败不阻断启动（伙伴是可选能力），但要在日志里留痕；
	// 成功后把「会话覆盖层」交给 Runtime，伙伴会话才会用伙伴的提示词与工具。
	buddySvc, buddyErr := openBuddyService(rt, chatApp)
	if buddyErr != nil {
		log.Printf("buddy: %v", buddyErr)
	} else if buddySvc != nil {
		// 侧栏「伙伴」区的渲染投影：启动时算一次，创建/删除后再刷新。
		chatApp.BuddyService = buddySvc
		chatApp.ReloadBuddies()
		// 助手主会话是控制面：CronCreate 据此强制显式 project/assistant scope。
		rt.SetAssistantSessionResolver(buddySvc.IsCanonicalSession)
	}
	chatApp.PlanCtrl = rt.PlanCtrl
	chatApp.PlanReg = rt.PlanReg
	chatApp.Scheduler = rt.Scheduler
	chatApp.HooksRunner = rt.HooksRunner
	// 用户级 hooks 保存后，运行时按各项目重建执行器（插件 hooks 按项目启停）。
	chatApp.OnHooksChanged = rt.ReloadHooks
	// 后台任务胶囊：状态行展示运行中的 run_in_background bash（对齐原版「活跃」）。
	chatApp.BackgroundTasks = rt.Background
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
			Title:     locales.DialogPickSourceFolder(),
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
			Title:    locales.DialogAddAttachments(),
			Multiple: true,
		})
	}
	// 自定义伙伴头像：只选一张图片，后续由 UI 进入圆形裁剪弹窗。
	chatApp.OnPickImage = func() (string, error) {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Title:   locales.DialogPickAvatar(),
			Filters: []mygo.FileFilter{{Name: locales.FilterImages(), MIMETypes: []string{"image/*"}}},
		})
		if err != nil || len(paths) == 0 {
			return "", err
		}
		return paths[0], nil
	}
	// 剪贴板图片（PNG）；没有图片时返回空。
	chatApp.OnPasteImage = func() ([]byte, error) {
		data := mygo.Clipboard.ReadImage()
		if len(data) == 0 {
			return nil, nil
		}
		return data, nil
	}
	// 剪贴板文件列表：文件管理器里「复制」的文件只给 text/uri-list，既没有文本
	// 也没有位图，Ctrl+V 时靠它认出粘贴的是一批文件。
	chatApp.OnPasteFiles = func() ([]string, error) {
		return mygo.Clipboard.ReadFiles()
	}
	// 图片预览的「保存」：系统保存对话框选目标路径，写入原图字节。
	chatApp.OnSaveImage = func(name string, data []byte) (string, error) {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Title:       locales.DialogSaveImage(),
			DefaultPath: name,
			Filters:     []mygo.FileFilter{{Name: locales.FilterImages(), MIMETypes: []string{"image/*"}}},
		})
		if err != nil || path == "" {
			return path, err
		}
		// 用户可能把文件名改得没有扩展名：沿用原附件的扩展名，
		// 避免存出一个系统认不出类型的文件。
		if filepath.Ext(path) == "" {
			if ext := filepath.Ext(name); ext != "" {
				path += ext
			}
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			return "", err
		}
		return path, nil
	}
	// 分享图「复制」：把 PNG 直接写进系统剪贴板，粘贴到聊天工具/文档里即可。
	// mygo.Clipboard.WriteImage 内部会做 png.Decode 校验，失败会把错误带回来，
	// 这样 UI 层能提示「复制失败」而不是静默无效。
	chatApp.OnCopyImage = func(data []byte) error {
		return mygo.Clipboard.WriteImage(data)
	}
	// / 菜单技能快照：UI 只读副本，不持有 skills.Registry 指针。
	chatApp.SkillCatalog = func() []internalui.SkillItem {
		reg := rt.SkillRegistry()
		if reg == nil {
			return nil
		}
		list := reg.List()
		out := make([]internalui.SkillItem, 0, len(list))
		for _, s := range list {
			out = append(out, internalui.SkillItem{
				Name:        s.Name,
				Description: s.Description,
				Path:        s.Path,
				Content:     s.Content,
				Source:      string(s.Source),
				Disabled:    !s.Enabled,
				PluginName:  s.PluginName,
			})
		}
		return out
	}
	// 内置工具快照：从 Runtime.Tools() (Registry) 动态反射元数据，UI 零硬编码
	chatApp.BuiltinToolCatalog = rt.Tools
	// 插件斜杠命令快照：/ 菜单的第三类候选（commands/*.md 投影）。
	chatApp.PluginCommandCatalog = rt.PluginCommands
	chatApp.OnSkillsReload = func() {
		rt.ReloadSkills()
		chatApp.InvalidateSkillsCache()
	}
	// 技能目录监听在后台重扫后通知 UI 清缓存：Agent 新建的 SKILL.md 要能
	// 立刻出现在 / 菜单与技能页，而不是等用户手动点刷新。
	// 回调发生在监听协程，必须经 Dispatcher 切回 UI 线程再改 UI 状态。
	rt.SetOnSkillsChanged(func() {
		dispatch := func() { chatApp.InvalidateSkillsCache() }
		if chatApp.Dispatcher != nil {
			chatApp.Dispatcher(dispatch)
			return
		}
		dispatch()
	})
	// 技能开关保存后立即用新配置快照重扫，不等配置文件监听器换指针。
	chatApp.OnSkillOverridesChanged = func(cfg *config.AppConfig) {
		rt.ReloadSkillsWithConfig(cfg)
		chatApp.InvalidateSkillsCache()
	}
	// 删除非插件技能：Runtime 负责受控根校验与注册表重扫。
	chatApp.OnSkillDelete = func(name, path string) error {
		if err := rt.DeleteSkill(name, path); err != nil {
			return err
		}
		chatApp.InvalidateSkillsCache()
		return nil
	}
	chatApp.OffPeakQueue = rt.OffPeakQueue
	// 闲时任务「运行下一个」：真实执行在 Runtime（隔离 runner + service 轮次编排），
	// UI 只持有这个入口，不依赖 Runtime 类型。
	chatApp.RunNextOffPeak = rt.RunNextOffPeak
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
	// 活跃胶囊里子代理行的停止按钮。Cancel 会写 killed 状态并把「被用户停止」
	// 的通知回投父会话，因此父模型会把这一轮说完，而不是干等一个不来的结果。
	chatApp.SubagentCancel = func(agentID string) error {
		if rt.SubagentMgr == nil {
			return fmt.Errorf("子智能体管理器未就绪")
		}
		// 返回 false 说明这条子代理已经自然结束、只是胶囊还没刷新：
		// 对用户来说等于「没停到」，提示一下顺带立刻重绘。
		if !rt.SubagentMgr.Cancel(agentID) {
			chatApp.RefreshFromAgent()
			return fmt.Errorf("子代理已不在运行")
		}
		chatApp.RefreshFromAgent()
		return nil
	}
	chatApp.OnModelConfigUpdated = func(modelCfg config.ModelConfig) {
		_ = rt.UpdateModelConfig(modelCfg)
	}
	// IM 适配器宿主（Telegram / 飞书）。
	//
	// 位置在 WatchConfig 之前：热更回调要能对它做 Restart，闭包引用的变量必须
	// 先声明。
	//
	// 它不是「第二个 Agent」：适配器拿到的 Service 就是 chatApp.Service，
	// 与手机远控/桌面输入框完全同一份会话世界。各建一份会让三者同时写
	// ~/.cofellow（internal/session 只有进程内锁），表现为静默丢数据。
	//
	// 未配置任何平台时零副作用：不建锁文件、不起 goroutine、不打日志。
	var botsCfg config.BotsConfig
	if rt.Config != nil {
		botsCfg = rt.Config.Bots
	}
	imHost := im.NewHost(im.HostConfig{
		Bots:    botsCfg,
		Service: chatApp.Service,
		Logf: func(format string, args ...any) {
			appLog.Info("im.host", fmt.Sprintf(format, args...), logging.Fields{})
		},
	})
	if err := imHost.Start(); err != nil {
		// 起不来不该拖垮桌面：用户配了个错的 token，仍然要能正常对话。
		appLog.Warn("im.start_failed", "IM adapters did not start", logging.Fields{
			Context: map[string]any{"error": err.Error()},
		})
	}
	// 退出时先停适配器、再释放锁（顺序由 Host.Stop 保证）。反过来会让另一个
	// 进程趁我们还在 long-poll 时抢到锁，两个进程各收一半消息。
	//
	// 这层 defer 只是兜底；正常路径在下面「收尾在跑的轮次」之前显式调用一次。
	// Stop 幂等，调用两次是安全的。
	stopIM := func() {
		imStopCtx, imStopCancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer imStopCancel()
		if err := imHost.Stop(imStopCtx); err != nil {
			appLog.Warn("im.stop_failed", "IM adapters did not stop cleanly", logging.Fields{
				Context: map[string]any{"error": err.Error()},
			})
		}
	}
	defer stopIM()

	// 外部改写 ~/.cofellow/config.json 后自动生效（2026-11-26 需求）。
	// 典型使用者是 Magpie 风格的插件：它直接改盘上的 baseUrl/apiKey/model，
	// 不该要求用户重启应用。监听在 Runtime 内部进行：
	//   1. ApplyConfig 按 diff 热更新（模型客户端/预算/权限/记忆/搜索）；
	//   2. 回调里把新配置投影到界面（模型胶囊/外观/档位）。
	// 进程内写盘的路径（设置页保存等）已在 Runtime 里同步过指纹，
	// 监听器不会把自写当成外部修改，因此这里不需要额外处理。
	rt.WatchConfig(ctx, 0, func(next *config.AppConfig) {
		chatApp.ApplyExternalConfig(next)
		// bots 段也走这条通路：外部工具写 config.json 换 token / 开关平台后
		// 不必重启应用。Restart 按平台做差异，未改动的平台连接保持不动。
		if err := imHost.Restart(next.Bots); err != nil {
			appLog.Warn("im.restart_failed", "IM adapters did not restart", logging.Fields{
				Context: map[string]any{"error": err.Error()},
			})
		}
	})
	chatApp.OnWebSearchConfigUpdated = rt.SetWebSearchConfig
	chatApp.OnWebFetchConfigUpdated = rt.SetWebFetchConfig
	// 个性化指令保存后重读 AGENTS.md，让之后新建会话立即使用新提示词；
	// 已存在会话历史里的 system message 保持不变。
	chatApp.OnUserInstructionsChanged = rt.ReloadUserInstructions
	// 记忆总开关：初始状态来自磁盘配置（Runtime 已 Normalize，缺失字段按开启），
	// 用户在设置里切换时由 UI 先写盘，再回调这里热应用召回/提炼。
	chatApp.MemoryEnabled = rt.MemoryEnabled()
	chatApp.OnMemoryEnabledChanged = func(enabled bool) {
		rt.SetMemoryEnabled(enabled)
	}
	// 工具加载策略：设置页切档后热应用到主循环、全部会话 runner 与子代理管理器。
	chatApp.OnToolLoadingChanged = func(deferred bool) {
		rt.SetToolLoading(deferred)
	}
	// 回复语言：写入尾部公告，下一轮请求生效。
	chatApp.OnReplyLanguageChanged = func(language string) {
		rt.SetReplyLanguage(language)
	}
	// 提问自动继续：关闭时立即撤销所有等待中提问的计时器。
	chatApp.OnAskAutoContinueChanged = func(enabled bool) {
		rt.SetAskAutoContinue(enabled)
	}
	// 子智能体总在后台运行：只影响下一次 Agent 调用。
	chatApp.OnAgentAlwaysBackgroundChanged = func(enabled bool) {
		rt.SetAgentAlwaysBackground(enabled)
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
	// 桌面通知：策略层（internal/notify）接进 UI，平台能力由 hostnotify 提供。
	// 事件转发在 applyTurnEvent 里完成；这里只装配 Sender、点击路由和前台清空。
	// 必须在 App.Run 之前调用（OnDidBecomeActive 的监听要求）。
	notifier := hostnotify.Mount(chatApp, showMainWindow)
	// 定时任务与闲时任务没有轮次事件，走显式上报入口。
	// 这两个路径原本执行完只写字段、界面无任何提示（automation-parity-spec A16）。
	rt.SetAutomationFinished(func(id, title string, err error) {
		if notifier != nil {
			notifier.AutomationFinished(notify.AutomationResult{ID: id, Title: title, Err: err})
		}
	})
	// 保持电脑唤醒：行为层（internal/powermgr）接进 UI，平台能力由 mygo 提供。
	// 只有真实应用装配它；Web / CLI / 无头测试的 chatApp.PowerMgr 为 nil，整体惰性。
	powerMgr := powermgr.New(powerKeeper{})
	chatApp.PowerMgr = powerMgr
	// 启动时按磁盘上的开关状态播种：用户上次开着就继续持锁，否则不碰系统电源策略。
	//
	// 必须推迟到 WhenReady：mygo.Power.KeepAwake 要求 App.Run 之后调用，
	// 在装配段直接驱动会触发 needsApp panic（Windows 上进程以退出码 2
	// 静默退出，窗口还没创建，用户看到的是「双击没反应」）。
	applyKeepAwakeOnReady(powerMgr, mygo.App.WhenReady, func() bool {
		kh, err := config.LoadConfig()
		return err == nil && kh != nil && kh.Behavior.IsKeepAwake()
	})
	// 外部改写 config.json 后通知偏好也要热更新（与 ApplyExternalConfig 同一链路）。
	chatApp.OnNotificationPreferencesChanged = func(cfg config.NotificationSettingsView) {
		if notifier != nil {
			notifier.UpdateSettings(notify.Settings{
				Enabled:      cfg.Enabled,
				Sound:        cfg.Sound,
				OnAsk:        cfg.OnAsk,
				OnAutomation: cfg.OnAutomation,
			})
		}
	}
	// 会话/项目切换：把运行时的工具根、提示词与记忆库绑到新工作区。
	chatApp.OnWorkspaceChanged = func(executionDir, projectRoot string) *store.MemoryStore {
		if err := rt.SetWorkspaceFor(executionDir, projectRoot); err != nil {
			log.Printf("set workspace %q (project %q): %v", executionDir, projectRoot, err)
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
	// 用户 MCP 服务器：设置页读取真实连接状态，并可按单个 server 重连。
	chatApp.MCPStatusProvider = func() []internalui.MCPStatusItem {
		list := rt.MCPStatus()
		out := make([]internalui.MCPStatusItem, 0, len(list))
		for _, st := range list {
			out = append(out, internalui.MCPStatusItem{
				Name:      st.Name,
				State:     string(st.State),
				ToolCount: st.ToolCount,
				Tools:     st.Tools,
				Error:     st.Error,
			})
		}
		return out
	}
	chatApp.OnMCPReconnect = func(name string) {
		go rt.ReconnectMCPServer(name)
	}
	// 后台连接/重连完成时请求重绘；否则设置页要等下一次交互才更新状态。
	rt.SetMCPStatusCallback(chatApp.NotifyMCPStatusChanged)

	// 手机远控（内嵌 web + 网关隧道）。
	//
	// 关键在于 Mounted 用的是**宿主已有的** rt 与 chatApp.Service：
	// 让 web 服务借道同一份 Runtime/Service，手机与桌面才会看到同一个会话世界。
	// 各建一份会让两者同时写 ~/.cofellow（internal/session 只有进程内锁），
	// 表现为「手机上发的消息把桌面的回复覆盖掉」这类静默丢数据。
	//
	// 起停由用户在设置页控制，这里只装配控制器——Started=false 时不监听任何端口。
	remoteCtrl := remotehost.NewController(webapi.Mounted{
		Runtime: rt,
		Service: chatApp.Service,
		Broker:  chatApp.Requests,
		Buddies: buddySvc,
		// 手机经内嵌 webapi 新建/改名/删除项目是直写 SQLite 项目表，
		// 不经过桌面侧栏的内存快照。这里把它切回 UI 线程重读，侧栏立刻可见。
		// 在 HTTP 协程里不能直接碰 app.Projects，必须走 dispatcher（我的铁律 5）。
		OnProjectsChanged: func() {
			dispatcher(func() { chatApp.ReloadProjects() })
		},
	}, "", defaultWs, nil)
	if _, err := remoteCtrl.LoadState(); err != nil {
		// 读凭据失败不阻断启动：远控是可选功能，
		// 用户的桌面不该因为一个 remote.json 损坏而打不开。
		log.Printf("remote: load state: %v", err)
	}
	chatApp.SetRemoteController(remoteCtrl)
	// 若上次退出时远控是开启的，按用户意图恢复（与关闭行为/电源偏好同一语义）。
	//
	// 用 context.Background 而不是带超时的 ctx：SetEnabled 会启动隧道，
	// 而隧道的存活不该受「启动超时」约束（那会让它在 20 秒后悄悄死掉，
	// 界面显示「网关离线」）。详见 internal/remotehost/manager.go 的 Start 注释。
	if st := remoteCtrl.State(); st.Enabled {
		go func() {
			if _, err := remoteCtrl.SetEnabled(context.Background(), true); err != nil {
				log.Printf("remote: resume: %v", err)
			}
		}()
	}
	// 进程退出时关掉内嵌 web 与隧道，避免留下占着端口的 goroutine。
	defer func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = remoteCtrl.Shutdown(shutdown)
	}()
	// 退出时结束所有 PTY 会话，避免遗留 shell 进程。
	defer chatApp.CloseAllTerminals()

	// 自动化/闲时任务复用同一套轮次编排（seat 队列 + 落盘 + 事件流）：
	// 后台轮次因此不会与用户对话并发写同一份会话历史，前端也能实时看到输出。
	rt.SetTurnService(chatApp.Service)
	// 调度循环在全部装配（服务层/执行器/权限 Broker）完成后才启动；
	// 构造期启动会在「runner 还是 nil」的窗口里把到期任务误判成业务失败。
	rt.StartAutomation(ctx)

	mygo.App.WhenReady(func() {
		win = mygo.NewWindow(mygo.WindowOptions{
			Title:     locales.AppWindowTitle(config.AppName),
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

		// WebView 宿主：HTML/SVG/浏览器面板都通过它创建原生 web view。
		// 必须在窗口创建后注入；测试/CLI 没有窗口时保持 nil，自动回退源码/纯 Go。
		chatApp.WebViewWindow = win

		// 外壳圆角由 UI 绘制，窗口管理器的最大化/全屏状态必须同步给它。
		chatApp.WindowMaximized = win.IsMaximized()
		chatApp.WindowFullScreen = win.IsFullScreen()
		// 通知策略需要知道窗口焦点：用它判断「用户是不是就在看」，
		// 从而抑制前台任务的终态通知。订阅 OnFocus/OnBlur 而不是轮询 IsFocused。
		hostnotify.TrackWindowFocus(win, chatApp)

		// 状态栏图标：把主窗口交给托盘（菜单要唤回它），并订阅「关窗到后台」链路。
		// 托盘在建窗之后才创建：菜单里的「打开窗口」需要窗口已存在。
		tray = hostnotify.MountTray(chatApp)
		if tray != nil {
			tray.AttachWindow(win)
			// 询问弹窗里用户选完 → 执行（隐藏到托盘 / 真正退出）。
			chatApp.OnCloseChoiceResolved = func(action string) {
				hostnotify.ResolveCloseChoice(chatApp, win, tray, action)
			}
			// 原生关闭（窗口管理器 ✕、Alt+F4、系统关窗）：按用户设置隐藏或退出。
			win.OnClose(func(e *mygo.CloseEvent) {
				if tray.HandleWindowClose(chatApp) {
					e.PreventDefault()
				}
			})
		}

		// 再次启动（双击图标 / 命令行再跑一次）时把窗口提到前台，而不是
		// 让第二个实例去抢同一个 SQLite 库。回调本身在文件开头注册（见
		// secondInstanceEarly 的说明），这里只补处理「窗口就绪前就到达」的那次。
		secondInstanceMu.Lock()
		early := secondInstanceEarly
		secondInstanceEarly = false
		secondInstanceMu.Unlock()
		if early {
			showMainWindow()
			chatApp.NotifySecondInstance()
		}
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
			// 自绘 ✕ 与系统关闭按钮走同一套判定：最小化到托盘 / 退出 / 首次询问。
			// 不能直接 win.Close()——那会绕过用户的「关闭主窗口时」设置。
			if tray != nil {
				if tray.HandleWindowClose(chatApp) {
					return
				}
			}
			// 没有托盘（平台不支持常驻图标）时退回原行为：落盘草稿后真正关闭。
			chatApp.SaveDrafts()
			win.Close()
		}
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatalf("MyGo App runtime error: %v", err)
	}

	// 退出前先把在跑的轮次收尾：否则本轮输出只存在 TurnLoop 的内存增量里，
	// 进程一结束就丢（用户实测「关掉软件，最后那一整轮回答没了」）。
	// 走 Interrupt 同一条路：TurnLoop 返回已产生的历史，seat 落盘半轮 +
	// 中断标记，重启后能看到内容而不是空的提问。
	//
	// 顺序：先停 IM 适配器，再收尾轮次。反过来会有一个窗口——收尾期间用户
	// 从手机再发一条，bot 用 startNow 打断正在落盘的半轮，用户看到的是
	// 「按了 ✕ 之后又多出一段回答」，而不是干净的收尾。
	stopIM()
	if chatApp != nil && chatApp.Service != nil {
		drainCtx, cancelDrain := context.WithTimeout(context.Background(), 5*time.Second)
		if !chatApp.Service.ShutdownTurns(drainCtx) {
			appLog.Info("turn.shutdown_timeout", "running turns did not settle before exit", logging.Fields{})
		}
		cancelDrain()
	}

	// Run 返回即进程即将结束：此前排队的后台写盘（项目偏好、侧栏状态）
	// 可能还没落完，等它们写完再退出，避免最后一次改动丢失。
	internalui.WaitBackgroundWrites()
	appLog.Info("app.stopped", "CoFellow stopped", logging.Fields{})
}

// openBuddyService 装配伙伴领域服务，并把它的 runner 覆盖层接进 Runtime。
//
// 伙伴服务失败是可选能力缺失，不是致命错误：调用方只记日志。
func openBuddyService(rt *agent.Runtime, app *internalui.ChatApp) (*buddy.Service, error) {
	if rt == nil || app == nil || app.Service == nil || rt.SessStore == nil {
		return nil, fmt.Errorf("runtime or agent service is not ready")
	}
	store, err := buddy.OpenStore(config.DBPath())
	if err != nil {
		return nil, err
	}
	svc, err := buddy.NewService(buddy.Config{
		Store:        store,
		Sessions:     rt.SessStore,
		Agent:        app.Service,
		Projects:     app.ProjectStore,
		GlobalSkills: rt.SkillRegistry,
	})
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	// 首次启动播种一个默认伙伴（对齐 Cindy 的 cindy-default）；失败不阻断宿主。
	_, _ = svc.EnsureDefault(context.Background())
	rt.SetSessionOverlayProvider(svc.RunnerOverlay)

	// 伙伴主会话每轮结束后尝试把 user/feedback 记忆蒸馏进 USER.md。
	//
	// 接在这里而不是让 UI 自己触发：蒸馏是数据维护，与哪个前端无关；CLI /
	// 无头宿主同样需要它。内部有 24h 节流，每轮都尝试也不会产生额外调用。
	//
	// 模型每次现取（rt.ModelClient 会被配置热重载替换），不能在这里
	// 捕获一份快照。
	personaTrigger := buddy.NewPersonaTrigger(svc, buddy.NewServiceTurnSource(func() (<-chan types.TurnEvent, func()) {
		stream := app.Service.SubscribeNotable()
		return stream.C(), stream.Close
	}), func() loop.ModelClient {
		return rt.ModelClient
	})
	personaTrigger.Start()
	rt.SetPersonaTrigger(personaTrigger)
	return svc, nil
}

// applyKeepAwakeOnReady 把「保持电脑唤醒」的启动播种推迟到应用就绪之后。
//
// mygo 的 Power.KeepAwake 有硬性前置条件：必须在 App.Run 之后调用，提前
// 调用会被 needsApp 直接 panic。把调度入口作为参数注入，测试就能在不启动
// mygo 事件循环的前提下锁定这条顺序约束（见 main_test.go）。
func applyKeepAwakeOnReady(mgr *powermgr.Manager, whenReady func(func()), enabled func() bool) {
	whenReady(func() { mgr.SetEnabled(enabled()) })
}

// powerKeeper 把 mygo 的「阻止休眠」能力包成 powermgr.Keeper。
//
// 为什么单独抽一层：powermgr 是纯 Go 的行为层，不能直接依赖 mygo——
// Web 与 CLI 端没有「本机电源」这个概念，它们注入 nil Keeper 即可整体惰性。
// 只有 mygo 宿主需要这个适配器，平台差异由 mygo.Power 自己处理
// （macOS 的 IOPMAssertion、Windows 的 SetThreadExecutionState、Linux 的 d-bus inhibit）。
type powerKeeper struct{}

func (powerKeeper) Acquire(reason string) func() {
	// display=false：只阻止系统休眠，仍允许关闭显示器与锁屏
	// （设置项描述里承诺的行为）。用户离开电脑时显示器本就该熄。
	return mygo.Power.KeepAwake(reason, false)
}
