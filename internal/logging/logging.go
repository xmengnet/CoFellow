// Package logging 是 CoFellow 的进程内运行日志：按天一个 JSONL 文件，
// 每行一个结构化事件，字段对齐原版 ZCode（timestamp/level/event/module/
// message/sessionId/turnId/toolCallId/durationMs/status/context/error）。
//
// # 为什么不是 log 标准库
//
// 标准库只能输出自由文本，排查时无法按 session/turn/toolCall 关联，也无法
// 用 jq 做聚合。桌面端从图标启动时 stderr 没有接收方（.desktop 的
// Terminal=false），只有落盘才有意义。
//
// # 边界
//
//   - 只记元数据，绝不记 prompt 正文、工具入参与输出：正文由会话库负责，
//     日志一旦写入磁盘就难以撤回。
//   - 上下文按 key 脱敏（api key / token / password 等），但计数类 key
//     （inputTokens 等）在白名单里保持原值——原版把 usageCacheReadTokens
//     也打成 [Redacted]，排障时看不到用量，这里不重复那个缺陷。
//   - 日志失败永远不能打断业务：写盘/序列化/目录创建的错误一律吞掉。
//
// # 默认关闭
//
// 包级默认 sink 是 nil，只有调用 Init 之后才写盘。因此单元测试与其他入口
// 不需要任何清理动作，也不会意外写进用户目录；Init 由各 cmd 入口显式调用。
package logging

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Level 是日志级别，数值越大越严重。
//
// 从 1 开始而不是 0：Options.Level 的零值必须能表示「未指定」并回落到 Info，
// 否则 Init(Options{Dir: ...}) 会静默打开 debug，默认日志量翻几倍。
type Level int

const (
	LevelDebug Level = iota + 1
	LevelInfo
	LevelWarn
	LevelError
)

var levelNames = map[Level]string{
	LevelDebug: "debug",
	LevelInfo:  "info",
	LevelWarn:  "warn",
	LevelError: "error",
}

// ParseLevel 解析 COFELLOW_LOG_LEVEL 的取值；无法识别时回落 info。
func ParseLevel(s string) Level {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return LevelDebug
	case "warn", "warning":
		return LevelWarn
	case "error":
		return LevelError
	default:
		return LevelInfo
	}
}

const (
	envLogDir     = "COFELLOW_LOG_DIR"
	envLogLevel   = "COFELLOW_LOG_LEVEL"
	envLogConsole = "COFELLOW_LOG_CONSOLE"

	filePrefix           = "cofellow-"
	fileSuffix           = ".jsonl"
	fileDateFormat       = "2006-01-02"
	defaultRetentionDays = 7
)

// Options 是 Init 的配置。Dir 为空时依次看 COFELLOW_LOG_DIR、COFELLOW_HOME，
// 最后回落到 ~/.cofellow/logs。
type Options struct {
	Dir string
	// Level 是写入文件的最低级别；默认 Info，COFELLOW_LOG_LEVEL 可覆盖。
	Level Level
	// Console 为 true 时同一份 JSONL 同时写 stderr；COFELLOW_LOG_CONSOLE=1 可覆盖。
	Console bool
	// RetentionDays 是保留天数，<=0 时取 7。
	RetentionDays int
	// Now 是时间源，测试可注入假时钟。
	Now func() time.Time
}

// Fields 是一条日志的关联字段。Context 里的内容会经过脱敏再落盘。
type Fields struct {
	SessionID  string
	TurnID     string
	ToolCallID string
	// Status 取 started / completed / failed / cancelled。
	Status   string
	Duration time.Duration
	Context  map[string]any
}

type entry struct {
	Timestamp  string         `json:"timestamp"`
	Level      string         `json:"level"`
	Event      string         `json:"event"`
	Module     string         `json:"module"`
	Message    string         `json:"message"`
	SessionID  string         `json:"sessionId,omitempty"`
	TurnID     string         `json:"turnId,omitempty"`
	ToolCallID string         `json:"toolCallId,omitempty"`
	DurationMS int64          `json:"durationMs,omitempty"`
	Status     string         `json:"status,omitempty"`
	Context    map[string]any `json:"context,omitempty"`
	Error      *errorInfo     `json:"error,omitempty"`
}

