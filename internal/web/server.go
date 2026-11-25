package web

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"zcode-go/internal/agent"
	"zcode-go/internal/agent/service"
	agentsession "zcode-go/internal/agent/session"
	"zcode-go/internal/config"
	"zcode-go/internal/core/permission"
	"zcode-go/internal/core/plan"
	"zcode-go/internal/project"
	"zcode-go/internal/session"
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
	reqBroker  *permission.RequestBroker
	httpServer *http.Server
	listener   net.Listener
	mux        *http.ServeMux
	mu         sync.Mutex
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
		SetModeFor: func(sessionID, mode string) {
			rt.SetPermissionModeFor(sessionID, permission.ParseMode(mode))
		},
		PrepareRunner: func(sess *session.Session, runner agentsession.TurnRunner) {
			if sess == nil || runner == nil {
				return
			}
			// 修复 Web 端会话模型与思考强度热同步缺失缺陷：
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
					}
				}
			}
			// 会话级权限模式热同步
			if sess.PermissionMode != "" {
				rt.SetPermissionModeFor(sess.ID, permission.ParseMode(sess.PermissionMode))
			}
		},
	})

	s := &Server{
		cfg:       cfg,
		runtime:   rt,
		service:   svc,
		store:     rt.SessStore,
		projects:  project.NewStore(),
		reqBroker: reqBroker,
		mux:       http.NewServeMux(),
	}

	s.registerRoutes()
	return s, nil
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

	s.mu.Lock()
	s.listener = ln
	s.httpServer = &http.Server{
		Handler:      s.corsMiddleware(s.mux),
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

// Stop 优雅关闭 HTTP 服务并释放内核运行时
func (s *Server) Stop(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var httpErr error
	if s.httpServer != nil {
		httpErr = s.httpServer.Shutdown(ctx)
	}
	if s.runtime != nil {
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
