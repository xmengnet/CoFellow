// Package buddy 实现伙伴（Buddy / 主助手）领域：Profile、Home 文件、
// canonical 会话绑定、生命周期与跨会话工具面。
//
// 设计立场（对齐 Cindy V2，见 docs/status/buddy-assistant-spec.md）：
// 伙伴不是一套新的轮次引擎，而是「一个普通项目 + 一条普通会话 + 一份身份」，
// 所有执行仍走 internal/agent/service 的 Submit / Interrupt / Snapshot。
package buddy

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"liyp.cc/cofellow/internal/sqliteutil"
)

// ErrNotFound 表示伙伴 Profile 或关联记录不存在。
var ErrNotFound = errors.New("buddy: not found")

// Status 是伙伴的生命周期状态。
type Status string

const (
	StatusActive   Status = "active"
	StatusPaused   Status = "paused"
	StatusArchived Status = "archived"
)

// Valid 报告状态是否是已知取值。
func (s Status) Valid() bool {
	switch s {
	case StatusActive, StatusPaused, StatusArchived:
		return true
	}
	return false
}

// LinkRole 是伙伴与 Session 的关联角色。
//
// 权威关系在 buddy_session_links：canonical 是伙伴的主时间线，
// delegation 是伙伴开出去的普通任务。
type LinkRole string

const (
	RoleCanonical  LinkRole = "canonical"
	RoleDelegation LinkRole = "delegation"
	// RoleHistory 是「曾经是 canonical、后来被重建替换」的历史关联。
	// 归档 canonical 时把 role 降为 history：partial unique index 只允许
	// 每个伙伴一条 canonical，直接保留 role 会挡住重建。
	RoleHistory LinkRole = "history"
)

// Profile 是伙伴的身份记录（buddy_profiles 一行）。
type Profile struct {
	ID                 string     `json:"id"`
	DisplayName        string     `json:"displayName"`
	Description        string     `json:"description"`
	Avatar             string     `json:"avatar"`
	Status             Status     `json:"status"`
	HiddenAt           *time.Time `json:"hiddenAt,omitempty"`
	PinnedAt           *time.Time `json:"pinnedAt,omitempty"`
	Version            int        `json:"version"`
	CanonicalSessionID string     `json:"canonicalSessionId,omitempty"`
	CreatedAt          time.Time  `json:"createdAt"`
	UpdatedAt          time.Time  `json:"updatedAt"`
}

// Link 是伙伴与 Session 的关联（buddy_session_links 一行）。
type Link struct {
	ID             string     `json:"id"`
	BuddyID        string     `json:"buddyId"`
	SessionID      string     `json:"sessionId"`
	Role           LinkRole   `json:"role"`
	ProfileVersion int        `json:"profileVersion"`
	CreatedAt      time.Time  `json:"createdAt"`
	ArchivedAt     *time.Time `json:"archivedAt,omitempty"`
}

// Store 是伙伴表的 SQLite 实现，与会话/自动化共用同一个 db.sqlite。
//
// 迁移只加不删；表结构见 docs/status/buddy-assistant-spec.md §4.2。
type Store struct {
	mu     sync.Mutex
	db     *sql.DB
	dbPath string
}

