package service

// session_ops.go：会话创建（kernel-ui-decoupling-spec.md §4.1.1）。
// Bot 的「新会话」与手机的「新任务」都走这里，不各自调 SessionStore。

import (
	"context"
	"fmt"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/session"
)

// CreateSessionRequest 创建会话的输入。
type CreateSessionRequest struct {
	// WorkspacePath 会话的工作区路径（文件操作与命令 cwd 的归属）。
	WorkspacePath string
	// Title 为空时按首条输入派生（DeriveTitle）。
	Title string
	// Channel 是创建入口的通道（"bot:telegram" | "web" 等），进审计与回投路由。
	// 与消息级 Origin（谁发的）分开：通道回答「从哪进来」，来源回答「谁写的」。
	Channel string
	// ProjectID / GroupID 项目与分组归属，可空。
	ProjectID string
	GroupID   string
	// DisplayText 标题派生的输入（Title 为空时使用）。
	DisplayText string
}

// CreateSession 创建会话并返回。Store 未接线时返回错误
// （无落盘就没有「会话」实体，调用方应先接存储）。
func (s *Service) CreateSession(_ context.Context, req CreateSessionRequest) (*session.Session, error) {
	if s.deps.Store == nil {
		return nil, fmt.Errorf("service has no session store")
	}
	title := req.Title
	if title == "" {
		title = DeriveTitle(req.DisplayText)
	}
	ws := req.WorkspacePath
	if ws == "" {
		ws = "."
	}
	sess, err := s.deps.Store.CreateSessionWithProject(ws, title, req.ProjectID, req.GroupID)
	if err != nil {
		return nil, fmt.Errorf("create session: %w", err)
	}
	// 记录来源：编辑器（ACP）创建的会话在桌面侧栏里默认不显示，
	// 否则每开一个编辑器线程就往任务列表里塞一条。
	if origin := originOfChannel(req.Channel); origin != "" {
		sess.Origin = origin
		if err := s.deps.Store.SaveSession(sess); err != nil {
			// 来源只是展示维度，写失败不该让建会话失败。
			return sess, nil
		}
	}
	return sess, nil
}

// originOfChannel 把创建通道折算成会话来源。
//
// 只有编辑器（ACP）需要区分：桌面/CLI/自动化/手机都是「本机用户」的会话，
// 共用同一个任务列表。
func originOfChannel(channel string) string {
	if strings.EqualFold(strings.TrimSpace(channel), "acp") {
		return "acp"
	}
	return ""
}

// LoadSession 读会话（Snapshot 之外的轻量入口，供 adapter 轮询标题/归档态）。
func (s *Service) LoadSession(sessionID string) (*session.Session, error) {
	if s.deps.Store == nil {
		return nil, fmt.Errorf("service has no session store")
	}
	sess, err := s.deps.Store.LoadSession(sessionID)
	if err != nil {
		return nil, fmt.Errorf("load session %q: %w", sessionID, err)
	}
	return sess, nil
}

// loadSession 读会话的宽松版（执行路径用）。
// 无 Store 时走进程内内存会话（无头测试/纯内存模式也能跨轮积累历史）；
// 有 Store 但缺条目时返回只带 ID 的占位（不落盘，执行完由收尾路径决定去留）。
func (s *Service) loadSession(sessionID string) *session.Session {
	if s.deps.Store == nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.memSessions == nil {
			s.memSessions = make(map[string]*session.Session)
		}
		if sess, ok := s.memSessions[sessionID]; ok {
			return sess
		}
		sess := &session.Session{ID: sessionID, CreatedAt: time.Now(), UpdatedAt: time.Now()}
		s.memSessions[sessionID] = sess
		return sess
	}
	sess, err := s.deps.Store.LoadSession(sessionID)
	if err != nil || sess == nil {
		return &session.Session{ID: sessionID, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	}
	return sess
}

