// Package acp 实现 Agent Client Protocol v1 的传输与协议类型。
//
// 本包只依赖标准库：它不知道 CoFellow 的会话、工具或模型，只负责
// 「在 stdio 上收发 JSON-RPC 2.0 帧」。业务适配在 internal/acp/adapter。
//
// 协议要点（见 docs/kernel/acp-adapter-spec.md §1.1）：
//   - 帧格式是 NDJSON：一行一个完整 JSON 对象，行内不得有裸换行；
//   - stdout 独占：只能写协议帧，人类可读输出必须走 stderr；
//   - 双向：客户端调 Agent，Agent 也可以调客户端（权限请求等）。
package acp

import (
	"encoding/json"
	"fmt"
)

// JSON-RPC 2.0 标准错误码 + ACP 自定义错误码。
//
// 自定义码避开 -32768..-32000 与 -32899..-32800 两段保留区间。
const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603
	// CodeRequestCancelled 是 LSP 保留段里的「请求被取消」。
	CodeRequestCancelled = -32800
	// CodeAuthRequired 表示需要先完成认证（未配置模型/API Key）。
	CodeAuthRequired = -32000
	// CodeResourceNotFound 表示会话/文件/终端不存在。
	CodeResourceNotFound = -32002
)

// Error 是 JSON-RPC 错误对象。
//
// Data 用于携带结构化上下文：CodeResourceNotFound 时规范要求把
// params.sessionId 复制进 data.sessionId，客户端据此定位是哪个会话没了。
type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	return fmt.Sprintf("jsonrpc error %d: %s", e.Code, e.Message)
}

// Errorf 构造一个错误对象。
func Errorf(code int, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// WithData 返回带 data 的错误副本（链式构造用）。
func (e *Error) WithData(data any) *Error {
	if e == nil {
		return nil
	}
	cp := *e
	cp.Data = data
	return &cp
}

// 常用错误构造器。消息文案面向最终用户，保持简短可读。
func ErrParse(detail string) *Error {
	return Errorf(CodeParseError, "解析失败：%s", detail)
}

func ErrInvalidRequest(detail string) *Error {
	return Errorf(CodeInvalidRequest, "非法请求：%s", detail)
}

func ErrMethodNotFound(method string) *Error {
	return Errorf(CodeMethodNotFound, "不支持的方法：%s", method)
}

func ErrInvalidParams(detail string) *Error {
	return Errorf(CodeInvalidParams, "参数非法：%s", detail)
}

func ErrInternal(detail string) *Error {
	return Errorf(CodeInternalError, "内部错误：%s", detail)
}

func ErrCancelled() *Error {
	return Errorf(CodeRequestCancelled, "请求已取消")
}

func ErrAuthRequired(detail string) *Error {
	return Errorf(CodeAuthRequired, "需要先配置模型：%s", detail)
}

// ErrSessionNotFound 构造「会话不存在」错误，并按规范把 sessionId 放进 data。
func ErrSessionNotFound(sessionID string) *Error {
	return Errorf(CodeResourceNotFound, "会话不存在：%s", sessionID).
		WithData(map[string]string{"sessionId": sessionID})
}

// Request 是一条 JSON-RPC 请求。
//
// ID 用 json.RawMessage 原样保存：JSON-RPC 允许数字或字符串 id，
// 回包必须逐字节回显，不能归一化成 int64（客户端会按自己的 id 匹配）。
type Request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// Response 是一条 JSON-RPC 响应。Result 与 Error 互斥。
type Response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// Notification 是一条 JSON-RPC 通知（无 id，无响应）。
type Notification struct {
	JSONRPC string          `json:"jsonrpc"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// envelope 是读循环用的宽松信封：一条消息可能是请求、通知或响应，
// 先整体解出来再按字段判定类型，避免解两次。
type envelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   *Error          `json:"error"`
}

// hasID 判断信封是否带有效 id。
//
// JSON-RPC 里 "id": null 等价于没有 id（通知），所以 null 也要当成缺失。
func (e *envelope) hasID() bool {
	if len(e.ID) == 0 {
		return false
	}
	return string(e.ID) != "null"
}

// idKey 把 id 的原始字节转成路由键。
//
// 数字 id 的写法可能带空格（"1 " 与 "1"），统一去掉首尾空白；
// 字符串 id 保留引号，避免与数字 id 撞键（"1" 与 1 是两个不同 id）。
func idKey(raw json.RawMessage) string {
	return string(trimSpaceBytes(raw))
}

func trimSpaceBytes(b []byte) []byte {
	start, end := 0, len(b)
	for start < end && isSpaceByte(b[start]) {
		start++
	}
	for end > start && isSpaceByte(b[end-1]) {
		end--
	}
	return b[start:end]
}

func isSpaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}
