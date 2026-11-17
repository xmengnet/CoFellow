package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"zcode-go/internal/tools"
)

// JSONRPCRequest 请求结构
type JSONRPCRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

// JSONRPCResponse 响应结构
type JSONRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int64           `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// Client 纯 Go JSON-RPC 2.0 MCP 客户端。
//
// 支持三种传输：
//   - stdio：子进程管道（默认，remote 为空）；
//   - http：MCP Streamable HTTP，POST JSON-RPC，响应可为 JSON 或 SSE 流；
//   - sse：legacy HTTP+SSE，GET 长连接下发消息，endpoint 事件给出 POST 地址。
type Client struct {
	mu         sync.Mutex
	reqCounter atomic.Int64
	stdin      io.WriteCloser
	stdout     *bufio.Scanner
	pending    map[int64]chan *JSONRPCResponse
	cmd        *exec.Cmd
	closed     bool

	// remote 传输类型："http" / "sse"；空串表示 stdio。
	remote     string
	httpClient *http.Client
	// endpoint 是配置里的原始 URL，legacy SSE 用它解析相对 endpoint 地址。
	endpoint string
	// ssePostURL 由 legacy SSE 的 endpoint 事件设置；sseReady 在拿到它后关闭。
	ssePostURL string
	sseReady   chan struct{}
	sseCancel  context.CancelFunc
	// sessionID 是 Streamable HTTP 的 Mcp-Session-Id，拿到后后续请求必须回传。
	sessionID string
}

// NewStdioClient 从任意 io.ReadWriteCloser 创建 MCP 客户端 (支持真实子进程或单测 Mock 管道)
func NewStdioClient(in io.WriteCloser, out io.Reader) *Client {
	c := &Client{
		stdin:   in,
		stdout:  bufio.NewScanner(out),
		pending: make(map[int64]chan *JSONRPCResponse),
	}
	go c.listenResponses()
	return c
}

// NewHTTPClient 创建 Streamable HTTP 客户端。真正的握手发生在 Initialize。
func NewHTTPClient(endpoint string) *Client {
	return &Client{
		remote:     "http",
		httpClient: &http.Client{},
		pending:    make(map[int64]chan *JSONRPCResponse),
		endpoint:   strings.TrimSpace(endpoint),
	}
}

// NewSSEClient 建立 legacy SSE 长连接并等待 endpoint 事件。
//
// 事件流的生命周期必须独立于调用方的投影/轮次 context：调用方在投影结束后会
// cancel 自己的 ctx，如果直接继承，SSE 连接会立刻断开，工具全部失效。
// 这里用独立 context，只在 Close 时取消；建链超时由 ResponseHeaderTimeout 兜底。
func NewSSEClient(endpoint string) (*Client, error) {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return nil, fmt.Errorf("empty sse endpoint")
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 30 * time.Second

	streamCtx, cancel := context.WithCancel(context.Background())
	c := &Client{
		remote:     "sse",
		httpClient: &http.Client{Transport: transport},
		pending:    make(map[int64]chan *JSONRPCResponse),
		endpoint:   endpoint,
		sseReady:   make(chan struct{}),
		sseCancel:  cancel,
	}

	req, err := http.NewRequestWithContext(streamCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("build sse request failed: %w", err)
	}
	req.Header.Set("Accept", "text/event-stream")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("connect sse stream failed: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_ = resp.Body.Close()
		cancel()
		return nil, fmt.Errorf("sse endpoint returned %s", resp.Status)
	}

	go c.readSSESession(resp)
	return c, nil
}

// StartSubprocessClient 启动外部子进程（如 npx 或独立可执行文件）作为 MCP 服务端
func StartSubprocessClient(command string, args []string, env map[string]string) (*Client, error) {
	cmd := exec.Command(command, args...)
	if len(env) > 0 {
		for k, v := range env {
			cmd.Env = append(cmd.Env, fmt.Sprintf("%s=%s", k, v))
		}
	}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("failed to open stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		return nil, fmt.Errorf("failed to open stdout pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		stdin.Close()
		stdout.Close()
		return nil, fmt.Errorf("failed to start mcp subprocess: %w", err)
	}

	client := NewStdioClient(stdin, stdout)
	client.cmd = cmd
	return client, nil
}

func (c *Client) listenResponses() {
	for c.stdout.Scan() {
		line := c.stdout.Bytes()
		if len(line) == 0 {
			continue
		}

		var resp JSONRPCResponse
		if err := json.Unmarshal(line, &resp); err != nil {
			continue
		}

		c.mu.Lock()
		ch, exists := c.pending[resp.ID]
		if exists {
			delete(c.pending, resp.ID)
		}
		c.mu.Unlock()

		if exists {
			ch <- &resp
		}
	}
}

// Call 发送带有 ID 的 JSON-RPC 请求并等待结果
func (c *Client) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	switch c.remote {
	case "http":
		return c.callHTTP(ctx, method, params)
	case "sse":
		return c.callSSE(ctx, method, params)
	}

	reqID := c.reqCounter.Add(1)
	req := JSONRPCRequest{
		JSONRPC: "2.0",
		ID:      reqID,
		Method:  method,
		Params:  params,
	}

	data, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}

	ch := make(chan *JSONRPCResponse, 1)
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, fmt.Errorf("mcp client is closed")
	}
	c.pending[reqID] = ch
	c.mu.Unlock()

	data = append(data, '\n')
	if _, err := c.stdin.Write(data); err != nil {
		c.mu.Lock()
		delete(c.pending, reqID)
		c.mu.Unlock()
		return nil, fmt.Errorf("failed to write to mcp stdin: %w", err)
	}

	return c.awaitResponse(ctx, reqID, ch)
}

// awaitResponse 等待指定请求的响应；超时或取消时清理 pending。
func (c *Client) awaitResponse(ctx context.Context, reqID int64, ch chan *JSONRPCResponse) (json.RawMessage, error) {
	select {
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, reqID)
		c.mu.Unlock()
		return nil, ctx.Err()
	case resp := <-ch:
		if resp.Error != nil {
			return nil, fmt.Errorf("mcp rpc error %d: %s", resp.Error.Code, resp.Error.Message)
		}
		return resp.Result, nil
	}
}

// Notify 发送无响应要求的通知
func (c *Client) Notify(method string, params any) error {
	switch c.remote {
	case "http":
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return c.postHTTP(ctx, JSONRPCRequest{JSONRPC: "2.0", Method: method, Params: params})
	case "sse":
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return c.postSSE(ctx, JSONRPCRequest{JSONRPC: "2.0", Method: method, Params: params})
	}

	req := JSONRPCRequest{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	}
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	_, err = c.stdin.Write(data)
	return err
}

// Close 关闭客户端与底层进程
func (c *Client) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	stdin := c.stdin
	cmd := c.cmd
	cancel := c.sseCancel
	c.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if stdin != nil {
		_ = stdin.Close()
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	return nil
}

// callHTTP 走 Streamable HTTP：POST JSON-RPC，响应可能是 JSON 或 SSE 流。
func (c *Client) callHTTP(ctx context.Context, method string, params any) (json.RawMessage, error) {
	reqID := c.reqCounter.Add(1)
	payload, err := json.Marshal(JSONRPCRequest{
		JSONRPC: "2.0",
		ID:      reqID,
		Method:  method,
		Params:  params,
	})
	if err != nil {
		return nil, err
	}

	resp, err := c.doHTTP(ctx, payload)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		return readSSEResponse(resp.Body, reqID)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("read mcp http response failed: %w", err)
	}
	var envelope JSONRPCResponse
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, fmt.Errorf("invalid mcp http response: %w", err)
	}
	if envelope.Error != nil {
		return nil, fmt.Errorf("mcp rpc error %d: %s", envelope.Error.Code, envelope.Error.Message)
	}
	return envelope.Result, nil
}

// postHTTP 发送通知（无 id），只关心服务端是否接受。
func (c *Client) postHTTP(ctx context.Context, req JSONRPCRequest) error {
	payload, err := json.Marshal(req)
	if err != nil {
		return err
	}
	resp, err := c.doHTTP(ctx, payload)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	return nil
}

// doHTTP 统一 POST 请求头与 Mcp-Session-Id 回传。
func (c *Client) doHTTP(ctx context.Context, payload []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("build mcp http request failed: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	// 初始化之后服务端会校验协议版本；统一带上，避免严格实现直接 400。
	req.Header.Set("MCP-Protocol-Version", "2024-11-05")

	c.mu.Lock()
	sessionID := c.sessionID
	c.mu.Unlock()
	if sessionID != "" {
		req.Header.Set("Mcp-Session-Id", sessionID)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("mcp http request failed: %w", err)
	}
	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		c.mu.Lock()
		c.sessionID = sid
		c.mu.Unlock()
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		_ = resp.Body.Close()
		return nil, fmt.Errorf("mcp http %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	return resp, nil
}

// callSSE 走 legacy SSE：请求体 POST 到 endpoint 事件给出的地址，响应从事件流回传。
func (c *Client) callSSE(ctx context.Context, method string, params any) (json.RawMessage, error) {
	reqID := c.reqCounter.Add(1)
	ch := make(chan *JSONRPCResponse, 1)

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, fmt.Errorf("mcp client is closed")
	}
	c.pending[reqID] = ch
	c.mu.Unlock()

	if err := c.postSSE(ctx, JSONRPCRequest{
		JSONRPC: "2.0",
		ID:      reqID,
		Method:  method,
		Params:  params,
	}); err != nil {
		c.mu.Lock()
		delete(c.pending, reqID)
		c.mu.Unlock()
		return nil, err
	}
	return c.awaitResponse(ctx, reqID, ch)
}

// postSSE 把 JSON-RPC 消息 POST 到 SSE endpoint 事件声明的地址。
func (c *Client) postSSE(ctx context.Context, req JSONRPCRequest) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.sseReady:
	}

	c.mu.Lock()
	postURL := c.ssePostURL
	c.mu.Unlock()
	if postURL == "" {
		return fmt.Errorf("mcp sse endpoint is not ready")
	}

	payload, err := json.Marshal(req)
	if err != nil {
		return err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, postURL, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("build mcp sse message request failed: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json, text/event-stream")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return fmt.Errorf("mcp sse message failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("mcp sse message %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	return nil
}

// readSSESession 持续消费 legacy SSE 事件流：endpoint 事件提供消息地址，
// message 事件承载 JSON-RPC 响应，按 id 交给等待者。
func (c *Client) readSSESession(resp *http.Response) {
	defer resp.Body.Close()

	_ = scanSSE(resp.Body, func(event, data string) bool {
		switch event {
		case "endpoint":
			resolved := c.resolveEndpoint(data)
			c.mu.Lock()
			if resolved != "" {
				c.ssePostURL = resolved
			}
			if c.sseReady != nil {
				select {
				case <-c.sseReady:
				default:
					close(c.sseReady)
				}
			}
			c.mu.Unlock()

		case "", "message":
			var msg JSONRPCResponse
			if err := json.Unmarshal([]byte(data), &msg); err != nil {
				return true
			}
			c.deliver(&msg)
		}
		return true
	})
}

// resolveEndpoint 把 SSE endpoint 事件里的地址按原始 URL 解析成绝对地址。
func (c *Client) resolveEndpoint(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	base, err := url.Parse(c.endpoint)
	if err != nil {
		return raw
	}
	ref, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return base.ResolveReference(ref).String()
}

// deliver 把响应交给等待对应 id 的调用方。
func (c *Client) deliver(resp *JSONRPCResponse) {
	c.mu.Lock()
	ch, exists := c.pending[resp.ID]
	if exists {
		delete(c.pending, resp.ID)
	}
	c.mu.Unlock()

	if exists {
		ch <- resp
	}
}

// readSSEResponse 从单次请求的 SSE 响应流里读取匹配 id 的结果。
func readSSEResponse(r io.Reader, id int64) (json.RawMessage, error) {
	var (
		result json.RawMessage
		rpcErr error
		found  bool
	)

	err := scanSSE(r, func(event, data string) bool {
		if event != "" && event != "message" {
			return true
		}
		var resp JSONRPCResponse
		if err := json.Unmarshal([]byte(data), &resp); err != nil {
			return true
		}
		if resp.ID != id {
			return true
		}

		found = true
		if resp.Error != nil {
			rpcErr = fmt.Errorf("mcp rpc error %d: %s", resp.Error.Code, resp.Error.Message)
			return false
		}
		result = resp.Result
		return false
	})
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("mcp sse stream ended without response for id %d", id)
	}
	return result, rpcErr
}

// scanSSE 解析 text/event-stream。handler 返回 false 时提前停止。
func scanSSE(r io.Reader, handle func(event, data string) bool) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)

	event := ""
	var dataLines []string
	flush := func() bool {
		if len(dataLines) == 0 {
			event = ""
			return true
		}
		ok := handle(event, strings.Join(dataLines, "\n"))
		event = ""
		dataLines = nil
		return ok
	}

	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if !flush() {
				return nil
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			event = value
		case "data":
			dataLines = append(dataLines, value)
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	flush()
	return nil
}

// Initialize 执行 MCP 握手协议
func (c *Client) Initialize(ctx context.Context) error {
	params := map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo": map[string]string{
			"name":    "CoFellow",
			"version": "1.0.0",
		},
	}
	_, err := c.Call(ctx, "initialize", params)
	if err != nil {
		return fmt.Errorf("mcp initialize failed: %w", err)
	}
	return c.Notify("notifications/initialized", map[string]any{})
}

// DiscoveredTool 从 tools/list 获取的工具元数据
type DiscoveredTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

// ListTools 发送 tools/list 探测外部可调用的工具集合
func (c *Client) ListTools(ctx context.Context) ([]DiscoveredTool, error) {
	result, err := c.Call(ctx, "tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}

	var payload struct {
		Tools []DiscoveredTool `json:"tools"`
	}
	if err := json.Unmarshal(result, &payload); err != nil {
		return nil, fmt.Errorf("invalid tools/list response: %w", err)
	}
	return payload.Tools, nil
}

// ToolAdapter 将 MCP DiscoveredTool 适配为内部标准的 tools.Tool 接口
type ToolAdapter struct {
	client *Client
	meta   tools.ToolMetadata
}

// NewToolAdapter 创建适配器
func NewToolAdapter(client *Client, dt DiscoveredTool) *ToolAdapter {
	return &ToolAdapter{
		client: client,
		meta: tools.ToolMetadata{
			Name:           dt.Name,
			Description:    dt.Description,
			Parameters:     dt.InputSchema,
			ReadOnly:       false,
			Destructive:    false,
			ConcurrentSafe: false,
		},
	}
}

func (a *ToolAdapter) Metadata() tools.ToolMetadata {
	return a.meta
}

func (a *ToolAdapter) Execute(ctx context.Context, input json.RawMessage) (string, error) {
	var args map[string]any
	if len(input) > 0 {
		_ = json.Unmarshal(input, &args)
	}

	params := map[string]any{
		"name":      a.meta.Name,
		"arguments": args,
	}

	resultBytes, err := a.client.Call(ctx, "tools/call", params)
	if err != nil {
		return "", fmt.Errorf("mcp tools/call failed: %w", err)
	}

	var resPayload struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	_ = json.Unmarshal(resultBytes, &resPayload)

	var sb strings.Builder
	for _, item := range resPayload.Content {
		sb.WriteString(item.Text)
	}
	output := sb.String()

	if resPayload.IsError {
		return output, fmt.Errorf("mcp tool reported error: %s", output)
	}
	return output, nil
}
