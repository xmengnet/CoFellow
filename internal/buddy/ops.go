package buddy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	agentservice "liyp.cc/cofellow/internal/agent/service"
	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// ops.go：伙伴的跨会话业务动作（工具面背后的领域逻辑）。
//
// 所有跨会话写操作都走 AgentService 的 Submit / Interrupt / Steer，
// 不直接改会话消息——那会绕开 seat 队列与落盘收尾。

const (
	defaultListLimit    = 20
	maxListLimit        = 50
	defaultHistoryLimit = 30
	maxHistoryLimit     = 200
	historyMaxBytes     = 64 << 10
	digestTextRunes     = 800
	reportMaxArtifacts  = 20
)

// reportRequestSuffix 追加在新建任务 brief 末尾的回报要求。
//
// 这是提示词提示，不是安全边界：委派任务的工具面里只有 ReportToBuddy，
// 目标由宿主注入，模型改不了。
const reportRequestSuffix = "\n\n---\n" +
	"完成后请调用 ReportToBuddy 把结果发回开启本任务的伙伴对话：" +
	"结论一句话、改了什么（文件/链接）、怎么验证、还剩什么或需要谁拍板。"

// dispatchOrigin 组装「伙伴派活」的消息来源。
//
// 来源由宿主盖章，模型改不了：工具入参里没有来源字段（见 tools.go SendToSessionInput）。
// SessionID 记伙伴主会话，便于 UI 跳回；名字与标题用当前 Profile 快照，
// 伙伴改名或删除后标签仍可读（docs/kernel/cross-session-message-origin-spec.md §2.1）。
func (s *Service) dispatchOrigin(ctx context.Context, buddyID string) *types.MessageOrigin {
	origin := &types.MessageOrigin{Kind: types.OriginKindBuddyDispatch, BuddyID: buddyID}
	// 取不到身份不是失败：宁可少一个名字，也不能让派活本身失败。
	if p, err := s.Get(ctx, buddyID); err == nil && p != nil {
		origin.BuddyName = p.DisplayName
		origin.SessionTitle = p.DisplayName
		origin.SessionID = p.CanonicalSessionID
	}
	return origin
}

// reportOrigin 组装「委派任务回报」的消息来源。
//
// 回报的发送方是那件任务本身，所以 SessionID/Title 指向任务会话；
// 伙伴身份保留下来，供伙伴侧标签显示它属于哪位伙伴。
func (s *Service) reportOrigin(ctx context.Context, buddyID, taskSessionID string) *types.MessageOrigin {
	origin := &types.MessageOrigin{
		Kind:      types.OriginKindBuddyReport,
		SessionID: taskSessionID,
		BuddyID:   buddyID,
	}
	if p, err := s.Get(ctx, buddyID); err == nil && p != nil {
		origin.BuddyName = p.DisplayName
	}
	// 任务会话标题用快照：任务随后可能被改名或归档。
	if sess, err := s.sessions.LoadSession(taskSessionID); err == nil && sess != nil {
		origin.SessionTitle = sess.Title
	}
	return origin
}

