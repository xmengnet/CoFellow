package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

// defaultMaxFrame 是单帧上限。diff 块会带整文件文本，几十 MB 是可能的；
// 超过这个量级基本可以判定是协议错乱或恶意输入，直接断开比 OOM 好。
const defaultMaxFrame = 64 << 20

// Handler 处理一条入站请求。返回 (result, nil) 表示成功；
// 返回 (nil, err) 表示失败。result 会被 json.Marshal 成响应体。
type Handler func(ctx context.Context, params json.RawMessage) (any, *Error)

// NotifyHandler 处理一条入站通知（无响应）。
type NotifyHandler func(params json.RawMessage)

// Conn 是一条双向 JSON-RPC 2.0 连接（NDJSON 帧）。
//
// 并发模型：
//   - 一个读循环（Serve）负责解帧与分发；
//   - 入站请求在独立 goroutine 里执行，互不阻塞；
//   - 入站通知在读循环内同步执行（只有 session/cancel 这类快操作，
//     同步才能保证「cancel 先于后续 prompt」的顺序）；
//   - 出站请求（Call）按 id 路由回包，支持 ctx 取消；
//   - 所有写操作串行化，保证帧不交错。
type Conn struct {
	in  io.Reader
	out io.Writer

	writeMu sync.Mutex

	mu       sync.Mutex
	pending  map[string]chan *Response
	inflight map[string]context.CancelFunc
	handlers map[string]Handler
	// syncHandlers 在读循环内同步执行，用于「必须早于后续请求生效」的方法
	// （典型是 initialize：它之后的所有请求都依赖协商结果）。
	syncHandlers map[string]Handler
	notifies     map[string]NotifyHandler
	nextID       int64
	closed       bool
	closeErr     error

	done      chan struct{}
	closeOnce sync.Once

	maxFrame int
	logf     func(format string, args ...any)
}

// ConnOption 调整连接行为。
type ConnOption func(*Conn)

// WithMaxFrame 设置单帧字节上限。
func WithMaxFrame(n int) ConnOption {
	return func(c *Conn) {
		if n > 0 {
			c.maxFrame = n
		}
	}
}

// WithLogf 注入诊断日志出口（必须写 stderr，不能写 stdout）。
func WithLogf(fn func(format string, args ...any)) ConnOption {
	return func(c *Conn) {
		if fn != nil {
			c.logf = fn
		}
	}
}

// NewConn 创建连接。in 通常是 stdin，out 通常是 stdout。
func NewConn(in io.Reader, out io.Writer, opts ...ConnOption) *Conn {
	c := &Conn{
		in:           in,
		out:          out,
		pending:      make(map[string]chan *Response),
		inflight:     make(map[string]context.CancelFunc),
		handlers:     make(map[string]Handler),
		syncHandlers: make(map[string]Handler),
		notifies:     make(map[string]NotifyHandler),
		done:         make(chan struct{}),
		maxFrame:     defaultMaxFrame,
		logf:         func(string, ...any) {},
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Handle 注册入站请求处理器。
func (c *Conn) Handle(method string, h Handler) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.handlers[method] = h
}

// HandleSync 注册一个在读循环内同步执行的请求处理器。
//
// 用途：initialize 这类「后续请求依赖其结果」的方法。异步执行时，
// 客户端紧接着发来的 session/new 可能先于 initialize 完成，被误判为
// 「未初始化」。同步执行只适合 O(1) 的短操作，长任务仍用 Handle。
func (c *Conn) HandleSync(method string, h Handler) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.syncHandlers[method] = h
}

// HandleNotify 注册入站通知处理器。
func (c *Conn) HandleNotify(method string, h NotifyHandler) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.notifies[method] = h
}

// Done 在连接关闭后关闭。
func (c *Conn) Done() <-chan struct{} { return c.done }

// Serve 跑读循环，直到对端关闭或出错。正常 EOF 返回 nil。
func (c *Conn) Serve(ctx context.Context) error {
	r := bufio.NewReaderSize(c.in, 64*1024)
	for {
		line, err := readFrame(r, c.maxFrame)
		if len(line) > 0 {
			if trimmed := trimSpaceBytes(line); len(trimmed) > 0 {
				c.handleFrame(ctx, trimmed)
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				c.shutdown(nil)
				return nil
			}
			c.shutdown(err)
			return err
		}
	}
}

