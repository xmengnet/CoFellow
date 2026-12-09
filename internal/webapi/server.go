package webapi

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"liyp.cc/cofellow/internal/agent"
	"liyp.cc/cofellow/internal/agent/service"
	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/buddy"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/core/plan"
	"liyp.cc/cofellow/internal/project"
	"liyp.cc/cofellow/internal/session"
)

// DefaultPort 为 CoFellow Web 服务的专属默认端口 (5735)
const DefaultPort = 5735

// ServerConfig 定义 Web 适配器服务的启动参数
type ServerConfig struct {
	Host          string
	Port          int
	WorkspacePath string
	StaticDir     string // 可选：指定外部前端静态资源目录 (优先于 embed.FS)
}

// Server 是专用于 Web 端的宿主适配器，与 MyGo 原生桌面 UI 完全解耦
type Server struct {
	cfg        ServerConfig
	runtime    *agent.Runtime
	service    *service.Service
	store      session.Store
	projects   project.Store
	buddies    *buddy.Service
	reqBroker  *permission.RequestBroker
	httpServer *http.Server
	listener   net.Listener
	mux        *http.ServeMux
	mu         sync.Mutex
	// fileCache 是 @ 提及的扁平工作区索引，按工作区路径缓存 3 秒：
	// 手机上每次输入都会查，不能每个请求都遍历整棵目录树。
	fileCacheMu sync.Mutex
	fileCache   map[string]workspaceFileCache
	// compacts 是手动压缩的后台任务状态。手机经网关的连接有 15s 响应头超时，
	// 同步压缩会被网关提前掐断，所以 POST 只启动任务、GET 轮询结果。
	compactMu sync.Mutex
	compacts  map[string]*compactJob
	// ownsRuntime 表示关闭 Server 时是否要关掉 Runtime。
	// 桌面内嵌形态为 false——Runtime 的生命周期归宿主（ChatApp）。
	ownsRuntime bool
	// closeBuddies 表示伙伴服务由本 Server 创建（而不是宿主传入），Stop 时要关闭。
	closeBuddies bool
}

