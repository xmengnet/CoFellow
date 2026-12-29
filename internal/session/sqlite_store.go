package session

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // 纯 Go SQLite 驱动，无 CGO，跨平台一致

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/sqliteutil"
)

// SqliteSessionStore 基于纯 Go SQLite 实现的高性能会话存储。
// 对齐原版 ZCode 规范：
// 1. 列表元数据与消息正文物理表解耦，ListSessions 毫秒级返回，不碰正文；
// 2. 状态变更（Unread, Pin, Rename）仅单行更新，微秒级落盘；
// 3. session 与 messages / turn_usages 设为 ON DELETE CASCADE 级联清理；
// 4. 开启 WAL 模式与 busy_timeout，提供稳健的高并发事务支持。
type SqliteSessionStore struct {
	mu     sync.RWMutex
	db     *sql.DB
	dbPath string
}

// NewSqliteSessionStore 初始化或打开 SQLite 会话存储
func NewSqliteSessionStore(dbPath string) (*SqliteSessionStore, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0755); err != nil {
		return nil, fmt.Errorf("failed to create sqlite dir: %w", err)
	}

	dsn := sqliteutil.DSN(dbPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open sqlite database %q: %w", dbPath, err)
	}

	// 限制连接池，保证嵌入式数据库稳定性
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(time.Hour)

	store := &SqliteSessionStore{
		db:     db,
		dbPath: dbPath,
	}

	if err := store.initSchema(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("failed to initialize sqlite schema: %w", err)
	}

	return store, nil
}

// DB 返回底层数据库句柄
func (s *SqliteSessionStore) DB() *sql.DB {
	return s.db
}

// BaseDir 返回底层数据库文件所在目录
func (s *SqliteSessionStore) BaseDir() string {
	return filepath.Dir(s.dbPath)
}

// TaskLocation 返回指定会话在磁盘上的实际存储位置（返回 SQLite 数据库路径）
func (s *SqliteSessionStore) TaskLocation(sessionID string) string {
	return s.dbPath
}

// SearchBodies 提取所有会话的可搜索纯文本正文（供侧栏搜索使用，单次查询毫秒级返回）
func (s *SqliteSessionStore) SearchBodies() map[string]string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	rows, err := s.db.Query(`
		SELECT session_id, role, content_json 
		FROM messages 
		WHERE role IN ('user', 'assistant') 
		ORDER BY sequence_number ASC
	`)
	if err != nil {
		return nil
	}
	defer rows.Close()

	bodies := make(map[string]*strings.Builder)
	for rows.Next() {
		var sessionID, role, contentJSON string
		if err := rows.Scan(&sessionID, &role, &contentJSON); err != nil {
			continue
		}
		var content types.ModelMessageContent
		if err := json.Unmarshal([]byte(contentJSON), &content); err != nil {
			continue
		}
		text := content.PlainText()
		if text == "" {
			continue
		}

		b, ok := bodies[sessionID]
		if !ok {
			b = &strings.Builder{}
			bodies[sessionID] = b
		}
		if b.Len() < maxSearchBodyRunes {
			if b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(text)
		}
	}

	result := make(map[string]string, len(bodies))
	for id, b := range bodies {
		result[id] = b.String()
	}
	return result
}

// Close 关闭数据库
func (s *SqliteSessionStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db != nil {
		// 先尝试把 WAL 合并回主库：进程被正常关闭时才做得到。失败不阻断
		// 退出——持有 WAL 的其他连接（项目/自动化/UI 偏好共用同一库）
		// 会让 checkpoint 报 busy，下次启动会自动重试。
		_ = sqliteutil.Checkpoint(s.db)
		return s.db.Close()
	}
	return nil
}

