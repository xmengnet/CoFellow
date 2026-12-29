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

	"liyp.cc/cofellow/internal/core/types"
)

// Session 描述完整的会话实体
type Session struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// TitleSource 记录标题来源：空值（旧数据）/ default / first_input 可由模型自动
	// 生成的标题覆盖；generated 表示已生成过；custom 表示用户手动重命名，不再覆盖。
	// 取值见 TitleSource* 常量。
	TitleSource   string `json:"titleSource,omitempty"`
	WorkspacePath string `json:"workspacePath,omitempty"`
	ProjectID     string `json:"projectId,omitempty"` // 归属项目名称/ID，为空表示未归类独立任务
	GroupID       string `json:"groupId,omitempty"`   // 归属分组名称（用户创建，空表示未分组）
	// ParentSessionID 记录分支来源；空值表示普通会话。软归档字段与本字段都只增不改旧 JSON。
	ParentSessionID string `json:"parentSessionId,omitempty"`
	// TaskType 区分普通任务与辅助会话（辅助侧栏对话 / 子智能体）。
	// 空值与 "interactive" 都按普通任务处理：旧数据没有该字段时不受影响。
	TaskType string `json:"taskType,omitempty"`
	// Origin 记录会话由哪个客户端创建：空值 = 本机桌面/CLI/自动化，
	// "acp" = 编辑器（Zed 等）通过 ACP 创建。
	//
	// 为什么需要：桌面侧栏与编辑器共用同一个会话库，编辑器每开一个线程
	// 就建一条会话，混进桌面任务列表会变成噪音。侧栏据此过滤/分组。
	// 旧数据没有该字段时按「本机」处理。
	Origin string `json:"origin,omitempty"`
	// SubagentID / SubagentType / ParentToolCallID 只在 TaskType=subagent 时有值，
	// 用来把「一条子会话」反查回派生它的那次 Agent 工具调用。
	//
	// 为什么要落成真会话而不是只存在实例表里：原版的子智能体详情就是
	// 「子会话 + 只读 SessionPane」，重启后仍能回看完整对话；只在内存里
	// 保留实例（maxRetainedInstances=50）会让历史轮次的子智能体永远只剩
	// 一张摘要卡。
	SubagentID       string `json:"subagentId,omitempty"`
	SubagentType     string `json:"subagentType,omitempty"`
	ParentToolCallID string `json:"parentToolCallId,omitempty"`
	// SubagentStatus 是子会话的终态（completed / failed / killed）。
	// 空值兼容旧数据：服务层把空值按 completed 处理，与引入该字段前的行为一致。
	SubagentStatus string `json:"subagentStatus,omitempty"`
	// ForkBoundaryCount 是辅助对话从父会话继承的历史消息条数。
	// 侧栏只展示「边界之后」的新轮次；发给模型的历史仍包含整段继承内容。
	// 普通任务恒为 0。
	ForkBoundaryCount int `json:"forkBoundaryCount,omitempty"`
	// KnowledgeBaseIDs 是本会话启用的知识库（输入框「+ → 知识库」勾选项）。
	// 空表示未启用任何库：kb_search 等工具不做作用域限制。
	// 只增字段，旧会话 JSON 没有它时按空处理。
	KnowledgeBaseIDs []string `json:"knowledgeBaseIds,omitempty"`
	// ProjectRoot 是会话所属项目的主目录（源仓库）。
	//
	// 它是「worktree 只是 cwd」这条模型的关键：WorkspacePath 是执行目录
	// （工具、终端、Git 面板都按它工作），而项目身份、记忆库、权限与设置
	// 一律按 ProjectRoot 推导。普通任务两者相同，ProjectRoot 可为空（视为
	// 等于 WorkspacePath）；worktree 任务里 ProjectRoot 是源仓库。
	ProjectRoot string `json:"projectRoot,omitempty"`
	// WorktreeRoot 非空表示该会话运行在受管 Git worktree 中。
	// 与 ProjectRoot 一起用于任务行标识与 worktree 管理弹窗的反查。
	WorktreeRoot string `json:"worktreeRoot,omitempty"`
	// WorktreeLog 是创建受管 worktree 时 git 的完整输出，
	// 用于在会话开头回放「已创建 worktree」卡片。
	// 它只在创建那一刻存在，事后无法重建，所以必须随会话落盘。
	WorktreeLog string    `json:"worktreeLog,omitempty"`
	Pinned      bool      `json:"pinned,omitempty"`
	Unread      bool      `json:"unread,omitempty"`
	Archived    bool      `json:"archived,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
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

// OriginACP 标记「由编辑器通过 ACP 创建」的会话。
//
// 桌面侧栏默认不显示这类会话（见 config.BehaviorConfig.ShowEditorSessions）。
const OriginACP = "acp"

// 会话标题来源取值（对齐原版 titleSource 语义）。
const (
	// TitleSourceDefault 表示占位标题（如 New Task），可被首条输入或模型覆盖。
	TitleSourceDefault = "default"
	// TitleSourceFirstInput 表示由首条输入本地派生的标题（DeriveTitle）。
	TitleSourceFirstInput = "first_input"
	// TitleSourceGenerated 表示模型自动生成并已写回。
	TitleSourceGenerated = "generated"
	// TitleSourceCustom 表示用户显式重命名，任何自动命名都不得覆盖。
	TitleSourceCustom = "custom"
)

// AcceptsGeneratedTitle 报告模型生成的标题是否可以覆盖当前标题：
// 只有系统派生（旧数据空值 / default / first_input）可以被替换；
// 用户手动重命名（custom）或已经生成过的标题保持不动。
func (s *Session) AcceptsGeneratedTitle() bool {
	if s == nil {
		return false
	}
	switch s.TitleSource {
	case "", TitleSourceDefault, TitleSourceFirstInput:
		return true
	default:
		return false
	}
}

// SessionMeta 描述用于左侧列表快速展示的轻量元数据
type SessionMeta struct {
	ID              string `json:"id"`
	Title           string `json:"title"`
	WorkspacePath   string `json:"workspacePath,omitempty"`
	ProjectID       string `json:"projectId,omitempty"`
	GroupID         string `json:"groupId,omitempty"`
	ParentSessionID string `json:"parentSessionId,omitempty"`
	// TaskType 与 Session.TaskType 同义：侧栏据此过滤辅助侧栏对话。
	TaskType string `json:"taskType,omitempty"`
	// Origin 与 Session.Origin 同义：空值 = 本机，acp = 编辑器。
	Origin string `json:"origin,omitempty"`
	// Subagent 身份（TaskType=subagent 时有值）：工具卡靠 SubagentID 反查子会话。
	SubagentID       string `json:"subagentId,omitempty"`
	SubagentType     string `json:"subagentType,omitempty"`
	ParentToolCallID string `json:"parentToolCallId,omitempty"`
	// SubagentStatus 与 Session.SubagentStatus 同义：空值按 completed 处理。
	SubagentStatus string `json:"subagentStatus,omitempty"`
	// ProjectRoot / WorktreeRoot 与 Session 同义：项目主目录与受管 worktree 根。
	ProjectRoot  string `json:"projectRoot,omitempty"`
	WorktreeRoot string `json:"worktreeRoot,omitempty"`
	Pinned       bool   `json:"pinned,omitempty"`
	Unread       bool   `json:"unread,omitempty"`
	Archived     bool   `json:"archived,omitempty"`
	MessageCount int    `json:"messageCount"`
	// CreatedAt 是会话创建时间。侧栏运行层用它做稳定排序：
	// 运行中的会话每步工具调用都会刷新 UpdatedAt，按 UpdatedAt 排会让
	// 同一批运行中的任务互相换位。UpdatedAt 仍用于非运行层的「最近完成」排序。
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`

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
	// nextOrgRev 记录组织操作（置顶/归档）的内存版本计数，仅用于测试与非 SQLite 撤销。
	nextOrgRev map[string]int64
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
		TitleSource:   TitleSourceFirstInput,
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
	return s.ForkSessionWithPlacement(sourceID, throughMessage, title, ForkPlacement{})
}