// NewServer 创建并装配 Web 服务实例，完成内核初始化与 API 路由挂载
func NewServer(ctx context.Context, cfg ServerConfig) (*Server, error) {
	if cfg.Host == "" {
		cfg.Host = "127.0.0.1"
	}
	if cfg.Port <= 0 {
		cfg.Port = DefaultPort
	}
	if cfg.WorkspacePath == "" {
		cfg.WorkspacePath = config.DefaultWorkspaceDir()
	}

	if err := config.EnsureDirectories(); err != nil {
		return nil, fmt.Errorf("ensure cofellow directories failed: %w", err)
	}

	// 1. 初始化纯内核运行时，不挂载任何 GUI 相关的 Callbacks
	rt, err := agent.NewRuntime(ctx, agent.RuntimeConfig{
		WorkspacePath: cfg.WorkspacePath,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to initialize agent runtime: %w", err)
	}

	// 2. 装配请求审批中间人 (RequestBroker)，注入 bash AST 风险分级器
	reqBroker := permission.NewRequestBroker()
	reqBroker.SetRiskClassifier(agent.ToolRiskLevel)
	rt.SetPermissionBroker(reqBroker)

	// 2.5 监听 ~/.cofellow/config.json 的外部改写并热应用。
	//
	// Web 端没有 UI 投影要做，回调留空：前端读的都是 /api/models、/api/config
	// 这类实时接口，Runtime 一更新就能拿到新配置。起这个监听的目的是让
	// cmd/web 与 cmd/app 行为一致——否则同一台机器上「桌面能热更、Web 不能」，
	// 而 Magpie 那类插件并不知道用户开的是哪个入口。
	rt.WatchConfig(ctx, 0, nil)

	// 3. 构建核心 Service 编排层
	projects := project.NewStore()
	// 定时任务目标解析：与桌面端同一套规则（项目默认权限/模型，不继承
	// 创建会话的档位）。Web/手机提交 CronCreate 时也按项目归属落库。
	targetByPath, targetByID := agent.NewProjectTargetResolvers(projects, func() string {
		if rt.Config != nil {
			return rt.Config.Permission.Mode
		}
		return ""
	})
	rt.SetAutomationProjectResolvers(targetByPath, targetByID)
	// 计划开关的生效值：会话显式值 → 项目覆盖 → 全局配置（默认开启）。
	// 会话没有显式写过的旧数据也要能正确回落，不能只看 PlanEnabled 指针。
	planEnabledFor := func(sess *session.Session) bool {
		if sess.PlanEnabled != nil {
			return *sess.PlanEnabled
		}
		if pid := strings.TrimSpace(sess.ProjectID); pid != "" {
			if proj, err := projects.GetProject(pid); err == nil && proj != nil &&
				proj.Execution != nil && proj.Execution.PlanEnabled != nil {
				return *proj.Execution.PlanEnabled
			}
		}
		if cfg, err := config.LoadConfig(); err == nil && cfg != nil {
			return cfg.Permission.PlanModeEnabled()
		}
		return config.DefaultPlanEnabled
	}

	// 会话级知识库作用域：kb_search/kb_read/kb_manage 按会话的
	// KnowledgeBaseIDs 限制范围。此前只有桌面入口（cmd/app）注入了这层，
	// Web 与手机经 webapi 启动的 Runtime 里 knowledgeScope 为 nil，
	// 工具会退化成「检索全部知识库」——会话隔离形同虚设。
	rt.SetKnowledgeScope(func(sessionID string) []string {
		if sessionID == "" {
			return nil
		}
		sess, err := rt.SessStore.LoadSession(sessionID)
		if err != nil || sess == nil {
			return nil
		}
		return append([]string(nil), sess.KnowledgeBaseIDs...)
	})

	seats := agentsession.NewRegistry(0)
	svc := service.New(service.Deps{
		Seats: seats,
		Runners: func(sessionID, wsPath string) agentsession.TurnRunner {
			return rt.NewSessionRunner(sessionID, wsPath)
		},
		Store:  rt.SessStore,
		Broker: reqBroker,
		Plans: func(sessionID string) *plan.Controller {
			if rt.PlanReg != nil {
				return rt.PlanReg.For(sessionID)
			}
			return rt.PlanCtrl
		},
		PlanEnabledFor: planEnabledFor,
		SetModeFor: func(sessionID, mode string) {
			rt.SetPermissionModeFor(sessionID, permission.ParseMode(mode))
		},
		// 会话级切模型：写会话记录并立即换掉已存在 runner 的客户端。
		// 此前这里没接线，Service.SetSessionModel 永远返回 "no model setter"。
		SetModelFor: func(sessionID, providerID, modelID, reasoning string) {
			rt.SetModelForSession(sessionID, providerID, modelID, reasoning)
		},
		PrepareRunner: prepareRunnerFor(rt),
	})

	buddyStore, err := buddy.OpenStore(config.DBPath())
	if err != nil {
		rt.Close()
		return nil, fmt.Errorf("failed to open buddy store: %w", err)
	}
	buddySvc, err := buddy.NewService(buddy.Config{
		Store:        buddyStore,
		Sessions:     rt.SessStore,
		Agent:        svc,
		Projects:     projects,
		GlobalSkills: rt.SkillRegistry,
	})
	if err != nil {
		_ = buddyStore.Close()
		rt.Close()
		return nil, fmt.Errorf("failed to initialize buddy service: %w", err)
	}
	// 伙伴会话（canonical / delegation）走自己的提示词、技能与工具面；
	// 普通会话不受影响。
	rt.SetSessionOverlayProvider(buddySvc.RunnerOverlay)
	rt.SetAssistantSessionResolver(buddySvc.IsCanonicalSession)

	// 无头宿主（手机远控 / CLI）同样需要画像蒸馏：它是数据维护，与前端无关。
	// 内部有 24h 节流，每轮尝试不会产生额外模型调用。
	personaTrigger := buddy.NewPersonaTrigger(buddySvc, buddy.NewServiceTurnSource(func() (<-chan types.TurnEvent, func()) {
		stream := svc.SubscribeNotable()
		return stream.C(), stream.Close
	}), func() loop.ModelClient {
		return rt.ModelClient
	})
	personaTrigger.Start()
	rt.SetPersonaTrigger(personaTrigger)

	s := &Server{
		cfg:          cfg,
		runtime:      rt,
		service:      svc,
		store:        rt.SessStore,
		projects:     projects,
		buddies:      buddySvc,
		reqBroker:    reqBroker,
		mux:          http.NewServeMux(),
		ownsRuntime:  true,
		closeBuddies: true,
	}

	// 自动化/闲时任务复用统一轮次编排；调度循环必须在服务层就绪后启动，
	// 否则启动窗口内的到期任务会被记成「no runner attached」的业务失败。
	rt.SetTurnService(svc)
	rt.StartAutomation(ctx)

	s.registerRoutes()
	return s, nil
}

// NewServerWithRuntime 在宿主已有的内核设施上装配 Web 服务。
//
// 与 NewServer 的唯一区别：不创建 Runtime / Service / Broker，全部用调用方
// 传入的那一份。路由、handler、鉴权完全一致，这样桌面内嵌与独立部署两种形态
// 不会出现「接口不一样」的分叉。
//
// 为什么必须复用而不是各建一份（这是本函数存在的全部理由）：
//   - 两份 Runtime 会同时写 ~/.cofellow。internal/session 的 saveLocked
//     只有进程内 mutex，没有跨进程/跨实例仲裁，于是 last-write-wins ——
//     表现为「手机上发的消息把桌面的回复覆盖掉」这类静默丢数据。
//   - 两份 service 会各自维护一套 seat、队列与事件环。手机与桌面看到的是
//     两个互不相干的会话世界，用户在手机上发的消息桌面完全没反应。
func NewServerWithRuntime(cfg ServerConfig, m Mounted) (*Server, error) {
	if m.Runtime == nil {
		return nil, fmt.Errorf("web: Mounted.Runtime is required")
	}
	if m.Service == nil {
		return nil, fmt.Errorf("web: Mounted.Service is required")
	}
	if cfg.Port <= 0 {
		cfg.Port = DefaultPort
	}
	if cfg.Host == "" {
		// 内嵌形态默认只监听回环：桌面进程不该在用户不知情时对外开端口。
		cfg.Host = "127.0.0.1"
	}

	store := m.Projects
	if store == nil {
		store = project.NewStore()
	}
	// 定时任务的项目目标解析：内嵌 Web 也必须与桌面一致，否则 CronCreate
	// 又会落出「不归属项目」的后台任务。
	if m.Runtime != nil {
		targetByPath, targetByID := agent.NewProjectTargetResolvers(store, func() string {
			if m.Runtime.Config != nil {
				return m.Runtime.Config.Permission.Mode
			}
			return ""
		})
		m.Runtime.SetAutomationProjectResolvers(targetByPath, targetByID)
	}

	// 伙伴服务：宿主传入就复用（桌面与内嵌 Web 必须看到同一份 Profile/关联）；
	// 没传则尽力自建，让「只嵌入 Web、不带桌面伙伴服务」的宿主也有管理接口。
	buddies := m.Buddies
	closeBuddies := false
	if buddies == nil && m.Runtime.SessStore != nil {
		if buddyStore, err := buddy.OpenStore(config.DBPath()); err == nil {
			if svc, err := buddy.NewService(buddy.Config{
				Store:        buddyStore,
				Sessions:     m.Runtime.SessStore,
				Agent:        m.Service,
				Projects:     store,
				GlobalSkills: m.Runtime.SkillRegistry,
			}); err == nil {
				buddies = svc
				closeBuddies = true
				m.Runtime.SetSessionOverlayProvider(svc.RunnerOverlay)
				m.Runtime.SetAssistantSessionResolver(svc.IsCanonicalSession)
			} else {
				_ = buddyStore.Close()
			}
		}
	}

	s := &Server{
		cfg:          cfg,
		runtime:      m.Runtime,
		service:      m.Service,
		store:        m.Runtime.SessStore,
		projects:     store,
		buddies:      buddies,
		reqBroker:    m.Broker,
		mux:          http.NewServeMux(),
		ownsRuntime:  m.OwnsRuntime,
		closeBuddies: closeBuddies,
	}
	s.registerRoutes()
	return s, nil
}

// Mounted 描述一份「已经存在于宿主里的」内核设施。
//
// 桌面入口（cmd/app）已经有 Runtime 与 service.Service（ChatApp 里那份，
// 承载着 UI 的全部轮次编排）。它内嵌 web 服务时复用这一份。
type Mounted struct {
	// Runtime 是宿主已有的内核运行时（必填）。
	Runtime *agent.Runtime
	// Service 是宿主已有的编排层（必填）。
	Service *service.Service
	// Broker 是宿主已有的审批请求表。
	//
	// 桌面的审批由 ChatApp 自己的 Requests 处理，web 端必须用同一个 Broker，
	// 否则手机上的「允许」会投给一张不存在的请求表。为 nil 时审批端点不路由。
	Broker *permission.RequestBroker
	// Projects 可选：宿主已有的项目存储；nil 时用默认的 project.NewStore()。
	Projects project.Store
	// Buddies 可选：宿主已有的伙伴服务。桌面必须传入，否则内嵌 Web 会自建
	// 第二份服务（同库但锁不共享），生命周期操作可能互相踩。
	Buddies *buddy.Service
	// OwnsRuntime 表示关闭 Server 时是否要关掉 Runtime。
	// 桌面传入 false——Runtime 的生命周期归 ChatApp，web 服务只是借用。
	OwnsRuntime bool
}

// prepareRunnerFor 构造「执行前热同步会话偏好」的回调。
//
// 抽成函数而不是内联闭包的原因：NewServer 与 NewServerWithRuntime 都要它，
// 而且它承载的是一条真实的缺陷修复（Web 端会话模型与思考强度热同步缺失），
// 内联复制两份必然漂移。
func prepareRunnerFor(rt *agent.Runtime) func(*session.Session, agentsession.TurnRunner) {
	return func(sess *session.Session, runner agentsession.TurnRunner) {
		if sess == nil || runner == nil {
			return
		}
		// 对齐 internal/ui/service_adapters.go 中的 prepareRunner 机制，
		// 确保会话专属绑定模型或继承项目偏好在执行前真正生效，不再静默回退全局基线。
		if sess.ProviderID != "" && sess.ModelID != "" {
			curProv, curMod := runner.ModelIdentity()
			cfg, err := config.LoadConfig()
			if err == nil && cfg != nil {
				cfg.Selection = config.Selection{
					ProviderID:     sess.ProviderID,
					ModelID:        sess.ModelID,
					ReasoningLevel: sess.ReasoningLevel,
				}
				if resolved, ok := cfg.ResolveSelection(); ok {
					cfg.Model = resolved
					want := config.ModelFingerprint(cfg.Model)
					if curProv != sess.ProviderID || curMod != sess.ModelID || modelFingerprintOf(runner) != want {
						client := rt.NewModelClient(cfg.Model)
						runner.SetModel(client)
						setModelFingerprint(runner, want)
						runner.SetModelInfo(sess.ProviderID, sess.ModelID)
					}
					setModelReasoningLevel(runner, resolved.ReasoningLevel)
					// 与桌面端同口径：预算按这一轮真正要用的模型重算，
					// 否则会话模型有 1M 窗口、压缩阈值却停在全局回落的 64000。
					agentsession.SetBudgetForModel(runner, cfg, cfg.Model)
				}
			}
		}
		// 会话级权限模式热同步
		if sess.PermissionMode != "" {
			rt.SetPermissionModeFor(sess.ID, permission.ParseMode(sess.PermissionMode))
		}
	}
}

// modelFingerprintOf 读取 Runner 的模型配置指纹（可选能力）。
// 未实现时返回空串，按「需要重建」处理。
func modelFingerprintOf(runner agentsession.TurnRunner) string {
	if r, ok := runner.(interface{ ModelFingerprint() string }); ok {
		return r.ModelFingerprint()
	}
	return ""
}

func setModelFingerprint(runner agentsession.TurnRunner, fingerprint string) {
	if r, ok := runner.(interface{ SetModelFingerprint(string) }); ok {
		r.SetModelFingerprint(fingerprint)
	}
}

func setModelReasoningLevel(runner agentsession.TurnRunner, level string) {
	if r, ok := runner.(interface{ SetModelReasoningLevel(string) }); ok {
		r.SetModelReasoningLevel(level)
	}
}

// Start 启动 HTTP 监听
func (s *Server) Start() error {
	addr := fmt.Sprintf("%s:%d", s.cfg.Host, s.cfg.Port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("failed to listen on %s: %w", addr, err)
	}
	return s.Serve(ln)
}

// Serve 在调用方提供的 listener 上提供服务。
//
// 单独暴露 Serve 而不是只留 Start 的原因：内嵌形态（桌面「手机访问」）
// 需要用端口 0 让内核分配空闲端口，而 Start 自己 Listen 就拿不到
// 「先绑定、再读地址」的机会——只有绑定之后才知道实际端口。
func (s *Server) Serve(ln net.Listener) error {
	s.mu.Lock()
	s.listener = ln
	s.httpServer = &http.Server{
		Handler:      s.logMiddleware(s.corsMiddleware(s.phonePresenceMiddleware(s.mux))),
		ReadTimeout:  120 * time.Second,
		WriteTimeout: 0, // SSE 长连接不设全局写超时
		IdleTimeout:  60 * time.Second,
	}
	s.mu.Unlock()

	return s.httpServer.Serve(ln)
}

// Addr 返回服务器监听的真实地址
func (s *Server) Addr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listener != nil {
		return s.listener.Addr().String()
	}
	return fmt.Sprintf("%s:%d", s.cfg.Host, s.cfg.Port)
}

