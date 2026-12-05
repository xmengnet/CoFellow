package session

import (
	"liyp.cc/cofellow/internal/core/types"
	store "liyp.cc/cofellow/internal/session"
)

// 本文件是 internal/session（持久化）到 Seat 收尾接口的适配层。
//
// 为什么要适配而不是让 seat 直接依赖 internal/session：
// seat 属于内核编排层，而存储是可替换实现（网关侧可能换成远端 Repo）。
// seat 只声明 SessionRepo，这里做一次薄转换，UI 与 CLI 共用同一份收尾逻辑。

// StoreRepo 把 store.Store 适配成 seat 的 SessionRepo。
type StoreRepo struct {
	Store store.Store
}

// SaveSession 把 seat 的会话视图写回存储。
//
// 只覆盖 seat 拥有的字段：全部历史、用量累计、上下文分类。
// 不整体替换 Session —— 标题、项目归属、归档标记等属于 UI 的事实，
// 若在这里覆盖，用户刚改的标题会被执行协程写回旧值。
func (r StoreRepo) SaveSession(rec *SessionRecord) error {
	if r.Store == nil || rec == nil || rec.ID == "" {
		return nil
	}
	sess, err := r.Store.LoadSession(rec.ID)
	if err != nil || sess == nil {
		return err
	}
	if rec.Messages != nil {
		sess.Messages = rec.Messages
	}
	if rec.ActiveContext != nil {
		sess.ActiveContext = rec.ActiveContext
	}
	if rec.CompactBoundary != nil {
		sess.CompactBoundary = rec.CompactBoundary
	}
	if rec.Usage != nil {
		sess.Usage = rec.Usage
	}
	if rec.LastBreakdown != nil {
		sess.LastBreakdown = rec.LastBreakdown
	}
	return r.Store.SaveSession(sess)
}

// RecordTurnUsage 追加一条逐轮明细。
func (r StoreRepo) RecordTurnUsage(sessionID string, rec types.TurnUsageRecord) error {
	if r.Store == nil {
		return nil
	}
	return r.Store.RecordTurnUsage(sessionID, rec)
}

// RecordFromSession 把一条会话记录转成 seat 的视图。
//
// Messages 指向原切片（不复制）：seat 收尾会用 runner 返回的新历史整体替换它，
// 复制一份反而会让调用方持有的旧切片不更新。
func RecordFromSession(sess *store.Session) *SessionRecord {
	if sess == nil {
		return nil
	}
	return &SessionRecord{
		ID:            sess.ID,
		Usage:         sess.Usage,
		LastBreakdown: sess.LastBreakdown,
		// transcript 单独复制：seat 会把本轮增量追加进去，
		// 直接指向会话切片会让「读方持有旧视图」与「执行协程追加」互相污染。
		Messages:        append([]types.ModelMessage(nil), sess.Messages...),
		ActiveContext:   append([]types.ModelMessage(nil), sess.ActiveContext...),
		CompactBoundary: sess.CompactBoundary,
	}
}

// ApplyTo 把 seat 收尾后的视图写回原 Session（调用方仍需自行落盘）。
// 只写回 seat 拥有的字段，理由同 StoreRepo.SaveSession。
func (r *SessionRecord) ApplyTo(sess *store.Session) {
	if r == nil || sess == nil {
		return
	}
	if r.Messages != nil {
		sess.Messages = r.Messages
	}
	if r.ActiveContext != nil {
		sess.ActiveContext = r.ActiveContext
	}
	if r.CompactBoundary != nil {
		sess.CompactBoundary = r.CompactBoundary
	}
	if r.Usage != nil {
		sess.Usage = r.Usage
	}
	if r.LastBreakdown != nil {
		sess.LastBreakdown = r.LastBreakdown
	}
}