type errorInfo struct {
	Type    string `json:"type,omitempty"`
	Message string `json:"message"`
	Code    string `json:"code,omitempty"`
}

// sink 是文件与控制台的共享写入端。level 用原子量，便于将来热调级别。
type sink struct {
	mu            sync.Mutex
	dir           string
	level         atomic.Int32
	console       bool
	retentionDays int
	now           func() time.Time

	file *os.File
	date string // 当前打开文件对应的本地日期
	done bool
}

var (
	defaultMu   sync.RWMutex
	defaultSink *sink
)

// Init 打开日志目录并安装为包级默认 sink，返回关闭函数（幂等）。
//
// 目录里的过期文件在这里同步清理一次；之后每次跨天轮转时再清一次，
// 不额外起后台 goroutine——日志系统本身不该再引入需要回收的生命周期。
func Init(opts Options) func() {
	dir := opts.Dir
	if env := os.Getenv(envLogDir); env != "" {
		dir = env
	}
	if dir == "" {
		dir = defaultDir()
	}

	level := opts.Level
	if level == 0 {
		level = LevelInfo
	}
	if env := os.Getenv(envLogLevel); env != "" {
		level = ParseLevel(env)
	}
	console := opts.Console || os.Getenv(envLogConsole) == "1"
	retention := opts.RetentionDays
	if retention <= 0 {
		retention = defaultRetentionDays
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}

	s := &sink{
		dir:           dir,
		console:       console,
		retentionDays: retention,
		now:           now,
	}
	s.level.Store(int32(level))
	cleanup(s.dir, s.now(), s.retentionDays)

	defaultMu.Lock()
	old := defaultSink
	defaultSink = s
	defaultMu.Unlock()
	if old != nil {
		old.close()
	}

	var once sync.Once
	return func() {
		once.Do(func() {
			defaultMu.Lock()
			if defaultSink == s {
				defaultSink = nil
			}
			defaultMu.Unlock()
			s.close()
		})
	}
}

// SetLevel 调整运行期最低级别（设置页/排障开关将来可用）。
func SetLevel(level Level) {
	defaultMu.RLock()
	s := defaultSink
	defaultMu.RUnlock()
	if s != nil {
		s.level.Store(int32(level))
	}
}

// Dir 返回当前生效的日志目录（未初始化时返回默认目录），供设置页展示与
// 「打开日志目录」使用。
func Dir() string {
	defaultMu.RLock()
	s := defaultSink
	defaultMu.RUnlock()
	if s != nil {
		return s.dir
	}
	if env := os.Getenv(envLogDir); env != "" {
		return env
	}
	return defaultDir()
}

// defaultDir 与 config.AppHome 保持同一套规则，但不导入 config：logging 是
// 叶子包，内核与 config 都可能用到它，反向依赖会制造环。
func defaultDir() string {
	home := os.Getenv("COFELLOW_HOME")
	if home == "" {
		if h, err := os.UserHomeDir(); err == nil {
			home = filepath.Join(h, ".cofellow")
		} else {
			home = filepath.Join(os.TempDir(), ".cofellow")
		}
	}
	return filepath.Join(home, "logs")
}

// Logger 是带模块名的日志句柄。零值不可用，请用 New 创建；
// 句柄本身不持有文件，Init 之前创建、之后打日志同样生效。
type Logger struct {
	module string
}

// New 返回一个模块日志句柄。module 对应原版的字段，例如 core.loop、
// adapters.model、app。
func New(module string) *Logger {
	return &Logger{module: module}
}

func (l *Logger) Debug(event, message string, f Fields) {
	l.log(LevelDebug, event, message, nil, f)
}

func (l *Logger) Info(event, message string, f Fields) {
	l.log(LevelInfo, event, message, nil, f)
}

func (l *Logger) Warn(event, message string, f Fields) {
	l.log(LevelWarn, event, message, nil, f)
}

// Error 记录一条错误。err 的文本与类型进 error 字段，其余关联信息进 Fields。
func (l *Logger) Error(event, message string, err error, f Fields) {
	l.log(LevelError, event, message, err, f)
}