// initSchema 创建会话与消息等规范化数据表
func (s *SqliteSessionStore) initSchema() error {
	schema := `
		CREATE TABLE IF NOT EXISTS sessions (
			id TEXT PRIMARY KEY,
			title TEXT NOT NULL,
			title_source TEXT NOT NULL DEFAULT '',
			workspace_path TEXT NOT NULL DEFAULT '',
			project_id TEXT NOT NULL DEFAULT '',
			group_id TEXT NOT NULL DEFAULT '',
			parent_session_id TEXT NOT NULL DEFAULT '',
			pinned INTEGER NOT NULL DEFAULT 0,
			unread INTEGER NOT NULL DEFAULT 0,
			archived INTEGER NOT NULL DEFAULT 0,
			message_count INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			usage_json TEXT,
			last_breakdown_json TEXT,
			active_context_json TEXT,
			compact_boundary_json TEXT,
			provider_id TEXT NOT NULL DEFAULT '',
			model_id TEXT NOT NULL DEFAULT '',
			reasoning_level TEXT NOT NULL DEFAULT '',
			permission_mode TEXT NOT NULL DEFAULT '',
			plan_enabled INTEGER NOT NULL DEFAULT -1,
			task_type TEXT NOT NULL DEFAULT '',
			fork_boundary_count INTEGER NOT NULL DEFAULT 0,
			project_root TEXT NOT NULL DEFAULT '',
			worktree_root TEXT NOT NULL DEFAULT '',
			worktree_log TEXT NOT NULL DEFAULT '',
			subagent_id TEXT NOT NULL DEFAULT '',
			subagent_type TEXT NOT NULL DEFAULT '',
			parent_tool_call_id TEXT NOT NULL DEFAULT '',
			subagent_status TEXT NOT NULL DEFAULT '',
			knowledge_base_ids TEXT NOT NULL DEFAULT ''
		);

	CREATE INDEX IF NOT EXISTS idx_sessions_sort ON sessions(pinned DESC, updated_at DESC);
	CREATE INDEX IF NOT EXISTS idx_sessions_project ON sessions(project_id);

	CREATE TABLE IF NOT EXISTS messages (
		id TEXT PRIMARY KEY,
		session_id TEXT NOT NULL,
		sequence_number INTEGER NOT NULL,
		role TEXT NOT NULL,
		content_json TEXT NOT NULL,
		tool_calls_json TEXT,
		tool_call_id TEXT,
		artifacts_json TEXT,
		synthetic INTEGER NOT NULL DEFAULT 0,
		display_text TEXT NOT NULL DEFAULT '',
		reasoning TEXT NOT NULL DEFAULT '',
		origin_json TEXT NOT NULL DEFAULT '',
		incomplete INTEGER NOT NULL DEFAULT 0,
		provider_id TEXT NOT NULL DEFAULT '',
		model_id TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL,
		FOREIGN KEY(session_id) REFERENCES sessions(id) ON DELETE CASCADE
	);

	CREATE INDEX IF NOT EXISTS idx_messages_session_seq ON messages(session_id, sequence_number ASC);

	CREATE TABLE IF NOT EXISTS turn_usages (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		session_id TEXT NOT NULL,
		turn_index INTEGER NOT NULL,
		record_json TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		FOREIGN KEY(session_id) REFERENCES sessions(id) ON DELETE CASCADE
	);

		CREATE INDEX IF NOT EXISTS idx_turn_usages_session ON turn_usages(session_id, turn_index ASC);

		-- 平台重投去重（Telegram/飞书的 message id → 提交），跨进程重启生效。
		-- 见 idempotency.go 与 agent/service.IdempotencyStore。
		CREATE TABLE IF NOT EXISTS submission_idempotency (
			session_id TEXT NOT NULL,
			key TEXT NOT NULL,
			submission_id TEXT NOT NULL,
			turn_id TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			PRIMARY KEY (session_id, key)
		);

		CREATE INDEX IF NOT EXISTS idx_submission_idempotency_created
			ON submission_idempotency(created_at);

		-- IM 路由绑定（平台会话 → 本地会话），见 routes.go 与 internal/im.RouteKey。
		-- route_key 是纯函数算出的确定性键，主键即唯一性；这里只记「键上挂着哪个会话」。
		-- 外键级联：会话被删时绑定一起消失，下一条消息自然新建会话——
		-- 比把消息塞进一个已经不存在的会话安全。
		CREATE TABLE IF NOT EXISTS session_routes (
			route_key TEXT PRIMARY KEY,
			session_id TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			last_seen_at INTEGER NOT NULL,
			FOREIGN KEY(session_id) REFERENCES sessions(id) ON DELETE CASCADE
		);

		CREATE INDEX IF NOT EXISTS idx_session_routes_seen
			ON session_routes(last_seen_at DESC);
		`
	if _, err := s.db.Exec(schema); err != nil {
		return err
	}

	// 幂等补充会话独立执行偏好字段（兼容已有存量 SQLite 数据库）
	colMigrations := []string{
		"ALTER TABLE sessions ADD COLUMN provider_id TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE sessions ADD COLUMN model_id TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE sessions ADD COLUMN reasoning_level TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE sessions ADD COLUMN permission_mode TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE sessions ADD COLUMN plan_enabled INTEGER NOT NULL DEFAULT -1",
		// 方案 B（docs/kernel/context-compaction-spec.md §3.3）：模型可见投影与压缩断点。
		// 旧库缺列时补空值；Messages 仍是完整 transcript，压缩不删除原文。
		"ALTER TABLE sessions ADD COLUMN active_context_json TEXT",
		"ALTER TABLE sessions ADD COLUMN compact_boundary_json TEXT",
		// 辅助侧栏对话：task_type 区分普通任务与 selection_side_chat，
		// fork_boundary_count 记录继承自父会话的历史条数（UI 只展示边界之后的部分）。
		"ALTER TABLE sessions ADD COLUMN task_type TEXT NOT NULL DEFAULT ''",
		// 会话来源：空值 = 本机桌面/CLI/自动化，"acp" = 编辑器通过 ACP 创建。
		// 桌面侧栏据此把编辑器线程挡在任务列表之外（旧库补空值即「本机」）。
		"ALTER TABLE sessions ADD COLUMN origin TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE sessions ADD COLUMN fork_boundary_count INTEGER NOT NULL DEFAULT 0",
		// 子智能体子会话：task_type=subagent 时记录 agent_id / 类型 / 派生它的工具调用 ID。
		// 三条都是查询与反查用的索引字段，旧库补空值即可，不参与历史消息读取。
		"ALTER TABLE sessions ADD COLUMN subagent_id TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE sessions ADD COLUMN subagent_type TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE sessions ADD COLUMN parent_tool_call_id TEXT NOT NULL DEFAULT ''",
		// 子会话终态：completed / failed / killed。旧库补空值，读取时按 completed 处理。
		"ALTER TABLE sessions ADD COLUMN subagent_status TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE sessions ADD COLUMN knowledge_base_ids TEXT NOT NULL DEFAULT ''",
		// worktree 只是会话 cwd：project_root 保存项目主目录（源仓库），
		// worktree_root 非空表示该会话运行在受管 worktree 中。
		"ALTER TABLE sessions ADD COLUMN project_root TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE sessions ADD COLUMN worktree_root TEXT NOT NULL DEFAULT ''",
		// worktree 创建日志：会话开头「已创建 worktree」卡片回放创建时的 git 输出；
		// 只在创建那一刻可得，事后无法重建，所以随会话落盘。旧库补空值。
		"ALTER TABLE sessions ADD COLUMN worktree_log TEXT NOT NULL DEFAULT ''",
		// 用户消息的展示原文：/技能 与插件命令的 Content 是展开后的长提示词，
		// 气泡/标题只显示用户敲的命令。旧库补空值，读取时回落到 Content。
		"ALTER TABLE messages ADD COLUMN display_text TEXT NOT NULL DEFAULT ''",
		// 标题来源：空值兼容旧库（按 first_input 处理），custom 保护用户重命名、
		// generated 标记已由模型生成，避免自动命名反复覆盖。
		"ALTER TABLE sessions ADD COLUMN title_source TEXT NOT NULL DEFAULT ''",
		// 工具产物与宿主注入消息标记：旧库补空值，读取时按空产物/非合成处理。
		"ALTER TABLE messages ADD COLUMN artifacts_json TEXT",
		"ALTER TABLE messages ADD COLUMN synthetic INTEGER NOT NULL DEFAULT 0",
		// 思考内容：此前只活在流式事件里，切会话/重启后丢失；随消息落盘，
		// 历史卡片才能回放。旧库补空值，未落盘的旧消息保持为空。
		"ALTER TABLE messages ADD COLUMN reasoning TEXT NOT NULL DEFAULT ''",
		// 消息级来源：伙伴派活 / 委派回报注入的 user 消息带了「谁发的」。
		// 旧库补空值即为「本机用户输入」，历史不回填——当初没记录的事实，
		// 事后猜测只会更糟（见 docs/kernel/cross-session-message-origin-spec.md）。
		"ALTER TABLE messages ADD COLUMN origin_json TEXT NOT NULL DEFAULT ''",
		// 失败轮的半轮输出：旧库补 0（完整消息）。请求投影据此排除
		// 失败推理，避免它进入下一轮上下文。
		"ALTER TABLE messages ADD COLUMN incomplete INTEGER NOT NULL DEFAULT 0",
		// 生成该条 assistant 的模型：切换模型后投影不再回放旧模型的 reasoning。
		"ALTER TABLE messages ADD COLUMN provider_id TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE messages ADD COLUMN model_id TEXT NOT NULL DEFAULT ''",
		// 后台唤醒独立轮次起点标记：旧库补 0（保持旧有聚合行为，不按文本猜测）。
		"ALTER TABLE messages ADD COLUMN wake_turn INTEGER NOT NULL DEFAULT 0",
		// 会话组织操作（置顶/归档）乐观版本号：供撤销/重做 CAS 校验状态未漂移。
		"ALTER TABLE sessions ADD COLUMN organization_revision INTEGER NOT NULL DEFAULT 0",
	}
	for _, cm := range colMigrations {
		_, _ = s.db.Exec(cm)
	}
	return nil
}