// Service 返回本 Server 使用的内核服务层。
//
// 暴露它不是为了让调用方绕过 HTTP 直接调业务方法，而是为了让**同一进程内**
// 的可选子系统复用同一份 Service——典型场景是 IM 适配器（cmd/remote 无头宿主
// 自己就是宿主，没有 ChatApp 交出 Service）：
//
//	imHost := im.NewHost(im.HostConfig{Bots: cfg.Bots, Service: srv.Service()})
//
// 各建一份 Service 会让两者同时写 ~/.cofellow（internal/session 只有进程内锁），
// 表现为「手机上发的消息把 bot 的回复覆盖掉」这类静默丢数据。
func (s *Server) Service() *service.Service {
	if s == nil {
		return nil
	}
	return s.service
}

// Runtime 返回本 Server 使用的内核运行时（可选子系统需要工作区/权限等上下文时用）。
func (s *Server) Runtime() *agent.Runtime {
	if s == nil {
		return nil
	}
	return s.runtime
}

// Stop 优雅关闭 HTTP 服务并释放内核运行时
func (s *Server) Stop(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var httpErr error
	if s.httpServer != nil {
		httpErr = s.httpServer.Shutdown(ctx)
	}
	// 伙伴服务自建时由本 Server 关闭；宿主传入的归宿主。
	if s.closeBuddies && s.buddies != nil {
		_ = s.buddies.Close()
	}
	// 只有自己创建的 Runtime 才由自己关闭：桌面内嵌形态的 Runtime
	// 归 ChatApp 所有，在这里关掉会让还在运行的桌面 UI 失去内核。
	if s.ownsRuntime && s.runtime != nil {
		s.runtime.Close()
	}
	return httpErr
}

// corsMiddleware 提供跨域与基础请求响应头保护
func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, Last-Event-ID")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
