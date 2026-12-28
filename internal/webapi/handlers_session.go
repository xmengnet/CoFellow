package webapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/agent/service"
	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/types"
	memstore "liyp.cc/cofellow/internal/memory/store"
	"liyp.cc/cofellow/internal/plugin"
	"liyp.cc/cofellow/internal/project"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/skills"
	"liyp.cc/cofellow/internal/worktree"
)

// writeJSON 统一输出 JSON 格式响应
func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

// writeError 统一输出标准错误
func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

// normalizeIDs 去掉空白与重复，保持原有顺序。
//
// 会话的知识库启用列表来自前端多选框，重复项只是噪声；
// 但顺序有语义（列表展示按用户勾选顺序），所以不能排序也不能用 map 重建。
func normalizeIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// sessionListEntry 是列表项：落盘元数据 + 进程内实时活动。
//
// 活动字段不塞进 session.SessionMeta：那是会写回磁盘的元数据，运行态/待确认
// 落盘会在异常退出后留下假状态。手机/Web 只是把它们当同一份 JSON 读。
type sessionListEntry struct {
	session.SessionMeta
	// Running 表示该会话此刻有轮次在跑（手机列表画转圈）。
	Running bool `json:"running,omitempty"`
	// AwaitingInteraction 表示该会话在等用户审批/回答（手机列表画待确认）。
	AwaitingInteraction bool `json:"awaitingInteraction,omitempty"`
	// ViewedAt 是桌面最近一次「真实查看」该会话的时刻（进程内信号）。
	// 手机端据此判断「PC 已经看过了」，抑制重复推送；旧桌面不返回时省略。
	ViewedAt time.Time `json:"viewedAt,omitzero"`
}

