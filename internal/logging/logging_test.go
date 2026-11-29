package logging

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fixedNow 返回可推进的假时钟，测试用它控制文件名与保留期。
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func readEntries(t *testing.T, path string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("log line is not valid JSON: %v\nline: %s", err, line)
		}
		out = append(out, m)
	}
	return out
}

func TestLogger_WritesStructuredEntry(t *testing.T) {
	dir := t.TempDir()
	clock := &fakeClock{now: time.Date(2026, 11, 30, 10, 0, 0, 0, time.Local)}
	closeFn := Init(Options{Dir: dir, Now: clock.Now})
	defer closeFn()

	New("core.loop").Info("turn.finished", "Turn finished", Fields{
		SessionID:  "sess_1",
		TurnID:     "turn_1",
		ToolCallID: "call_1",
		Status:     "completed",
		Duration:   1500 * time.Millisecond,
		Context: map[string]any{
			"inputTokens":  120,
			"outputTokens": 30,
			"steps":        2,
		},
	})

	path := filepath.Join(dir, "cofellow-2026-11-30.jsonl")
	entries := readEntries(t, path)
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries))
	}
	e := entries[0]
	if e["level"] != "info" || e["event"] != "turn.finished" || e["module"] != "core.loop" {
		t.Fatalf("bad identity fields: %+v", e)
	}
	if e["sessionId"] != "sess_1" || e["turnId"] != "turn_1" || e["toolCallId"] != "call_1" {
		t.Fatalf("bad correlation fields: %+v", e)
	}
	if e["durationMs"].(float64) != 1500 || e["status"] != "completed" {
		t.Fatalf("bad settlement fields: %+v", e)
	}
	ctx := e["context"].(map[string]any)
	if ctx["inputTokens"].(float64) != 120 || ctx["steps"].(float64) != 2 {
		t.Fatalf("bad context: %+v", ctx)
	}
	if _, err := time.Parse(time.RFC3339Nano, e["timestamp"].(string)); err != nil {
		t.Fatalf("timestamp is not RFC3339Nano: %v", err)
	}
}

func TestLogger_LevelFilter(t *testing.T) {
	dir := t.TempDir()
	closeFn := Init(Options{Dir: dir, Level: LevelWarn, Now: func() time.Time {
		return time.Date(2026, 11, 30, 10, 0, 0, 0, time.Local)
	}})
	defer closeFn()
	l := New("test")
	l.Debug("d", "debug", Fields{})
	l.Info("i", "info", Fields{})
	l.Warn("w", "warn", Fields{})
	l.Error("e", "error", errors.New("boom"), Fields{})

	entries := readEntries(t, filepath.Join(dir, "cofellow-2026-11-30.jsonl"))
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2 (warn+error)", len(entries))
	}
	if entries[0]["level"] != "warn" || entries[1]["level"] != "error" {
		t.Fatalf("levels = %v/%v", entries[0]["level"], entries[1]["level"])
	}
}

// Options.Level 的零值是「未指定」，默认必须是 Info：否则每个入口
// Init(Options{Dir: ...}) 都会静默打开 debug，把逐条工具 started 也写进去。
func TestInit_DefaultsToInfoLevel(t *testing.T) {
	dir := t.TempDir()
	closeFn := Init(Options{Dir: dir, Now: func() time.Time {
		return time.Date(2026, 11, 30, 10, 0, 0, 0, time.Local)
	}})
	defer closeFn()

	l := New("test")
	l.Debug("debug.event", "debug", Fields{})
	l.Info("info.event", "info", Fields{})

	entries := readEntries(t, filepath.Join(dir, "cofellow-2026-11-30.jsonl"))
	if len(entries) != 1 || entries[0]["event"] != "info.event" {
		t.Fatalf("entries = %+v, want only info.event", entries)
	}

	// 显式 debug（Options 或 SetLevel）仍然要生效。
	SetLevel(LevelDebug)
	l.Debug("debug.after", "debug", Fields{})
	if got := len(readEntries(t, filepath.Join(dir, "cofellow-2026-11-30.jsonl"))); got != 2 {
		t.Fatalf("entries after SetLevel = %d, want 2", got)
	}
}

