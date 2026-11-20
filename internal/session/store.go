package session

import "zcode-go/internal/core/types"

// Store 定义统一的会话持久化与查询接口。
// 无论是单文件 JSON 实现（带内存索引）还是基于纯 Go SQLite 的关系型实现，均严格遵守该契约。
type Store interface {
	BaseDir() string
	TaskLocation(sessionID string) string
	SearchBodies() map[string]string
	CreateSession(workspacePath, title string) (*Session, error)
	CreateSessionWithProject(workspacePath, title, projectID, groupID string) (*Session, error)
	ForkSession(sourceID string, throughMessage int, title string) (*Session, error)
	SaveSession(sess *Session) error
	RecordTurnUsage(sessionID string, rec types.TurnUsageRecord) error
	LoadSession(id string) (*Session, error)
	RenameSession(id, newTitle string) error
	TogglePinSession(id string) (bool, error)
	SetSessionArchived(id string, archived bool) error
	SetSessionUnread(id string, unread bool) error
	UpdateSessionProjectAndGroup(id, projectID, groupID string) error
	ListSessions() ([]SessionMeta, error)
	DeleteSession(id string) error
}

// 编译期断言：确保两种实现均满足 Store 契约
var (
	_ Store = (*SessionStore)(nil)
	_ Store = (*SqliteSessionStore)(nil)
)
