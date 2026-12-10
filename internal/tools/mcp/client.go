package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/pkg/shell"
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
	// waitDone 在子进程被 Wait 回收后关闭；Close 用它判断进程是否已经收尸完毕。
	waitDone chan struct{}
	closed   bool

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
	// headers 是配置里声明的自定义请求头（多为鉴权信息），HTTP/SSE 每次请求都要带上。
	headers http.Header
	// timeout 只作用于远程传输；stdio 子进程的启动与调用由 ctx 控制。
	timeout time.Duration
	// protocolVersion 同时用于 initialize 参数和 MCP-Protocol-Version 请求头。
	protocolVersion string
}

// DefaultProtocolVersion 是未显式配置时使用的 MCP 协议版本。
const DefaultProtocolVersion = "2024-11-05"

// RemoteOptions 描述 HTTP/SSE 远程 MCP 的连接参数。
type RemoteOptions struct {
	// Headers 原样写入请求头，允许覆盖 Authorization、X-API-Key 等服务端鉴权头。
	Headers map[string]string
	// Timeout 为单次请求与 SSE 建链预算；0 表示沿用默认值。
	Timeout time.Duration
	// ProtocolVersion 为空或 "auto" 时使用 DefaultProtocolVersion。
	ProtocolVersion string
}

// normalizeProtocolVersion 把配置里的下拉值收敛成实际协议版本。
func normalizeProtocolVersion(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "auto", "legacy":
		return DefaultProtocolVersion
	default:
		return strings.TrimSpace(raw)
	}
}

// AuthError 表示远程 MCP 因鉴权失败（HTTP 401/403）拒绝了请求。
//
// 为什么要单独建模：401/403 与「连不上」「协议不兼容」对应完全不同的用户动作。
// 前者要在设置页提示「需要授权 / 填写 Token」并直接带用户去填请求头；后者
// 是改命令或改地址。过去两者都只是原始 HTTP 串，用户看不出该做什么。
type AuthError struct {
	StatusCode int
	Status     string
	Body       string
}

func (e *AuthError) Error() string {
	body := strings.TrimSpace(e.Body)
	if body == "" {
		return fmt.Sprintf("mcp 鉴权失败 (%s)", e.Status)
	}
	return fmt.Sprintf("mcp 鉴权失败 (%s): %s", e.Status, body)
}

// IsAuthError 判断错误链里是否有鉴权失败。
func IsAuthError(err error) (*AuthError, bool) {
	var target *AuthError
	if errors.As(err, &target) {
		return target, true
	}
	return nil, false
}

// newHTTPStatusError 按状态码收敛远程请求失败：401/403 归为可识别的 AuthError，
// 其余保留原始文案（含短 body，便于用户判断是网关 502 还是路径写错）。
func newHTTPStatusError(resp *http.Response, body, prefix string) error {
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return &AuthError{StatusCode: resp.StatusCode, Status: resp.Status, Body: body}
	}
	if strings.TrimSpace(body) == "" {
		return fmt.Errorf("%s %s", prefix, resp.Status)
	}
	return fmt.Errorf("%s %s: %s", prefix, resp.Status, strings.TrimSpace(body))
}