// CreateSession 创建新会话（未归类独立任务）
func (s *SqliteSessionStore) CreateSession(workspacePath, title string) (*Session, error) {
	return s.CreateSessionWithProject(workspacePath, title, "", "")
}

// CreateSessionWithProject 创建带项目归属与分组标签的新会话
func (s *SqliteSessionStore) CreateSessionWithProject(workspacePath, title, projectID, groupID string) (*Session, error) {
	now := time.Now()
	id := fmt.Sprintf("sess_%d", now.UnixNano())
	if title == "" {
		title = "New Task " + now.Format("01-02 15:04")
	}

	sess := &Session{
		ID:            id,
		Title:         title,
		TitleSource:   TitleSourceFirstInput,
		WorkspacePath: workspacePath,
		ProjectID:     projectID,
		GroupID:       groupID,
		CreatedAt:     now,
		UpdatedAt:     now,
		Messages:      []types.ModelMessage{},
	}

	if err := s.SaveSession(sess); err != nil {
		return nil, err
	}
	return sess, nil
}

// SaveSession 保存或更新会话（事务内原子写入元数据与关联消息）
func (s *SqliteSessionStore) SaveSession(sess *Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	sess.UpdatedAt = time.Now()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var usageJSON sql.NullString
	if sess.Usage != nil {
		raw, err := json.Marshal(sess.Usage)
		if err == nil {
			usageJSON = sql.NullString{String: string(raw), Valid: true}
		}
	}

	var breakdownJSON sql.NullString
	if sess.LastBreakdown != nil {
		raw, err := json.Marshal(sess.LastBreakdown)
		if err == nil {
			breakdownJSON = sql.NullString{String: string(raw), Valid: true}
		}
	}

	var activeContextJSON sql.NullString
	if len(sess.ActiveContext) > 0 {
		raw, err := json.Marshal(sess.ActiveContext)
		if err == nil {
			activeContextJSON = sql.NullString{String: string(raw), Valid: true}
		}
	}

	var compactBoundaryJSON sql.NullString
	if sess.CompactBoundary != nil {
		raw, err := json.Marshal(sess.CompactBoundary)
		if err == nil {
			compactBoundaryJSON = sql.NullString{String: string(raw), Valid: true}
		}
	}

	pinnedInt := 0
	if sess.Pinned {
		pinnedInt = 1
	}
	unreadInt := 0
	if sess.Unread {
		unreadInt = 1
	}
	archivedInt := 0
	if sess.Archived {
		archivedInt = 1
	}

	planEnabledInt := -1
	if sess.PlanEnabled != nil {
		if *sess.PlanEnabled {
			planEnabledInt = 1
		} else {
			planEnabledInt = 0
		}
	}

	upsertSessionSQL := `
	INSERT INTO sessions (
		id, title, title_source, workspace_path, project_id, group_id, parent_session_id,
		pinned, unread, archived, message_count, created_at, updated_at,
		usage_json, last_breakdown_json, active_context_json, compact_boundary_json,
		provider_id, model_id, reasoning_level, permission_mode, plan_enabled,
		task_type, fork_boundary_count, project_root, worktree_root, worktree_log,
		subagent_id, subagent_type, parent_tool_call_id, subagent_status, knowledge_base_ids,
		origin
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(id) DO UPDATE SET
		title = excluded.title,
		title_source = excluded.title_source,
		workspace_path = excluded.workspace_path,
		project_id = excluded.project_id,
		group_id = excluded.group_id,
		parent_session_id = excluded.parent_session_id,
		pinned = excluded.pinned,
		unread = excluded.unread,
		archived = excluded.archived,
		message_count = excluded.message_count,
		updated_at = excluded.updated_at,
		usage_json = excluded.usage_json,
		last_breakdown_json = excluded.last_breakdown_json,
		active_context_json = excluded.active_context_json,
		compact_boundary_json = excluded.compact_boundary_json,
		provider_id = excluded.provider_id,
		model_id = excluded.model_id,
		reasoning_level = excluded.reasoning_level,
		permission_mode = excluded.permission_mode,
		plan_enabled = excluded.plan_enabled,
		task_type = excluded.task_type,
		fork_boundary_count = excluded.fork_boundary_count,
		project_root = excluded.project_root,
		worktree_root = excluded.worktree_root,
		worktree_log = excluded.worktree_log,
		subagent_id = excluded.subagent_id,
		subagent_type = excluded.subagent_type,
		parent_tool_call_id = excluded.parent_tool_call_id,
		subagent_status = excluded.subagent_status,
		knowledge_base_ids = excluded.knowledge_base_ids,
		origin = excluded.origin;
	`
	_, err = tx.Exec(
		upsertSessionSQL,
		sess.ID,
		sess.Title,
		sess.TitleSource,
		sess.WorkspacePath,
		sess.ProjectID,
		sess.GroupID,
		sess.ParentSessionID,
		pinnedInt,
		unreadInt,
		archivedInt,
		len(sess.Messages),
		sess.CreatedAt.UnixNano(),
		sess.UpdatedAt.UnixNano(),
		usageJSON,
		breakdownJSON,
		activeContextJSON,
		compactBoundaryJSON,
		sess.ProviderID,
		sess.ModelID,
		sess.ReasoningLevel,
		sess.PermissionMode,
		planEnabledInt,
		sess.TaskType,
		sess.ForkBoundaryCount,
		sess.ProjectRoot,
		sess.WorktreeRoot,
		sess.WorktreeLog,
		sess.SubagentID,
		sess.SubagentType,
		sess.ParentToolCallID,
		sess.SubagentStatus,
		strings.Join(sess.KnowledgeBaseIDs, ","),
		sess.Origin,
	)
	if err != nil {
		return fmt.Errorf("failed to upsert session row: %w", err)
	}

	// 覆盖保存关联消息：先删旧行再按序插入
	_, err = tx.Exec("DELETE FROM messages WHERE session_id = ?", sess.ID)
	if err != nil {
		return fmt.Errorf("failed to clear old messages: %w", err)
	}

	insertMsgSQL := `
	INSERT INTO messages (
		id, session_id, sequence_number, role, content_json, tool_calls_json, tool_call_id,
		artifacts_json, synthetic, display_text, reasoning, origin_json,
		incomplete, provider_id, model_id, wake_turn, created_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);
	`
	msgStmt, err := tx.Prepare(insertMsgSQL)
	if err != nil {
		return fmt.Errorf("prepare insert message stmt: %w", err)
	}
	defer msgStmt.Close()

	for i, m := range sess.Messages {
		// 优先使用消息自己的稳定 ID（压缩边界按它定位）；
		// 旧会话没有 ID 时沿用位置编号，并在加载时补齐。
		msgID := m.ID
		if msgID == "" {
			msgID = fmt.Sprintf("%s_m%d", sess.ID, i)
		}
		contentBytes, err := json.Marshal(m.Content)
		if err != nil {
			return fmt.Errorf("marshal message content: %w", err)
		}

		var toolCallsJSON sql.NullString
		if len(m.ToolCalls) > 0 {
			tcBytes, err := json.Marshal(m.ToolCalls)
			if err == nil {
				toolCallsJSON = sql.NullString{String: string(tcBytes), Valid: true}
			}
		}

		var toolCallID sql.NullString
		if m.ToolCallID != "" {
			toolCallID = sql.NullString{String: m.ToolCallID, Valid: true}
		}

		var artifactsJSON sql.NullString
		if len(m.Artifacts) > 0 {
			if raw, err := json.Marshal(m.Artifacts); err == nil {
				artifactsJSON = sql.NullString{String: string(raw), Valid: true}
			}
		}
		synthetic := 0
		if m.Synthetic {
			synthetic = 1
		}
		incomplete := 0
		if m.Incomplete {
			incomplete = 1
		}
		wakeTurn := 0
		if m.WakeTurn {
			wakeTurn = 1
		}

		var createdAtNano int64
		if !m.CreatedAt.IsZero() {
			createdAtNano = m.CreatedAt.UnixNano()
		}

		// 来源为空串即不落 JSON：读取侧把空串当作「本机用户输入」。
		var originJSON string
		if m.Origin != nil {
			if raw, err := json.Marshal(m.Origin); err == nil {
				originJSON = string(raw)
			}
		}

		_, err = msgStmt.Exec(
			msgID,
			sess.ID,
			i,
			string(m.Role),
			string(contentBytes),
			toolCallsJSON,
			toolCallID,
			artifactsJSON,
			synthetic,
			m.DisplayText,
			m.Reasoning,
			originJSON,
			incomplete,
			m.ProviderID,
			m.ModelID,
			wakeTurn,
			createdAtNano,
		)
		if err != nil {
			return fmt.Errorf("insert message %d failed: %w", i, err)
		}
	}

	return tx.Commit()
}