// SendToSession 实现“发消息 / 开任务”。
func (s *Service) SendToSession(ctx context.Context, buddyID, defaultWorkspace string, in SendToSessionInput) (SendToSessionResult, error) {
	message := strings.TrimSpace(in.Message)
	if message == "" {
		return SendToSessionResult{}, fmt.Errorf("message is required")
	}

	// jump：发给已有任务。
	if target := strings.TrimSpace(in.TargetSessionID); target != "" {
		sess, err := s.sessions.LoadSession(target)
		if err != nil || sess == nil {
			return SendToSessionResult{}, fmt.Errorf("target session %q not found", target)
		}
		if sess.Archived {
			return SendToSessionResult{}, fmt.Errorf("target session %q is archived", target)
		}
		res, err := s.agent.Submit(ctx, agentservice.Submission{
			SessionID:   target,
			Content:     types.NewTextContent(message),
			DisplayText: message,
			Channel:     "buddy:" + buddyID,
			Origin:      s.dispatchOrigin(ctx, buddyID),
		})
		if err != nil {
			return SendToSessionResult{}, err
		}
		return SendToSessionResult{
			TargetSessionID: target,
			Title:           sess.Title,
			Queued:          res.Queued,
			TurnID:          res.TurnID,
			Workspace:       sess.WorkspacePath,
		}, nil
	}

	// create：新建普通任务。
	ws := strings.TrimSpace(in.WorkingDir)
	if ws == "" {
		ws = strings.TrimSpace(in.ProjectPath)
	}
	if ws == "" {
		ws = defaultWorkspace
	}
	ws, err := ensureWorkspace(ws)
	if err != nil {
		return SendToSessionResult{}, err
	}
	projectID, projectNote := s.resolveProject(in.ProjectPath, ws)

	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = agentservice.DeriveTitle(message)
	}
	sess, err := s.agent.CreateSession(ctx, agentservice.CreateSessionRequest{
		WorkspacePath: ws,
		Title:         title,
		ProjectID:     projectID,
		Channel:       "buddy:" + buddyID,
		DisplayText:   message,
	})
	if err != nil {
		return SendToSessionResult{}, err
	}
	// 来源标记 + 项目根：记忆库、项目技能与设置都按项目根隔离。
	sess.TaskType = session.BuddyTaskType
	sess.ProjectRoot = ws
	if err := s.sessions.SaveSession(sess); err != nil {
		return SendToSessionResult{}, fmt.Errorf("mark buddy task: %w", err)
	}
	if err := s.store.LinkSession(ctx, &Link{
		BuddyID:   buddyID,
		SessionID: sess.ID,
		Role:      RoleDelegation,
	}); err != nil {
		return SendToSessionResult{}, err
	}

	res, err := s.agent.Submit(ctx, agentservice.Submission{
		SessionID: sess.ID,
		// Content 带回报要求（模型读），DisplayText 只放原文（UI 与标题读）。
		Content:     types.NewTextContent(message + reportRequestSuffix),
		DisplayText: message,
		Channel:     "buddy:" + buddyID,
		Origin:      s.dispatchOrigin(ctx, buddyID),
	})
	if err != nil {
		return SendToSessionResult{TargetSessionID: sess.ID, Title: title, Created: true, Workspace: ws},
			fmt.Errorf("task %q was created but the first turn was not started: %w", sess.ID, err)
	}
	return SendToSessionResult{
		TargetSessionID: sess.ID,
		Title:           title,
		Created:         true,
		Queued:          res.Queued,
		TurnID:          res.TurnID,
		ProjectID:       projectID,
		ProjectNote:     projectNote,
		Workspace:       ws,
	}, nil
}

// resolveProject 把项目目录解析成已登记的项目 id。
//
// 目录已登记就用它的 id；没登记不拒绝任务，只在回执里说明（区别于 Cindy
// 的 fail-closed——CoFellow 允许不绑项目的普通任务，但要让模型看见归属）。
func (s *Service) resolveProject(projectPath, workspace string) (string, string) {
	if s.projects == nil {
		return "", ""
	}
	list, err := s.projects.ListProjects()
	if err != nil {
		return "", ""
	}
	absOf := func(p string) string {
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
		return p
	}
	if requested := strings.TrimSpace(projectPath); requested != "" {
		want := absOf(requested)
		for _, p := range list {
			if p != nil && absOf(p.Path) == want {
				return p.ID, ""
			}
		}
		return "", "project_path 未登记为项目，任务不会绑定项目；如需归属，请先把该目录添加为项目。"
	}
	// 只给了 working_dir：选包含它的项目。
	target := absOf(workspace)
	for _, p := range list {
		if p == nil {
			continue
		}
		root := absOf(p.Path)
		if root != "" && (target == root || strings.HasPrefix(target, root+string(filepath.Separator))) {
			return p.ID, "任务按 working_dir 归入包含它的项目；如需指定其它项目请传 project_path。"
		}
	}
	return "", ""
}

// SessionSummary 是 ListSessions 的一行。
type SessionSummary struct {
	ID            string    `json:"id"`
	Title         string    `json:"title"`
	TaskType      string    `json:"taskType,omitempty"`
	WorkspacePath string    `json:"workspacePath,omitempty"`
	ProjectID     string    `json:"projectId,omitempty"`
	Archived      bool      `json:"archived"`
	UpdatedAt     time.Time `json:"updatedAt"`
	MessageCount  int       `json:"messageCount"`
}

