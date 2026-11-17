package session

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"zcode-go/internal/core/types"
)

// Session 描述完整的会话实体
type Session struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	WorkspacePath string `json:"workspacePath,omitempty"`
	ProjectID     string `json:"projectId,omitempty"` // 归属项目名称/ID，为空表示未归类独立任务
	GroupID       string `json:"groupId,omitempty"`   // 归属分组名称（如 "对话"、"New Group"）
	// ParentSessionID 记录分支来源；空值表示普通会话。软归档字段与本字段都只增不改旧 JSON。
	ParentSessionID string               `json:"parentSessionId,omitempty"`
	Pinned          bool                 `json:"pinned,omitempty"`
	Unread          bool                 `json:"unread,omitempty"`
	Archived        bool                 `json:"archived,omitempty"`
	CreatedAt       time.Time            `json:"createdAt"`
	UpdatedAt       time.Time            `json:"updatedAt"`
	Messages        []types.ModelMessage `json:"messages"`
	// Usage 是该会话累计 token 用量。旧会话没有该字段时按零值处理，读取不受影响。
	Usage *types.TokenUsage `json:"usage,omitempty"`
}

// SessionMeta 描述用于左侧列表快速展示的轻量元数据
type SessionMeta struct {
	ID              string    `json:"id"`
	Title           string    `json:"title"`
	WorkspacePath   string    `json:"workspacePath,omitempty"`
	ProjectID       string    `json:"projectId,omitempty"`
	GroupID         string    `json:"groupId,omitempty"`
	ParentSessionID string    `json:"parentSessionId,omitempty"`
	Pinned          bool      `json:"pinned,omitempty"`
	Unread          bool      `json:"unread,omitempty"`
	Archived        bool      `json:"archived,omitempty"`
	MessageCount    int       `json:"messageCount"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

// SessionStore 管理本地持久化会话
type SessionStore struct {
	mu      sync.RWMutex
	baseDir string // 指向 ~/.cofellow/sessions/
}

// NewSessionStore 初始化会话存储器
func NewSessionStore(baseDir string) (*SessionStore, error) {
	if err := os.MkdirAll(baseDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create sessions directory %q: %w", baseDir, err)
	}
	return &SessionStore{
		baseDir: baseDir,
	}, nil
}

// BaseDir 返回会话持久化存储目录
func (s *SessionStore) BaseDir() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.baseDir
}

// CreateSession 创建新会话（独立未归类任务）
func (s *SessionStore) CreateSession(workspacePath, title string) (*Session, error) {
	return s.CreateSessionWithProject(workspacePath, title, "", "")
}

// CreateSessionWithProject 创建带项目归属与分组标签的新会话
func (s *SessionStore) CreateSessionWithProject(workspacePath, title, projectID, groupID string) (*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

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

	if err := s.saveLocked(sess); err != nil {
		return nil, err
	}
	return sess, nil
}

// ForkSession 把源会话 fork 点及之前的历史复制到一个新会话。
// throughMessage 是 Messages 的闭区间末尾下标；UI 负责把它映射到某一轮 assistant 的末尾。
// 这里在同一把锁内 load + save，避免复制期间源会话被改写；消息用 JSON 往返深拷贝，
// 防止子会话与父会话共享 ToolCalls / Blocks 的底层切片。
func (s *SessionStore) ForkSession(sourceID string, throughMessage int, title string) (*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	src, err := s.loadLocked(sourceID)
	if err != nil {
		return nil, err
	}
	if throughMessage < 0 || throughMessage >= len(src.Messages) {
		return nil, fmt.Errorf("fork boundary %d out of range for session %q (%d messages)", throughMessage, sourceID, len(src.Messages))
	}

	prefix := src.Messages[:throughMessage+1]
	// 分支点必须落在工具调用闭合处：否则子会话会带着只发出、没结果的 tool call
	// 继续请求，模型侧会直接拒绝。历史正常情况下只在整轮成功后落盘，这里是兜底。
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
	}
	if err := s.saveLocked(branch); err != nil {
		return nil, err
	}
	return branch, nil
}

// forkPrefixComplete 检查前缀里每个工具调用都有匹配结果（Provider 端已执行的调用除外）。
func forkPrefixComplete(msgs []types.ModelMessage) bool {
	pending := make(map[string]struct{})
	for _, m := range msgs {
		switch m.Role {
		case types.RoleAssistant:
			for _, call := range m.ToolCalls {
				if call.ProviderExecuted != nil && *call.ProviderExecuted {
					continue
				}
				pending[call.ID] = struct{}{}
			}
		case types.RoleTool:
			delete(pending, m.ToolCallID)
		}
	}
	return len(pending) == 0
}

// cloneMessages 用 JSON 往返深拷贝消息，复用 ModelMessageContent 的自定义编解码。
func cloneMessages(msgs []types.ModelMessage) ([]types.ModelMessage, error) {
	raw, err := json.Marshal(msgs)
	if err != nil {
		return nil, fmt.Errorf("failed to clone fork messages: %w", err)
	}
	var out []types.ModelMessage
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("failed to clone fork messages: %w", err)
	}
	return out, nil
}

// SaveSession 保存或更新会话 (原子写)
func (s *SessionStore) SaveSession(sess *Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	sess.UpdatedAt = time.Now()
	return s.saveLocked(sess)
}

func (s *SessionStore) saveLocked(sess *Session) error {
	filePath := filepath.Join(s.baseDir, sess.ID+".json")

	data, err := json.MarshalIndent(sess, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal session: %w", err)
	}

	tmpFile, err := os.CreateTemp(s.baseDir, ".session-tmp-*")
	if err != nil {
		return fmt.Errorf("failed to create temp session file: %w", err)
	}
	tmpName := tmpFile.Name()
	defer os.Remove(tmpName)

	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}

	return os.Rename(tmpName, filePath)
}

// LoadSession 读取指定 ID 的完整会话
func (s *SessionStore) LoadSession(id string) (*Session, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.loadLocked(id)
}

func (s *SessionStore) loadLocked(id string) (*Session, error) {
	filePath := filepath.Join(s.baseDir, id+".json")
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to read session %q: %w", id, err)
	}

	var sess Session
	if err := json.Unmarshal(data, &sess); err != nil {
		return nil, fmt.Errorf("failed to unmarshal session %q: %w", id, err)
	}
	return &sess, nil
}

// RenameSession 重命名会话标题
func (s *SessionStore) RenameSession(id, newTitle string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, err := s.loadLocked(id)
	if err != nil {
		return err
	}
	sess.Title = newTitle
	sess.UpdatedAt = time.Now()
	return s.saveLocked(sess)
}

// TogglePinSession 切换会话置顶状态
func (s *SessionStore) TogglePinSession(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, err := s.loadLocked(id)
	if err != nil {
		return false, err
	}
	sess.Pinned = !sess.Pinned
	sess.UpdatedAt = time.Now()
	return sess.Pinned, s.saveLocked(sess)
}

// SetSessionArchived 设置会话归档标记（软归档：只从常规列表隐藏，不删数据）。
func (s *SessionStore) SetSessionArchived(id string, archived bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, err := s.loadLocked(id)
	if err != nil {
		return err
	}
	sess.Archived = archived
	sess.UpdatedAt = time.Now()
	return s.saveLocked(sess)
}

// SetSessionUnread 设置会话未读标记。
func (s *SessionStore) SetSessionUnread(id string, unread bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, err := s.loadLocked(id)
	if err != nil {
		return err
	}
	sess.Unread = unread
	sess.UpdatedAt = time.Now()
	return s.saveLocked(sess)
}

// UpdateSessionProjectAndGroup 更新会话的项目归属与分组标签
func (s *SessionStore) UpdateSessionProjectAndGroup(id, projectID, groupID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, err := s.loadLocked(id)
	if err != nil {
		return err
	}
	sess.ProjectID = projectID
	sess.GroupID = groupID
	sess.UpdatedAt = time.Now()
	return s.saveLocked(sess)
}

// ListSessions 列出所有会话元数据，按置顶优先 + 更新时间倒序排序
func (s *SessionStore) ListSessions() ([]SessionMeta, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entries, err := os.ReadDir(s.baseDir)
	if err != nil {
		return nil, fmt.Errorf("failed to list sessions: %w", err)
	}

	var list []SessionMeta
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") || strings.HasPrefix(entry.Name(), ".") {
			continue
		}

		filePath := filepath.Join(s.baseDir, entry.Name())
		data, err := os.ReadFile(filePath)
		if err != nil {
			continue
		}

		var sess Session
		if err := json.Unmarshal(data, &sess); err != nil {
			continue
		}

		list = append(list, SessionMeta{
			ID:              sess.ID,
			Title:           sess.Title,
			WorkspacePath:   sess.WorkspacePath,
			ProjectID:       sess.ProjectID,
			GroupID:         sess.GroupID,
			ParentSessionID: sess.ParentSessionID,
			Pinned:          sess.Pinned,
			Unread:          sess.Unread,
			Archived:        sess.Archived,
			MessageCount:    len(sess.Messages),
			UpdatedAt:       sess.UpdatedAt,
		})
	}

	// 置顶项优先，然后按最新更新时间倒序排列
	sort.Slice(list, func(i, j int) bool {
		if list[i].Pinned != list[j].Pinned {
			return list[i].Pinned
		}
		return list[i].UpdatedAt.After(list[j].UpdatedAt)
	})

	return list, nil
}

// DeleteSession 删除指定会话
func (s *SessionStore) DeleteSession(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	filePath := filepath.Join(s.baseDir, id+".json")
	return os.Remove(filePath)
}