// cloneHeaders 过滤空 key，避免把非法请求头写进 http.Request。
func cloneHeaders(in map[string]string) http.Header {
	if len(in) == 0 {
		return nil
	}
	out := make(http.Header, len(in))
	for key, value := range in {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		out.Set(key, value)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// applyHeaders 写入用户自定义头；协议关键头由调用方在之后设置，避免被误覆盖。
func (c *Client) applyHeaders(req *http.Request) {
	for key, values := range c.headers {
		for _, value := range values {
			req.Header.Set(key, value)
		}
	}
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
	return NewHTTPClientWithOptions(endpoint, RemoteOptions{})
}

// NewHTTPClientWithOptions 创建带鉴权头与超时的 Streamable HTTP 客户端。
func NewHTTPClientWithOptions(endpoint string, opts RemoteOptions) *Client {
	timeout := opts.Timeout
	if timeout < 0 {
		timeout = 0
	}
	return &Client{
		remote:          "http",
		httpClient:      &http.Client{Timeout: timeout},
		pending:         make(map[int64]chan *JSONRPCResponse),
		endpoint:        strings.TrimSpace(endpoint),
		headers:         cloneHeaders(opts.Headers),
		timeout:         timeout,
		protocolVersion: normalizeProtocolVersion(opts.ProtocolVersion),
	}
}

// NewSSEClient 建立 legacy SSE 长连接并等待 endpoint 事件。
//
// 事件流的生命周期必须独立于调用方的投影/轮次 context：调用方在投影结束后会
// cancel 自己的 ctx，如果直接继承，SSE 连接会立刻断开，工具全部失效。
// 这里用独立 context，只在 Close 时取消；建链超时由 ResponseHeaderTimeout 兜底。
func NewSSEClient(endpoint string) (*Client, error) {
	return NewSSEClientWithOptions(endpoint, RemoteOptions{})
}

// NewSSEClientWithOptions 建立带鉴权头的 legacy SSE 长连接。
func NewSSEClientWithOptions(endpoint string, opts RemoteOptions) (*Client, error) {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return nil, fmt.Errorf("empty sse endpoint")
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = timeout

	streamCtx, cancel := context.WithCancel(context.Background())
	c := &Client{
		remote:          "sse",
		httpClient:      &http.Client{Transport: transport},
		pending:         make(map[int64]chan *JSONRPCResponse),
		endpoint:        endpoint,
		sseReady:        make(chan struct{}),
		sseCancel:       cancel,
		headers:         cloneHeaders(opts.Headers),
		timeout:         timeout,
		protocolVersion: normalizeProtocolVersion(opts.ProtocolVersion),
	}

	req, err := http.NewRequestWithContext(streamCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("build sse request failed: %w", err)
	}
	c.applyHeaders(req)
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("MCP-Protocol-Version", c.protocolVersion)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("connect sse stream failed: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		_ = resp.Body.Close()
		cancel()
		return nil, newHTTPStatusError(resp, string(body), "sse endpoint returned")
	}

	go c.readSSESession(resp)
	return c, nil
}

// SubprocessSpec 描述一个 stdio MCP 子进程的启动参数。
//
// Env 是插件/配置声明的增量环境变量，会**追加在宿主 os.Environ() 之后**（POSIX 语义下后者生效），
// 这样插件既能覆盖 PATH 等变量，又能继承 HOME/LANG/代理等宿主上下文——只带声明变量会让
// 任何调用 npx 或读 $HOME 的插件直接失败。
type SubprocessSpec struct {
	Command string
	Args    []string
	Env     map[string]string
	// Cwd 为空表示继承宿主工作目录；插件清单里的 cwd 必须落到这里才真的生效。
	Cwd string
}

// StartSubprocessClient 启动外部子进程（如 npx 或独立可执行文件）作为 MCP 服务端。
// 这是不指定 cwd 的便捷入口，保留给配置里的用户自建 MCP server。
func StartSubprocessClient(command string, args []string, env map[string]string) (*Client, error) {
	return StartSubprocessClientSpec(SubprocessSpec{Command: command, Args: args, Env: env})
}

// StartSubprocessClientSpec 按完整规格启动子进程。
func StartSubprocessClientSpec(spec SubprocessSpec) (*Client, error) {
	// buildSubprocessCmd 按平台处理两件 Windows 专属的事：
	// - `npx` 这类 .cmd 包装脚本必须交给 cmd.exe 才能执行；
	// - 桌面端以 -H=windowsgui 构建、自身没有控制台，必须给子进程加 CREATE_NO_WINDOW，
	//   否则每次启动/重连 MCP 服务器都会弹出一个黑色控制台窗口。
	cmd := buildSubprocessCmd(spec.Command, spec.Args)
	// 必须先把宿主环境整份带上，再追加声明变量；否则子进程只有插件自己声明的几个键。
	//
	// Windows 上先清洗一遍：从 Git Bash / WSL 启动时，宿主环境里带着
	// SHELL=/usr/bin/bash 与 /c/... 形式的 PATH，子进程（npx、node、git）
	// 会因此找不到解释器或可执行文件。POSIX 平台原样透传。
	cmd.Env = append(shell.SanitizeEnv(os.Environ()), formatEnv(spec.Env)...)
	if dir := strings.TrimSpace(spec.Cwd); dir != "" {
		cmd.Dir = dir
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
	// 立刻起一个 Wait 协程收尸：只 Kill 不 Wait 的子进程会以 Z（defunct）状态留在进程表，
	// 直到父进程退出。Wait 只能调用一次，所以统一由这里负责，Close 只负责关闭信号。
	client.waitDone = make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(client.waitDone)
	}()
	return client, nil
}

// formatEnv 把增量环境变量渲染成 "K=V" 列表，按 key 排序保证同一配置生成相同环境（便于测试比对）。
func formatEnv(env map[string]string) []string {
	if len(env) == 0 {
		return nil
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+env[k])
	}
	return out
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
		ctx, cancel := context.WithTimeout(context.Background(), c.remoteRequestTimeout())
		defer cancel()
		return c.postHTTP(ctx, JSONRPCRequest{JSONRPC: "2.0", Method: method, Params: params})
	case "sse":
		ctx, cancel := context.WithTimeout(context.Background(), c.remoteRequestTimeout())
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

// remoteRequestTimeout 为通知类请求提供兜底预算；显式配置优先。
func (c *Client) remoteRequestTimeout() time.Duration {
	if c.timeout > 0 {
		return c.timeout
	}
	return 30 * time.Second
}

// ProcessID 返回 stdio 子进程 PID；非 stdio 传输或进程已退出返回 0。
// 供诊断与内存排查使用，不参与任何协议逻辑。
func (c *Client) ProcessID() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cmd == nil || c.cmd.Process == nil {
		return 0
	}
	return c.cmd.Process.Pid
}

// closeGrace 是关闭子进程时的等待预算：先关 stdin 让插件自行退出（MCP 约定 stdin EOF 即停），
// 超过预算再强杀。收尸由 StartSubprocessClientSpec 里的 Wait 协程负责，这里只等它结束。
const closeGrace = 3 * time.Second

// Close 关闭客户端与底层进程。
// 顺序固定：关 stdin（正常的 MCP 退出信号）→ 等进程自行退出 → 超时强杀 → 等 Wait 收尸。
// 少了最后一步会留下 Z 态僵尸进程。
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
	waitDone := c.waitDone
	c.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if stdin != nil {
		_ = stdin.Close()
	}
	if cmd == nil || cmd.Process == nil || waitDone == nil {
		return nil
	}

	// 插件多数按 stdin EOF 自行退出，这个分支是常态路径，不触发任何信号。
	select {
	case <-waitDone:
		return nil
	case <-time.After(closeGrace):
	}

	_ = cmd.Process.Kill()
	// 强杀后仍要等 Wait 返回，否则进程处于 defunct 状态。
	select {
	case <-waitDone:
	case <-time.After(closeGrace):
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
	c.applyHeaders(req)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", c.protocolVersion)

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
		return nil, newHTTPStatusError(resp, string(body), "mcp http")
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
	c.applyHeaders(httpReq)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json, text/event-stream")
	httpReq.Header.Set("MCP-Protocol-Version", c.protocolVersion)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return fmt.Errorf("mcp sse message failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return newHTTPStatusError(resp, string(body), "mcp sse message")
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
	version := c.protocolVersion
	if version == "" {
		version = DefaultProtocolVersion
	}
	params := map[string]any{
		"protocolVersion": version,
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

// ToolAnnotations 是 MCP tools/list 返回的工具注解。
//
// 规范里 readOnlyHint/destructiveHint 等字段是可选的；用指针区分
// 「服务端明确声明 false」与「服务端没声明」——后者绝不能当成危险工具，
// 否则所有 MCP 工具都会被权限层在非自主模式下拦下来。
type ToolAnnotations struct {
	Title           string `json:"title,omitempty"`
	ReadOnlyHint    *bool  `json:"readOnlyHint,omitempty"`
	DestructiveHint *bool  `json:"destructiveHint,omitempty"`
	IdempotentHint  *bool  `json:"idempotentHint,omitempty"`
	OpenWorldHint   *bool  `json:"openWorldHint,omitempty"`
}

// DiscoveredTool 从 tools/list 获取的工具元数据
type DiscoveredTool struct {
	Name        string           `json:"name"`
	Description string           `json:"description"`
	InputSchema json.RawMessage  `json:"inputSchema"`
	Annotations *ToolAnnotations `json:"annotations,omitempty"`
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

// ToolAdapter 将 MCP DiscoveredTool 适配为内部标准的 tools.Tool 接口。
//
// exposedName 是注册进 tools.Registry 的名字（插件工具带命名空间前缀），serverName
// 是 MCP 服务端认识的真实工具名。两者必须分开：tools/call 只能发 serverName，
// 发 exposedName 会让服务端报"未知工具"。
type ToolAdapter struct {
	client     *Client
	meta       tools.ToolMetadata
	serverName string
}

// NewToolAdapter 创建适配器，注册名与服务端工具名相同。
func NewToolAdapter(client *Client, dt DiscoveredTool) *ToolAdapter {
	return NewToolAdapterAs(client, dt.Name, dt)
}

// NewToolAdapterAs 创建适配器；exposedName 是注册进 Registry 的名字（插件工具带命名空间前缀），
// 服务端工具名始终取 dt.Name。
func NewToolAdapterAs(client *Client, exposedName string, dt DiscoveredTool) *ToolAdapter {
	meta := tools.ToolMetadata{
		Name:           exposedName,
		Description:    dt.Description,
		Parameters:     dt.InputSchema,
		ReadOnly:       false,
		Destructive:    false,
		ConcurrentSafe: false,
		// MCP 工具一律按需加载：数量随服务器增长，单个会话通常只用一两个。
		Category:   "MCP 工具",
		Icon:       "cpu",
		Deferrable: true,
	}

	// 只在服务端明确声明时采纳注解：
	//   - readOnlyHint=true  → 只读，plan 模式可放行，调度器可并发；
	//   - destructiveHint=true 且非只读 → 破坏性，权限层按档位拦截；
	//   - 未声明保持旧行为（只读=false / 破坏性=false），避免把所有 MCP 工具
	//     误判成写操作而在 build/edit 模式下每次都要确认。
	if ann := dt.Annotations; ann != nil {
		if title := strings.TrimSpace(ann.Title); title != "" {
			meta.DisplayTitle = title
		}
		if ann.ReadOnlyHint != nil {
			meta.ReadOnly = *ann.ReadOnlyHint
		}
		if ann.DestructiveHint != nil && !meta.ReadOnly {
			meta.Destructive = *ann.DestructiveHint
		}
		if meta.ReadOnly {
			meta.ConcurrentSafe = true
		}
	}

	return &ToolAdapter{
		client:     client,
		serverName: dt.Name,
		meta:       meta,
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
		"name":      a.serverName,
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
			// image 类型内容：MCP 规范用 data(base64) + mimeType 两个字段，
			// 没有 text 字段——只拼 Text 会把图片静默吞掉。
			Data     string `json:"data"`
			MimeType string `json:"mimeType"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	_ = json.Unmarshal(resultBytes, &resPayload)

	var sb strings.Builder
	for _, item := range resPayload.Content {
		if item.Type == "image" {
			sb.WriteString(absorbMCPImage(ctx, a.meta.Name, item.Data, item.MimeType))
			continue
		}
		sb.WriteString(item.Text)
	}
	output := sb.String()

	if resPayload.IsError {
		return output, fmt.Errorf("mcp tool reported error: %s", output)
	}
	return output, nil
}

// mcpImageInlineBase64Bytes 是 MCP 图片内联上限，对齐原版 MCP_IMAGE_INLINE_BASE64_BYTES。
//
// 200KB 而不是 read 的 5MB：MCP 服务端可能一次返回几十帧截图（浏览器自动化常见），
// 单张 5MB 会让一次工具结果直接吃掉整个上下文预算。超过这个量的图改走产物，
// 模型拿路径而不是像素——原版同样如此（第三方 MCP 不做压缩，只落盘）。
const mcpImageInlineBase64Bytes = 200 * 1024

// absorbMCPImage 把 MCP 的 image 内容块转成模型可见的文字。
//
// 为什么不直接内联：Tool.Execute 返回 string，图片只能走产物侧通道回灌；
// 而 kernel 的回灌只认 Artifacts 里的图片文件。因此这里一律落盘 + 登记产物，
// 再由 loop 拼成合成 user 消息——模型既看到图，也拿到稳定路径可供后续引用。
//
// 任何失败都降级成一句说明：MCP 的图片拿不到不该让整个工具调用失败，
// 文本结果仍然有效（对齐原版 normalizeMcpContentBlockForModel 的降级策略）。
func absorbMCPImage(ctx context.Context, toolName, data, mimeType string) string {
	payload := strings.TrimSpace(data)
	if payload == "" {
		return ""
	}
	// 兼容部分服务端直接给 data URL 而不是裸 base64。
	if idx := strings.Index(payload, "base64,"); strings.HasPrefix(payload, "data:") && idx >= 0 {
		payload = payload[idx+len("base64,"):]
	}
	raw, err := base64.StdEncoding.DecodeString(payload)
	if err != nil || len(raw) == 0 {
		return fmt.Sprintf("\n[MCP image omitted: invalid base64%s]\n", formatMCPMime(mimeType))
	}

	name := fmt.Sprintf("%s-%s", sanitizeMCPToolName(toolName), time.Now().Format("20060102-150405.000"))
	artifact, err := tools.SaveToolImage(ctx, raw, mcpImageMediaType(raw, mimeType), name)
	if err != nil {
		return fmt.Sprintf("\n[MCP image omitted: %s, base64=%d bytes, could not save artifact: %v]\n",
			formatMCPMime(mimeType), len(payload), err)
	}
	artifact.Label = "MCP 图片"
	tools.AddArtifact(ctx, artifact)

	hint := ""
	if len(payload) > mcpImageInlineBase64Bytes {
		hint = "（超过内联上限，只保留产物文件）"
	}
	return fmt.Sprintf("\n[MCP 图片已保存为产物%s：%s，%dx%d]\n", hint, artifact.Path, artifact.Width, artifact.Height)
}

func formatMCPMime(mimeType string) string {
	if normalized := tools.NormalizeImageMediaType(mimeType); normalized != "" {
		return normalized
	}
	return "image"
}

// mcpImageMediaType 以魔数为准、声明值兜底：服务端把 PNG 标成 JPEG 是常见的事，
// 产物扩展名跟着声明走会让预览解码失败。
func mcpImageMediaType(raw []byte, declared string) string {
	if detected := tools.DetectImageMediaType(raw); detected != "" {
		return detected
	}
	if normalized := tools.NormalizeImageMediaType(declared); normalized != "" {
		return normalized
	}
	return "image/png"
}

// sanitizeMCPToolName 把工具名压成可做文件名的形式（mcp__server__tool 含下划线与竖线）。
func sanitizeMCPToolName(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "mcp-image"
	}
	safe := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			return r
		default:
			return '-'
		}
	}, trimmed)
	if safe == "" {
		return "mcp-image"
	}
	return safe
}

// TestOptions 是设置页“测试连接”使用的完整配置快照。
//
// 与运行时挂载共用同一套字段，避免测试通过但保存后因缺 Headers/Timeout 失败。
type TestOptions struct {
	Transport       string
	Command         string
	Args            []string
	Env             map[string]string
	Headers         map[string]string
	Endpoint        string
	Timeout         time.Duration
	ProtocolVersion string
}

// TestConnection 测试指定 MCP 服务配置的连通性与握手结果，返回成功发现的工具名称列表。
func TestConnection(ctx context.Context, opts TestOptions) ([]string, error) {
	var (
		client *Client
		err    error
	)
	remoteOpts := RemoteOptions{
		Headers:         opts.Headers,
		Timeout:         opts.Timeout,
		ProtocolVersion: opts.ProtocolVersion,
	}
	switch strings.ToLower(strings.TrimSpace(opts.Transport)) {
	case "http":
		if strings.TrimSpace(opts.Endpoint) == "" {
			return nil, fmt.Errorf("HTTP 端点 URL 不能为空")
		}
		client = NewHTTPClientWithOptions(opts.Endpoint, remoteOpts)
	case "sse":
		if strings.TrimSpace(opts.Endpoint) == "" {
			return nil, fmt.Errorf("SSE 端点 URL 不能为空")
		}
		client, err = NewSSEClientWithOptions(opts.Endpoint, remoteOpts)
	default: // stdio
		if strings.TrimSpace(opts.Command) == "" {
			return nil, fmt.Errorf("启动命令 (Command) 不能为空")
		}
		client, err = StartSubprocessClient(opts.Command, opts.Args, opts.Env)
	}
	if err != nil {
		return nil, fmt.Errorf("启动连接失败: %w", err)
	}
	defer client.Close()

	// 执行 initialize 握手协议
	if err := client.Initialize(ctx); err != nil {
		return nil, fmt.Errorf("初始化握手失败: %w", err)
	}

	// 探测暴露的 tools
	toolsList, err := client.ListTools(ctx)
	if err != nil {
		return nil, fmt.Errorf("获取工具列表失败: %w", err)
	}

	names := make([]string, 0, len(toolsList))
	for _, t := range toolsList {
		if t.Name != "" {
			names = append(names, t.Name)
		}
	}
	sort.Strings(names)
	return names, nil
}