// handleSessions 处理会话列表与创建
func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		list, err := s.store.ListSessions()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if list == nil {
			list = []session.SessionMeta{}
		}

		// 支持按项目过滤: ?projectId=proj_xxx
		projID := r.URL.Query().Get("projectId")
		if projID != "" {
			filtered := make([]session.SessionMeta, 0)
			for _, m := range list {
				if m.ProjectID == projID {
					filtered = append(filtered, m)
				}
			}
			list = filtered
		}

		// 支持按归档状态过滤: ?archived=true|false
		archivedParam := r.URL.Query().Get("archived")
		if archivedParam != "" {
			wantArchived := archivedParam == "true"
			filtered := make([]session.SessionMeta, 0)
			for _, m := range list {
				if m.Archived == wantArchived {
					filtered = append(filtered, m)
				}
			}
			list = filtered
		}

		// 拼上实时活动：手机端按秒轮询列表，靠它画「运行中 / 待确认」。
		// 信号只来自进程内（seat + 交互请求表），与桌面侧栏的判断同源。
		entries := make([]sessionListEntry, len(list))
		index := make(map[string]int, len(list))
		ids := make([]string, len(list))
		for i, m := range list {
			entries[i] = sessionListEntry{SessionMeta: m}
			index[m.ID] = i
			ids[i] = m.ID
		}
		if s.service != nil {
			for id, act := range s.service.Activities(ids) {
				if i, ok := index[id]; ok {
					entries[i].Running = act.Running
					entries[i].AwaitingInteraction = act.AwaitingInteraction
				}
			}
			// 桌面「真实查看」时刻：手机端据此抑制「PC 已看过还推」的提醒。
			for id, at := range s.service.ViewedAt(ids) {
				if i, ok := index[id]; ok {
					entries[i].ViewedAt = at
				}
			}
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"sessions": entries,
			"count":    len(entries),
		})

	case http.MethodPost:
		var req struct {
			Title          string `json:"title"`
			WorkspacePath  string `json:"workspacePath"`
			ProjectID      string `json:"projectId"`
			ProviderID     string `json:"providerId"`
			ModelID        string `json:"modelId"`
			ReasoningLevel string `json:"reasoningLevel"`
			PermissionMode string `json:"permissionMode"`
			PlanEnabled    *bool  `json:"planEnabled"`
			// Worktree 为真时先在项目仓库上创建受管 worktree，再把会话 cwd
			// 指过去。手机端草稿的「worktree」开关走这条。
			Worktree bool `json:"worktree"`
			// WorktreeRef 是检出起点（分支/Tag/Commit）；空表示当前 HEAD。
			WorktreeRef string `json:"worktreeRef"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && err.Error() != "EOF" {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}

		ws := req.WorkspacePath
		if ws == "" {
			ws = s.cfg.WorkspacePath
		}

		cleanProjID := strings.TrimSpace(req.ProjectID)
		var boundProj *project.ProjectItem
		// 若指定了 projectId，校验目标项目必须存在（防拼错产生孤儿分组），并继承项目的物理工作区根目录
		if cleanProjID != "" {
			proj, err := s.projects.GetProject(cleanProjID)
			if err != nil || proj == nil {
				writeError(w, http.StatusBadRequest, "target project not found: "+cleanProjID)
				return
			}
			boundProj = proj
			if req.WorkspacePath == "" && proj.Path != "" {
				ws = proj.Path
			}
		}

		title := req.Title
		if title == "" {
			title = "New Web Session"
		}

		// worktree 会话：先建目录再建会话（cwd 一次确定），与桌面草稿同一语义。
		// 只允许基于项目创建：项目目录是仓库身份的来源，也避免远程端传任意路径。
		var (
			createdWorktree  *worktree.CreateResult
			worktreeRepoRoot string
		)
		if req.Worktree {
			if boundProj == nil || strings.TrimSpace(boundProj.Path) == "" {
				writeError(w, http.StatusBadRequest, "worktree 需要一个已绑定路径的项目")
				return
			}
			worktreeRepoRoot = strings.TrimSpace(boundProj.Path)
			if abs, err := filepath.Abs(worktreeRepoRoot); err == nil {
				worktreeRepoRoot = abs
			}
			if custom := strings.TrimSpace(req.WorkspacePath); custom != "" {
				customAbs := custom
				if abs, err := filepath.Abs(custom); err == nil {
					customAbs = abs
				}
				if filepath.Clean(customAbs) != filepath.Clean(worktreeRepoRoot) {
					writeError(w, http.StatusBadRequest, "worktree 只能基于项目目录创建，不能指定其它工作区")
					return
				}
			}

			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
			layout := worktree.Layout{
				Root: filepath.Join(config.AppHome(), "worktrees", memstore.ComputeProjectHash(worktreeRepoRoot)),
			}
			created, err := worktree.CreateManaged(ctx, layout, worktreeRepoRoot, req.WorktreeRef)
			cancel()
			if err != nil {
				writeError(w, http.StatusBadRequest, "创建 worktree 失败: "+err.Error())
				return
			}
			createdWorktree = created
			ws = created.Path
		}

		sess, err := s.service.CreateSession(r.Context(), service.CreateSessionRequest{
			WorkspacePath: ws,
			Title:         title,
			Channel:       "web",
			ProjectID:     cleanProjID,
			DisplayText:   title,
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}

		// 1. 若该项目定义了专属执行偏好，自动继承写入新会话
		hasCustomConfig := false
		loaded, lErr := s.store.LoadSession(sess.ID)
		if lErr != nil || loaded == nil {
			// 加载失败也继续：已拿到的 sess 至少能返回，worktree 字段尽量补齐。
			loaded = sess
		}
		if createdWorktree != nil {
			// worktree 只是 cwd：WorkspacePath 指 worktree，ProjectRoot 仍是源仓库。
			loaded.WorkspacePath = createdWorktree.Path
			loaded.ApplyWorktreePlacement(worktreeRepoRoot, createdWorktree.Path)
			loaded.WorktreeLog = worktree.CreationLog(createdWorktree)
			hasCustomConfig = true
		}
		if boundProj != nil && boundProj.Execution != nil {
			exec := boundProj.Execution
			loaded.ProviderID = exec.ProviderID
			loaded.ModelID = exec.ModelID
			loaded.ReasoningLevel = exec.ReasoningLevel
			loaded.PermissionMode = exec.PermissionMode
			loaded.PlanEnabled = exec.PlanEnabled
			hasCustomConfig = true
		}
		// 2. 若请求体显式指定了专属模型/权限偏好，以请求为准覆盖
		if req.ProviderID != "" {
			loaded.ProviderID = req.ProviderID
			hasCustomConfig = true
		}
		if req.ModelID != "" {
			loaded.ModelID = req.ModelID
			hasCustomConfig = true
		}
		if req.ReasoningLevel != "" {
			loaded.ReasoningLevel = req.ReasoningLevel
			hasCustomConfig = true
		}
		if req.PermissionMode != "" {
			// 旧 Web 端把 plan 当权限档位提交：拆成 build + planEnabled。
			if strings.EqualFold(strings.TrimSpace(req.PermissionMode), config.LegacyPermissionModePlan) {
				loaded.PermissionMode = config.DefaultPermissionMode
				if req.PlanEnabled == nil {
					enabled := true
					loaded.PlanEnabled = &enabled
				}
			} else {
				loaded.PermissionMode = req.PermissionMode
			}
			hasCustomConfig = true
		}
		if req.PlanEnabled != nil {
			loaded.PlanEnabled = req.PlanEnabled
			hasCustomConfig = true
		}
		if hasCustomConfig {
			_ = s.store.SaveSession(loaded)
			sess = loaded
		}

		writeJSON(w, http.StatusCreated, sess)

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleSessionByID 处理单会话的获取、更新与删除
func (s *Server) handleSessionByID(w http.ResponseWriter, r *http.Request) {
	id := extractSessionID(r.URL.Path, "/api/sessions/")
	if id == "" {
		writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	switch r.Method {
	case http.MethodGet:
		snap, err := s.service.Snapshot(id)
		if err != nil {
			writeError(w, http.StatusNotFound, "session not found")
			return
		}
		writeJSON(w, http.StatusOK, snap)

	case http.MethodDelete:
		s.service.DropSession(id)
		s.runtime.ReleaseSessionRunner(id)
		if err := s.store.DeleteSession(id); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})

	case http.MethodPatch:
		var req struct {
			Title          *string `json:"title"`
			Pinned         *bool   `json:"pinned"`
			Archived       *bool   `json:"archived"`
			Unread         *bool   `json:"unread"`
			ProviderID     *string `json:"providerId"`
			ModelID        *string `json:"modelId"`
			ReasoningLevel *string `json:"reasoningLevel"`
			PermissionMode *string `json:"permissionMode"`
			PlanEnabled    *bool   `json:"planEnabled"`
			// ProjectID 是「移动到项目」的唯一入口（side bar 分组规范 §4.2）：
			// 传空串表示移入「任务」组（未归类），不伪造项目实体。
			ProjectID *string `json:"projectId"`
			GroupID   *string `json:"groupId"`
			// KnowledgeBaseIDs 是本会话启用的知识库（手机输入框「知识库」勾选）。
			KnowledgeBaseIDs *[]string `json:"knowledgeBaseIds"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}

		// 移动前先校验目标项目存在：拼错 id 不该静默把会话变成孤儿。
		// 置空（移入「任务」组）始终允许。
		if req.ProjectID != nil && strings.TrimSpace(*req.ProjectID) != "" {
			if _, err := s.projects.GetProject(strings.TrimSpace(*req.ProjectID)); err != nil {
				writeError(w, http.StatusBadRequest, "target project not found: "+*req.ProjectID)
				return
			}
		}

		sess, err := s.store.LoadSession(id)
		if err != nil {
			writeError(w, http.StatusNotFound, "session not found")
			return
		}

		modified := false
		if req.Title != nil {
			sess.Title = *req.Title
			// 用户在任意端（桌面/Web/手机）重命名后，自动标题不得再覆盖。
			sess.TitleSource = session.TitleSourceCustom
			modified = true
		}
		if req.Pinned != nil {
			sess.Pinned = *req.Pinned
			modified = true
		}
		if req.Archived != nil {
			sess.Archived = *req.Archived
			modified = true
		}
		if req.Unread != nil {
			// 手机/Web 打开会话后要把未读清掉；桌面端一直在本机读，不需要这条。
			sess.Unread = *req.Unread
			modified = true
		}
		if req.ProviderID != nil {
			sess.ProviderID = *req.ProviderID
			modified = true
		}
		if req.ModelID != nil {
			sess.ModelID = *req.ModelID
			modified = true
		}
		if req.ReasoningLevel != nil {
			sess.ReasoningLevel = *req.ReasoningLevel
			modified = true
		}
		if req.PermissionMode != nil {
			mode := strings.TrimSpace(*req.PermissionMode)
			// 兼容旧 Web 端把 plan 当成权限档位提交：拆成 build + planEnabled。
			if strings.EqualFold(mode, config.LegacyPermissionModePlan) {
				sess.PermissionMode = config.DefaultPermissionMode
				if req.PlanEnabled == nil {
					enabled := true
					sess.PlanEnabled = &enabled
					s.applySessionPlanRuntime(id, true)
				}
			} else {
				sess.PermissionMode = mode
			}
			modified = true
		}
		if req.PlanEnabled != nil {
			sess.PlanEnabled = req.PlanEnabled
			// 远端 UI 切换后立即生效：不等下一轮起跑，也不让当前轮的只读
			// 闸门继续挂在一份已取消的计划上。
			s.applySessionPlanRuntime(id, *req.PlanEnabled)
			modified = true
		}
		if req.ProjectID != nil {
			sess.ProjectID = strings.TrimSpace(*req.ProjectID)
			modified = true
		}
		if req.GroupID != nil {
			sess.GroupID = strings.TrimSpace(*req.GroupID)
			modified = true
		}
		if req.KnowledgeBaseIDs != nil {
			// 空数组表示「本会话不启用任何库」，与 nil（不改）区分开：
			// 手机端取消全部勾选时必须能落到「不启用」，而不是被静默忽略。
			sess.KnowledgeBaseIDs = normalizeIDs(*req.KnowledgeBaseIDs)
			modified = true
		}

		if modified {
			if err := s.store.SaveSession(sess); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
		}

		snap, err := s.service.Snapshot(id)
		if err != nil {
			writeError(w, http.StatusNotFound, "session not found")
			return
		}
		writeJSON(w, http.StatusOK, snap)

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleSubmit 向指定会话提交新的提问或指令
func (s *Server) handleSubmit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	id := extractSessionID(r.URL.Path, "/api/sessions/")
	id = strings.TrimSuffix(id, "/submit")
	if id == "" {
		writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	var req struct {
		Text           string           `json:"text"`
		ClientRef      string           `json:"clientRef"`
		IdempotencyKey string           `json:"idempotencyKey"`
		Attachments    []AttachmentMeta `json:"attachments"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && err.Error() != "EOF" {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if strings.TrimSpace(req.Text) == "" && len(req.Attachments) == 0 {
		writeError(w, http.StatusBadRequest, "text content or attachments required")
		return
	}

	text := req.Text
	if startsComposerTrigger(text) {
		var skillList []*skills.Skill
		var pluginCommands []plugin.ProjectedCommand
		if s.runtime != nil {
			if registry := s.runtime.SkillRegistry(); registry != nil {
				skillList = registry.List()
			}
			pluginCommands = s.runtime.PluginCommands()
		}
		expanded, expandErr := expandComposerPrompt(text, skillList, pluginCommands)
		if expandErr != nil {
			status := http.StatusBadRequest
			if errors.Is(expandErr, errComposerSkillDisabled) {
				status = http.StatusConflict
			}
			writeError(w, status, expandErr.Error())
			return
		}
		text = expanded
	}

	mentions := resolveComposerMentions(s.resolveRequestWorkspace(r), text)
	content := buildComposerContent(text, req.Attachments, mentions)

	displayText := req.Text
	if strings.TrimSpace(displayText) == "" {
		names := make([]string, 0, len(req.Attachments)+len(mentions))
		for _, a := range req.Attachments {
			names = append(names, a.Name)
		}
		for _, m := range mentions {
			names = append(names, m.Name)
		}
		if len(names) > 0 {
			displayText = "[附件] " + strings.Join(names, ", ")
		}
	}

	sub := service.Submission{
		SessionID:      id,
		Content:        content,
		DisplayText:    displayText,
		Channel:        "web",
		Delivery:       agentsession.DeliveryQueue,
		IdempotencyKey: req.IdempotencyKey,
		ClientRef:      req.ClientRef,
	}

	// 首轮标题生成：submit 会立即把用户消息写进历史，必须在提交前取快照。
	preSess, loadErr := s.store.LoadSession(id)
	if loadErr != nil {
		preSess = nil
	}

	res, err := s.service.Submit(r.Context(), sub)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if res.TurnID != "" && preSess != nil && len(preSess.Messages) == 0 {
		s.maybeGenerateSessionTitle(preSess, strings.TrimSpace(req.Text))
	}
	writeJSON(w, http.StatusOK, res)
}

// handleInterrupt 中断会话的当前运行轮次
func (s *Server) handleInterrupt(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	id := extractSessionID(r.URL.Path, "/api/sessions/")
	id = strings.TrimSuffix(id, "/interrupt")
	if id == "" {
		writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	// pauseQueue 由新客户端显式请求：手机有「排队消息」面板，Stop 时希望
	// 连队列一起暂停；旧客户端不带该字段，保持只停当前轮，避免队列无人恢复。
	var req struct {
		PauseQueue bool `json:"pauseQueue"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if !s.service.StopTurnWithReason(id, req.PauseQueue, agentsession.InterruptReasonMobileStop) {
		writeError(w, http.StatusBadRequest, "当前没有正在执行的轮次")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"interrupted": true})
}