// LoadSession 读取指定 ID 的完整会话与关联消息
func (s *SqliteSessionStore) LoadSession(id string) (*Session, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	querySessionSQL := `
	SELECT id, title, title_source, workspace_path, project_id, group_id, parent_session_id,
       pinned, unread, archived, created_at, updated_at, usage_json, last_breakdown_json,
       active_context_json, compact_boundary_json,
       provider_id, model_id, reasoning_level, permission_mode, plan_enabled,
       task_type, fork_boundary_count, project_root, worktree_root, worktree_log,
       subagent_id, subagent_type, parent_tool_call_id, subagent_status, knowledge_base_ids,
       origin
	FROM sessions WHERE id = ?;
	`
	row := s.db.QueryRow(querySessionSQL, id)

	var (
		sess                Session
		createdAtNano       int64
		updatedAtNano       int64
		pinnedInt           int
		unreadInt           int
		archivedInt         int
		planEnabledInt      int
		usageJSON           sql.NullString
		lastBreakdownJSON   sql.NullString
		activeContextJSON   sql.NullString
		compactBoundaryJSON sql.NullString
		knowledgeBaseIDs    string
	)

	err := row.Scan(
		&sess.ID,
		&sess.Title,
		&sess.TitleSource,
		&sess.WorkspacePath,
		&sess.ProjectID,
		&sess.GroupID,
		&sess.ParentSessionID,
		&pinnedInt,
		&unreadInt,
		&archivedInt,
		&createdAtNano,
		&updatedAtNano,
		&usageJSON,
		&lastBreakdownJSON,
		&activeContextJSON,
		&compactBoundaryJSON,
		&sess.ProviderID,
		&sess.ModelID,
		&sess.ReasoningLevel,
		&sess.PermissionMode,
		&planEnabledInt,
		&sess.TaskType,
		&sess.ForkBoundaryCount,
		&sess.ProjectRoot,
		&sess.WorktreeRoot,
		&sess.WorktreeLog,
		&sess.SubagentID,
		&sess.SubagentType,
		&sess.ParentToolCallID,
		&sess.SubagentStatus,
		&knowledgeBaseIDs,
		&sess.Origin,
	)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("session %q not found", id)
		}
		return nil, fmt.Errorf("load session %q: %w", id, err)
	}

	sess.KnowledgeBaseIDs = splitKnowledgeBaseIDs(knowledgeBaseIDs)
	sess.Pinned = pinnedInt == 1
	sess.Unread = unreadInt == 1
	sess.Archived = archivedInt == 1
	sess.CreatedAt = time.Unix(0, createdAtNano)
	sess.UpdatedAt = time.Unix(0, updatedAtNano)
	if planEnabledInt >= 0 {
		val := planEnabledInt == 1
		sess.PlanEnabled = &val
	}

	if usageJSON.Valid && strings.TrimSpace(usageJSON.String) != "" {
		var u types.TokenUsage
		if err := json.Unmarshal([]byte(usageJSON.String), &u); err == nil {
			sess.Usage = &u
		}
	}

	if lastBreakdownJSON.Valid && strings.TrimSpace(lastBreakdownJSON.String) != "" {
		var bd types.ContextBreakdown
		if err := json.Unmarshal([]byte(lastBreakdownJSON.String), &bd); err == nil {
			sess.LastBreakdown = &bd
		}
	}

	if activeContextJSON.Valid && strings.TrimSpace(activeContextJSON.String) != "" {
		var active []types.ModelMessage
		if err := json.Unmarshal([]byte(activeContextJSON.String), &active); err == nil {
			sess.ActiveContext = active
		}
	}
	if compactBoundaryJSON.Valid && strings.TrimSpace(compactBoundaryJSON.String) != "" {
		var b types.CompactBoundary
		if err := json.Unmarshal([]byte(compactBoundaryJSON.String), &b); err == nil {
			sess.CompactBoundary = &b
		}
	}

	// 读取消息列表
	msgRows, err := s.db.Query(
		"SELECT id, role, content_json, tool_calls_json, tool_call_id, artifacts_json, synthetic, display_text, reasoning, origin_json, incomplete, provider_id, model_id, wake_turn, created_at FROM messages WHERE session_id = ? ORDER BY sequence_number ASC",
		id,
	)
	if err != nil {
		return nil, fmt.Errorf("query messages for session %q: %w", id, err)
	}
	defer msgRows.Close()

	var messages []types.ModelMessage
	for msgRows.Next() {
		var (
			msgID         string
			roleStr       string
			contentJSON   string
			toolCallsJSON sql.NullString
			toolCallID    sql.NullString
			artifactsJSON sql.NullString
			synthetic     int
			displayText   string
			reasoning     string
			originJSON    sql.NullString
			incomplete    int
			providerID    string
			modelID       string
			wakeTurn      int
			msgCreatedAt  int64
		)
		if err := msgRows.Scan(&msgID, &roleStr, &contentJSON, &toolCallsJSON, &toolCallID, &artifactsJSON, &synthetic, &displayText, &reasoning, &originJSON, &incomplete, &providerID, &modelID, &wakeTurn, &msgCreatedAt); err != nil {
			return nil, fmt.Errorf("scan message: %w", err)
		}

		var content types.ModelMessageContent
		_ = json.Unmarshal([]byte(contentJSON), &content)

		var toolCalls []types.ModelToolCall
		if toolCallsJSON.Valid && strings.TrimSpace(toolCallsJSON.String) != "" {
			_ = json.Unmarshal([]byte(toolCallsJSON.String), &toolCalls)
		}

		var artifacts []types.ToolArtifact
		if artifactsJSON.Valid && strings.TrimSpace(artifactsJSON.String) != "" {
			_ = json.Unmarshal([]byte(artifactsJSON.String), &artifacts)
		}

		m := types.ModelMessage{
			ID:          msgID,
			Role:        types.RoleType(roleStr),
			Content:     content,
			ToolCalls:   toolCalls,
			ToolCallID:  toolCallID.String,
			Artifacts:   artifacts,
			Synthetic:   synthetic != 0,
			DisplayText: displayText,
			Reasoning:   reasoning,
			Incomplete:  incomplete != 0,
			WakeTurn:    wakeTurn != 0,
			ProviderID:  providerID,
			ModelID:     modelID,
		}
		// 宽容读：解析失败按「本机用户输入」处理，宁可少一个来源标签，
		// 也不能让一条坏 JSON 把整条会话读不出来。
		if originJSON.Valid && strings.TrimSpace(originJSON.String) != "" {
			var origin types.MessageOrigin
			if err := json.Unmarshal([]byte(originJSON.String), &origin); err == nil && origin.Kind != "" {
				m.Origin = &origin
			}
		}
		if msgCreatedAt > 0 {
			m.CreatedAt = time.Unix(0, msgCreatedAt)
		}
		messages = append(messages, m)
	}
	sess.Messages = messages
	types.EnsureMessageIDs(sess.Messages, sess.ID)
	// 旧版技能展开消息没有 DisplayText：加载时按固定模板补回 `/name args`。
	BackfillDisplayText(sess.Messages)
	NormalizeCompaction(&sess)

	// 读取逐轮用量记录
	tuRows, err := s.db.Query(
		"SELECT record_json FROM turn_usages WHERE session_id = ? ORDER BY turn_index ASC",
		id,
	)
	if err == nil {
		defer tuRows.Close()
		var turnUsages []types.TurnUsageRecord
		for tuRows.Next() {
			var recJSON string
			if err := tuRows.Scan(&recJSON); err == nil {
				var rec types.TurnUsageRecord
				if err := json.Unmarshal([]byte(recJSON), &rec); err == nil {
					turnUsages = append(turnUsages, rec)
				}
			}
		}
		sess.TurnUsages = turnUsages
	}

	return &sess, nil
}

