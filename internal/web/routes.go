package web

import (
	"embed"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

//go:embed all:static
var staticFS embed.FS

// registerRoutes 注册所有的 REST API、SSE 通道以及内嵌静态前端资源
func (s *Server) registerRoutes() {
	// 项目管理
	s.mux.HandleFunc("/api/projects", s.handleProjects)
	s.mux.HandleFunc("/api/projects/", s.handleProjectByID)

	// 会话根路由
	s.mux.HandleFunc("/api/sessions", s.handleSessions)

	// 会话子路由 (前缀匹配)
	s.mux.HandleFunc("/api/sessions/", func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		// /api/sessions/search 是集合级检索，必须排在 {id} 兜底之前，
		// 否则会被当成 id 为 "search" 的会话查询。
		case path == "/api/sessions/search":
			s.handleSessionSearch(w, r)
		case strings.HasSuffix(path, "/submit"):
			s.handleSubmit(w, r)
		case strings.HasSuffix(path, "/interrupt"):
			s.handleInterrupt(w, r)
		case strings.HasSuffix(path, "/steer"):
			s.handleSteer(w, r)
		case strings.HasSuffix(path, "/retry"):
			s.handleRetry(w, r)
		case strings.HasSuffix(path, "/fork"):
			s.handleFork(w, r)
		case strings.HasSuffix(path, "/model"):
			s.handleSessionModel(w, r)
		case strings.HasSuffix(path, "/truncate"):
			s.handleTruncate(w, r)
		case strings.HasSuffix(path, "/events"):
			s.handleSessionEvents(w, r)
		case strings.HasSuffix(path, "/terminal"):
			s.handleTerminalWS(w, r)
		default:
			s.handleSessionByID(w, r)
		}
	})

	// 网页端内置终端 WebSocket 通道 (v1.6)
	s.mux.HandleFunc("/api/terminal/ws", s.handleTerminalWS)

	// 统一交互卡片响应 (审批 / 提问 / 方案)
	s.mux.HandleFunc("/api/interactions/permission", s.handlePermissionResponse)
	s.mux.HandleFunc("/api/interactions/questions", s.handleQuestionsResponse)
	s.mux.HandleFunc("/api/interactions/plan-approval", s.handlePlanApprovalResponse)

	// 模型与提供商管理
	s.mux.HandleFunc("/api/models", s.handleModels)

	// 技能与工具元数据查询
	s.mux.HandleFunc("/api/skills", s.handleSkills)
	s.mux.HandleFunc("/api/skills/", s.handleSkillByName)
	s.mux.HandleFunc("/api/tools", s.handleTools)

	// 插件市场与插件生态体系 (v1.6)
	s.mux.HandleFunc("/api/plugins/marketplaces", s.handleMarketplaces)
	s.mux.HandleFunc("/api/plugins/marketplaces/refresh", s.handleMarketplaces)
	s.mux.HandleFunc("/api/plugins/installed", s.handleInstalledPlugins)
	s.mux.HandleFunc("/api/plugins/install", s.handleInstallPlugin)
	s.mux.HandleFunc("/api/plugins/diagnostics", s.handlePluginDiagnostics)
	s.mux.HandleFunc("/api/plugins/", s.handlePluginByID)

	// 设置项：个性化指令与 MCP 服务器清单
	s.mux.HandleFunc("/api/settings/user-instructions", s.handleUserInstructions)
	s.mux.HandleFunc("/api/mcp/servers", s.handleMCPServers)

	// 工作区文件树与文件安全读取
	s.mux.HandleFunc("/api/workspace/tree", s.handleWorkspaceTree)
	s.mux.HandleFunc("/api/workspace/file", s.handleWorkspaceFile)

	// Git 仓库状态与变更差异
	s.mux.HandleFunc("/api/git/status", s.handleGitStatus)
	s.mux.HandleFunc("/api/git/diff", s.handleGitDiff)

	// 多模态附件上传与读取
	s.mux.HandleFunc("/api/attachments", s.handleAttachments)
	s.mux.HandleFunc("/api/attachments/", s.handleAttachmentByID)

	// 使用量与用量统计
	s.mux.HandleFunc("/api/usage", s.handleUsage)

	// 自动化计划任务
	s.mux.HandleFunc("/api/automations", s.handleAutomations)
	s.mux.HandleFunc("/api/automations/", s.handleAutomationByID)

	// 长期记忆与知识检索
	s.mux.HandleFunc("/api/memory", s.handleMemory)
	s.mux.HandleFunc("/api/memory/", s.handleMemoryByName)

	// 系统诊断与健康探针
	s.mux.HandleFunc("/api/health", s.handleHealth)
	s.mux.HandleFunc("/api/system", s.handleSystemInfo)

	// 配置管理
	s.mux.HandleFunc("/api/config", s.handleConfig)

	// 静态前端资源服务：优先使用指定的外部产物目录，未指定或不存在时回退到内嵌资源
	staticDir := s.cfg.StaticDir
	if staticDir == "" {
		staticDir = os.Getenv("COFELLOW_STATIC_DIR")
	}

	var staticHandler http.Handler
	if staticDir != "" {
		if fi, err := os.Stat(staticDir); err == nil && fi.IsDir() {
			staticHandler = http.FileServer(http.Dir(staticDir))
		}
	}

	if staticHandler == nil {
		subFS, err := fs.Sub(staticFS, "static")
		if err == nil {
			staticHandler = http.FileServer(http.FS(subFS))
		}
	}

	if staticHandler != nil {
		subFS, _ := fs.Sub(staticFS, "static")
		s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeError(w, http.StatusNotFound, "api route not found")
				return
			}
			// 检查是否有前端构建产物 index.html；若未构建则提供友好指引而非 404
			var hasIndex bool
			if staticDir != "" {
				if _, err := os.Stat(filepath.Join(staticDir, "index.html")); err == nil {
					hasIndex = true
				}
			}
			if !hasIndex && subFS != nil {
				if f, err := subFS.Open("index.html"); err == nil {
					_ = f.Close()
					hasIndex = true
				}
			}
			if !hasIndex {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`<!doctype html><html><head><meta charset="utf-8"><title>CoFellow Web</title></head><body style="font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,sans-serif;padding:60px 20px;text-align:center;color:#333;"><h2 style="margin-bottom:12px;">CoFellow Web 前端尚未构建</h2><p style="color:#666;line-height:1.6;">请在 <code>apps/zcode-go/web</code> 目录下运行 <code>pnpm build</code> 进行前端构建，<br/>或在开发期间启动 Vite 开发服务器 (<code>pnpm dev</code>) 进行调试。</p></body></html>`))
				return
			}
			staticHandler.ServeHTTP(w, r)
		})
	}
}