// OpenStore 打开（必要时创建）伙伴表。
func OpenStore(dbPath string) (*Store, error) {
	if dbPath == "" {
		return nil, fmt.Errorf("buddy store: empty db path")
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0755); err != nil {
		return nil, fmt.Errorf("buddy store: create dir: %w", err)
	}
	db, err := sql.Open("sqlite", sqliteutil.DSN(dbPath))
	if err != nil {
		return nil, fmt.Errorf("buddy store: open sqlite: %w", err)
	}
	// 单连接：同进程内避免连接竞争锁，跨进程由 WAL + busy_timeout 串行化。
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	s := &Store{db: db, dbPath: dbPath}
	if err := s.initSchema(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close 关闭底层连接。
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	err := s.db.Close()
	s.db = nil
	return err
}

// DBPath 返回数据库文件路径。
func (s *Store) DBPath() string {
	if s == nil {
		return ""
	}
	return s.dbPath
}

func (s *Store) initSchema() error {
	const schema = `
CREATE TABLE IF NOT EXISTS buddy_profiles (
  id                   TEXT PRIMARY KEY,
  display_name         TEXT NOT NULL,
  description          TEXT NOT NULL DEFAULT '',
  avatar               TEXT NOT NULL DEFAULT '🤖',
  status               TEXT NOT NULL DEFAULT 'active',
  hidden_at            INTEGER,
  pinned_at            INTEGER,
  current_version      INTEGER NOT NULL DEFAULT 1,
  canonical_session_id TEXT NOT NULL DEFAULT '',
  created_at           INTEGER NOT NULL,
  updated_at           INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS buddy_session_links (
  id              TEXT PRIMARY KEY,
  buddy_id        TEXT NOT NULL,
  session_id      TEXT NOT NULL,
  role            TEXT NOT NULL,
  profile_version INTEGER NOT NULL DEFAULT 1,
  created_at      INTEGER NOT NULL,
  archived_at     INTEGER
);

CREATE UNIQUE INDEX IF NOT EXISTS uniq_buddy_session_links_session
  ON buddy_session_links(session_id);
CREATE UNIQUE INDEX IF NOT EXISTS uniq_buddy_session_links_canonical
  ON buddy_session_links(buddy_id) WHERE role = 'canonical';
CREATE INDEX IF NOT EXISTS idx_buddy_session_links_buddy_role
  ON buddy_session_links(buddy_id, role);

-- 伙伴模块自己的元数据（默认伙伴是否已播种等）。
CREATE TABLE IF NOT EXISTS buddy_meta (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

-- 委派任务的最近一次运行进度（落盘事实；运行态/等待确认等实时信号仍只在内存）。
CREATE TABLE IF NOT EXISTS buddy_task_runs (
  task_session_id TEXT PRIMARY KEY,
  buddy_id        TEXT NOT NULL,
  title           TEXT NOT NULL DEFAULT '',
  status          TEXT NOT NULL DEFAULT '',
  step            INTEGER NOT NULL DEFAULT 0,
  activity        TEXT NOT NULL DEFAULT '',
  activity_code   INTEGER NOT NULL DEFAULT 0,
  started_at      INTEGER,
  finished_at     INTEGER,
  error           TEXT NOT NULL DEFAULT '',
  updated_at      INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_buddy_task_runs_buddy
  ON buddy_task_runs(buddy_id, updated_at DESC);
`
	if _, err := s.db.Exec(schema); err != nil {
		return fmt.Errorf("buddy store: init schema: %w", err)
	}
	return nil
}

// Meta 读取一条伙伴模块元数据；不存在时 ok=false。
func (s *Store) Meta(ctx context.Context, key string) (string, bool, error) {
	if s == nil || s.db == nil || key == "" {
		return "", false, nil
	}
	var value string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM buddy_meta WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("buddy store: read meta %q: %w", key, err)
	}
	return value, true, nil
}

