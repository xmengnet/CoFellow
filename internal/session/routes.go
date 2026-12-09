package session

// routes.go：IM 路由绑定表（session_routes）。
//
// 存在的理由：internal/im 的 RouteKey 是纯函数，它能算出「这条平台消息属于
// 哪个键」，但算不出「这个键上挂着哪个会话 ID」——后者只能落盘。这张表就是
// 那份备忘录。
//
// 与 submission_idempotency 的分工：
//   - session_routes   回答「这个群/这个私聊长期对应哪个会话」（跨轮、跨重启）；
//   - submission_idempotency 回答「这条平台消息是不是已经处理过」（单条消息级）。
//
// 两者都只由 *SqliteSessionStore 实现，服务层/适配器用可选接口探测，
// 缺失时退化（见 agent/service/routes.go）。JSON 文件存储没有并发安全的
// 表结构，不实现这套方法——这与幂等表的取舍一致。

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// RouteRecord 是一条「路由键 → 会话」绑定。
type RouteRecord struct {
	// RouteKey 由 im.RouteKey 算出的确定性键（平台:bot:会话类型:chat[:thread][:u:user]）。
	RouteKey string
	// SessionID 该键当前挂着的会话。
	SessionID string
	// CreatedAt 首次绑定时间；用于「这条绑定多久了」的排查。
	CreatedAt time.Time
	// LastSeenAt 最近一次收到该键的消息（TouchRoute 刷新），
	// 用于列出「长时间没动静的绑定」以便清理。不参与路由判定。
	LastSeenAt time.Time
}

// LookupRoute 查路由绑定。不存在返回 ok=false。
func (s *SqliteSessionStore) LookupRoute(routeKey string) (RouteRecord, bool, error) {
	if routeKey == "" {
		return RouteRecord{}, false, nil
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	var rec RouteRecord
	var created, seen int64
	err := s.db.QueryRow(
		`SELECT route_key, session_id, created_at, last_seen_at
		   FROM session_routes
		  WHERE route_key = ?`,
		routeKey,
	).Scan(&rec.RouteKey, &rec.SessionID, &created, &seen)
	if errors.Is(err, sql.ErrNoRows) {
		return RouteRecord{}, false, nil
	}
	if err != nil {
		return RouteRecord{}, false, fmt.Errorf("lookup route: %w", err)
	}
	rec.CreatedAt = time.UnixMilli(created)
	rec.LastSeenAt = time.UnixMilli(seen)
	return rec, true, nil
}

// SaveRoute 写入路由绑定，返回**最终生效**的那条记录。
//
// 为什么返回记录而不只是 error：并发首建时两个 adapter goroutine 可能
// 同时发现「这个键还没绑定」，于是各自建了一个会话。DB 侧用
// ON CONFLICT DO NOTHING 保证只有一条活下来，再把活下来的读回来返回，
// 让输的那一方也用赢家的 sessionID 提交——否则两个会话里各有一半对话。
func (s *SqliteSessionStore) SaveRoute(rec RouteRecord) (RouteRecord, error) {
	if rec.RouteKey == "" || rec.SessionID == "" {
		return RouteRecord{}, errors.New("save route: route key and session id are required")
	}
	now := time.Now()
	created := rec.CreatedAt
	if created.IsZero() {
		created = now
	}
	seen := rec.LastSeenAt
	if seen.IsZero() {
		seen = created
	}

	// 写与读回分两段加锁：sync.RWMutex 不可重入，持写锁时再调 LookupRoute
	// （内部要 RLock）会自己把自己锁死。先写完解锁，再走公开读取路径拿最终值。
	s.mu.Lock()
	tx, err := s.db.Begin()
	if err != nil {
		s.mu.Unlock()
		return RouteRecord{}, fmt.Errorf("save route: %w", err)
	}
	if _, err := tx.Exec(
		`INSERT INTO session_routes (route_key, session_id, created_at, last_seen_at)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT(route_key) DO NOTHING`,
		rec.RouteKey, rec.SessionID, created.UnixMilli(), seen.UnixMilli(),
	); err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return RouteRecord{}, fmt.Errorf("insert route: %w", err)
	}
	if err := tx.Commit(); err != nil {
		s.mu.Unlock()
		return RouteRecord{}, fmt.Errorf("commit route: %w", err)
	}
	s.mu.Unlock()

	// 读回：可能是自己刚写的，也可能是并发对手先写的。以库里的为准。
	effective, ok, err := s.LookupRoute(rec.RouteKey)
	if err != nil {
		return RouteRecord{}, err
	}
	if !ok {
		// 写入成功却查不到，只可能是被并发的 DeleteRoute 删掉了。
		// 不静默返回 rec（那是假象），让调用方看到错误。
		return RouteRecord{}, fmt.Errorf("save route: binding for %q vanished right after write", rec.RouteKey)
	}
	return effective, nil
}

// TouchRoute 刷新 last_seen_at（每次收到该键的消息调一次）。
//
// 不用事务、不检查影响行数：绑定不存在时是空操作，这不是错误——
// 路由判定已经由 LookupRoute 做过，这里只是给清理策略留时间戳。
func (s *SqliteSessionStore) TouchRoute(routeKey string) error {
	if routeKey == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := s.db.Exec(
		`UPDATE session_routes SET last_seen_at = ? WHERE route_key = ?`,
		time.Now().UnixMilli(), routeKey,
	); err != nil {
		return fmt.Errorf("touch route: %w", err)
	}
	return nil
}

// DeleteRoute 删除一条绑定（会话被删除 / 用户显式解绑）。
//
// 删掉之后同一个路由键会新建会话——这是刻意的：绑定丢了最坏结果是
// 「上下文接不上」，比「消息串进一个陌生会话」好得多。
func (s *SqliteSessionStore) DeleteRoute(routeKey string) error {
	if routeKey == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := s.db.Exec(`DELETE FROM session_routes WHERE route_key = ?`, routeKey); err != nil {
		return fmt.Errorf("delete route: %w", err)
	}
	return nil
}

// ListRoutes 列出全部绑定（诊断/设置页展示用）。
func (s *SqliteSessionStore) ListRoutes() ([]RouteRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	rows, err := s.db.Query(
		`SELECT route_key, session_id, created_at, last_seen_at
		   FROM session_routes ORDER BY last_seen_at DESC`,
	)
	if err != nil {
		return nil, fmt.Errorf("list routes: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []RouteRecord
	for rows.Next() {
		var rec RouteRecord
		var created, seen int64
		if err := rows.Scan(&rec.RouteKey, &rec.SessionID, &created, &seen); err != nil {
			return nil, fmt.Errorf("scan route: %w", err)
		}
		rec.CreatedAt = time.UnixMilli(created)
		rec.LastSeenAt = time.UnixMilli(seen)
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate routes: %w", err)
	}
	return out, nil
}
