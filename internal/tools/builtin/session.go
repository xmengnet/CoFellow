package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/tools"
)

// 本文件实现 ReadSession：按 id 读取另一段会话（任务）的摘要或历史消息。
//
// 对齐原版 ZCode 的会话引用链路：输入框里插入的 `#sess_…` 只是纯文本引用，
// 不会自动展开；轮次开始时由内核对引用 id 注入一条模型可见提醒，模型再按需
// 调用本工具。原版对应 packages/session-control 的 ReadSession（view=summary|
// messages、offset 分页、32 KiB 输出预算、只在根会话注册）。
//
// 与 buddy 的 GetChatHistory 的区别：那个工具只挂在伙伴 canonical 会话上，
// 普通任务拿不到；本工具是根会话的通用能力，子代理仍被排除（见 subagent
// 的 blockedChildTools）。

const (
	// readSessionDefaultLimit / readSessionMaxLimit 对齐原版 paginationShape。
	readSessionDefaultLimit = 50
	readSessionMaxLimit     = 200
	// readSessionMaxMessageRunes 限制单条消息正文；超长工具输出（bash 全量日志）
	// 直接用一条消息撑爆整页，后续消息就再也读不到了。
	readSessionMaxMessageRunes = 4000
	// readSessionTextBudgetBytes 是整页正文预算（不含 JSON 结构）。
	// 必须小于调度器的 ToolOutputCapBytes(8 KiB)，否则结果会被统一裁剪成头尾两段。
	readSessionTextBudgetBytes = 6 * 1024
)

// ReadSessionTool 读取本机会话库中的指定会话。
type ReadSessionTool struct{ store session.Store }

// NewReadSessionTool 创建 ReadSession 工具。store 为 nil 时工具照常注册，
// 调用会返回明确的不可用错误（无头测试/初始化失败的兜底）。
func NewReadSessionTool(store session.Store) *ReadSessionTool {
	return &ReadSessionTool{store: store}
}

// ReadSessionInput 是模型可见入参。字段名与内置工具一致使用 snake_case。
type ReadSessionInput struct {
	SessionID string `json:"session_id"`
	View      string `json:"view"`
	Cursor    string `json:"cursor,omitempty"`
	Limit     int    `json:"limit,omitempty"`
}

// Metadata 声明元数据。只读、可并发、低风险：不执行目标会话、不改状态。
func (t *ReadSessionTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           "ReadSession",
		Category:       "会话引用",
		DisplayTitle:   "读会话",
		Icon:           "file-text",
		Description:    "读取某个会话（任务）的摘要或历史消息，用于用户用 #会话引用 另一段对话时按需取背景。view=summary 返回标题、工作区与更新时间；view=messages 按时间顺序分页返回消息正文（默认 50 条、最多 200 条，超长正文会截断）。只读：不执行目标会话、不切换、不标记已读。",
		ReadOnly:       true,
		Destructive:    false,
		ConcurrentSafe: true,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"session_id": map[string]interface{}{
					"type":        "string",
					"description": "要读取的会话 id（canonical，形如 sess_… / session_…）",
				},
				"view": map[string]interface{}{
					"type":        "string",
					"enum":        []string{"summary", "messages"},
					"description": "summary 只返回摘要；messages 返回历史消息（可配合 cursor 翻页）。",
				},
				"cursor": map[string]interface{}{
					"type":        "string",
					"description": "上一页返回的 nextCursor，原样传回；第一页省略。",
				},
				"limit": map[string]interface{}{
					"type":        "integer",
					"description": "本页最多返回多少条消息，默认 50，最大 200。",
				},
			},
			"required": []string{"session_id", "view"},
		},
	}
}

// readSessionRef 是会话身份，对齐原版 sessionRef 的最小字段。
type readSessionRef struct {
	SessionID     string `json:"sessionId"`
	WorkspacePath string `json:"workspacePath,omitempty"`
}

type readSessionSummary struct {
	View         string         `json:"view"`
	Session      readSessionRef `json:"session"`
	Title        string         `json:"title"`
	UpdatedAt    string         `json:"updatedAt,omitempty"`
	MessageCount int            `json:"messageCount"`
	Archived     bool           `json:"archived,omitempty"`
	Pinned       bool           `json:"pinned,omitempty"`
}

type readSessionMessage struct {
	ID   string `json:"id"`
	Role string `json:"role"`
	Text string `json:"text"`
}

type readSessionMessages struct {
	View       string               `json:"view"`
	Session    readSessionRef       `json:"session"`
	Messages   []readSessionMessage `json:"messages"`
	NextCursor string               `json:"nextCursor,omitempty"`
	Truncated  bool                 `json:"truncated,omitempty"`
}