// ListSessions 列出本机任务（不含辅助侧栏对话）。
func (s *Service) ListSessions(ctx context.Context, archived bool, projectPath, query string, limit int) ([]SessionSummary, error) {
	metas, err := s.sessions.ListSessions()
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = defaultListLimit
	}
	if limit > maxListLimit {
		limit = maxListLimit
	}
	var projectAbs string
	if p := strings.TrimSpace(projectPath); p != "" {
		projectAbs, _ = filepath.Abs(p)
	}
	q := strings.ToLower(strings.TrimSpace(query))

	out := make([]SessionSummary, 0, limit)
	for _, m := range metas {
		if m.Archived != archived {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(m.Title), q) {
			continue
		}
		if projectAbs != "" {
			root := m.ProjectRoot
			if root == "" {
				root = m.WorkspacePath
			}
			if abs, err := filepath.Abs(root); err != nil || (abs != projectAbs && !strings.HasPrefix(abs, projectAbs+string(filepath.Separator))) {
				continue
			}
		}
		out = append(out, SessionSummary{
			ID:            m.ID,
			Title:         m.Title,
			TaskType:      m.TaskType,
			WorkspacePath: m.WorkspacePath,
			ProjectID:     m.ProjectID,
			Archived:      m.Archived,
			UpdatedAt:     m.UpdatedAt,
			MessageCount:  m.MessageCount,
		})
		if len(out) >= limit {
			break
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out, nil
}

// HistoryMessage 是 GetChatHistory 的一条消息。
type HistoryMessage struct {
	Role      string    `json:"role"`
	Text      string    `json:"text,omitempty"`
	ToolCalls []string  `json:"toolCalls,omitempty"`
	At        time.Time `json:"at,omitempty"`
}

// History 是 GetChatHistory 的输出。
type History struct {
	SessionID string           `json:"sessionId"`
	Title     string           `json:"title"`
	Messages  []HistoryMessage `json:"messages"`
	Truncated bool             `json:"truncated"`
}

// ChatHistory 从最近往前读会话历史，正文与总量都有上限。
func (s *Service) ChatHistory(ctx context.Context, sessionID string, limit int, roles []string) (History, error) {
	sess, err := s.sessions.LoadSession(sessionID)
	if err != nil || sess == nil {
		return History{}, fmt.Errorf("session %q not found", sessionID)
	}
	if limit <= 0 {
		limit = defaultHistoryLimit
	}
	if limit > maxHistoryLimit {
		limit = maxHistoryLimit
	}
	allow := map[string]bool{}
	for _, r := range roles {
		allow[strings.TrimSpace(r)] = true
	}

	out := History{SessionID: sessionID, Title: sess.Title}
	budget := historyMaxBytes
	for i := len(sess.Messages) - 1; i >= 0 && len(out.Messages) < limit; i-- {
		m := sess.Messages[i]
		role := string(m.Role)
		if len(allow) > 0 && !allow[role] {
			continue
		}
		text := m.Content.Text
		if text == "" && len(m.ToolCalls) == 0 {
			continue
		}
		text = truncateRunes(text, 4000)
		if len(text) > budget {
			text = truncateRunes(text, budget)
			out.Truncated = true
		}
		budget -= len(text)
		msg := HistoryMessage{Role: role, Text: text, At: m.CreatedAt}
		for _, tc := range m.ToolCalls {
			msg.ToolCalls = append(msg.ToolCalls, tc.Name)
		}
		out.Messages = append(out.Messages, msg)
		if budget <= 0 {
			out.Truncated = true
			break
		}
	}
	// 收集顺序是从近到远；输出按时间正序，模型更好读。
	for i, j := 0, len(out.Messages)-1; i < j; i, j = i+1, j-1 {
		out.Messages[i], out.Messages[j] = out.Messages[j], out.Messages[i]
	}
	return out, nil
}

// DigestInteraction 是摘要里的待处理交互（不含完整 payload）。
type DigestInteraction struct {
	Kind      string `json:"kind"`
	RequestID string `json:"requestId"`
}

// Digest 是 GetTaskDigest 的输出（有界）。
type Digest struct {
	SessionID     string              `json:"sessionId"`
	Title         string              `json:"title"`
	TaskType      string              `json:"taskType,omitempty"`
	Archived      bool                `json:"archived"`
	UpdatedAt     time.Time           `json:"updatedAt,omitempty"`
	LastUser      string              `json:"lastUser,omitempty"`
	LastAssistant string              `json:"lastAssistant,omitempty"`
	Pending       []DigestInteraction `json:"pendingInteractions,omitempty"`
	Usage         *types.TokenUsage   `json:"usage,omitempty"`
}

// Digest 返回任务的有界摘要：状态、最近往来、待处理交互与用量。
func (s *Service) Digest(ctx context.Context, sessionID string) (Digest, error) {
	snap, err := s.agent.Snapshot(sessionID)
	if err != nil {
		return Digest{}, err
	}
	sess := snap.Session
	if sess == nil {
		return Digest{}, fmt.Errorf("session %q not found", sessionID)
	}
	out := Digest{
		SessionID: sess.ID,
		Title:     sess.Title,
		TaskType:  sess.TaskType,
		Archived:  sess.Archived,
		UpdatedAt: sess.UpdatedAt,
		Usage:     sess.Usage,
	}
	for i := len(sess.Messages) - 1; i >= 0; i-- {
		m := sess.Messages[i]
		text := strings.TrimSpace(m.Content.Text)
		if text == "" {
			continue
		}
		if m.Role == types.RoleUser && out.LastUser == "" {
			if text == "[Request interrupted by user]" {
				continue
			}
			out.LastUser = truncateRunes(text, digestTextRunes)
		}
		if m.Role == types.RoleAssistant && out.LastAssistant == "" {
			out.LastAssistant = truncateRunes(text, digestTextRunes)
		}
		if out.LastUser != "" && out.LastAssistant != "" {
			break
		}
	}
	for _, p := range snap.PendingInteractions {
		out.Pending = append(out.Pending, DigestInteraction{Kind: p.Kind, RequestID: p.RequestID})
	}
	return out, nil
}

// Steer 向运行中的任务注入引导消息。
func (s *Service) Steer(ctx context.Context, sessionID, message string) error {
	if strings.TrimSpace(sessionID) == "" {
		return fmt.Errorf("target_session_id is required")
	}
	if strings.TrimSpace(message) == "" {
		return fmt.Errorf("message is required")
	}
	return s.agent.Steer(sessionID, types.NewTextContent(message))
}

// Stop 停止某个任务当前轮。
func (s *Service) Stop(ctx context.Context, sessionID string) error {
	if strings.TrimSpace(sessionID) == "" {
		return fmt.Errorf("target_session_id is required")
	}
	return s.agent.InterruptWithReason(sessionID, agentsession.InterruptReasonBuddyStop)
}

// Report 把任务结果发回伙伴主会话。
//
// 正文只放回报原文，**不再**拼 `[来自任务 xxx]`：来源改由 Origin 承载，
// 写给模型的说明由内核在派发那一刻前置（wire-only，见 origin spec §4.2）。
// 幂等键由「任务 id + 回报内容哈希」生成，同一回报在进程内重试不会产生
// 两条消息（跨重启的持久幂等在接 IM 前不做）。
func (s *Service) Report(ctx context.Context, buddyID, canonicalSessionID, taskSessionID string, in ReportToBuddyInput) error {
	summary := strings.TrimSpace(in.Summary)
	if summary == "" {
		return fmt.Errorf("summary is required")
	}
	artifacts := in.Artifacts
	if len(artifacts) > reportMaxArtifacts {
		artifacts = artifacts[:reportMaxArtifacts]
	}

	var b strings.Builder
	b.WriteString(summary)
	if len(artifacts) > 0 {
		b.WriteString("\n\n产物：\n")
		for _, a := range artifacts {
			if a = strings.TrimSpace(a); a != "" {
				b.WriteString("- ")
				b.WriteString(a)
				b.WriteString("\n")
			}
		}
	}
	body := b.String()

	canonical, err := s.sessions.LoadSession(canonicalSessionID)
	if err != nil || canonical == nil {
		return fmt.Errorf("buddy session %q not found", canonicalSessionID)
	}
	if canonical.Archived {
		return fmt.Errorf("buddy session %q is archived", canonicalSessionID)
	}

	sum := sha256.Sum256([]byte(summary + "\x00" + strings.Join(artifacts, "\x00")))
	_, err = s.agent.Submit(ctx, agentservice.Submission{
		SessionID:      canonicalSessionID,
		Content:        types.NewTextContent(body),
		DisplayText:    summary,
		Channel:        "buddy-report",
		Origin:         s.reportOrigin(ctx, buddyID, taskSessionID),
		Delivery:       agentsession.DeliveryQueue,
		IdempotencyKey: "report:" + taskSessionID + ":" + hex.EncodeToString(sum[:8]),
	})
	return err
}