// ListSessions 列出主任务会话元数据（按置顶优先 + 更新时间倒序）。
//
// 默认**排除**辅助侧栏对话（task_type = selection_side_chat）：它们是父任务的
// 侧栏分支，只应出现在右侧面板 tab 里。侧栏、项目统计、未读角标、用量统计、
// 归档列表与会话搜索都走这个入口，因此过滤必须在这里做一次，而不是让十几处
// 消费方各写一遍条件（漏一处就会出现「辅助对话跑到任务列表里」）。
//
// 需要完整集合的内部路径用 ListSessionsIncludingSideChats。
// 毫秒级单 SQL 查询，完全不接触任何消息正文，保障极速渲染！
func (s *SqliteSessionStore) ListSessions() ([]SessionMeta, error) {
	return s.listSessions(listMainTasksOnly)
}

// ListSessionsIncludingSideChats 返回包含辅助侧栏对话在内的全部会话元数据。
func (s *SqliteSessionStore) ListSessionsIncludingSideChats() ([]SessionMeta, error) {
	return s.listSessions(listIncludingSideChats)
}

// listSessions 是 ListSessions 的共同实现。
func (s *SqliteSessionStore) listSessions(filter sessionListFilter) ([]SessionMeta, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	queryListSQL := `
	SELECT id, title, workspace_path, project_id, group_id, parent_session_id,
       pinned, unread, archived, message_count, created_at, updated_at,
       provider_id, model_id, reasoning_level, permission_mode, plan_enabled,
       task_type, project_root, worktree_root,
       subagent_id, subagent_type, parent_tool_call_id, subagent_status, origin
	FROM sessions
	ORDER BY pinned DESC, updated_at DESC;
	`
	rows, err := s.db.Query(queryListSQL)
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	defer rows.Close()

	var list []SessionMeta
	for rows.Next() {
		m, err := scanSessionMeta(rows)
		if err != nil {
			return nil, err
		}
		if filter == listMainTasksOnly && m.IsAuxiliary() {
			continue
		}
		list = append(list, m)
	}

	return list, nil
}

// sessionMetaScanner 是 rows 与 row 的最小公共扫描接口。
type sessionMetaScanner interface {
	Scan(dest ...any) error
}

// scanSessionMeta 从一行「列表查询」结果扫描出 SessionMeta。
//
// 抽成函数是为了让 ListSessions / ListSubagentSessions 共用同一份列顺序与
// 布尔转换：加一列时只需改这里，不会出现「列表有值、子会话查询为空白」。
func scanSessionMeta(row sessionMetaScanner) (SessionMeta, error) {
	var (
		m              SessionMeta
		pinnedInt      int
		unreadInt      int
		archivedInt    int
		planEnabledInt int
		createdAtNano  int64
		updatedAtNano  int64
	)
	if err := row.Scan(
		&m.ID,
		&m.Title,
		&m.WorkspacePath,
		&m.ProjectID,
		&m.GroupID,
		&m.ParentSessionID,
		&pinnedInt,
		&unreadInt,
		&archivedInt,
		&m.MessageCount,
		&createdAtNano,
		&updatedAtNano,
		&m.ProviderID,
		&m.ModelID,
		&m.ReasoningLevel,
		&m.PermissionMode,
		&planEnabledInt,
		&m.TaskType,
		&m.ProjectRoot,
		&m.WorktreeRoot,
		&m.SubagentID,
		&m.SubagentType,
		&m.ParentToolCallID,
		&m.SubagentStatus,
		&m.Origin,
	); err != nil {
		return SessionMeta{}, fmt.Errorf("scan session meta: %w", err)
	}
	m.Pinned = pinnedInt == 1
	m.Unread = unreadInt == 1
	m.Archived = archivedInt == 1
	m.CreatedAt = time.Unix(0, createdAtNano)
	m.UpdatedAt = time.Unix(0, updatedAtNano)
	if planEnabledInt >= 0 {
		val := planEnabledInt == 1
		m.PlanEnabled = &val
	}
	return m, nil
}

// sessionListFilter 控制 ListSessions 是否包含辅助侧栏对话。
// 主任务列表（侧栏、项目统计、未读、用量、归档、搜索）一律排除；
// 需要完整集合的内部路径显式要求包含。
type sessionListFilter int

