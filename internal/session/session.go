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
	GroupID       string `json:"groupId,omitempty"`   // 归属分组名称（用户创建，空表示未分组）
	// ParentSessionID 记录分支来源；空值表示普通会话。软归档字段与本字段都只增不改旧 JSON。
	ParentSessionID string    `json:"parentSessionId,omitempty"`
	Pinned          bool      `json:"pinned,omitempty"`
	Unread          bool      `json:"unread,omitempty"`
	Archived        bool      `json:"archived,omitempty"`
	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
	// Messages 是完整 transcript（append-only）：UI 渲染、搜索、分支、导入都读它。
	// 压缩绝不删除这里的原始消息，否则用户会永久失去可回看的历史
	// （docs/kernel/context-compaction-spec.md §3.2）。
	Messages []types.ModelMessage `json:"messages"`
	// ActiveContext 是模型可见的投影（summary + 保留段）。
	// 为空表示尚未压缩，模型直接使用 Messages；旧会话没有该字段时按空处理。
	ActiveContext []types.ModelMessage `json:"activeContext,omitempty"`
	// CompactBoundary 是最近一次有效压缩边界；nil 表示从未压缩。
	CompactBoundary *types.CompactBoundary `json:"compactBoundary,omitempty"`
	// Usage 是该会话累计 token 用量。旧会话没有该字段时按零值处理，读取不受影响。
	Usage *types.TokenUsage `json:"usage,omitempty"`
	// TurnUsages 是逐轮用量明细（时间 / 逐步模型归属 / 工具结算），供设置页统计聚合。
	// 唯一写入入口是 RecordTurnUsage；旧会话缺该字段时按空处理。
	TurnUsages []types.TurnUsageRecord `json:"turnUsages,omitempty"`
	// LastBreakdown 是最近一次真实请求的输入 token 分类（系统提示词 / 工具 / 技能 / 消息…）。
	// 修复背景（用户 2026-11-19 报障「上下文容量都显示消息」）：它此前只存在 ChatApp 内存里，
	// 切换会话时被重新按字符估算成「全部归入消息」，各来源比例丢失。
	// 现在随会话落盘，切回该会话时恢复上一次真实请求的拆分。
	LastBreakdown *types.ContextBreakdown `json:"lastBreakdown,omitempty"`

	// 会话独立执行偏好（模型/模式）：
	// 切换会话时优先使用该会话记录的配置，避免串扰全局或项目设置；
	// 为空时继承所在项目偏好或全局基线。
	ProviderID     string `json:"providerId,omitempty"`
	ModelID        string `json:"modelId,omitempty"`
	ReasoningLevel string `json:"reasoningLevel,omitempty"`
	PermissionMode string `json:"permissionMode,omitempty"`
	PlanEnabled    *bool  `json:"planEnabled,omitempty"`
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

	ProviderID     string `json:"providerId,omitempty"`
	ModelID        string `json:"modelId,omitempty"`
	ReasoningLevel string `json:"reasoningLevel,omitempty"`
	PermissionMode string `json:"permissionMode,omitempty"`
	PlanEnabled    *bool  `json:"planEnabled,omitempty"`
}

// SessionStore 管理本地持久化会话（内存元数据缓存 + 磁盘持久化）
// Clone 返回会话的独立快照（副本）。
//
// 修复数据竞态：SessionStore 的缓存之前把活 *Session 交给读方，
// 执行协程原地改 Messages（追加用户消息/收尾定稿）与 UI 读方（hydrate 等）
// 并发访问同一对象，-race 稳定报红。快照语义：缓存对象只被整体替换，
// LoadSession / CreateSession 返回的永远是调用方私有副本。
func (sess *Session) Clone() *Session {
	if sess == nil {
		return nil
	}
	cp := *sess
	if sess.Messages != nil {
		cp.Messages = append([]types.ModelMessage(nil), sess.Messages...)
	}
	if sess.ActiveContext != nil {
		cp.ActiveContext = append([]types.ModelMessage(nil), sess.ActiveContext...)
	}
	if sess.CompactBoundary != nil {
		b := *sess.CompactBoundary
		b.Summary = sess.CompactBoundary.Summary
		cp.CompactBoundary = &b
	}
	if sess.TurnUsages != nil {
		cp.TurnUsages = append([]types.TurnUsageRecord(nil), sess.TurnUsages...)
	}
	return &cp
}