// ForkSessionWithPlacement 与 ForkSession 相同，但允许覆盖子会话的放置信息
// （「在新 worktree 中分叉」）。placement 为零值时与 ForkSession 完全一致。
func (s *SessionStore) ForkSessionWithPlacement(sourceID string, throughMessage int, title string, placement ForkPlacement) (*Session, error) {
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
		TitleSource:     TitleSourceCustom,
		WorkspacePath:   src.WorkspacePath,
		ProjectID:       src.ProjectID,
		GroupID:         src.GroupID,
		ParentSessionID: src.ID,
		CreatedAt:       now,
		UpdatedAt:       now,
		Messages:        cloned,
		TurnUsages:      forkTurnUsages(prefix, src.TurnUsages),
		// 会话独立执行偏好与放置信息必须与 SQLite 版同一口径：
		// 漏掉 ProviderID/ModelID 会让分支回落到项目/全局默认模型，
		// 漏掉 ProjectRoot 会让内核按 worktree 目录推导项目身份（记忆库分裂）。
		ProviderID:       src.ProviderID,
		ModelID:          src.ModelID,
		ReasoningLevel:   src.ReasoningLevel,
		PermissionMode:   src.PermissionMode,
		PlanEnabled:      src.PlanEnabled,
		ProjectRoot:      src.ProjectRoot,
		WorktreeRoot:     src.WorktreeRoot,
		KnowledgeBaseIDs: append([]string(nil), src.KnowledgeBaseIDs...),
		// WorktreeLog 故意不继承：见 SqliteSessionStore.ForkSession 的说明。
	}
	// 「在新 worktree 中分叉」：调用方给出的放置信息覆盖继承值。
	ApplyForkPlacement(branch, placement)
	// 分支只继承它真实覆盖的历史：源会话的压缩边界可能已越界，
	// 这里按「无压缩」重建，避免新分支带着指向不存在消息的摘要。
	InvalidateCompaction(branch)
	if err := s.saveLocked(branch); err != nil {
		return nil, err
	}
	return branch, nil
}