const (
	listMainTasksOnly sessionListFilter = iota
	listIncludingSideChats
)

// RenameSession 单行更新会话标题
func (s *SqliteSessionStore) RenameSession(id, newTitle string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().UnixNano()
	res, err := s.db.Exec("UPDATE sessions SET title = ?, title_source = ?, updated_at = ? WHERE id = ?", newTitle, TitleSourceCustom, now, id)
	if err != nil {
		return err
	}
	rows, _ := res.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("session %q not found", id)
	}
	return nil
}

// UpdateGeneratedTitle 以单条 CAS UPDATE 写入模型生成的标题：
// 只有标题仍等于 expectedTitle、且 titleSource 允许自动命名时才会命中。
// 不触碰 messages / 用量，避免与执行中的轮次写会话互相覆盖。
func (s *SqliteSessionStore) UpdateGeneratedTitle(id, expectedTitle, newTitle string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().UnixNano()
	res, err := s.db.Exec(
		`UPDATE sessions SET title = ?, title_source = ?, updated_at = ?
		 WHERE id = ? AND title = ?
		   AND (title_source = '' OR title_source IN (?, ?, ?))`,
		newTitle, TitleSourceGenerated, now, id, expectedTitle,
		TitleSourceDefault, TitleSourceFirstInput, "",
	)
	if err != nil {
		return false, err
	}
	rows, _ := res.RowsAffected()
	return rows > 0, nil
}

// TogglePinSession 单行切换会话置顶状态
func (s *SqliteSessionStore) TogglePinSession(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var pinnedInt int
	err := s.db.QueryRow("SELECT pinned FROM sessions WHERE id = ?", id).Scan(&pinnedInt)
	if err != nil {
		return false, err
	}

	newPinned := 0
	if pinnedInt == 0 {
		newPinned = 1
	}

	now := time.Now().UnixNano()
	_, err = s.db.Exec("UPDATE sessions SET pinned = ?, organization_revision = organization_revision + 1, updated_at = ? WHERE id = ?", newPinned, now, id)
	if err != nil {
		return false, err
	}
	return newPinned == 1, nil
}

// SetSessionArchived 单行设置会话归档标记；归档时在同一事务内暂停绑定该会话的活动定时任务。
func (s *SqliteSessionStore) SetSessionArchived(id string, archived bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if err := updateSessionArchivedTx(tx, id, archived, true); err != nil {
		return err
	}
	return tx.Commit()
}

// updateSessionArchivedTx 在事务内更新归档状态；bumpRevision 为 true 时同时递增 organization_revision。
// 归档跃迁时暂停绑定该会话的活动定时任务（取消归档不自动恢复定时任务）。
func updateSessionArchivedTx(tx *sql.Tx, id string, archived bool, bumpRevision bool) error {
	archivedInt := 0
	if archived {
		archivedInt = 1
	}
	now := time.Now()
	nowNs := now.UnixNano()

	var wasArchived int
	if err := tx.QueryRow("SELECT archived FROM sessions WHERE id = ?", id).Scan(&wasArchived); err != nil {
		return err
	}
	transitionToArchived := archived && wasArchived == 0

	if bumpRevision {
		_, err := tx.Exec("UPDATE sessions SET archived = ?, organization_revision = organization_revision + 1, updated_at = ? WHERE id = ?", archivedInt, nowNs, id)
		if err != nil {
			return err
		}
	} else {
		_, err := tx.Exec("UPDATE sessions SET archived = ?, updated_at = ? WHERE id = ?", archivedInt, nowNs, id)
		if err != nil {
			return err
		}
	}

	if transitionToArchived && automationsHasArchiveColumns(tx) {
		if _, err := tx.Exec(
			`UPDATE automations
			 SET enabled = 0, status = 'paused', updated_at = ?, updated_at_ms = ?
			 WHERE (session_id = ? OR origin_session_id = ?) AND enabled = 1 AND status = 'active'`,
			now, now.UnixMilli(), id, id,
		); err != nil {
			return err
		}
	}
	return nil
}

// GetSessionOrganizationState 读取会话当前的置顶/归档状态与组织版本号。
func (s *SqliteSessionStore) GetSessionOrganizationState(id string) (pinned, archived bool, revision int64, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var pInt, aInt int
	err = s.db.QueryRow("SELECT pinned, archived, organization_revision FROM sessions WHERE id = ?", id).Scan(&pInt, &aInt, &revision)
	if err != nil {
		return false, false, 0, err
	}
	return pInt != 0, aInt != 0, revision, nil
}

// ApplySessionOrganizationAction 按显式目标值 + 期望源值 CAS 写入置顶/归档变更。
// expectBefore 非 nil 时校验当前列值等于 *expectBefore（用于撤销/重做）；
// 为 nil 时直接写目标值（用于用户新操作入栈）。
// 事务内列值校验保证：任何外部绕过撤销栈对该列的修改都会判为 ErrStaleSessionOrgRevision，
// 同时不会因本栈前序撤销写过新 revision 而误伤自己的连续撤销/重做。
func (s *SqliteSessionStore) ApplySessionOrganizationAction(id string, action SessionOrgAction, targetValue bool, expectBefore *bool) (int64, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = tx.Rollback() }()

	var pInt, aInt int
	var rev int64
	if err := tx.QueryRow("SELECT pinned, archived, organization_revision FROM sessions WHERE id = ?", id).Scan(&pInt, &aInt, &rev); err != nil {
		return 0, false, err
	}

	var current bool
	switch action {
	case SessionOrgPin:
		current = pInt != 0
	case SessionOrgArchive:
		current = aInt != 0
	default:
		return 0, false, errors.New("unsupported session organization action")
	}
	if expectBefore != nil && current != *expectBefore {
		return 0, false, ErrStaleSessionOrgRevision
	}
	if current == targetValue {
		return rev, false, nil
	}

	nowNs := time.Now().UnixNano()
	switch action {
	case SessionOrgPin:
		t := 0
		if targetValue {
			t = 1
		}
		if _, err := tx.Exec("UPDATE sessions SET pinned = ?, organization_revision = organization_revision + 1, updated_at = ? WHERE id = ?", t, nowNs, id); err != nil {
			return 0, false, err
		}
	case SessionOrgArchive:
		// 撤销归档时也走 updateSessionArchivedTx，但保留不自动恢复定时任务的语义。
		if err := updateSessionArchivedTx(tx, id, targetValue, true); err != nil {
			return 0, false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, false, err
	}
	return rev + 1, true, nil
}

// automationsHasArchiveColumns 报告同库 automations 表是否具备归档联动所需的全部列。
func automationsHasArchiveColumns(tx *sql.Tx) bool {
	required := map[string]bool{
		"session_id":        false,
		"origin_session_id": false,
		"status":            false,
		"enabled":           false,
		"updated_at":        false,
		"updated_at_ms":     false,
	}
	rows, err := tx.Query("SELECT name FROM pragma_table_info('automations')")
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err == nil {
			if _, ok := required[name]; ok {
				required[name] = true
			}
		}
	}
	for _, ok := range required {
		if !ok {
			return false
		}
	}
	return true
}

