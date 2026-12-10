package webapi

import (
	"net/http"
	"strings"

	"liyp.cc/cofellow/internal/webstatic"
)

// registerRoutes 注册所有的 REST API、SSE 通道以及前端静态产物托管
func (s *Server) registerRoutes() {
	// 项目管理
	s.mux.HandleFunc("/api/projects", s.handleProjects)
	s.mux.HandleFunc("/api/projects/", s.handleProjectByID)

	// 跨会话关注事件流（浏览器通知 / 未读 / 角标）。
	// 必须排在 /api/sessions/ 前缀分支之外，否则会被当成 id 为 "events" 的会话路径。
	s.mux.HandleFunc("/api/notable-events", s.handleNotableEvents)

	// 工具产物（截图/文件）：/api/artifacts/{sessionID}/{callID}/{artifactID}
	// 单独前缀而不是塞进 /api/sessions/，避免与 {id} 兜底路由混淆。
	s.mux.HandleFunc("/api/artifacts/", s.handleArtifactByID)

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
		case strings.HasSuffix(path, "/clear"):
			s.handleClearSession(w, r)
		case strings.HasSuffix(path, "/compact"):
			s.handleCompactSession(w, r)
		case strings.HasSuffix(path, "/queue/remove"):
			s.handleQueueRemove(w, r)
		case strings.HasSuffix(path, "/queue/send"):
			s.handleQueueSend(w, r)
		case strings.HasSuffix(path, "/queue/resume"):
			s.handleQueueResume(w, r)
		case strings.HasSuffix(path, "/queue"):
			s.handleQueue(w, r)
		case strings.HasSuffix(path, "/events"):
			s.handleSessionEvents(w, r)
		case strings.Contains(path, "/background-tasks"):
			// 后台 bash 任务：列表 / 输出尾读 / 停止（手机端胶囊与输出面板）。
			// 子路径（/{taskId}/output、/{taskId}/stop）由 handler 自己拆。
			s.handleSessionBackgroundTasks(w, r)
		case strings.HasSuffix(path, "/subagents"):
			// 子智能体列表：返回该会话派生的只读子会话（含运行态）。
			// 必须排在 {id} 兜底之前，否则会被当成 id 以 /subagents 结尾的会话。
			s.handleSessionSubagents(w, r)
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
	// 插件斜杠命令（/ 面板用）；app 命令由客户端本地维护
	s.mux.HandleFunc("/api/commands", s.handleCommands)

	// 插件市场与插件生态体系 (v1.6)
	s.mux.HandleFunc("/api/plugins/marketplaces", s.handleMarketplaces)
	s.mux.HandleFunc("/api/plugins/marketplaces/refresh", s.handleMarketplaces)
	s.mux.HandleFunc("/api/plugins/installed", s.handleInstalledPlugins)
	s.mux.HandleFunc("/api/plugins/install", s.handleInstallPlugin)
	s.mux.HandleFunc("/api/plugins/diagnostics", s.handlePluginDiagnostics)
	// 内置插件的品牌图标：目录里给的是 builtin:<name> 伪 URL（二进制内嵌资源），
	// 浏览器不能直接解析，由这里转成真实字节。
	s.mux.HandleFunc("/api/plugins/icon/", s.handlePluginBuiltinIcon)
	s.mux.HandleFunc("/api/plugins/", s.handlePluginByID)

	// 设置项：个性化指令、记忆开关与 MCP 服务器清单
	s.mux.HandleFunc("/api/settings/user-instructions", s.handleUserInstructions)
	s.mux.HandleFunc("/api/settings/memory", s.handleMemorySettings)
	s.mux.HandleFunc("/api/mcp/servers", s.handleMCPServers)
	s.mux.HandleFunc("/api/mcp/servers/test", s.handleMCPTest)
	s.mux.HandleFunc("/api/mcp/servers/reconnect", s.handleMCPReconnect)

	// 电脑本机目录浏览（手机端新建项目选文件夹用）。
	// 与 workspace/* 的「锁死在工作区内」相反：这里要能走到工作区之外的任意目录。
	s.mux.HandleFunc("/api/fs/dirs", s.handleFSDirs)

	// 工作区文件树与文件安全读取
	s.mux.HandleFunc("/api/workspace/tree", s.handleWorkspaceTree)
	s.mux.HandleFunc("/api/workspace/files", s.handleWorkspaceFiles)
	s.mux.HandleFunc("/api/workspace/file", s.handleWorkspaceFile)

	// Git 仓库状态与变更差异
	s.mux.HandleFunc("/api/git/status", s.handleGitStatus)
	s.mux.HandleFunc("/api/git/diff", s.handleGitDiff)
	// Git 提交图谱（手机端/Web 用；桌面端直接调 pkg/gitgraph）
	s.mux.HandleFunc("/api/git/graph", s.handleGitGraph)

	// 多模态附件上传与读取
	s.mux.HandleFunc("/api/attachments", s.handleAttachments)
	s.mux.HandleFunc("/api/attachments/", s.handleAttachmentByID)

	// 使用量与用量统计
	s.mux.HandleFunc("/api/usage", s.handleUsage)

	// 自动化计划任务（管理面：CRUD + 立即运行 + 历史 + 重启）
	s.mux.HandleFunc("/api/automations", s.handleAutomations)
	s.mux.HandleFunc("/api/automations/", s.handleAutomationByID)

	// 闲时任务（独立领域：不占 20 条定时任务名额）
	s.mux.HandleFunc("/api/offpeak/tasks", s.handleOffPeakTasks)
	s.mux.HandleFunc("/api/offpeak/tasks/", s.handleOffPeakByID)

	// 长期记忆与知识检索
	s.mux.HandleFunc("/api/memory", s.handleMemory)
	s.mux.HandleFunc("/api/memory/", s.handleMemoryByName)

	// 知识库管理面（Web 与手机共用：列表/新建/改参/删除/导入/检索/重建）
	s.mux.HandleFunc("/api/knowledge/bases", s.handleKnowledge)
	s.mux.HandleFunc("/api/knowledge/bases/", s.handleKnowledgeBase)
	s.mux.HandleFunc("/api/knowledge/items/", s.handleKnowledgeItem)
	s.mux.HandleFunc("/api/knowledge/chunks/", s.handleKnowledgeChunk)

	// 伙伴（主助手）：Profile、主会话消息、身份文件与生命周期
	if s.buddies != nil {
		s.mux.HandleFunc("/api/buddies", s.handleBuddies)
		// 预设头像清单必须显式注册整条路径：否则会落到 /api/buddies/ 的
		// {id} 兜底分支，被当成 id 为 "avatar-presets" 的伙伴查询。
		s.mux.HandleFunc("/api/buddies/avatar-presets", s.handleBuddyAvatarPresets)
		s.mux.HandleFunc("/api/buddies/", s.handleBuddyByID)
	}

	// 系统诊断与健康探针
	s.mux.HandleFunc("/api/health", s.handleHealth)
	s.mux.HandleFunc("/api/system", s.handleSystemInfo)

	// 配置管理
	s.mux.HandleFunc("/api/config", s.handleConfig)

	// 前端静态产物托管：外部目录 → 内嵌产物 → 可读提示页。
	//
	// 实现在 internal/webstatic：那个包只依赖标准库，WebView 宿主（不链内核）
	// 也用它，两条路径共用同一套 SPA 回退与缓存规则。
	staticHandler := webstatic.Handler(webstatic.Options{Dir: s.cfg.StaticDir})
	s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		// /api/ 前缀落在这里说明没有匹配的接口：给 JSON 404 而不是 index.html——
		// 拿 HTML 当 JSON 解析会让客户端显示"解析失败"，最难排查的一类错误。
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeError(w, http.StatusNotFound, "api route not found")
			return
		}
		staticHandler.ServeHTTP(w, r)
	})
}