// readFrame 读一行完整帧。允许最后一行没有换行符（对端直接关管道）。
func readFrame(r *bufio.Reader, max int) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := r.ReadSlice('\n')
		if len(buf)+len(chunk) > max {
			return nil, fmt.Errorf("单帧超过 %d 字节上限", max)
		}
		buf = append(buf, chunk...)
		switch {
		case err == nil:
			return buf, nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case errors.Is(err, io.EOF) && len(buf) > 0:
			return buf, nil
		default:
			return buf, err
		}
	}
}

func (c *Conn) handleFrame(ctx context.Context, line []byte) {
	var env envelope
	if err := json.Unmarshal(line, &env); err != nil {
		c.writeError(nil, ErrParse(err.Error()))
		return
	}
	switch {
	case env.Method != "" && env.hasID():
		c.dispatchRequest(ctx, &env)
	case env.Method != "":
		c.dispatchNotification(&env)
	case env.hasID():
		c.deliver(&env)
	default:
		c.writeError(nil, ErrInvalidRequest("缺少 method 与 id"))
	}
}

func (c *Conn) dispatchRequest(parent context.Context, env *envelope) {
	c.mu.Lock()
	h := c.handlers[env.Method]
	sync := c.syncHandlers[env.Method]
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return
	}
	if sync != nil {
		// 同步执行：保证它之后到达的请求能看到它的副作用。
		result, rerr := invokeHandler(parent, sync, env.Params)
		if rerr != nil {
			c.writeError(env.ID, rerr)
			return
		}
		c.writeResult(env.ID, result)
		return
	}
	if h == nil {
		c.writeError(env.ID, ErrMethodNotFound(env.Method))
		return
	}

	key := idKey(env.ID)
	ctx, cancel := context.WithCancel(parent)
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		cancel()
		return
	}
	c.inflight[key] = cancel
	c.mu.Unlock()

	go func() {
		defer func() {
			c.mu.Lock()
			delete(c.inflight, key)
			c.mu.Unlock()
			cancel()
		}()
		result, rerr := invokeHandler(ctx, h, env.Params)
		if rerr != nil {
			c.writeError(env.ID, rerr)
			return
		}
		c.writeResult(env.ID, result)
	}()
}

// invokeHandler 执行处理器并把 panic 收敛成内部错误：
// 一条请求把进程打挂会让编辑器里的整个会话消失，代价远大于返回一个错误。
func invokeHandler(ctx context.Context, h Handler, params json.RawMessage) (result any, rerr *Error) {
	defer func() {
		if rec := recover(); rec != nil {
			result = nil
			rerr = ErrInternal(fmt.Sprintf("handler panic: %v", rec))
		}
	}()
	return h(ctx, params)
}

func (c *Conn) dispatchNotification(env *envelope) {
	c.mu.Lock()
	h := c.notifies[env.Method]
	c.mu.Unlock()
	if h == nil {
		// 未知通知按规范忽略（不能回错误：通知没有 id）。
		c.logf("acp: 忽略未知通知 %s", env.Method)
		return
	}
	h(env.Params)
}

func (c *Conn) deliver(env *envelope) {
	key := idKey(env.ID)
	c.mu.Lock()
	ch := c.pending[key]
	c.mu.Unlock()
	if ch == nil {
		c.logf("acp: 收到未知 id 的响应 %s", key)
		return
	}
	select {
	case ch <- &Response{ID: env.ID, Result: env.Result, Error: env.Error}:
	default:
	}
}

// Call 发一条出站请求并等待响应。
//
// ctx 结束时返回 ErrCancelled，但**不会**自动给对端发 $/cancel_request：
// 是否通知对端由调用方决定（见 CancelRequest）。
func (c *Conn) Call(ctx context.Context, method string, params any) (json.RawMessage, *Error) {
	id, raw, err := c.newRequest(method, params)
	if err != nil {
		return nil, ErrInternal(err.Error())
	}
	key := idKey(id)
	ch := make(chan *Response, 1)

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, c.closedError()
	}
	c.pending[key] = ch
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.pending, key)
		c.mu.Unlock()
	}()

	if werr := c.writeMessage(Request{JSONRPC: "2.0", ID: id, Method: method, Params: raw}); werr != nil {
		return nil, ErrInternal(werr.Error())
	}

	select {
	case resp := <-ch:
		return resp.Result, resp.Error
	case <-ctx.Done():
		return nil, ErrCancelled()
	case <-c.done:
		return nil, c.closedError()
	}
}