// SetSessionUnread 单行设置会话未读标记（微秒级完成，杜绝重新全量序列化大文件）
func (s *SqliteSessionStore) SetSessionUnread(id string, unread bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	unreadInt := 0
	if unread {
		unreadInt = 1
	}

	now := time.Now().UnixNano()
	_, err := s.db.Exec("UPDATE sessions SET unread = ?, updated_at = ? WHERE id = ?", unreadInt, now, id)
	return err
}

// UpdateSessionProjectAndGroup 单行更新项目归属与分组
func (s *SqliteSessionStore) UpdateSessionProjectAndGroup(id, projectID, groupID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().UnixNano()
	_, err := s.db.Exec("UPDATE sessions SET project_id = ?, group_id = ?, updated_at = ? WHERE id = ?", projectID, groupID, now, id)
	return err
}

// UpdateSessionWorkspacePath 单行更新工作目录（项目源文件夹变更后迁移会话）。
func (s *SqliteSessionStore) UpdateSessionWorkspacePath(id, workspacePath string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().UnixNano()
	_, err := s.db.Exec("UPDATE sessions SET workspace_path = ?, updated_at = ? WHERE id = ?", workspacePath, now, id)
	return err
}

// DeleteSession 删除会话（由 ON DELETE CASCADE 自动清理级联 messages 与 turn_usages）。
//
// 同时删除该会话派生的附属会话（子智能体与辅助侧栏对话）：它们本质上是
// 父任务的隐藏子记录，父会话没了就没有任何 UI 入口，留着只会积累孤儿。
// 语义与 JSON 实现一致（见 SessionStore.DeleteSession），用一条语句完成。
func (s *SqliteSessionStore) DeleteSession(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := s.db.Exec(
		"DELETE FROM sessions WHERE id = ? OR (task_type IN (?, ?) AND parent_session_id = ?)",
		id, SubagentTaskType, SideChatTaskType, id,
	); err != nil {
		return err
	}
	return nil
}

