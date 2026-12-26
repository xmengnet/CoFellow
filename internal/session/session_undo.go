package session

import (
	"errors"
	"sync"
	"time"
)

// SessionOrgAction 是可以撤销的会话列表组织操作（置顶/取消置顶、归档/恢复归档）。
type SessionOrgAction string

const (
	SessionOrgPin     SessionOrgAction = "pin"
	SessionOrgArchive SessionOrgAction = "archive"
)

// ErrStaleSessionOrgRevision 表示会话自上次组织操作后已被其他入口修改，
// 基于旧状态的撤销/重做不再安全（列值 CAS 校验失败）。
var ErrStaleSessionOrgRevision = errors.New("session organization state has changed; cannot undo/redo")

// ErrSessionUndoOutdated 表示 Toast 上携带的 sequence 已过期（用户期间又做了新操作），
// 拒绝执行过期按钮回调，避免撤销了用户没看见的那一步。
var ErrSessionUndoOutdated = errors.New("session undo/redo entry is outdated")

// SessionOrgStore 支持带版本号 CAS 的组织操作写入（由 *SqliteSessionStore 实现）。
type SessionOrgStore interface {
	ApplySessionOrganizationAction(id string, action SessionOrgAction, targetValue bool, expectBefore *bool) (newRevision int64, changed bool, err error)
	GetSessionOrganizationState(id string) (pinned, archived bool, revision int64, err error)
}

// SessionUndoEntry 记录一次已完成的组织操作，供撤销或重做。
type SessionUndoEntry struct {
	ID        uint64
	SessionID string
	Action    SessionOrgAction
	Before    bool
	After     bool
	BeforeRev int64
	AfterRev  int64
}

// SessionUndoHistory 是桌面会话管理操作的内存撤销/重做栈。
//
// 设计规则：
//   - 栈只在内存，重启清空；容量上限 5 条；
//   - 维护游标 cursor 指向「下一个可重做的条目」，length 之前的条目均可撤销；
//   - sequence 单调递增，UI 每次把当前 sequence 写进 Toast 按钮闭包；按钮点击时
//     若 sequence 已变化说明期间又有新操作，拒绝执行（防误撤销别步）；
//   - 所有入口由 mutex 串行化，CAS 失败的条目从栈中剔除防止死链。
type SessionUndoHistory struct {
	mu       sync.Mutex
	entries  []SessionUndoEntry
	cursor   int
	seq      uint64
	nextID   uint64
	capacity int
}

// NewSessionUndoHistory 创建默认容量（5 条）的撤销栈。
func NewSessionUndoHistory() *SessionUndoHistory {
	return &SessionUndoHistory{capacity: 5}
}

// Record 记录一次刚完成的操作并返回压栈后的条目与当前 sequence。
// 新操作会截断当前游标之后的 redo 分支。
func (h *SessionUndoHistory) Record(entry SessionUndoEntry) (SessionUndoEntry, uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.capacity <= 0 {
		h.capacity = 5
	}
	h.nextID++
	entry.ID = h.nextID
	if h.cursor < len(h.entries) {
		h.entries = h.entries[:h.cursor]
	}
	h.entries = append(h.entries, entry)
	if len(h.entries) > h.capacity {
		h.entries = h.entries[1:]
	}
	h.cursor = len(h.entries)
	h.seq++
	return entry, h.seq
}

// CanUndo 报告当前是否可撤销。
func (h *SessionUndoHistory) CanUndo() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cursor > 0
}

// CanRedo 报告当前是否可重做。
func (h *SessionUndoHistory) CanRedo() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cursor < len(h.entries)
}