// SetMeta 写入一条伙伴模块元数据（覆盖）。
func (s *Store) SetMeta(ctx context.Context, key, value string) error {
	if s == nil || s.db == nil || key == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO buddy_meta (key, value) VALUES (?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	if err != nil {
		return fmt.Errorf("buddy store: write meta %q: %w", key, err)
	}
	return nil
}

func nano(t time.Time) int64 {
	if t.IsZero() {
		return time.Now().UnixNano()
	}
	return t.UnixNano()
}

func nanoPtr(t *time.Time) sql.NullInt64 {
	if t == nil || t.IsZero() {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: t.UnixNano(), Valid: true}
}

func timeFromNano(v int64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.Unix(0, v)
}

func timePtrFromNano(v sql.NullInt64) *time.Time {
	if !v.Valid || v.Int64 == 0 {
		return nil
	}
	t := time.Unix(0, v.Int64)
	return &t
}

// CreateProfile 插入一条伙伴记录。ID 由调用方生成。
func (s *Store) CreateProfile(ctx context.Context, p *Profile) error {
	if p == nil || p.ID == "" || p.DisplayName == "" {
		return fmt.Errorf("buddy store: profile id and display name are required")
	}
	if p.Status == "" {
		p.Status = StatusActive
	}
	if p.Avatar == "" {
		p.Avatar = "🤖"
	}
	if p.Version <= 0 {
		p.Version = 1
	}
	now := time.Now()
	if p.CreatedAt.IsZero() {
		p.CreatedAt = now
	}
	p.UpdatedAt = now

	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `INSERT INTO buddy_profiles
		(id, display_name, description, avatar, status, hidden_at, pinned_at,
		 current_version, canonical_session_id, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.DisplayName, p.Description, p.Avatar, string(p.Status),
		nanoPtr(p.HiddenAt), nanoPtr(p.PinnedAt), p.Version, p.CanonicalSessionID,
		nano(p.CreatedAt), nano(p.UpdatedAt))
	if err != nil {
		return fmt.Errorf("buddy store: create profile: %w", err)
	}
	return nil
}

const profileColumns = `id, display_name, description, avatar, status, hidden_at, pinned_at,
	current_version, canonical_session_id, created_at, updated_at`

func scanProfile(scanner interface{ Scan(...any) error }) (*Profile, error) {
	var (
		p              Profile
		status         string
		hidden, pinned sql.NullInt64
		created, upd   int64
	)
	if err := scanner.Scan(&p.ID, &p.DisplayName, &p.Description, &p.Avatar, &status,
		&hidden, &pinned, &p.Version, &p.CanonicalSessionID, &created, &upd); err != nil {
		return nil, err
	}
	p.Status = Status(status)
	p.HiddenAt = timePtrFromNano(hidden)
	p.PinnedAt = timePtrFromNano(pinned)
	p.CreatedAt = timeFromNano(created)
	p.UpdatedAt = timeFromNano(upd)
	return &p, nil
}

// GetProfile 读取一个伙伴。
func (s *Store) GetProfile(ctx context.Context, id string) (*Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row := s.db.QueryRowContext(ctx, `SELECT `+profileColumns+` FROM buddy_profiles WHERE id = ?`, id)
	p, err := scanProfile(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("buddy store: get profile: %w", err)
	}
	return p, nil
}

// ListProfiles 列出全部伙伴（置顶在前，最近更新在前）。
func (s *Store) ListProfiles(ctx context.Context) ([]*Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.QueryContext(ctx, `SELECT `+profileColumns+` FROM buddy_profiles
		ORDER BY (pinned_at IS NULL), pinned_at DESC, updated_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("buddy store: list profiles: %w", err)
	}
	defer rows.Close()

	var out []*Profile
	for rows.Next() {
		p, err := scanProfile(rows)
		if err != nil {
			return nil, fmt.Errorf("buddy store: scan profile: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// UpdateProfile 保存可变字段（显示名、简介、头像、状态、置顶/隐藏、版本、镜像）。
func (s *Store) UpdateProfile(ctx context.Context, p *Profile) error {
	if p == nil || p.ID == "" {
		return fmt.Errorf("buddy store: profile id is required")
	}
	p.UpdatedAt = time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.ExecContext(ctx, `UPDATE buddy_profiles SET
		display_name = ?, description = ?, avatar = ?, status = ?,
		hidden_at = ?, pinned_at = ?, current_version = ?, canonical_session_id = ?, updated_at = ?
		WHERE id = ?`,
		p.DisplayName, p.Description, p.Avatar, string(p.Status),
		nanoPtr(p.HiddenAt), nanoPtr(p.PinnedAt), p.Version, p.CanonicalSessionID,
		nano(p.UpdatedAt), p.ID)
	if err != nil {
		return fmt.Errorf("buddy store: update profile: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteProfile 删除伙伴记录及其全部关联（调用方负责先停任务）。
func (s *Store) DeleteProfile(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("buddy store: begin delete: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM buddy_session_links WHERE buddy_id = ?`, id); err != nil {
		return fmt.Errorf("buddy store: delete links: %w", err)
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM buddy_profiles WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("buddy store: delete profile: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

// LinkSession 建立伙伴与 Session 的关联。
func (s *Store) LinkSession(ctx context.Context, l *Link) error {
	if l == nil || l.BuddyID == "" || l.SessionID == "" {
		return fmt.Errorf("buddy store: link needs buddy and session ids")
	}
	if l.ID == "" {
		l.ID = fmt.Sprintf("blink_%d", time.Now().UnixNano())
	}
	if l.Role == "" {
		l.Role = RoleDelegation
	}
	if l.CreatedAt.IsZero() {
		l.CreatedAt = time.Now()
	}
	if l.ProfileVersion <= 0 {
		l.ProfileVersion = 1
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `INSERT INTO buddy_session_links
		(id, buddy_id, session_id, role, profile_version, created_at, archived_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		l.ID, l.BuddyID, l.SessionID, string(l.Role), l.ProfileVersion,
		nano(l.CreatedAt), nanoPtr(l.ArchivedAt))
	if err != nil {
		return fmt.Errorf("buddy store: link session: %w", err)
	}
	return nil
}

const linkColumns = `id, buddy_id, session_id, role, profile_version, created_at, archived_at`

func scanLink(scanner interface{ Scan(...any) error }) (*Link, error) {
	var (
		l        Link
		role     string
		created  int64
		archived sql.NullInt64
	)
	if err := scanner.Scan(&l.ID, &l.BuddyID, &l.SessionID, &role, &l.ProfileVersion, &created, &archived); err != nil {
		return nil, err
	}
	l.Role = LinkRole(role)
	l.CreatedAt = timeFromNano(created)
	l.ArchivedAt = timePtrFromNano(archived)
	return &l, nil
}

// CanonicalLink 返回伙伴当前有效的主会话关联。
func (s *Store) CanonicalLink(ctx context.Context, buddyID string) (*Link, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row := s.db.QueryRowContext(ctx, `SELECT `+linkColumns+` FROM buddy_session_links
		WHERE buddy_id = ? AND role = 'canonical' AND archived_at IS NULL`, buddyID)
	l, err := scanLink(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("buddy store: canonical link: %w", err)
	}
	return l, nil
}

// IsCanonicalSession 报告某个会话当前是否是某个伙伴的主会话。
//
// 调度器需要它来区分「助手控制面」与「普通任务」：助手主会话不能被后台
// 定时任务当作执行现场复用。
func (s *Store) IsCanonicalSession(ctx context.Context, sessionID string) (bool, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return false, nil
	}
	var one int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM buddy_session_links
		WHERE session_id = ? AND role = 'canonical' AND archived_at IS NULL LIMIT 1`, sessionID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("buddy store: canonical session: %w", err)
	}
	return true, nil
}

// Links 返回伙伴指定角色的有效关联。
func (s *Store) Links(ctx context.Context, buddyID string, role LinkRole) ([]*Link, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.QueryContext(ctx, `SELECT `+linkColumns+` FROM buddy_session_links
		WHERE buddy_id = ? AND role = ? AND archived_at IS NULL
		ORDER BY created_at ASC`, buddyID, string(role))
	if err != nil {
		return nil, fmt.Errorf("buddy store: links: %w", err)
	}
	defer rows.Close()

	var out []*Link
	for rows.Next() {
		l, err := scanLink(rows)
		if err != nil {
			return nil, fmt.Errorf("buddy store: scan link: %w", err)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// LinkForSession 反查某个 Session 的伙伴关联。
func (s *Store) LinkForSession(ctx context.Context, sessionID string) (*Link, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		// 关闭后的迟到调用（后台调度 goroutine）只能当作「没有关联」，
		// 不能对 nil *sql.DB 调 QueryRowContext 直接 panic。
		return nil, ErrNotFound
	}
	row := s.db.QueryRowContext(ctx, `SELECT `+linkColumns+` FROM buddy_session_links
		WHERE session_id = ? AND archived_at IS NULL`, sessionID)
	l, err := scanLink(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("buddy store: link for session: %w", err)
	}
	return l, nil
}

// ArchiveLink 结束一条关联（Session 本身不受影响）。
//
// canonical 归档时降级为 history：partial unique index 只允许每个伙伴一条
// role='canonical'，保留原 role 会让重建被唯一约束挡住。
func (s *Store) ArchiveLink(ctx context.Context, sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `UPDATE buddy_session_links SET
		archived_at = ?,
		role = CASE WHEN role = 'canonical' THEN 'history' ELSE role END
		WHERE session_id = ? AND archived_at IS NULL`, time.Now().UnixNano(), sessionID)
	if err != nil {
		return fmt.Errorf("buddy store: archive link: %w", err)
	}
	return nil
}

// SetCanonicalMirror 同步 buddy_profiles.canonical_session_id。
func (s *Store) SetCanonicalMirror(ctx context.Context, buddyID, sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `UPDATE buddy_profiles SET canonical_session_id = ?, updated_at = ?
		WHERE id = ?`, sessionID, time.Now().UnixNano(), buddyID)
	if err != nil {
		return fmt.Errorf("buddy store: canonical mirror: %w", err)
	}
	return nil
}

// TaskOwners 返回所有有效 delegation 关联的 sessionID → 伙伴显示名。
//
// 一次性查全量而不是按行反查：侧栏每帧都要给任务行画来源标记，
// 逐行查库会把渲染变成 N 次查询。
func (s *Store) TaskOwners(ctx context.Context) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.QueryContext(ctx, `SELECT l.session_id, p.display_name
		FROM buddy_session_links l
		JOIN buddy_profiles p ON p.id = l.buddy_id
		WHERE l.role = 'delegation' AND l.archived_at IS NULL`)
	if err != nil {
		return nil, fmt.Errorf("buddy store: task owners: %w", err)
	}
	defer rows.Close()

	out := map[string]string{}
	for rows.Next() {
		var sessionID, name string
		if err := rows.Scan(&sessionID, &name); err != nil {
			return nil, fmt.Errorf("buddy store: scan task owner: %w", err)
		}
		out[sessionID] = name
	}
	return out, rows.Err()
}