func TestLogger_RedactsSensitiveKeysButKeepsTokenCounts(t *testing.T) {
	dir := t.TempDir()
	closeFn := Init(Options{Dir: dir, Now: func() time.Time {
		return time.Date(2026, 11, 30, 10, 0, 0, 0, time.Local)
	}})
	defer closeFn()

	New("test").Info("redact", "redaction", Fields{Context: map[string]any{
		"apiKey":          "sk-secret",
		"password":        "hunter2",
		"authorization":   "Bearer abc",
		"inputTokens":     42,
		"cacheReadTokens": 7,
		"nested": map[string]any{
			"secret": "s",
			"outer":  "visible",
		},
	}})

	ctx := readEntries(t, filepath.Join(dir, "cofellow-2026-11-30.jsonl"))[0]["context"].(map[string]any)
	for _, k := range []string{"apiKey", "password", "authorization"} {
		if ctx[k] != redactedMarker {
			t.Fatalf("%s = %v, want %s", k, ctx[k], redactedMarker)
		}
	}
	if ctx["inputTokens"].(float64) != 42 || ctx["cacheReadTokens"].(float64) != 7 {
		t.Fatalf("token counts must stay readable: %+v", ctx)
	}
	nested := ctx["nested"].(map[string]any)
	if nested["secret"] != redactedMarker || nested["outer"] != "visible" {
		t.Fatalf("nested redaction = %+v", nested)
	}
}

func TestLogger_RotatesByLocalDay(t *testing.T) {
	dir := t.TempDir()
	clock := &fakeClock{now: time.Date(2026, 11, 30, 23, 59, 0, 0, time.Local)}
	closeFn := Init(Options{Dir: dir, Now: clock.Now})
	defer closeFn()

	l := New("test")
	l.Info("day1", "first", Fields{})
	clock.Advance(2 * time.Minute) // 跨到次日 00:01
	l.Info("day2", "second", Fields{})

	for _, day := range []string{"2026-11-30", "2026-12-01"} {
		entries := readEntries(t, filepath.Join(dir, "cofellow-"+day+".jsonl"))
		if len(entries) != 1 {
			t.Fatalf("%s entries = %d, want 1", day, len(entries))
		}
	}
}

func TestLogger_CleansUpExpiredFiles(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.Local)
	old := filepath.Join(dir, "cofellow-2026-11-20.jsonl")
	keep := filepath.Join(dir, "cofellow-2026-11-25.jsonl")
	other := filepath.Join(dir, "notes.txt")
	for _, p := range []string{old, keep, other} {
		if err := os.WriteFile(p, []byte("{}\n"), 0o600); err != nil {
			t.Fatalf("seed %s: %v", p, err)
		}
	}

	closeFn := Init(Options{Dir: dir, Now: func() time.Time { return now }, RetentionDays: 7})
	defer closeFn()

	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("expired log should be removed, stat err = %v", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("log inside retention window removed: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("unrelated file must not be touched: %v", err)
	}
}

func TestLogger_ConcurrentWritesStayParseable(t *testing.T) {
	dir := t.TempDir()
	closeFn := Init(Options{Dir: dir, Now: func() time.Time {
		return time.Date(2026, 11, 30, 10, 0, 0, 0, time.Local)
	}})
	defer closeFn()

	l := New("test")
	var wg sync.WaitGroup
	for g := 0; g < 20; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				l.Info("concurrent", "line", Fields{Context: map[string]any{"g": g, "i": i}})
			}
		}(g)
	}
	wg.Wait()

	entries := readEntries(t, filepath.Join(dir, "cofellow-2026-11-30.jsonl"))
	if len(entries) != 1000 {
		t.Fatalf("entries = %d, want 1000", len(entries))
	}
}