// ApplyForkPlacement 把非空的放置覆盖写到分支会话上（两种 store 与 webapi 共用）。
//
// 只覆盖非空字段：默认 fork 的 placement 是零值，此时分支完全继承父会话。
// 「在新 worktree 中分叉」时调用方给出 WorkspacePath（新 worktree cwd）、
// WorktreeRoot 与 WorktreeLog；ProjectRoot 通常继承父会话（源仓库），
// 父会话是普通任务时由调用方显式给出。
func ApplyForkPlacement(branch *Session, placement ForkPlacement) {
	if branch == nil {
		return
	}
	if v := strings.TrimSpace(placement.WorkspacePath); v != "" {
		branch.WorkspacePath = v
	}
	if v := strings.TrimSpace(placement.ProjectRoot); v != "" {
		branch.ProjectRoot = v
	}
	if v := strings.TrimSpace(placement.WorktreeRoot); v != "" {
		branch.WorktreeRoot = v
	}
	if v := strings.TrimSpace(placement.WorktreeLog); v != "" {
		branch.WorktreeLog = v
	}
}

// ForkSideChatSession 实现 Store 契约：从父会话最近稳定边界分叉辅助侧栏对话。
func (s *SessionStore) ForkSideChatSession(parentID string) (*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	src, err := s.loadLocked(parentID)
	if err != nil {
		return nil, err
	}
	boundary := StableForkBoundary(src.Messages)
	if boundary <= 0 {
		return nil, fmt.Errorf("cannot fork side chat from session %q: no stable boundary (parent may be mid-turn)", parentID)
	}
	cloned, err := cloneMessages(src.Messages[:boundary])
	if err != nil {
		return nil, err
	}

	now := time.Now()
	branchID := fmt.Sprintf("sess_%d", now.UnixNano())
	// 消息 ID 必须重分配：JSON 存储不共享主键，但保持两种 store 行为一致，
	// 也便于压缩边界按 ID 定位。
	for i := range cloned {
		cloned[i].ID = fmt.Sprintf("%s_m%d", branchID, i)
	}

	n := 1
	for {
		candidate := fmt.Sprintf("辅助对话 %d", n)
		if !s.titleExistsLocked(candidate) {
			break
		}
		n++
	}

	branch := &Session{
		ID:                branchID,
		Title:             fmt.Sprintf("辅助对话 %d", n),
		TitleSource:       TitleSourceCustom,
		WorkspacePath:     src.WorkspacePath,
		ProjectID:         src.ProjectID,
		GroupID:           src.GroupID,
		ParentSessionID:   src.ID,
		TaskType:          SideChatTaskType,
		ForkBoundaryCount: boundary,
		CreatedAt:         now,
		UpdatedAt:         now,
		Messages:          cloned,
		ProviderID:        src.ProviderID,
		ModelID:           src.ModelID,
		ReasoningLevel:    src.ReasoningLevel,
		PermissionMode:    src.PermissionMode,
		PlanEnabled:       src.PlanEnabled,
		// 与 ForkSession 同一口径：辅助对话也继承项目身份与 worktree 标识。
		ProjectRoot:      src.ProjectRoot,
		WorktreeRoot:     src.WorktreeRoot,
		KnowledgeBaseIDs: append([]string(nil), src.KnowledgeBaseIDs...),
	}
	// 继承前缀覆盖的历史可能与父会话的压缩边界不一致：按「无压缩」重建，
	// 让继承内容完整呈现给模型（辅助对话只参考，不续跑父任务）。
	InvalidateCompaction(branch)
	if err := s.saveLocked(branch); err != nil {
		return nil, err
	}
	return branch.Clone(), nil
}