// Log 是带错误但不定级别的入口：工具失败等「预期内的错误」用 Warn，
// 系统故障用 Error，避免把正常的模型自纠偏刷成一片红色。
func (l *Logger) Log(level Level, event, message string, err error, f Fields) {
	l.log(level, event, message, err, f)
}

func (l *Logger) log(level Level, event, message string, err error, f Fields) {
	defaultMu.RLock()
	s := defaultSink
	defaultMu.RUnlock()
	if s == nil || int32(level) < s.level.Load() {
		return
	}

	e := entry{
		Timestamp:  s.now().UTC().Format(time.RFC3339Nano),
		Level:      levelNames[level],
		Event:      event,
		Module:     l.module,
		Message:    message,
		SessionID:  f.SessionID,
		TurnID:     f.TurnID,
		ToolCallID: f.ToolCallID,
		DurationMS: f.Duration.Milliseconds(),
		Status:     f.Status,
		Context:    redactMap(f.Context),
	}
	if err != nil {
		e.Error = newErrorInfo(err)
	}
	s.write(e)
}

func newErrorInfo(err error) *errorInfo {
	info := &errorInfo{
		Type:    reflect.TypeOf(err).String(),
		Message: sanitizeErrorText(err.Error()),
	}
	if coder, ok := err.(interface{ Code() string }); ok {
		info.Code = coder.Code()
	}
	return info
}

func (s *sink) write(e entry) {
	line, err := json.Marshal(e)
	if err != nil {
		return
	}
	line = append(line, '\n')

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done {
		return
	}

	date := s.now().Format(fileDateFormat)
	if date != s.date {
		s.closeFileLocked()
		s.openFileLocked(date)
		// 跨天时顺手清理过期文件；每天最多一次，代价可忽略。
		cleanup(s.dir, s.now(), s.retentionDays)
	}
	if s.file != nil {
		_, _ = s.file.Write(line)
	}
	if s.console {
		_, _ = os.Stderr.Write(line)
	}
}

func (s *sink) openFileLocked(date string) {
	// 先记日期：目录创建失败时也不要在下一次写时反复重试 mkdir。
	s.date = date
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return
	}
	path := filepath.Join(s.dir, filePrefix+date+fileSuffix)
	// 日志是元数据但仍有 session/turn 关联，按 0600 收紧读权限。
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	s.file = f
}

func (s *sink) closeFileLocked() {
	if s.file != nil {
		_ = s.file.Close()
		s.file = nil
	}
}

func (s *sink) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done {
		return
	}
	s.done = true
	s.closeFileLocked()
}

// cleanup 删除目录中早于保留期的按天日志。只处理自己命名的文件，
// 不碰目录里的其他内容。
func cleanup(dir string, now time.Time, retentionDays int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	// 今天 12:00 减 7 天 → 第 7 天之前的文件被删，保留今天与之前 6 天。
	cutoff := now.AddDate(0, 0, -retentionDays)
	for _, de := range entries {
		name := de.Name()
		if de.IsDir() || !strings.HasPrefix(name, filePrefix) || !strings.HasSuffix(name, fileSuffix) {
			continue
		}
		datePart := strings.TrimSuffix(strings.TrimPrefix(name, filePrefix), fileSuffix)
		day, err := time.ParseInLocation(fileDateFormat, datePart, time.Local)
		if err != nil {
			continue
		}
		if day.Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}

// StdLogWriter 把标准库 log 的输出接进结构化日志（event=std.log）。
// 桌面端启动时用它替换默认 stderr 输出，让既有的 log.Printf 不再丢失。
func StdLogWriter() *StdWriter {
	return &StdWriter{logger: New("std")}
}

// StdWriter 是 lineWriter 的对外类型。
type StdWriter struct {
	mu     sync.Mutex
	buf    string
	logger *Logger
}

func (w *StdWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf += string(p)
	for {
		idx := strings.IndexByte(w.buf, '\n')
		if idx < 0 {
			break
		}
		line := strings.TrimRight(w.buf[:idx], "\r")
		w.buf = w.buf[idx+1:]
		if line != "" {
			w.logger.Info("std.log", line, Fields{})
		}
	}
	if len(w.buf) > 64<<10 {
		// 异常超长的无换行输出（例如未以换行结尾的二进制）不能无限吃内存。
		w.buf = w.buf[:64<<10]
	}
	return len(p), nil
}
