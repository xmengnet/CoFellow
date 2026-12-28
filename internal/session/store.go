package session

import "liyp.cc/cofellow/internal/core/types"

// ForkPlacement 是分支会话的放置覆盖（「在新 worktree 中分叉」）。
//
// 零值表示完全继承父会话（默认 fork 行为）。非空字段覆盖继承值：
// WorkspacePath 是新的执行目录（worktree cwd），ProjectRoot 是项目主目录
// （源仓库，记忆/设置/权限的归属），WorktreeRoot 是 worktree 根（标识反查），
// WorktreeLog 是创建输出（会话开头卡片正文）。
type ForkPlacement struct {
	WorkspacePath string
	ProjectRoot   string
	WorktreeRoot  string
	WorktreeLog   string
}

// Store 定义统一的会话持久化与查询接口。
// 无论是单文件 JSON 实现（带内存索引）还是基于纯 Go SQLite 的关系型实现，均严格遵守该契约。
type Store interface {
	BaseDir() string
	TaskLocation(sessionID string) string
	SearchBodies() map[string]string
	CreateSession(workspacePath, title string) (*Session, error)
	CreateSessionWithProject(workspacePath, title, projectID, groupID string) (*Session, error)
	ForkSession(sourceID string, throughMessage int, title string) (*Session, error)
	// ForkSessionWithPlacement 与 ForkSession 相同，但允许覆盖子会话的放置信息
	// （「在新 worktree 中分叉」）。placement 为零值时行为与 ForkSession 完全一致。
	ForkSessionWithPlacement(sourceID string, throughMessage int, title string, placement ForkPlacement) (*Session, error)
	// ForkSideChatSession 从父会话的最近稳定边界分叉出辅助侧栏对话。
	// 与 ForkSession 的差别：不要求调用方给出边界，自己回退到无悬空工具调用的位置；
	// 子会话 TaskType = SideChatTaskType，且记录 ForkBoundaryCount 供 UI 只显示新轮次。
	ForkSideChatSession(parentID string) (*Session, error)
	SaveSession(sess *Session) error
	// UpdateGeneratedTitle 以 CAS 方式写入模型自动生成的标题：
	// 仅当标题仍是 expectedTitle 且 titleSource 允许自动命名（空/default/first_input）
	// 时更新，返回是否真的写回。用户已重命名或标题已变化时返回 false。
	UpdateGeneratedTitle(id, expectedTitle, newTitle string) (bool, error)
	RecordTurnUsage(sessionID string, rec types.TurnUsageRecord) error
	LoadSession(id string) (*Session, error)
	RenameSession(id, newTitle string) error
	TogglePinSession(id string) (bool, error)
	SetSessionArchived(id string, archived bool) error
	SetSessionUnread(id string, unread bool) error
	UpdateSessionProjectAndGroup(id, projectID, groupID string) error
	// UpdateSessionWorkspacePath 改写会话的工作目录。
	// 用于项目源文件夹变更后，把原本指向旧目录的会话迁移过去。
	UpdateSessionWorkspacePath(id, workspacePath string) error
	ListSessions() ([]SessionMeta, error)
	// ListSessionsIncludingSideChats 是 ListSessions 的完整版：包含辅助侧栏对话。
	// 主任务列表（侧栏/统计/搜索）用 ListSessions，本方法只给按 ID 反查、
	// 级联清理与「谁占用了这个 worktree」这类内部统计使用。
	ListSessionsIncludingSideChats() ([]SessionMeta, error)
	// ListSubagentSessions 列出某个父会话派生的全部子智能体子会话（按创建时间正序）。
	//
	// 与 ListSessionsIncludingSideChats 的区别：这里按 ParentSessionID + task_type
	// 精确筛选，供「子智能体列表」接口使用；父会话为空时返回空切片（不做全表扫描），
	// 避免调用方传空串时把所有子会话都捞出来。
	ListSubagentSessions(parentSessionID string) ([]SessionMeta, error)
	DeleteSession(id string) error
}

// 编译期断言：确保两种实现均满足 Store 契约
var (
	_ Store = (*SessionStore)(nil)
	_ Store = (*SqliteSessionStore)(nil)
)