func TestLogger_ErrorCarriesTypeAndCode(t *testing.T) {
	dir := t.TempDir()
	closeFn := Init(Options{Dir: dir, Now: func() time.Time {
		return time.Date(2026, 11, 30, 10, 0, 0, 0, time.Local)
	}})
	defer closeFn()

	New("test").Error("model.request.failed", "failed", codedError{}, Fields{})
	e := readEntries(t, filepath.Join(dir, "cofellow-2026-11-30.jsonl"))[0]
	errObj := e["error"].(map[string]any)
	if errObj["message"] != "upstream exploded" || errObj["code"] != "upstream_error" {
		t.Fatalf("error object = %+v", errObj)
	}
	if !strings.Contains(errObj["type"].(string), "codedError") {
		t.Fatalf("error type = %v", errObj["type"])
	}
}

type codedError struct{}

func (codedError) Error() string { return "upstream exploded" }
func (codedError) Code() string  { return "upstream_error" }

// 错误消息里拼进来的 URL 可能带 userinfo 密码或 query token，
// 这类凭据不是结构化字段，key 脱敏覆盖不到，必须在文本层再兜一次。
func TestLogger_ErrorTextRedactsURLSecrets(t *testing.T) {
	dir := t.TempDir()
	closeFn := Init(Options{Dir: dir, Now: func() time.Time {
		return time.Date(2026, 11, 30, 10, 0, 0, 0, time.Local)
	}})
	defer closeFn()

	New("test").Error("fetch.failed", "failed",
		errors.New("get https://user:hunter2@example.com/cb?token=abc123 failed"), Fields{})

	e := readEntries(t, filepath.Join(dir, "cofellow-2026-11-30.jsonl"))[0]
	msg := e["error"].(map[string]any)["message"].(string)
	for _, secret := range []string{"hunter2", "abc123"} {
		if strings.Contains(msg, secret) {
			t.Fatalf("error message leaked %q: %s", secret, msg)
		}
	}
	if !strings.Contains(msg, "user:[Redacted]@example.com") || !strings.Contains(msg, "token=[Redacted]") {
		t.Fatalf("unexpected sanitized message: %s", msg)
	}
}

func TestStdLogWriter_BridgesStandardLog(t *testing.T) {
	dir := t.TempDir()
	closeFn := Init(Options{Dir: dir, Now: func() time.Time {
		return time.Date(2026, 11, 30, 10, 0, 0, 0, time.Local)
	}})
	defer closeFn()

	logger := log.New(StdLogWriter(), "", 0)
	logger.Printf("pprof: listening on %s", "127.0.0.1:6060")

	entries := readEntries(t, filepath.Join(dir, "cofellow-2026-11-30.jsonl"))
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries))
	}
	if entries[0]["event"] != "std.log" || entries[0]["module"] != "std" {
		t.Fatalf("entry = %+v", entries[0])
	}
	if !strings.Contains(entries[0]["message"].(string), "pprof: listening") {
		t.Fatalf("message = %v", entries[0]["message"])
	}
}

func TestLogger_NoopBeforeInit(t *testing.T) {
	// 未 Init 时打日志不能 panic，也不能在默认目录写文件。
	l := New("test")
	l.Info("x", "y", Fields{Context: map[string]any{"n": 1}})
}

func TestRedact_UnsupportedValuesBecomePlaceholder(t *testing.T) {
	out := redactMap(map[string]any{"structured": struct{ A int }{A: 1}})
	if got := out["structured"]; got != "[Redacted:Unsupported]" {
		t.Fatalf("got %v", got)
	}
}

func TestRedact_DepthLimit(t *testing.T) {
	var v any = "deep"
	for i := 0; i < 20; i++ {
		v = map[string]any{"k": v}
	}
	out := redactMap(map[string]any{"root": v})
	// 逐层下钻，第 9 层应出现深度占位符。
	cur := out["root"]
	for i := 0; i < 8; i++ {
		m, ok := cur.(map[string]any)
		if !ok {
			t.Fatalf("level %d: unexpected %T", i, cur)
		}
		cur = m["k"]
	}
	if cur != depthLimitMarker {
		t.Fatalf("got %v, want %v", cur, depthLimitMarker)
	}
}