type SessionStore struct {
	mu           sync.RWMutex
	baseDir      string // 指向 ~/.cofellow/sessions/
	metaCache    map[string]SessionMeta
	sessionCache map[string]*Session
	fileModTimes map[string]time.Time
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

// TaskLocation 返回指定会话在磁盘上的实际存储位置
func (s *SessionStore) TaskLocation(sessionID string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return filepath.Join(s.baseDir, sessionID+".json")
}

// SearchBodies 返回所有会话的可搜索文本正文
func (s *SessionStore) SearchBodies() map[string]string {
	idx := NewSearchIndex(s.BaseDir())
	return idx.Bodies()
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
	branchID := fmt.Sprintf("sess_%d", now.UnixNano())
	// 分支是独立会话：消息 ID 必须重新分配，否则 SQLite 的 messages.id 主键
	// 会与源会话冲突（插入直接失败）。ID 用分支前缀，保证稳定且可定位。
	for i := range cloned {
		cloned[i].ID = fmt.Sprintf("%s_m%d", branchID, i)
	}

	title = strings.TrimSpace(title)
	if title == "" {
		base := strings.TrimSpace(src.Title)
		if base == "" {
			base = "未命名任务"
		}
		title = "分支 · " + base
	}

	branch := &Session{
		ID:              branchID,
		Title:           title,
		WorkspacePath:   src.WorkspacePath,
		ProjectID:       src.ProjectID,
		GroupID:         src.GroupID,
		ParentSessionID: src.ID,
		CreatedAt:       now,
		UpdatedAt:       now,
		Messages:        cloned,
		TurnUsages:      forkTurnUsages(prefix, src.TurnUsages),
	}
	// 分支只继承它真实覆盖的历史：源会话的压缩边界可能已越界，
	// 这里按「无压缩」重建，避免新分支带着指向不存在消息的摘要。
	InvalidateCompaction(branch)
	if err := s.saveLocked(branch); err != nil {
		return nil, err
	}
	return branch, nil
}

// forkTurnUsages 按分支前缀截取轮次用量。
//
// 对齐方式：前缀里每条用户消息开启一轮，因此「轮次数 = 前缀中的 RoleUser 条数」。
// 分支继承的上下文正好覆盖这些轮次，它们的 token 也确实被消耗过，计入分支是准确的；
// 超出此数（前缀只到半轮）之后的记录不复制，避免分支带上它没经历过的用量。
// 源会话可能没有明细（改造前的旧会话），此时返回空。
func forkTurnUsages(prefix []types.ModelMessage, src []types.TurnUsageRecord) []types.TurnUsageRecord {
	turns := 0
	for _, m := range prefix {
		if m.Role == types.RoleUser {
			turns++
		}
	}
	if turns == 0 || len(src) == 0 {
		return nil
	}
	if turns > len(src) {
		// 明细缺失（旧会话或采集未接线）：不猜，留空。
		return nil
	}
	return append([]types.TurnUsageRecord(nil), src[:turns]...)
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

// RecordTurnUsage 追加一轮用量明细，并同步累加会话级 Usage。
//
// 这是 TurnUsages 的唯一写入入口：调用方禁止先改 Session.TurnUsages 再各自
// SaveSession，否则并发轮次会互相覆盖、Usage 与明细也会不一致。
// 会话不存在时返回错误，由调用方决定是否忽略（自动化任务的会话已落盘，正常不会失败）。
func (s *SessionStore) RecordTurnUsage(sessionID string, rec types.TurnUsageRecord) error {
	if sessionID == "" {
		return fmt.Errorf("record turn usage: empty session id")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, err := s.loadLocked(sessionID)
	if err != nil {
		return err
	}
	sess.TurnUsages = append(sess.TurnUsages, rec)
	if usage := rec.Totals(); !usage.IsZero() {
		if sess.Usage == nil {
			sess.Usage = &types.TokenUsage{}
		}
		sess.Usage.Add(usage)
	}
	sess.UpdatedAt = time.Now()
	return s.saveLocked(sess)
}

// sessionToMeta 从完整 Session 提炼轻量级列表展示元数据
func sessionToMeta(sess *Session) SessionMeta {
	return SessionMeta{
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
	}
}

// ensureCacheLoadedLocked 保证内存元数据索引与磁盘一致。
// 基于文件 mtime 增量更新，杜绝重复读盘反序列化大消息。
func (s *SessionStore) ensureCacheLoadedLocked() error {
	if s.metaCache == nil {
		s.metaCache = make(map[string]SessionMeta)
	}
	if s.sessionCache == nil {
		s.sessionCache = make(map[string]*Session)
	}
	if s.fileModTimes == nil {
		s.fileModTimes = make(map[string]time.Time)
	}

	entries, err := os.ReadDir(s.baseDir)
	if err != nil {
		return fmt.Errorf("failed to read sessions directory %q: %w", s.baseDir, err)
	}

	activeIDs := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".json") || strings.HasPrefix(name, ".") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		activeIDs[id] = struct{}{}

		info, statErr := entry.Info()
		if statErr != nil {
			continue
		}

		// 若文件未被修改且已有缓存，直接复用内存数据，0 读盘 0 解码！
		if cachedTime, ok := s.fileModTimes[id]; ok && info.ModTime().Equal(cachedTime) {
			continue
		}

		filePath := filepath.Join(s.baseDir, name)
		data, readErr := os.ReadFile(filePath)
		if readErr != nil {
			continue
		}

		var sess Session
		if unmarshalErr := json.Unmarshal(data, &sess); unmarshalErr != nil {
			continue
		}

		s.metaCache[id] = sessionToMeta(&sess)
		s.sessionCache[id] = &sess
		s.fileModTimes[id] = info.ModTime()
	}

	// 清除外部已删除的会话缓存
	for id := range s.metaCache {
		if _, exists := activeIDs[id]; !exists {
			delete(s.metaCache, id)
			delete(s.sessionCache, id)
			delete(s.fileModTimes, id)
		}
	}
	return nil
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

	if err := os.Rename(tmpName, filePath); err != nil {
		return err
	}

	// 维护内存元数据缓存与会话对象缓存
	if s.metaCache == nil {
		s.metaCache = make(map[string]SessionMeta)
	}
	if s.sessionCache == nil {
		s.sessionCache = make(map[string]*Session)
	}
	if s.fileModTimes == nil {
		s.fileModTimes = make(map[string]time.Time)
	}
	s.metaCache[sess.ID] = sessionToMeta(sess)
	s.sessionCache[sess.ID] = sess.Clone()
	if fi, err := os.Stat(filePath); err == nil {
		s.fileModTimes[sess.ID] = fi.ModTime()
	}
	return nil
}

// LoadSession 读取指定 ID 的完整会话（优先命中内存缓存）
func (s *SessionStore) LoadSession(id string) (*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadLocked(id)
}

func (s *SessionStore) loadLocked(id string) (*Session, error) {
	if s.sessionCache != nil {
		if sess, ok := s.sessionCache[id]; ok && sess != nil {
			return sess.Clone(), nil
		}
	}

	filePath := filepath.Join(s.baseDir, id+".json")
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to read session %q: %w", id, err)
	}

	var sess Session
	if err := json.Unmarshal(data, &sess); err != nil {
		return nil, fmt.Errorf("failed to unmarshal session %q: %w", id, err)
	}
	types.EnsureMessageIDs(sess.Messages, id)
	NormalizeCompaction(&sess)

	if s.sessionCache == nil {
		s.sessionCache = make(map[string]*Session)
	}
	s.sessionCache[id] = &sess
	if s.metaCache == nil {
		s.metaCache = make(map[string]SessionMeta)
	}
	s.metaCache[id] = sessionToMeta(&sess)
	return (&sess).Clone(), nil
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
	if sess.Unread == unread {
		return nil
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

// ListSessions 列出所有会话元数据，按置顶优先 + 更新时间倒序排序。
// 基于内存索引秒级返回，彻底杜绝 UI 渲染循环每帧遍历磁盘与全量反序列化。
func (s *SessionStore) ListSessions() ([]SessionMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.ensureCacheLoadedLocked(); err != nil {
		return nil, err
	}

	list := make([]SessionMeta, 0, len(s.metaCache))
	for _, m := range s.metaCache {
		list = append(list, m)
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
	err := os.Remove(filePath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if s.metaCache != nil {
		delete(s.metaCache, id)
	}
	if s.sessionCache != nil {
		delete(s.sessionCache, id)
	}
	if s.fileModTimes != nil {
		delete(s.fileModTimes, id)
	}
	return nil
}
