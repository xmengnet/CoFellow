package session

// idempotency.go：提交幂等表（submission_idempotency）。
//
// 存在的理由：Agent 服务层的去重 map 只在进程内有效，且轮次收尾即删。
// IM（Telegram / 飞书）的平台重投可能落在进程重启之后——同一 message id
// 再投一次就会重复起跑一轮。这张表把「平台 key → 提交」落盘到 db.sqlite，
// 跨重启生效，保留窗口见 IdempotencyTTL。
//
// 只由 *SqliteSessionStore 实现：JSON 文件存储没有并发安全的表结构，
// 服务层用可选接口（agent/service.IdempotencyStore）探测，缺失时退化为
// 进程内去重，本地 UI 不受影响。

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// IdempotencyTTL 是幂等记录的保留窗口。
//
// IM 平台的同一条消息重投通常在分钟级内；7 天足够宽裕，也让误重投
// 不会在很久以后被吞掉。行很小（几十字节），无需更精细的淘汰策略。
const IdempotencyTTL = 7 * 24 * time.Hour

// IdempotencyRecord 是一条「平台消息 → 提交」映射。
type IdempotencyRecord struct {
	SessionID    string
	Key          string
	SubmissionID string
	// TurnID 在提交真正起跑后由 SetIdempotentTurn 补写；空值表示已准入但未起跑
	// （排队中被取消，或进程在起跑前崩掉）。
	TurnID    string
	CreatedAt time.Time
}

// LookupIdempotent 查询未过期的幂等记录。不存在（或已过期）返回 ok=false。
func (s *SqliteSessionStore) LookupIdempotent(sessionID, key string) (IdempotencyRecord, bool, error) {
	if sessionID == "" || key == "" {
		return IdempotencyRecord{}, false, nil
	}
	cutoff := time.Now().Add(-IdempotencyTTL).UnixMilli()

	s.mu.RLock()
	defer s.mu.RUnlock()

	var rec IdempotencyRecord
	var created int64
	err := s.db.QueryRow(
		`SELECT session_id, key, submission_id, turn_id, created_at
		   FROM submission_idempotency
		  WHERE session_id = ? AND key = ? AND created_at >= ?`,
		sessionID, key, cutoff,
	).Scan(&rec.SessionID, &rec.Key, &rec.SubmissionID, &rec.TurnID, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return IdempotencyRecord{}, false, nil
	}
	if err != nil {
		return IdempotencyRecord{}, false, fmt.Errorf("lookup idempotency: %w", err)
	}
	rec.CreatedAt = time.UnixMilli(created)
	return rec, true, nil
}

// SaveIdempotent 记录一次提交，并顺带清理过期行。
//
// 同一 (session_id, key) 以首次写入为准（ON CONFLICT DO NOTHING）：
// 并发重投不应改写已经返回给调用方的 SubmissionID。
func (s *SqliteSessionStore) SaveIdempotent(rec IdempotencyRecord) error {
	if rec.SessionID == "" || rec.Key == "" || rec.SubmissionID == "" {
		return errors.New("save idempotency: session, key and submission id are required")
	}
	created := rec.CreatedAt
	if created.IsZero() {
		created = time.Now()
	}
	cutoff := time.Now().Add(-IdempotencyTTL).UnixMilli()

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("save idempotency: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(
		`INSERT INTO submission_idempotency (session_id, key, submission_id, turn_id, created_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(session_id, key) DO NOTHING`,
		rec.SessionID, rec.Key, rec.SubmissionID, rec.TurnID, created.UnixMilli(),
	); err != nil {
		return fmt.Errorf("insert idempotency: %w", err)
	}
	if _, err := tx.Exec(
		`DELETE FROM submission_idempotency WHERE created_at < ?`, cutoff,
	); err != nil {
		return fmt.Errorf("prune idempotency: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit idempotency: %w", err)
	}
	return nil
}

// SetIdempotentTurn 补写起跑后的轮次 ID（排队期间 TurnID 还没生成）。
func (s *SqliteSessionStore) SetIdempotentTurn(sessionID, key, turnID string) error {
	if sessionID == "" || key == "" || turnID == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := s.db.Exec(
		`UPDATE submission_idempotency SET turn_id = ? WHERE session_id = ? AND key = ?`,
		turnID, sessionID, key,
	); err != nil {
		return fmt.Errorf("set idempotency turn: %w", err)
	}
	return nil
}

// DeleteIdempotent 撤销一条尚未起跑的记录（准入失败/排队取消）。
// 已起跑的记录保留到 TTL 到期，保证重启后的重投不会重复执行。
func (s *SqliteSessionStore) DeleteIdempotent(sessionID, key string) error {
	if sessionID == "" || key == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := s.db.Exec(
		`DELETE FROM submission_idempotency WHERE session_id = ? AND key = ?`,
		sessionID, key,
	); err != nil {
		return fmt.Errorf("delete idempotency: %w", err)
	}
	return nil
}