// Execute 读取目标会话。
func (t *ReadSessionTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var input ReadSessionInput
	if err := json.Unmarshal(rawInput, &input); err != nil {
		return "", fmt.Errorf("invalid ReadSession input: %w", err)
	}
	sessionID := strings.TrimSpace(input.SessionID)
	if !isSessionRefID(sessionID) {
		return "", fmt.Errorf("invalid session_id %q: expected a canonical sess_/session_ id", input.SessionID)
	}
	if input.View != "summary" && input.View != "messages" {
		return "", fmt.Errorf("invalid view %q: expected summary or messages", input.View)
	}
	if t.store == nil {
		return "", fmt.Errorf("session store unavailable")
	}
	sess, err := t.store.LoadSession(sessionID)
	if err != nil {
		return "", fmt.Errorf("read session %s: %w", sessionID, err)
	}
	if sess == nil {
		return "", fmt.Errorf("session %s not found", sessionID)
	}
	ref := readSessionRef{SessionID: sess.ID, WorkspacePath: sess.WorkspacePath}

	if input.View == "summary" {
		summary := readSessionSummary{
			View:         "summary",
			Session:      ref,
			Title:        sess.Title,
			MessageCount: len(sess.Messages),
			Archived:     sess.Archived,
			Pinned:       sess.Pinned,
		}
		if !sess.UpdatedAt.IsZero() {
			summary.UpdatedAt = sess.UpdatedAt.Format("2006-01-02T15:04:05Z07:00")
		}
		raw, err := json.Marshal(summary)
		if err != nil {
			return "", fmt.Errorf("marshal session summary: %w", err)
		}
		return string(raw), nil
	}

	offset, err := parseSessionPageCursor(input.Cursor)
	if err != nil {
		return "", err
	}
	limit := input.Limit
	if limit <= 0 {
		limit = readSessionDefaultLimit
	}
	if limit > readSessionMaxLimit {
		limit = readSessionMaxLimit
	}

	visible := visibleSessionMessages(sess.Messages)
	if offset > len(visible) {
		return "", fmt.Errorf("invalid cursor: offset %d exceeds %d visible messages", offset, len(visible))
	}

	out := readSessionMessages{
		View:     "messages",
		Session:  ref,
		Messages: make([]readSessionMessage, 0, limit),
	}
	budget := readSessionTextBudgetBytes
	index := offset
	for index < len(visible) && len(out.Messages) < limit {
		message := visible[index]
		text := strings.TrimSpace(message.Content.PlainText())
		if text == "" {
			// 只有工具调用的 assistant 消息没有正文：给模型留一个空壳只会白占一页。
			index++
			continue
		}
		if capped := truncateSessionRunes(text, readSessionMaxMessageRunes); len(capped) != len(text) {
			text = capped
			out.Truncated = true
		}
		if budget <= 0 {
			// 预算用完仍是下一页的起点；当前消息不能被半截塞进来。
			break
		}
		if len(text) > budget {
			text = truncateSessionBytes(text, budget)
			out.Truncated = true
		}
		budget -= len(text)
		out.Messages = append(out.Messages, readSessionMessage{
			ID:   message.ID,
			Role: string(message.Role),
			Text: text,
		})
		index++
	}
	if index < len(visible) {
		out.NextCursor = fmt.Sprintf("offset:%d", index)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return "", fmt.Errorf("marshal session messages: %w", err)
	}
	return string(raw), nil
}

// visibleSessionMessages 返回「用户在界面上看到的那条对话」。
//
// transcript 只增不删，里面混着 Host 注入的 synthetic 提醒与压缩摘要：
//   - Synthetic 消息 UI 不渲染，读给模型只会被误当成用户说过的话；
//   - CompactSummary 是压缩产物，界面只显示「上下文已压缩」提示。
//
// 与 session.ProjectActiveContext 不同：这里读完整 transcript（原版的读取语义），
// 不做压缩投影——引用方要看的是当时真实发生的对话。
func visibleSessionMessages(messages []types.ModelMessage) []types.ModelMessage {
	out := make([]types.ModelMessage, 0, len(messages))
	for _, message := range messages {
		if message.Synthetic || message.CompactSummary {
			continue
		}
		out = append(out, message)
	}
	return out
}

// isSessionRefID 只接受 canonical 会话 id，拒绝模型编造的标题或路径。
// 原版 regex 允许旧 Host 的 session_ 前缀与点号后缀，这里保持一致。
func isSessionRefID(id string) bool {
	if !strings.HasPrefix(id, "sess_") && !strings.HasPrefix(id, "session_") {
		return false
	}
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			continue
		}
		if r == '_' || r == '-' || r == '.' {
			continue
		}
		return false
	}
	return true
}

func parseSessionPageCursor(cursor string) (int, error) {
	trimmed := strings.TrimSpace(cursor)
	if trimmed == "" {
		return 0, nil
	}
	if !strings.HasPrefix(trimmed, "offset:") {
		return 0, fmt.Errorf("invalid cursor %q: expected offset:<n>", cursor)
	}
	offset, err := strconv.Atoi(strings.TrimPrefix(trimmed, "offset:"))
	if err != nil || offset < 0 {
		return 0, fmt.Errorf("invalid cursor %q: expected offset:<n>", cursor)
	}
	return offset, nil
}

// truncateSessionRunes 按码点截断，避免切坏多字节字符。
func truncateSessionRunes(text string, max int) string {
	if max <= 0 || utf8.RuneCountInString(text) <= max {
		return text
	}
	runes := []rune(text)
	return string(runes[:max])
}

// truncateSessionBytes 按字节预算截断并保持合法 UTF-8。
func truncateSessionBytes(text string, max int) string {
	if max <= 0 {
		return ""
	}
	if len(text) <= max {
		return text
	}
	for max > 0 && !utf8.RuneStart(text[max]) {
		max--
	}
	return text[:max]
}
