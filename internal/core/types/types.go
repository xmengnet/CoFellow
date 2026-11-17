package types

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// ContentBlockType 消息内容块类型枚举
type ContentBlockType string

const (
	BlockText         ContentBlockType = "text"
	BlockReasoning    ContentBlockType = "reasoning" // 深度思考内容 (DeepSeek R1 / Claude 3.7)
	BlockImage        ContentBlockType = "image"
	BlockVideo        ContentBlockType = "video"
	BlockFile         ContentBlockType = "file"
	BlockResourceLink ContentBlockType = "resource_link"
)

// ContentBlock 统一多模态/推理内容块
type ContentBlock struct {
	Type            ContentBlockType       `json:"type"`
	Text            string                 `json:"text,omitempty"`
	BlockIndex      *int                   `json:"blockIndex,omitempty"`
	ProviderOptions map[string]interface{} `json:"providerOptions,omitempty"`
	MediaType       string                 `json:"mediaType,omitempty"`
	DataURL         string                 `json:"dataUrl,omitempty"`
	Detail          string                 `json:"detail,omitempty"`
	Name            string                 `json:"name,omitempty"`
	URI             string                 `json:"uri,omitempty"`
}

// ModelMessageContent 联合体：支持纯字符串或结构化内容块切片
type ModelMessageContent struct {
	IsText bool
	Text   string
	Blocks []ContentBlock
}

// UnmarshalJSON 自定义解析，无缝兼容 JSON 字符串和 ContentBlock 数组
func (c *ModelMessageContent) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		c.IsText = true
		c.Text = ""
		c.Blocks = nil
		return nil
	}
	if trimmed[0] == '"' {
		c.IsText = true
		c.Blocks = nil
		return json.Unmarshal(trimmed, &c.Text)
	}
	if trimmed[0] == '[' {
		c.IsText = false
		c.Text = ""
		return json.Unmarshal(trimmed, &c.Blocks)
	}
	return fmt.Errorf("invalid ModelMessageContent JSON: %s", string(data))
}

// MarshalJSON 序列化为纯字符串或内容块数组
func (c ModelMessageContent) MarshalJSON() ([]byte, error) {
	if c.IsText {
		return json.Marshal(c.Text)
	}
	if c.Blocks == nil {
		return []byte("[]"), nil
	}
	return json.Marshal(c.Blocks)
}

// NewTextContent 构造纯文本内容。
func NewTextContent(text string) ModelMessageContent {
	return ModelMessageContent{IsText: true, Text: text}
}

// PlainText 返回内容中的可读文本：纯文本直接返回；块内容按顺序拼接 text 块。
// 不包含图片 base64 与文件正文，避免把附件误当作用户输入。
func (c ModelMessageContent) PlainText() string {
	if c.IsText {
		return c.Text
	}
	var parts []string
	for _, b := range c.Blocks {
		if b.Type == BlockText && b.Text != "" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// HasBlocks 判断是否携带结构化内容块。
func (c ModelMessageContent) HasBlocks() bool {
	return !c.IsText && len(c.Blocks) > 0
}

// EqualContent 判断两份消息内容是否等价，用于 ExecuteTurn 的幂等追加。
func EqualContent(a, b ModelMessageContent) bool {
	if a.IsText != b.IsText {
		return false
	}
	if a.IsText {
		return a.Text == b.Text
	}
	if len(a.Blocks) != len(b.Blocks) {
		return false
	}
	for i := range a.Blocks {
		x, y := a.Blocks[i], b.Blocks[i]
		if x.Type != y.Type || x.Text != y.Text || x.MediaType != y.MediaType ||
			x.DataURL != y.DataURL || x.Name != y.Name || x.URI != y.URI {
			return false
		}
	}
	return true
}

// TokenUsage 单次模型调用或单个轮次的 token 用量。
// 各供应商字段口径不同（Anthropic 的 input/output、OpenAI 的 prompt/completion），
// 统一在这里归一化，UI 只读这一份。
type TokenUsage struct {
	PromptTokens     int `json:"promptTokens,omitempty"`
	CompletionTokens int `json:"completionTokens,omitempty"`
	TotalTokens      int `json:"totalTokens,omitempty"`
	CachedTokens     int `json:"cachedTokens,omitempty"`
}

// Normalize 补齐 TotalTokens（部分供应商只给 prompt/completion）。
func (u TokenUsage) Normalize() TokenUsage {
	if u.TotalTokens == 0 && (u.PromptTokens > 0 || u.CompletionTokens > 0) {
		u.TotalTokens = u.PromptTokens + u.CompletionTokens
	}
	return u
}

// IsZero 判断是否没有任何用量。
func (u TokenUsage) IsZero() bool {
	return u.PromptTokens == 0 && u.CompletionTokens == 0 && u.TotalTokens == 0 && u.CachedTokens == 0
}

// Add 累加另一份用量。
func (u *TokenUsage) Add(other TokenUsage) {
	if u == nil {
		return
	}
	other = other.Normalize()
	u.PromptTokens += other.PromptTokens
	u.CompletionTokens += other.CompletionTokens
	u.TotalTokens += other.TotalTokens
	u.CachedTokens += other.CachedTokens
}

// ModelToolCall 描述模型返回的工具调用指令
type ModelToolCall struct {
	ID               string          `json:"id"`
	Name             string          `json:"name"`
	Input            json.RawMessage `json:"input"`                      // 保持原始 JSON 负载
	ProviderExecuted *bool           `json:"providerExecuted,omitempty"` // Provider 端原生执行标记
	BlockIndex       *int            `json:"blockIndex,omitempty"`       // 与 text/reasoning 的全局顺序
}

// ToolState 工具执行状态
type ToolState string

const (
	ToolStatePending   ToolState = "pending"   // 准备执行或等待审批
	ToolStateRunning   ToolState = "running"   // 正在执行
	ToolStateCompleted ToolState = "completed" // 执行成功
	ToolStateError     ToolState = "error"     // 执行失败或超时
)

// ToolPart 记录工具在会话转录中的执行生命周期与结算结果
type ToolPart struct {
	ID         string                 `json:"id"`
	Type       string                 `json:"type"` // 固定为 "tool"
	ToolCallID string                 `json:"toolCallId"`
	ToolName   string                 `json:"toolName"`
	State      ToolState              `json:"state"`
	Input      map[string]interface{} `json:"input,omitempty"`
	Output     string                 `json:"output,omitempty"`
	Error      string                 `json:"error,omitempty"`
	DurationMs int64                  `json:"durationMs,omitempty"`
	CreatedAt  time.Time              `json:"createdAt"`
}

// RoleType 消息角色类型
type RoleType string

const (
	RoleUser      RoleType = "user"
	RoleAssistant RoleType = "assistant"
	RoleSystem    RoleType = "system"
	RoleTool      RoleType = "tool"
)

// ModelMessage 模型请求/响应消息结构
type ModelMessage struct {
	Role       RoleType            `json:"role"`
	Content    ModelMessageContent `json:"content"`
	ToolCalls  []ModelToolCall     `json:"toolCalls,omitempty"`
	ToolCallID string              `json:"toolCallId,omitempty"` // 当 Role 为 RoleTool 时必填
}

// SessionEvent 会话单调事件定义 (严格单调序号)
type SessionEvent struct {
	SequenceNumber uint64          `json:"sequenceNumber"`
	Type           string          `json:"type"`
	TurnID         string          `json:"turnId"`
	Payload        json.RawMessage `json:"payload,omitempty"`
	Timestamp      time.Time       `json:"timestamp"`
}