// Undo 撤销栈顶最近一次未撤销的操作。expectedSeq 为 0 表示来自全局快捷键（跳过 sequence 检查）。
func (h *SessionUndoHistory) Undo(store SessionOrgStore, expectedSeq uint64) (*SessionUndoEntry, uint64, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if expectedSeq != 0 && expectedSeq != h.seq {
		return nil, h.seq, ErrSessionUndoOutdated
	}
	if h.cursor <= 0 {
		return nil, h.seq, ErrSessionUndoOutdated
	}
	item := h.entries[h.cursor-1]
	// 事务内已校验当前列值等于 item.After；因严格 LIFO 游标顺序，不会再有未撤销的同列操作改变当前列值。
	expect := item.After
	_, changed, err := store.ApplySessionOrganizationAction(item.SessionID, item.Action, item.Before, &expect)
	if err != nil {
		// CAS 冲突：当前值已不是这条操作之后的状态，剔除这条死链。
		h.removeAt(h.cursor - 1)
		return nil, h.seq, err
	}
	if !changed {
		// 值已经等于目标值（外部改过），同样剔除避免卡住游标。
		h.removeAt(h.cursor - 1)
		return nil, h.seq, ErrStaleSessionOrgRevision
	}
	h.cursor--
	h.seq++
	out := item
	return &out, h.seq, nil
}

// Redo 重做下一个可重做的操作。expectedSeq 为 0 表示跳过 sequence 检查。
func (h *SessionUndoHistory) Redo(store SessionOrgStore, expectedSeq uint64) (*SessionUndoEntry, uint64, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if expectedSeq != 0 && expectedSeq != h.seq {
		return nil, h.seq, ErrSessionUndoOutdated
	}
	if h.cursor >= len(h.entries) {
		return nil, h.seq, ErrSessionUndoOutdated
	}
	item := h.entries[h.cursor]
	expect := item.Before
	_, changed, err := store.ApplySessionOrganizationAction(item.SessionID, item.Action, item.After, &expect)
	if err != nil || !changed {
		h.removeAt(h.cursor)
		if err != nil {
			return nil, h.seq, err
		}
		return nil, h.seq, ErrStaleSessionOrgRevision
	}
	h.cursor++
	h.seq++
	out := item
	return &out, h.seq, nil
}

func (h *SessionUndoHistory) removeAt(idx int) {
	h.entries = append(h.entries[:idx], h.entries[idx+1:]...)
	if h.cursor > idx {
		h.cursor--
	}
	h.seq++
}

// ApplySessionOrganizationAction 内存版 SessionStore 的同名实现（供测试与非 SQLite 存储复用撤销栈）。
func (s *SessionStore) ApplySessionOrganizationAction(id string, action SessionOrgAction, targetValue bool, expectBefore *bool) (int64, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, err := s.loadLocked(id)
	if err != nil || sess == nil {
		return 0, false, errors.New("session not found")
	}
	var current bool
	switch action {
	case SessionOrgPin:
		current = sess.Pinned
	case SessionOrgArchive:
		current = sess.Archived
	default:
		return 0, false, errors.New("unsupported session organization action")
	}
	if expectBefore != nil && current != *expectBefore {
		return 0, false, ErrStaleSessionOrgRevision
	}
	if current == targetValue {
		return s.nextOrgRev[id], false, nil
	}
	switch action {
	case SessionOrgPin:
		sess.Pinned = targetValue
	case SessionOrgArchive:
		sess.Archived = targetValue
	}
	sess.UpdatedAt = time.Now()
	if s.nextOrgRev == nil {
		s.nextOrgRev = make(map[string]int64)
	}
	s.nextOrgRev[id]++
	if err := s.saveLocked(sess); err != nil {
		return s.nextOrgRev[id], false, err
	}
	return s.nextOrgRev[id], true, nil
}

// GetSessionOrganizationState 读取内存版会话的置顶/归档状态。
func (s *SessionStore) GetSessionOrganizationState(id string) (pinned, archived bool, revision int64, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, err := s.loadLocked(id)
	if err != nil || sess == nil {
		return false, false, 0, errors.New("session not found")
	}
	return sess.Pinned, sess.Archived, s.nextOrgRev[id], nil
}