// TruncateAt 截断会话历史到 index（不含），并落盘。
// 编辑/重试的截断语义由内核拥有（§10.1 A 表 #2）：UI 不再直写 Messages，
// 否则与「执行时从存储加载」的 service 各持一份历史，出现分叉。
func (s *Service) TruncateAt(sessionID string, index int) error {
	sess := s.loadSession(sessionID)
	if sess == nil {
		return fmt.Errorf("session %q not found", sessionID)
	}
	if index < 0 || index > len(sess.Messages) {
		return fmt.Errorf("truncate index %d out of range (0..%d)", index, len(sess.Messages))
	}
	// 用量记录必须与消息一起截断：残留的 error/cancelled 记录会在 hydrate
	// 时被当成孤儿失败轮补回对话（编辑重发后旧「本轮失败」卡还在）。
	keepTurns := session.CountUserTurns(sess.Messages[:index])
	sess.TurnUsages = session.KeepTurnUsages(sess.TurnUsages, keepTurns)
	sess.Messages = sess.Messages[:index:index]
	// 截断可能落回压缩边界之前：此时摘要覆盖的内容已经不存在，
	// 必须失效，否则模型会带着「摘要说做过」但实际被删掉的上下文继续执行。
	session.InvalidateCompaction(sess)
	if s.deps.Store != nil {
		// 先删用量再写消息：SQLite 的 SaveSession 不处理 turn_usages，
		// 反过来会让失败卡在库里多留一轮。
		if truncater, ok := s.deps.Store.(interface {
			TruncateTurnUsages(sessionID string, keep int) error
		}); ok {
			if err := truncater.TruncateTurnUsages(sessionID, keepTurns); err != nil {
				return fmt.Errorf("truncate turn usages for %q: %w", sessionID, err)
			}
		}
		if err := s.deps.Store.SaveSession(sess); err != nil {
			return fmt.Errorf("save truncated session %q: %w", sessionID, err)
		}
	}
	// 被截掉的消息里可能包含动态上下文公告（日期/项目指令/技能/召回增量），
	// 它们已经不在历史里，runner 必须重新公告。
	s.resetRunnerContextAnnouncements(sess)
	return nil
}

// resetRunnerContextAnnouncements 让会话 runner 丢弃「已公告」进度。
//
// 通过可选接口调用：只有真实的 TurnLoop 实现了 ResetContextAnnouncements，
// 测试桩与其它 Runner 不受影响。
func (s *Service) resetRunnerContextAnnouncements(sess *session.Session) {
	if s == nil || sess == nil || s.deps.Runners == nil {
		return
	}
	runner := s.deps.Runners(sess.ID, sess.WorkspacePath)
	if runner == nil {
		return
	}
	if resetter, ok := runner.(interface{ ResetContextAnnouncements() }); ok {
		resetter.ResetContextAnnouncements()
	}
}

// CreateSideChatSession 从父会话的最近稳定边界分叉出一个辅助侧栏对话。
//
// 与普通会话创建的区别：
//   - 继承父会话的工作区、项目归属、模型与权限档位（辅助对话与父任务同一环境）；
//   - TaskType = selection_side_chat，父会话的侧栏列表与全局搜索都会过滤它；
//   - 返回的子会话带 ForkBoundaryCount，首轮请求会插入模型可见边界提醒。
func (s *Service) CreateSideChatSession(_ context.Context, parentID string) (*session.Session, error) {
	if s.deps.Store == nil {
		return nil, fmt.Errorf("service has no session store")
	}
	parentID = strings.TrimSpace(parentID)
	if parentID == "" {
		return nil, fmt.Errorf("side chat requires a parent session id")
	}
	child, err := s.deps.Store.ForkSideChatSession(parentID)
	if err != nil {
		return nil, fmt.Errorf("fork side chat from %q: %w", parentID, err)
	}
	// 会话级授权/模型继承由宿主在 PrepareRunner 时按会话记录生效；
	// 这里只需把子会话的模型选择显式带出，避免依赖父会话的运行时状态。
	if s.deps.SetModelFor != nil && child.ProviderID != "" && child.ModelID != "" {
		s.deps.SetModelFor(child.ID, child.ProviderID, child.ModelID, child.ReasoningLevel)
	}
	if s.deps.SetModeFor != nil && child.PermissionMode != "" {
		s.deps.SetModeFor(child.ID, child.PermissionMode)
	}
	return child, nil
}

// SetSessionMode 切换会话级权限档位（对接 permission.Service.sessionModes）。
// 经 Deps.SetModeFor 注入执行：service 不直接持有 permission.Service，保持依赖方向。
func (s *Service) SetSessionMode(sessionID, mode string) error {
	if s.deps.SetModeFor == nil {
		return fmt.Errorf("service has no mode setter")
	}
	s.deps.SetModeFor(sessionID, mode)
	return nil
}

// SetSessionModel 切换会话的模型选择（下一轮立即生效）。
func (s *Service) SetSessionModel(sessionID, providerID, modelID, reasoning string) error {
	if s.deps.SetModelFor == nil {
		return fmt.Errorf("service has no model setter")
	}
	s.deps.SetModelFor(sessionID, providerID, modelID, reasoning)
	return nil
}