// CallInto 是 Call 的便捷版：把 result 解到 out。
func (c *Conn) CallInto(ctx context.Context, method string, params, out any) *Error {
	raw, rerr := c.Call(ctx, method, params)
	if rerr != nil {
		return rerr
	}
	if out == nil || len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return ErrInternal(fmt.Sprintf("解析 %s 响应失败：%v", method, err))
	}
	return nil
}

// Notify 发一条通知。
func (c *Conn) Notify(method string, params any) error {
	raw, err := marshalParams(params)
	if err != nil {
		return err
	}
	return c.writeMessage(Notification{JSONRPC: "2.0", Method: method, Params: raw})
}

// CancelRequest 通知对端取消某个在飞请求（$/cancel_request）。
func (c *Conn) CancelRequest(id json.RawMessage) error {
	return c.Notify("$/cancel_request", map[string]json.RawMessage{"requestId": id})
}

// CancelInbound 取消一条正在执行的入站请求（本地取消，不等对端）。
func (c *Conn) CancelInbound(id json.RawMessage) bool {
	key := idKey(id)
	c.mu.Lock()
	cancel := c.inflight[key]
	c.mu.Unlock()
	if cancel == nil {
		return false
	}
	cancel()
	return true
}

// Close 关闭连接：取消在飞请求、唤醒等待方、关闭底层 writer。
func (c *Conn) Close() error {
	c.shutdown(nil)
	if closer, ok := c.out.(io.Closer); ok {
		return closer.Close()
	}
	return nil
}

func (c *Conn) newRequest(method string, params any) (json.RawMessage, json.RawMessage, error) {
	raw, err := marshalParams(params)
	if err != nil {
		return nil, nil, err
	}
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	c.mu.Unlock()
	idRaw, err := json.Marshal(id)
	if err != nil {
		return nil, nil, err
	}
	return idRaw, raw, nil
}

// marshalParams 把参数序列化；nil 参数序列化成省略（omitempty 生效）。
func marshalParams(params any) (json.RawMessage, error) {
	if params == nil {
		return nil, nil
	}
	if raw, ok := params.(json.RawMessage); ok {
		return raw, nil
	}
	return json.Marshal(params)
}

func (c *Conn) writeResult(id json.RawMessage, result any) {
	var raw json.RawMessage
	if result != nil {
		data, err := json.Marshal(result)
		if err != nil {
			c.writeError(id, ErrInternal(fmt.Sprintf("序列化响应失败：%v", err)))
			return
		}
		raw = data
	} else {
		raw = json.RawMessage("null")
	}
	if err := c.writeMessage(Response{JSONRPC: "2.0", ID: id, Result: raw}); err != nil {
		c.logf("acp: 写响应失败：%v", err)
	}
}

func (c *Conn) writeError(id json.RawMessage, e *Error) {
	if id == nil {
		id = json.RawMessage("null")
	}
	if err := c.writeMessage(Response{JSONRPC: "2.0", ID: id, Error: e}); err != nil {
		c.logf("acp: 写错误响应失败：%v", err)
	}
}

func (c *Conn) writeMessage(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	// json.Marshal 不会产生裸换行，所以这里只需补帧分隔符。
	data = append(data, '\n')
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.out.Write(data)
	return err
}

func (c *Conn) shutdown(err error) {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		c.closed = true
		c.closeErr = err
		pending := c.pending
		c.pending = make(map[string]chan *Response)
		inflight := c.inflight
		c.inflight = make(map[string]context.CancelFunc)
		c.mu.Unlock()

		for _, cancel := range inflight {
			cancel()
		}
		for _, ch := range pending {
			select {
			case ch <- &Response{Error: c.closedError()}:
			default:
			}
		}
		close(c.done)
	})
}

func (c *Conn) closedError() *Error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closeErr != nil {
		return ErrInternal(fmt.Sprintf("连接已关闭：%v", c.closeErr))
	}
	return ErrInternal("连接已关闭")
}
