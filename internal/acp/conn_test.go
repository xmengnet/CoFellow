package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

// newPair 建一对背靠背的连接：a 的写端接 b 的读端，反之亦然。
// 两个 Serve 都在后台跑，测试结束时统一关闭。
func newPair(t *testing.T) (*Conn, *Conn) {
	t.Helper()
	a2bR, a2bW := io.Pipe()
	b2aR, b2aW := io.Pipe()
	a := NewConn(a2bR, b2aW)
	b := NewConn(b2aR, a2bW)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		_ = a.Close()
		_ = b.Close()
	})
	go func() { _ = a.Serve(ctx) }()
	go func() { _ = b.Serve(ctx) }()
	return a, b
}

func TestConn_Call_RoutesResponseByID(t *testing.T) {
	a, b := newPair(t)
	b.Handle("echo", func(_ context.Context, params json.RawMessage) (any, *Error) {
		var in struct {
			V string `json:"v"`
		}
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, ErrInvalidParams(err.Error())
		}
		return map[string]string{"v": in.V}, nil
	})

	var wg sync.WaitGroup
	results := make([]string, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			var out struct {
				V string `json:"v"`
			}
			if rerr := a.CallInto(context.Background(), "echo", map[string]string{"v": string(rune('a' + i))}, &out); rerr != nil {
				t.Errorf("call %d: %v", i, rerr)
				return
			}
			results[i] = out.V
		}(i)
	}
	wg.Wait()

	for i, got := range results {
		want := string(rune('a' + i))
		if got != want {
			t.Fatalf("第 %d 个并发请求拿错了响应：got %q want %q", i, got, want)
		}
	}
}

func TestConn_Handle_StringIDIsEchoedVerbatim(t *testing.T) {
	// 对端用字符串 id 发请求：响应必须逐字节回显同一个 id。
	// 客户端按自己的 id 匹配回包，归一化成数字会让它永远等不到结果。
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	c := NewConn(inR, outW)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = c.Serve(ctx) }()
	defer c.Close()

	c.Handle("ping", func(context.Context, json.RawMessage) (any, *Error) {
		return map[string]bool{"ok": true}, nil
	})

	go func() {
		_, _ = inW.Write([]byte(`{"jsonrpc":"2.0","id":"req-abc","method":"ping"}` + "\n"))
	}()

	line, err := bufio.NewReader(outR).ReadString('\n')
	if err != nil {
		t.Fatalf("读响应失败：%v", err)
	}
	var resp Response
	if err := json.Unmarshal([]byte(line), &resp); err != nil {
		t.Fatalf("响应不是合法 JSON：%v", err)
	}
	if string(resp.ID) != `"req-abc"` {
		t.Fatalf("id 未原样回显：%s", resp.ID)
	}
	if resp.Error != nil {
		t.Fatalf("不应有错误：%+v", resp.Error)
	}
}

func TestConn_Deliver_IgnoresMismatchedID(t *testing.T) {
	// 对端回了一个没人等的 id：必须丢弃，不能投给「当前」的等待者。
	// 投错会让两个并发请求互相拿到对方的结果。
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	c := NewConn(inR, outW)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = c.Serve(ctx) }()
	defer c.Close()

	done := make(chan *Error, 1)
	go func() {
		_, rerr := c.Call(context.Background(), "ping", nil)
		done <- rerr
	}()

	reqLine, err := bufio.NewReader(outR).ReadString('\n')
	if err != nil {
		t.Fatalf("读请求失败：%v", err)
	}
	var req Request
	if err := json.Unmarshal([]byte(reqLine), &req); err != nil {
		t.Fatalf("请求不是合法 JSON：%v", err)
	}
	go func() {
		_, _ = inW.Write([]byte(`{"jsonrpc":"2.0","id":9999,"result":{"ok":true}}` + "\n"))
	}()

	select {
	case rerr := <-done:
		t.Fatalf("错误 id 的响应不应被投递，实际返回 %+v", rerr)
	case <-time.After(100 * time.Millisecond):
		// 正确：仍在等待。
	}

	go func() {
		_, _ = inW.Write([]byte(`{"jsonrpc":"2.0","id":` + string(req.ID) + `,"result":{"ok":true}}` + "\n"))
	}()
	select {
	case rerr := <-done:
		if rerr != nil {
			t.Fatalf("正确 id 的响应应被投递：%+v", rerr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("正确 id 的响应没有被投递")
	}
}

func TestConn_Handle_UnknownMethodReturnsMethodNotFound(t *testing.T) {
	a, b := newPair(t)
	_ = b // 只有 a 发请求，b 没注册任何处理器

	_, rerr := a.Call(context.Background(), "nope", nil)
	if rerr == nil {
		t.Fatal("期望 method not found，实际成功")
	}
	if rerr.Code != CodeMethodNotFound {
		t.Fatalf("错误码 = %d，期望 %d", rerr.Code, CodeMethodNotFound)
	}
}

func TestConn_Handle_PanicBecomesInternalError(t *testing.T) {
	a, b := newPair(t)
	b.Handle("boom", func(context.Context, json.RawMessage) (any, *Error) {
		panic("kaboom")
	})

	_, rerr := a.Call(context.Background(), "boom", nil)
	if rerr == nil || rerr.Code != CodeInternalError {
		t.Fatalf("panic 未收敛成内部错误：%+v", rerr)
	}
	if !strings.Contains(rerr.Message, "kaboom") {
		t.Fatalf("错误信息丢了 panic 内容：%q", rerr.Message)
	}
}

func TestConn_Notify_UnknownNotificationIgnored(t *testing.T) {
	a, b := newPair(t)
	// b 没注册该通知：不能回错误（通知没有 id），也不能断开连接。
	if err := a.Notify("unknown/notify", map[string]string{"x": "1"}); err != nil {
		t.Fatalf("发通知失败：%v", err)
	}
	// 连接仍然可用。
	b.Handle("ping", func(context.Context, json.RawMessage) (any, *Error) {
		return map[string]bool{"ok": true}, nil
	})
	if _, rerr := a.Call(context.Background(), "ping", nil); rerr != nil {
		t.Fatalf("未知通知后连接不可用：%v", rerr)
	}
}

func TestConn_Call_ContextCancelReturnsCancelled(t *testing.T) {
	a, b := newPair(t)
	release := make(chan struct{})
	b.Handle("slow", func(ctx context.Context, _ json.RawMessage) (any, *Error) {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil, nil
	})
	defer close(release)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, rerr := a.Call(ctx, "slow", nil)
	if rerr == nil || rerr.Code != CodeRequestCancelled {
		t.Fatalf("ctx 超时未返回 cancelled：%+v", rerr)
	}
}

func TestConn_Serve_InvalidJSONReturnsParseError(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	c := NewConn(inR, outW)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = c.Serve(ctx) }()
	defer c.Close()

	go func() { _, _ = inW.Write([]byte("{not json}\n")) }()

	line, err := bufio.NewReader(outR).ReadString('\n')
	if err != nil {
		t.Fatalf("读响应失败：%v", err)
	}
	var resp Response
	if err := json.Unmarshal([]byte(line), &resp); err != nil {
		t.Fatalf("响应不是合法 JSON：%v", err)
	}
	if resp.Error == nil || resp.Error.Code != CodeParseError {
		t.Fatalf("期望 parse error，实际 %+v", resp.Error)
	}
}