// titleExistsLocked 判断是否已有同名会话（辅助对话编号复用需要）。调用方需持有 s.mu。
func (s *SessionStore) titleExistsLocked(title string) bool {
	if entries, err := os.ReadDir(s.baseDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			data, err := os.ReadFile(filepath.Join(s.baseDir, e.Name()))
			if err != nil {
				continue
			}
			var meta struct {
				Title string `json:"title"`
			}
			if json.Unmarshal(data, &meta) == nil && meta.Title == title {
				return true
			}
		}
	}
	return false
}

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

// TruncateTurnUsages 丢弃前 keep 轮之后的用量记录（JSON 实现的 Store 契约）。
func (s *SessionStore) TruncateTurnUsages(sessionID string, keep int) error {
	if sessionID == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, err := s.loadLocked(sessionID)
	if err != nil {
		return err
	}
	if keep < 0 {
		keep = 0
	}
	if keep >= len(sess.TurnUsages) {
		return nil
	}
	sess.TurnUsages = KeepTurnUsages(sess.TurnUsages, keep)
	sess.UpdatedAt = time.Now()
	return s.saveLocked(sess)
}

// sessionToMeta 从完整 Session 提炼轻量级列表展示元数据
func sessionToMeta(sess *Session) SessionMeta {
	return SessionMeta{
		ID:               sess.ID,
		Title:            sess.Title,
		WorkspacePath:    sess.WorkspacePath,
		ProjectID:        sess.ProjectID,
		GroupID:          sess.GroupID,
		ParentSessionID:  sess.ParentSessionID,
		TaskType:         sess.TaskType,
		SubagentID:       sess.SubagentID,
		SubagentType:     sess.SubagentType,
		ParentToolCallID: sess.ParentToolCallID,
		SubagentStatus:   sess.SubagentStatus,
		ProjectRoot:      sess.ProjectRoot,
		WorktreeRoot:     sess.WorktreeRoot,
		Pinned:           sess.Pinned,
		Unread:           sess.Unread,
		Archived:         sess.Archived,
		MessageCount:     len(sess.Messages),
		CreatedAt:        sess.CreatedAt,
		UpdatedAt:        sess.UpdatedAt,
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
	// 旧版技能展开消息没有 DisplayText：加载时按固定模板补回 `/name args`。
	BackfillDisplayText(sess.Messages)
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
	// 用户手动重命名后，自动命名不得再覆盖（见 UpdateGeneratedTitle）。
	sess.TitleSource = TitleSourceCustom
	sess.UpdatedAt = time.Now()
	return s.saveLocked(sess)
}

// UpdateGeneratedTitle 以 CAS 方式写入模型生成的标题。
// 仅当会话仍存在、标题仍是 expectedTitle、且 titleSource 允许自动命名时更新；
// 返回是否真的写回（用户已重命名 / 已生成过 / 标题已变时返回 false，不报错）。
func (s *SessionStore) UpdateGeneratedTitle(id, expectedTitle, newTitle string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, err := s.loadLocked(id)
	if err != nil {
		return false, err
	}
	if !sess.AcceptsGeneratedTitle() || sess.Title != expectedTitle {
		return false, nil
	}
	sess.Title = newTitle
	sess.TitleSource = TitleSourceGenerated
	sess.UpdatedAt = time.Now()
	return true, s.saveLocked(sess)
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

// UpdateSessionWorkspacePath 改写会话的工作目录。
//
// 用途：用户改了项目的源文件夹，原本指向旧目录的会话必须跟着走，
// 否则下一条消息会在一个已不存在的 cwd 上启动工具。
// 只动 WorkspacePath：worktree 会话的 cwd 不是项目主目录，路径比对不会命中它。
func (s *SessionStore) UpdateSessionWorkspacePath(id, workspacePath string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, err := s.loadLocked(id)
	if err != nil {
		return err
	}
	sess.WorkspacePath = workspacePath
	sess.UpdatedAt = time.Now()
	return s.saveLocked(sess)
}

// ListSessions 列出主任务会话元数据，按置顶优先 + 更新时间倒序排序。
// 默认排除辅助侧栏对话（语义见 sqlite 实现的注释）。基于内存索引秒级返回，
// 彻底杜绝 UI 渲染循环每帧遍历磁盘与全量反序列化。
func (s *SessionStore) ListSessions() ([]SessionMeta, error) {
	return s.listSessions(listMainTasksOnly)
}

// ListSessionsIncludingSideChats 返回包含辅助侧栏对话在内的全部会话元数据。
func (s *SessionStore) ListSessionsIncludingSideChats() ([]SessionMeta, error) {
	return s.listSessions(listIncludingSideChats)
}

// ListSubagentSessions 列出某个父会话派生的子智能体子会话（按创建时间正序）。
//
// 实现走内存索引，不需要读盘；排序用 UpdatedAt 正序，让 UI 的列表与
// 「父轮里 Agent 工具出现的先后」一致（子会话在 Spawn 时创建，之后只被
// 自己续跑更新，不会因父会话变动而乱序）。
func (s *SessionStore) ListSubagentSessions(parentSessionID string) ([]SessionMeta, error) {
	if strings.TrimSpace(parentSessionID) == "" {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.ensureCacheLoadedLocked(); err != nil {
		return nil, err
	}

	list := make([]SessionMeta, 0, 4)
	for _, m := range s.metaCache {
		if m.IsSubagent() && m.ParentSessionID == parentSessionID {
			list = append(list, m)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		// 子会话按创建时间正序：与父轮里 Agent 工具调用的先后一致。
		// CreatedAt 是后补字段，旧数据为零值时用 UpdatedAt 兜底，
		// 否则所有历史子会话会挤在 0001-01-01 同一秒，顺序变成随机的。
		ti, tj := list[i].CreatedAt, list[j].CreatedAt
		if ti.IsZero() {
			ti = list[i].UpdatedAt
		}
		if tj.IsZero() {
			tj = list[j].UpdatedAt
		}
		return ti.Before(tj)
	})
	return list, nil
}

func (s *SessionStore) listSessions(filter sessionListFilter) ([]SessionMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.ensureCacheLoadedLocked(); err != nil {
		return nil, err
	}

	list := make([]SessionMeta, 0, len(s.metaCache))
	for _, m := range s.metaCache {
		if filter == listMainTasksOnly && m.IsAuxiliary() {
			continue
		}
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

// DeleteSession 删除指定会话，并级联删除它派生的子智能体子会话。
//
// 为什么要级联：子会话是「父会话某次 Agent 调用的执行记录」，父会话没了
// 它既没有入口也没有意义，留一堆孤儿 JSON 会让下次启动的索引扫描变慢。
// 辅助侧栏对话不在这里级联——它的生命周期由关闭 tab 单独管理。
func (s *SessionStore) DeleteSession(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.ensureCacheLoadedLocked(); err != nil {
		return err
	}
	children := make([]string, 0, 4)
	for _, m := range s.metaCache {
		if (m.IsSubagent() || m.IsSideChat()) && m.ParentSessionID == id {
			children = append(children, m.ID)
		}
	}
	for _, childID := range children {
		if err := s.deleteSessionLocked(childID); err != nil {
			return err
		}
	}
	return s.deleteSessionLocked(id)
}

// deleteSessionLocked 删除单个会话文件与它占用的全部内存索引项。
// 调用方需持有 s.mu。
func (s *SessionStore) deleteSessionLocked(id string) error {
	if id == "" {
		return nil
	}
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