// ListSubagentSessions 列出某个父会话派生的子智能体子会话（按创建时间正序）。
//
// 直接按 (task_type, parent_session_id) 过滤后复用 listSessions 的扫描逻辑：
// 这样 meta 字段（含三个 subagent 字段）只有一处 Scan，加列时不会漏。
func (s *SqliteSessionStore) ListSubagentSessions(parentSessionID string) ([]SessionMeta, error) {
	if strings.TrimSpace(parentSessionID) == "" {
		return nil, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	querySQL := `
	SELECT id, title, workspace_path, project_id, group_id, parent_session_id,
       pinned, unread, archived, message_count, created_at, updated_at,
       provider_id, model_id, reasoning_level, permission_mode, plan_enabled,
       task_type, project_root, worktree_root,
       subagent_id, subagent_type, parent_tool_call_id, subagent_status, origin
	FROM sessions
	WHERE task_type = ? AND parent_session_id = ?
	ORDER BY created_at ASC;
	`
	rows, err := s.db.Query(querySQL, SubagentTaskType, parentSessionID)
	if err != nil {
		return nil, fmt.Errorf("list subagent sessions: %w", err)
	}
	defer rows.Close()

	var list []SessionMeta
	for rows.Next() {
		m, err := scanSessionMeta(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list subagent sessions: %w", err)
	}
	return list, nil
}

// RecordTurnUsage 追加一轮用量并同步更新会话级总用量
func (s *SqliteSessionStore) RecordTurnUsage(sessionID string, rec types.TurnUsageRecord) error {
	if sessionID == "" {
		return fmt.Errorf("record turn usage: empty session id")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var (
		curIndex  int
		usageJSON sql.NullString
	)
	err = tx.QueryRow("SELECT COALESCE(MAX(turn_index), -1) + 1 FROM turn_usages WHERE session_id = ?", sessionID).Scan(&curIndex)
	if err != nil {
		return err
	}

	recBytes, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("marshal turn usage: %w", err)
	}

	now := time.Now().UnixNano()
	_, err = tx.Exec(
		"INSERT INTO turn_usages (session_id, turn_index, record_json, created_at) VALUES (?, ?, ?, ?)",
		sessionID, curIndex, string(recBytes), now,
	)
	if err != nil {
		return fmt.Errorf("insert turn usage: %w", err)
	}

	// 累加会话级 Usage
	if usage := rec.Totals(); !usage.IsZero() {
		err = tx.QueryRow("SELECT usage_json FROM sessions WHERE id = ?", sessionID).Scan(&usageJSON)
		if err == nil {
			var sessUsage types.TokenUsage
			if usageJSON.Valid && strings.TrimSpace(usageJSON.String) != "" {
				_ = json.Unmarshal([]byte(usageJSON.String), &sessUsage)
			}
			sessUsage.Add(usage)
			updatedBytes, _ := json.Marshal(sessUsage)
			_, _ = tx.Exec("UPDATE sessions SET usage_json = ?, updated_at = ? WHERE id = ?", string(updatedBytes), now, sessionID)
		}
	}

	return tx.Commit()
}

// TruncateTurnUsages 删除 turn_index >= keep 的逐轮用量。
//
// 消息被 TruncateAt 截断时必须同步调用：残留的 error/cancelled 记录
// 会在 hydrate 时被当成孤儿失败轮补回对话（用户反馈的「编辑重发后
// 旧失败卡还在」）。
func (s *SqliteSessionStore) TruncateTurnUsages(sessionID string, keep int) error {
	if sessionID == "" {
		return nil
	}
	if keep < 0 {
		keep = 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := s.db.Exec(
		`DELETE FROM turn_usages WHERE session_id = ? AND turn_index >= ?`,
		sessionID, keep,
	); err != nil {
		return fmt.Errorf("truncate turn usages: %w", err)
	}
	return nil
}

// ForkSideChatSession 从父会话最近稳定边界分叉出辅助侧栏对话。
//
// 与 ForkSession 的差别：边界由自己计算（父会话可能在流式生成中被触发），
// 子会话 TaskType = SideChatTaskType、记录 ForkBoundaryCount，且不继承用量明细
// （辅助对话只是参考父历史，不续跑父任务，把父任务的 token 记到子会话会失真）。
func (s *SqliteSessionStore) ForkSideChatSession(parentID string) (*Session, error) {
	src, err := s.LoadSession(parentID)
	if err != nil {
		return nil, err
	}
	boundary := StableForkBoundary(src.Messages)
	if boundary <= 0 {
		return nil, fmt.Errorf("cannot fork side chat from session %q: no stable boundary (parent may be mid-turn)", parentID)
	}
	cloned, err := cloneMessages(src.Messages[:boundary])
	if err != nil {
		return nil, err
	}

	now := time.Now()
	branchID := fmt.Sprintf("sess_%d", now.UnixNano())
	// 消息 ID 必须重分配：messages.id 是全局主键，沿用源会话的 ID 会插入失败。
	for i := range cloned {
		cloned[i].ID = fmt.Sprintf("%s_m%d", branchID, i)
	}

	branch := &Session{
		ID:                branchID,
		Title:             "辅助对话",
		TitleSource:       TitleSourceCustom,
		WorkspacePath:     src.WorkspacePath,
		ProjectID:         src.ProjectID,
		GroupID:           src.GroupID,
		ParentSessionID:   src.ID,
		TaskType:          SideChatTaskType,
		ForkBoundaryCount: boundary,
		CreatedAt:         now,
		UpdatedAt:         now,
		Messages:          cloned,
		ProviderID:        src.ProviderID,
		ModelID:           src.ModelID,
		ReasoningLevel:    src.ReasoningLevel,
		PermissionMode:    src.PermissionMode,
		PlanEnabled:       src.PlanEnabled,
		// 与 ForkSession 同一口径：辅助对话也继承项目身份与 worktree 标识，
		// 否则从 worktree 任务开侧栏对话会落到一份空白记忆库。
		ProjectRoot:      src.ProjectRoot,
		WorktreeRoot:     src.WorktreeRoot,
		KnowledgeBaseIDs: append([]string(nil), src.KnowledgeBaseIDs...),
	}
	// 继承前缀可能与父会话的压缩边界不一致：按「无压缩」重建，
	// 让模型看到完整继承内容（辅助对话只参考，不续跑父任务）。
	InvalidateCompaction(branch)
	if err := s.SaveSession(branch); err != nil {
		return nil, err
	}
	return branch, nil
}

// ForkSession 在 SQLite 事务中完成分支创建
func (s *SqliteSessionStore) ForkSession(sourceID string, throughMessage int, title string) (*Session, error) {
	return s.ForkSessionWithPlacement(sourceID, throughMessage, title, ForkPlacement{})
}

// ForkSessionWithPlacement 在 SQLite 事务中完成分支创建，并允许覆盖放置信息
// （「在新 worktree 中分叉」）。placement 为零值时与 ForkSession 完全一致。
func (s *SqliteSessionStore) ForkSessionWithPlacement(sourceID string, throughMessage int, title string, placement ForkPlacement) (*Session, error) {
	src, err := s.LoadSession(sourceID)
	if err != nil {
		return nil, err
	}
	if throughMessage < 0 || throughMessage >= len(src.Messages) {
		return nil, fmt.Errorf("fork boundary %d out of range for session %q (%d messages)", throughMessage, sourceID, len(src.Messages))
	}

	prefix := src.Messages[:throughMessage+1]
	if !forkPrefixComplete(prefix) {
		return nil, fmt.Errorf("cannot fork session %q at message %d: tool calls are still pending", sourceID, throughMessage)
	}

	cloned, err := cloneMessages(prefix)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	title = strings.TrimSpace(title)
	if title == "" {
		base := strings.TrimSpace(src.Title)
		if base == "" {
			base = "未命名任务"
		}
		title = "分支 · " + base
	}

	branch := &Session{
		ID:              fmt.Sprintf("sess_%d", now.UnixNano()),
		Title:           title,
		TitleSource:     TitleSourceCustom,
		WorkspacePath:   src.WorkspacePath,
		ProjectID:       src.ProjectID,
		GroupID:         src.GroupID,
		ParentSessionID: src.ID,
		CreatedAt:       now,
		UpdatedAt:       now,
		Messages:        cloned,
		TurnUsages:      forkTurnUsages(prefix, src.TurnUsages),
		ProviderID:      src.ProviderID,
		ModelID:         src.ModelID,
		ReasoningLevel:  src.ReasoningLevel,
		PermissionMode:  src.PermissionMode,
		PlanEnabled:     src.PlanEnabled,
		// 分支继承父会话的放置信息（对齐原版 buildForkedSessionInput 默认分支）：
		// ProjectRoot 是项目身份（记忆库/项目设置/技能/hooks/MCP 作用域），
		// WorktreeRoot 是 worktree 标识（侧栏图标、导航、删除占用检查）。
		// 漏掉 ProjectRoot 会让内核按 WorkspacePath（worktree 目录）推导项目身份，
		// 记忆库 hash 与父会话不同，分支会话看到一份空白记忆。
		ProjectRoot:      src.ProjectRoot,
		WorktreeRoot:     src.WorktreeRoot,
		KnowledgeBaseIDs: append([]string(nil), src.KnowledgeBaseIDs...),
		// WorktreeLog 故意不继承：它是「创建那一刻」的 git 输出，属于父会话的创建事件；
		// 原版默认 fork 不产生新的 worktree_creation 卡片，分支卡片正文由路径合成。
	}
	// 「在新 worktree 中分叉」：调用方给出的放置信息覆盖继承值。
	ApplyForkPlacement(branch, placement)
	// 分支是独立会话：消息 ID 必须重新分配，否则 SQLite 的 messages.id 主键
	// 会与源会话冲突（插入直接失败）。
	for i := range branch.Messages {
		branch.Messages[i].ID = fmt.Sprintf("%s_m%d", branch.ID, i)
	}
	InvalidateCompaction(branch)

	if err := s.SaveSession(branch); err != nil {
		return nil, err
	}
	if len(branch.TurnUsages) > 0 {
		if err := s.replaceTurnUsages(branch.ID, branch.TurnUsages); err != nil {
			return nil, err
		}
	}
	return branch, nil
}

// replaceTurnUsages 整体写入或替换指定会话的逐轮用量明细（不修改 sessions.usage_json）。
// 用于分支创建与 JSON 迁移等直接携带 TurnUsages 切片的持久化路径。
func (s *SqliteSessionStore) replaceTurnUsages(sessionID string, usages []types.TurnUsageRecord) error {
	if sessionID == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec("DELETE FROM turn_usages WHERE session_id = ?", sessionID); err != nil {
		return err
	}
	stmt, err := tx.Prepare("INSERT INTO turn_usages (session_id, turn_index, record_json, created_at) VALUES (?, ?, ?, ?)")
	if err != nil {
		return err
	}
	defer stmt.Close()

	fallbackNow := time.Now().UnixNano()
	for i, rec := range usages {
		recBytes, err := json.Marshal(rec)
		if err != nil {
			return fmt.Errorf("marshal turn usage %d: %w", i, err)
		}
		ts := fallbackNow
		if !rec.CompletedAt.IsZero() {
			ts = rec.CompletedAt.UnixNano()
		} else if !rec.StartedAt.IsZero() {
			ts = rec.StartedAt.UnixNano()
		}
		if _, err := stmt.Exec(sessionID, i, string(recBytes), ts); err != nil {
			return fmt.Errorf("insert turn usage %d: %w", i, err)
		}
	}
	return tx.Commit()
}

// splitKnowledgeBaseIDs 解析逗号分隔的知识库 ID。
func splitKnowledgeBaseIDs(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