func TestConn_Serve_EOFClosesPendingCalls(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	c := NewConn(inR, outW)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = c.Serve(ctx) }()

	done := make(chan *Error, 1)
	go func() {
		_, rerr := c.Call(context.Background(), "never/answered", nil)
		done <- rerr
	}()

	// 等请求写出去，再关掉对端。
	time.Sleep(20 * time.Millisecond)
	_ = inW.Close()
	_ = outR.Close()

	select {
	case rerr := <-done:
		if rerr == nil {
			t.Fatal("对端关闭后 pending 调用应返回错误")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("对端关闭后 pending 调用没有返回")
	}
}

func TestConn_CancelInbound_CancelsHandlerContext(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	c := NewConn(inR, outW)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = c.Serve(ctx) }()
	defer c.Close()

	started := make(chan struct{})
	cancelled := make(chan struct{})
	c.Handle("work", func(hctx context.Context, _ json.RawMessage) (any, *Error) {
		close(started)
		<-hctx.Done()
		close(cancelled)
		return nil, ErrCancelled()
	})

	go func() { _, _ = inW.Write([]byte(`{"jsonrpc":"2.0","id":7,"method":"work"}` + "\n")) }()
	<-started
	if !c.CancelInbound(json.RawMessage("7")) {
		t.Fatal("CancelInbound 未找到在飞请求")
	}
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("处理器 ctx 未被取消")
	}
	// 响应仍应写出（cancelled 错误）。
	line, err := bufio.NewReader(outR).ReadString('\n')
	if err != nil {
		t.Fatalf("读响应失败：%v", err)
	}
	var resp Response
	if err := json.Unmarshal([]byte(line), &resp); err != nil {
		t.Fatalf("响应不是合法 JSON：%v", err)
	}
	if resp.Error == nil || resp.Error.Code != CodeRequestCancelled {
		t.Fatalf("期望 cancelled 错误，实际 %+v", resp.Error)
	}
}

func TestConn_Write_FramesAreSingleLine(t *testing.T) {
	var buf strings.Builder
	c := NewConn(strings.NewReader(""), &buf)
	// 带换行的文本必须被 JSON 转义，不能把一帧拆成两行。
	if err := c.Notify("x", map[string]string{"text": "a\nb"}); err != nil {
		t.Fatalf("发通知失败：%v", err)
	}
	out := buf.String()
	if strings.Count(out, "\n") != 1 || !strings.HasSuffix(out, "\n") {
		t.Fatalf("帧不是单行 NDJSON：%q", out)
	}
}

func TestConn_MaxFrame_RejectsOversizedLine(t *testing.T) {
	inR, inW := io.Pipe()
	c := NewConn(inR, io.Discard, WithMaxFrame(32))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() { errCh <- c.Serve(ctx) }()

	go func() {
		_, _ = inW.Write([]byte(strings.Repeat("x", 64) + "\n"))
	}()

	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("超长帧应返回错误")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("超长帧没有触发断开")
	}
}

func TestConn_ReadFrame_LastLineWithoutNewline(t *testing.T) {
	// 对端直接关管道时最后一行可能没有换行符，仍要当成完整帧。
	r := bufio.NewReader(strings.NewReader(`{"jsonrpc":"2.0","method":"x"}`))
	line, err := readFrame(r, 1024)
	if err != nil && !errors.Is(err, io.EOF) {
		t.Fatalf("读帧失败：%v", err)
	}
	if !strings.Contains(string(line), `"method":"x"`) {
		t.Fatalf("最后一行未按完整帧返回：%q", line)
	}
}