// handleRetry 重试最后一条提问
func (s *Server) handleRetry(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	id := extractSessionID(r.URL.Path, "/api/sessions/")
	id = strings.TrimSuffix(id, "/retry")
	if id == "" {
		writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	res, err := s.service.Retry(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// handleFork 从指定会话分叉产生新的会话分支
func (s *Server) handleFork(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	id := extractSessionID(r.URL.Path, "/api/sessions/")
	id = strings.TrimSuffix(id, "/fork")
	if id == "" {
		writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	var req struct {
		ThroughMessage *int   `json:"throughMessage"`
		MessageIndex   *int   `json:"messageIndex"` // 前端参数别名兼容
		Title          string `json:"title"`
		// Worktree 为真时把子会话放到一个新的受管 worktree 中
		// （对齐原版 forkAssistant.targetCwd / forkToWorktree）。
		Worktree bool `json:"worktree"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if req.ThroughMessage == nil && req.MessageIndex != nil {
		req.ThroughMessage = req.MessageIndex
	}

	sess, err := s.store.LoadSession(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}

	// 「在新 worktree 中分叉」：先建 worktree 再 fork。
	// 检出源是父会话的执行目录（可能本身是 worktree），并带入未提交改动；
	// 项目身份仍是源仓库（ProjectRoot），记忆/设置/权限不随 worktree 分裂。
	var placement session.ForkPlacement
	if req.Worktree {
		projectRoot := strings.TrimSpace(sess.ProjectRoot)
		if projectRoot == "" {
			projectRoot = strings.TrimSpace(sess.WorkspacePath)
		}
		parentCwd := strings.TrimSpace(sess.WorkspacePath)
		if projectRoot == "" || parentCwd == "" {
			writeError(w, http.StatusBadRequest, "worktree 需要一个已绑定路径的项目")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
		layout := worktree.Layout{
			Root: filepath.Join(config.AppHome(), "worktrees", memstore.ComputeProjectHash(projectRoot)),
		}
		created, err := worktree.CreateManagedWithOptions(ctx, layout, worktree.CreateManagedOptions{
			RepoRoot:     parentCwd,
			CarryChanges: true,
		})
		cancel()
		if err != nil {
			writeError(w, http.StatusBadRequest, "创建 worktree 失败: "+err.Error())
			return
		}
		placement = session.ForkPlacement{
			WorkspacePath: created.Path,
			ProjectRoot:   projectRoot,
			WorktreeRoot:  created.Path,
			WorktreeLog:   worktree.CreationLog(created),
		}
	}

	if len(sess.Messages) == 0 {
		now := time.Now()
		branchTitle := strings.TrimSpace(req.Title)
		if branchTitle == "" {
			base := strings.TrimSpace(sess.Title)
			if base == "" {
				base = "未命名任务"
			}
			branchTitle = "分支 · " + base
		}
		branch := &session.Session{
			ID:              fmt.Sprintf("sess_%d", now.UnixNano()),
			Title:           branchTitle,
			WorkspacePath:   sess.WorkspacePath,
			ProjectID:       sess.ProjectID,
			GroupID:         sess.GroupID,
			ParentSessionID: sess.ID,
			CreatedAt:       now,
			UpdatedAt:       now,
			ProviderID:      sess.ProviderID,
			ModelID:         sess.ModelID,
			ReasoningLevel:  sess.ReasoningLevel,
			PermissionMode:  sess.PermissionMode,
			PlanEnabled:     sess.PlanEnabled,
			// 与 store.ForkSession 同一口径：空会话分支也要继承项目身份与 worktree 标识，
			// 否则从 worktree 任务分叉出的空分支会按 worktree 目录推导记忆库。
			ProjectRoot:      sess.ProjectRoot,
			WorktreeRoot:     sess.WorktreeRoot,
			KnowledgeBaseIDs: append([]string(nil), sess.KnowledgeBaseIDs...),
		}
		// 「在新 worktree 中分叉」：空会话分支同样落到新 worktree。
		session.ApplyForkPlacement(branch, placement)
		if err := s.store.SaveSession(branch); err != nil {
			if placement.WorktreeRoot != "" {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				_ = worktree.Remove(ctx, strings.TrimSpace(sess.WorkspacePath), placement.WorktreeRoot, true)
				cancel()
			}
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, branch)
		return
	}

	through := len(sess.Messages) - 1
	if req.ThroughMessage != nil {
		through = *req.ThroughMessage
	}

	forked, err := s.store.ForkSessionWithPlacement(id, through, req.Title, placement)
	if err != nil {
		// 分支失败时清掉刚建的 worktree，不留无会话引用的残留目录。
		if placement.WorktreeRoot != "" {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			_ = worktree.Remove(ctx, strings.TrimSpace(sess.WorkspacePath), placement.WorktreeRoot, true)
			cancel()
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusCreated, forked)
}

// handleSteer 向正在运行的会话注入实时引导（用户消息）
func (s *Server) handleSteer(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	id := extractSessionID(r.URL.Path, "/api/sessions/")
	id = strings.TrimSuffix(id, "/steer")
	if id == "" {
		writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	var req struct {
		Prompt string `json:"prompt"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Prompt) == "" {
		writeError(w, http.StatusBadRequest, "prompt is required")
		return
	}

	content := types.NewTextContent(strings.TrimSpace(req.Prompt))
	if err := s.service.Steer(id, content); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("steer failed: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "steered": true})
}

// extractSessionID 从 URL 路径中安全解析出 session id
func extractSessionID(path, prefix string) string {
	raw := strings.TrimPrefix(path, prefix)
	parts := strings.Split(raw, "/")
	if len(parts) > 0 {
		return parts[0]
	}
	return ""
}

// applySessionPlanRuntime 让计划开关在远端 UI 切换时立即生效（不等下一轮）。
//
// 与桌面 ChatApp.applyPlanRuntime 同一口径：开启时若不在计划态才进入
// （避免清空正在制定/待审批的方案），关闭时直接 LeavePlanMode 解除只读闸门
// 并驳回仍在等待的方案。
func (s *Server) applySessionPlanRuntime(sessionID string, enabled bool) {
	if s.runtime == nil || s.runtime.PlanReg == nil {
		return
	}
	ctrl := s.runtime.PlanReg.For(sessionID)
	if ctrl == nil {
		return
	}
	if enabled {
		if !ctrl.IsInPlanMode() {
			_ = ctrl.EnterPlanMode()
		}
		return
	}
	ctrl.LeavePlanMode()
}
