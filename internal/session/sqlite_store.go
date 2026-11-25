package session

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // 纯 Go SQLite 驱动，无 CGO，跨平台一致

	"zcode-go/internal/core/types"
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

	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)", filepath.ToSlash(dbPath))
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
			plan_enabled INTEGER NOT NULL DEFAULT -1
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
		id, title, workspace_path, project_id, group_id, parent_session_id,
		pinned, unread, archived, message_count, created_at, updated_at,
		usage_json, last_breakdown_json, active_context_json, compact_boundary_json,
		provider_id, model_id, reasoning_level, permission_mode, plan_enabled
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(id) DO UPDATE SET
		title = excluded.title,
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
		plan_enabled = excluded.plan_enabled;
	`
	_, err = tx.Exec(
		upsertSessionSQL,
		sess.ID,
		sess.Title,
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
		id, session_id, sequence_number, role, content_json, tool_calls_json, tool_call_id, created_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?);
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

		var createdAtNano int64
		if !m.CreatedAt.IsZero() {
			createdAtNano = m.CreatedAt.UnixNano()
		}

		_, err = msgStmt.Exec(
			msgID,
			sess.ID,
			i,
			string(m.Role),
			string(contentBytes),
			toolCallsJSON,
			toolCallID,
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
	SELECT id, title, workspace_path, project_id, group_id, parent_session_id,
	       pinned, unread, archived, created_at, updated_at, usage_json, last_breakdown_json,
	       active_context_json, compact_boundary_json,
	       provider_id, model_id, reasoning_level, permission_mode, plan_enabled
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
	)

	err := row.Scan(
		&sess.ID,
		&sess.Title,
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
	)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("session %q not found", id)
		}
		return nil, fmt.Errorf("load session %q: %w", id, err)
	}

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
		"SELECT id, role, content_json, tool_calls_json, tool_call_id, created_at FROM messages WHERE session_id = ? ORDER BY sequence_number ASC",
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
			msgCreatedAt  int64
		)
		if err := msgRows.Scan(&msgID, &roleStr, &contentJSON, &toolCallsJSON, &toolCallID, &msgCreatedAt); err != nil {
			return nil, fmt.Errorf("scan message: %w", err)
		}

		var content types.ModelMessageContent
		_ = json.Unmarshal([]byte(contentJSON), &content)

		var toolCalls []types.ModelToolCall
		if toolCallsJSON.Valid && strings.TrimSpace(toolCallsJSON.String) != "" {
			_ = json.Unmarshal([]byte(toolCallsJSON.String), &toolCalls)
		}

		m := types.ModelMessage{
			ID:         msgID,
			Role:       types.RoleType(roleStr),
			Content:    content,
			ToolCalls:  toolCalls,
			ToolCallID: toolCallID.String,
		}
		if msgCreatedAt > 0 {
			m.CreatedAt = time.Unix(0, msgCreatedAt)
		}
		messages = append(messages, m)
	}
	sess.Messages = messages
	types.EnsureMessageIDs(sess.Messages, sess.ID)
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

// ListSessions 列出所有会话元数据（按置顶优先 + 更新时间倒序）。
// 毫秒级单 SQL 查询，完全不接触任何消息正文，保障极速渲染！
func (s *SqliteSessionStore) ListSessions() ([]SessionMeta, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	queryListSQL := `
	SELECT id, title, workspace_path, project_id, group_id, parent_session_id,
	       pinned, unread, archived, message_count, updated_at,
	       provider_id, model_id, reasoning_level, permission_mode, plan_enabled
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
		var (
			m              SessionMeta
			pinnedInt      int
			unreadInt      int
			archivedInt    int
			planEnabledInt int
			updatedAtNano  int64
		)
		err := rows.Scan(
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
			&updatedAtNano,
			&m.ProviderID,
			&m.ModelID,
			&m.ReasoningLevel,
			&m.PermissionMode,
			&planEnabledInt,
		)
		if err != nil {
			return nil, fmt.Errorf("scan session meta: %w", err)
		}
		m.Pinned = pinnedInt == 1
		m.Unread = unreadInt == 1
		m.Archived = archivedInt == 1
		m.UpdatedAt = time.Unix(0, updatedAtNano)
		if planEnabledInt >= 0 {
			val := planEnabledInt == 1
			m.PlanEnabled = &val
		}
		list = append(list, m)
	}

	return list, nil
}

// RenameSession 单行更新会话标题
func (s *SqliteSessionStore) RenameSession(id, newTitle string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().UnixNano()
	res, err := s.db.Exec("UPDATE sessions SET title = ?, updated_at = ? WHERE id = ?", newTitle, now, id)
	if err != nil {
		return err
	}
	rows, _ := res.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("session %q not found", id)
	}
	return nil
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
	_, err = s.db.Exec("UPDATE sessions SET pinned = ?, updated_at = ? WHERE id = ?", newPinned, now, id)
	if err != nil {
		return false, err
	}
	return newPinned == 1, nil
}

// SetSessionArchived 单行设置会话归档标记
func (s *SqliteSessionStore) SetSessionArchived(id string, archived bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	archivedInt := 0
	if archived {
		archivedInt = 1
	}

	now := time.Now().UnixNano()
	_, err := s.db.Exec("UPDATE sessions SET archived = ?, updated_at = ? WHERE id = ?", archivedInt, now, id)
	return err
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

// DeleteSession 删除会话（由 ON DELETE CASCADE 自动清理级联 messages 与 turn_usages）
func (s *SqliteSessionStore) DeleteSession(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, err := s.db.Exec("DELETE FROM sessions WHERE id = ?", id)
	return err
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

// ForkSession 在 SQLite 事务中完成分支创建
func (s *SqliteSessionStore) ForkSession(sourceID string, throughMessage int, title string) (*Session, error) {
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
	}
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
