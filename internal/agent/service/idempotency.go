package service

// idempotency.go：平台重投去重的持久化契约。
//
// Bot adapter（Telegram/飞书）的同一 message id 可能被平台重投，且重投可能
// 发生在进程重启之后。进程内 map 只能覆盖「排队/执行中」窗口，这里把
// 幂等记录接到外部存储，让去重跨重启生效。
//
// 由 *session.SqliteSessionStore 实现；Store 为 nil、JSON 文件实现或测试桩
// 时探测不到，服务层退化为只用进程内 map（本地 UI 足够）。
// 相关实现见 internal/session/idempotency.go。

import (
	sessionstore "liyp.cc/cofellow/internal/session"
)

// IdempotencyStore 持久化「平台消息 → 提交」映射。
type IdempotencyStore interface {
	// LookupIdempotent 查询未过期的记录；不存在返回 ok=false。
	LookupIdempotent(sessionID, key string) (sessionstore.IdempotencyRecord, bool, error)
	// SaveIdempotent 写入记录（同 key 以首次为准），并清理过期行。
	SaveIdempotent(rec sessionstore.IdempotencyRecord) error
	// SetIdempotentTurn 补写起跑后生成的 TurnID。
	SetIdempotentTurn(sessionID, key, turnID string) error
	// DeleteIdempotent 撤销尚未起跑的记录（准入失败/排队取消）。
	DeleteIdempotent(sessionID, key string) error
}
