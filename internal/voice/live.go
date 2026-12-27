package voice

import (
	"context"
	"errors"
	"math"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// LiveConfig 调节边录边转的切片节奏。零值字段会自动填默认。
type LiveConfig struct {
	// Interval 是尾部临时窗口两次重转写之间的最小间隔（默认 1.6s）。
	Interval time.Duration
	// CommitSilence 是触发自动定稿的连续静音时长（默认 0.65s）。
	CommitSilence time.Duration
	// MaxTail 是未提交尾部的最长秒数，超过后强制定稿（默认 12s）。
	MaxTail time.Duration
	// SilencePeak 是静音峰值阈值（0..1，默认 0.015，约 -36dBFS）。
	SilencePeak float64
}

func (c LiveConfig) withDefaults() LiveConfig {
	if c.Interval <= 0 {
		c.Interval = 1600 * time.Millisecond
	}
	if c.CommitSilence <= 0 {
		c.CommitSilence = 650 * time.Millisecond
	}
	if c.MaxTail <= 0 {
		c.MaxTail = 12 * time.Second
	}
	if c.SilencePeak <= 0 {
		c.SilencePeak = 0.015
	}
	return c
}

// LiveCallbacks 接收实时文本与错误。
// committed 是已定稿前缀（只增不改），interim 是当前尾部临时快照（每次整体替换）。
type LiveCallbacks struct {
	OnText  func(committed, interim string)
	OnError func(err error)
}

// liveJobKind 区分「尾部临时转写」与「定稿段转写」。
type liveJobKind int

const (
	liveJobTail liveJobKind = iota
	liveJobCommit
)

// liveTranscribeFn 转写一段 WAV。prompt 由会话按已提交文本拼接。
type liveTranscribeFn func(ctx context.Context, wav []byte, prompt string, onDelta func(string)) (string, error)

type liveEvent struct {
	kind  liveJobKind
	delta string
	done  bool
	text  string
	err   error
}

// LiveSession 把连续麦克风输入变成「已提交前缀 + 临时尾部」的实时文本。
//
// 为什么不用 OpenAI Realtime 或 WebSocket：多数 OpenAI 兼容网关只在 multipart
// POST /audio/transcriptions 上提供转写，WebSocket 路径常返回 404。因此这里：
//   - 每次请求的起点都是当前 pos（上次定稿位置），返回的是这段未提交语音的
//     全量快照，整体替换 tail 即可，天然无需重叠文本去重；
//   - 同时最多一个请求在飞，旧结果永远不会覆盖新结果；
//   - tail 请求支持 SSE 增量逐词显示；端点不支持 SSE 时自动退回 JSON 一次性更新；
//   - 连续静音超过 CommitSilence 或尾部超过 MaxTail 时把该段定稿为 committed，
//     并把 committed 末尾作为 prompt 传给下一段，保持专有名词与风格连贯。
//
// 状态同步：committed / tail / pos 等字段由 mu 保护。网络请求只在 loop 外
// 的子协程中执行，loop 内绝不持锁等待网络，因此 UI 调用 Text / Finish 不会卡。
type LiveSession struct {
	rec       *Recorder
	rate      int
	channels  int
	cfg       LiveConfig
	baseCfg   Config
	cb        LiveCallbacks
	transcribe liveTranscribeFn

	ctx       context.Context
	cancel    context.CancelFunc
	stop      chan struct{}
	stopOnce  sync.Once
	loopDone  chan struct{}

	mu          sync.Mutex
	committed   string
	tail        string
	pos         int
	jobActive   bool
	jobKind     liveJobKind
	jobBuf      string
	commitEnd   int
	lastRun     time.Time
	silentSince time.Time
	cancelled   bool
	levels      [10]float64

	finishOnce sync.Once
	result     string
}

// StartLiveSession 在已经 Start 成功的 Recorder 上启动实时转写。
func StartLiveSession(rec *Recorder, cfg Config, streamCfg LiveConfig, cb LiveCallbacks) *LiveSession {
	return newLiveSession(rec, cfg, streamCfg, nil, cb)
}

func newLiveSession(rec *Recorder, cfg Config, streamCfg LiveConfig, fn liveTranscribeFn, cb LiveCallbacks) *LiveSession {
	if fn == nil {
		baseCfg := cfg
		fn = func(ctx context.Context, wav []byte, prompt string, onDelta func(string)) (string, error) {
			jc := baseCfg
			jc.Prompt = prompt
			return NewClient(jc).TranscribeStream(ctx, wav, "wav", onDelta)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &LiveSession{
		rec: rec, rate: rec.Rate(), channels: rec.Channels(),
		cfg: streamCfg.withDefaults(), baseCfg: cfg, cb: cb,
		transcribe: fn, ctx: ctx, cancel: cancel,
		stop: make(chan struct{}), loopDone: make(chan struct{}),
	}
	go s.loop()
	return s
}

// Text 返回当前的（committed, interim）快照。
func (s *LiveSession) Text() (string, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.committed, s.tail
}

// Levels 返回最近 10 个 100ms 窗口的音量条高度（0..1，右端最新）。
func (s *LiveSession) Levels() [10]float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.levels
}

func (s *LiveSession) publish() {
	s.mu.Lock()
	c, i := s.committed, s.tail
	cb := s.cb.OnText
	s.mu.Unlock()
	if cb != nil {
		cb(c, i)
	}
}

// contextPromptLocked 调用方需持 s.mu。
func (s *LiveSession) contextPromptLocked() string {
	runes := []rune(s.committed)
	if len(runes) > 200 {
		runes = runes[len(runes)-200:]
	}
	tail := strings.TrimSpace(string(runes))
	base := strings.TrimSpace(s.baseCfg.Prompt)
	if base == "" {
		return tail
	}
	if tail == "" {
		return base
	}
	return base + "\n" + tail
}

// startJob 启动一个转写子协程（调用方需持 s.mu）。同时最多一个在飞请求。
func (s *LiveSession) startJob(events chan<- liveEvent, kind liveJobKind, samples []float32, end int) {
	start := s.pos
	if end < start+s.channels || end > len(samples) {
		return
	}
	wav, err := EncodeWAV(samples[start:end], s.rate, s.channels)
	if err != nil {
		return
	}
	prompt := s.contextPromptLocked()
	s.jobActive = true
	s.jobKind = kind
	s.jobBuf = ""
	if kind == liveJobTail {
		s.lastRun = time.Now()
	}
	// 注意：不在这里 s.mu.Unlock()，锁的释放统一由 loop 的 switch 分支完成。

	// 网络请求在独立子协程里跑，loop 继续收 delta、画波形、响应收尾。
	go func() {
		ctx := s.ctx
		var cancel context.CancelFunc
		if kind == liveJobTail {
			// tail 请求在收尾时可被取消（收尾会对剩余音频做一次干净的全量转写）。
			ctx, cancel = context.WithCancel(s.ctx)
			defer cancel()
			go func() {
				select {
				case <-s.stop:
					cancel()
				case <-ctx.Done():
				}
			}()
		}
		text, runErr := s.transcribe(ctx, wav, prompt, func(d string) {
			select {
			case events <- liveEvent{kind: kind, delta: d}:
			case <-ctx.Done():
			}
		})
		select {
		case events <- liveEvent{kind: kind, done: true, text: text, err: runErr}:
		case <-ctx.Done():
		}
	}()
}

func (s *LiveSession) loop() {
	defer close(s.loopDone)
	defer s.cancel()

	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	events := make(chan liveEvent, 256)
	chunkFrames := s.rate / 10 * s.channels

	for {
		select {
		case <-s.stop:
			s.mu.Lock()
			s.jobActive = false
			s.mu.Unlock()
			s.publish()
			return

		case ev := <-events:
			s.mu.Lock()
			if !s.jobActive {
				s.mu.Unlock()
				continue
			}
			if ev.delta != "" {
				s.jobBuf += ev.delta
				if s.jobKind == liveJobTail {
					s.tail = strings.TrimSpace(s.jobBuf)
				}
			}
			if ev.done {
				s.jobActive = false
				if ev.err != nil {
					if !errors.Is(ev.err, context.Canceled) {
						go s.notifyErr(ev.err)
					}
				} else {
					text := strings.TrimSpace(ev.text)
					if ev.kind == liveJobCommit {
						if text != "" {
							s.committed = joinVoiceText(s.committed, text)
						}
						if s.commitEnd > s.pos {
							s.pos = s.commitEnd
						}
						s.tail = ""
					} else {
						s.tail = text
					}
				}
			}
			s.mu.Unlock()
			s.publish()

		case <-ticker.C:
			samples := s.rec.Snapshot()
			from := len(samples) - chunkFrames
			if from < 0 {
				from = 0
			}
			var peak float64
			for i := from; i < len(samples); i++ {
				if v := math.Abs(float64(samples[i])); v > peak {
					peak = v
				}
			}

			s.mu.Lock()
			lv := s.levels
			copy(lv[:9], lv[1:])
			lv[9] = levelToDB(peak)
			s.levels = lv

			if s.jobActive {
				s.mu.Unlock()
				continue
			}
			now := time.Now()
			if peak < s.cfg.SilencePeak {
				if s.silentSince.IsZero() {
					s.silentSince = now
				}
			} else {
				s.silentSince = time.Time{}
			}

			uncommittedSec := float64((len(samples)-s.pos)/s.channels) / float64(s.rate)
			silenceSec := 0.0
			if !s.silentSince.IsZero() {
				silenceSec = now.Sub(s.silentSince).Seconds()
			}

			switch {
			case silenceSec >= s.cfg.CommitSilence.Seconds() && uncommittedSec >= 0.5:
				cutSec := uncommittedSec - silenceSec + 0.1
				if cutSec < 0.3 {
					cutSec = 0.3
				}
				end := s.pos + int(cutSec*float64(s.rate))*s.channels
				if end > len(samples) {
					end = len(samples)
				}
				s.commitEnd = end
				s.startJob(events, liveJobCommit, samples, end)
			case uncommittedSec >= s.cfg.MaxTail.Seconds():
				s.commitEnd = len(samples)
				s.startJob(events, liveJobCommit, samples, len(samples))
			case uncommittedSec >= 0.6 && now.Sub(s.lastRun) >= s.cfg.Interval:
				s.commitEnd = len(samples)
				s.startJob(events, liveJobTail, samples, len(samples))
			}
			s.mu.Unlock()
		}
	}
}

func (s *LiveSession) notifyErr(err error) {
	if s.cb.OnError != nil {
		s.cb.OnError(err)
	}
}

// Finish 结束采集并完成最后一段未提交语音的转写，返回最终全文。
// 若最后一次转写失败，回退为已写入的文本（不丢字）。并发/重复调用安全。
func (s *LiveSession) Finish() string {
	s.finishOnce.Do(func() {
		s.mu.Lock()
		alreadyCancelled := s.cancelled
		s.mu.Unlock()

		s.stopOnce.Do(func() { close(s.stop) })
		<-s.loopDone
		var final string
		if !alreadyCancelled {
			samples := s.rec.Snapshot()
			_, _, _, _ = s.rec.Stop()

			s.mu.Lock()
			start := s.pos
			prompt := s.contextPromptLocked()
			s.mu.Unlock()

			if float64((len(samples)-start)/s.channels)/float64(s.rate) >= 0.2 {
				if wav, err := EncodeWAV(samples[start:], s.rate, s.channels); err == nil {
					ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
					text, runErr := s.transcribe(ctx, wav, prompt, nil)
					cancel()
					if runErr == nil && strings.TrimSpace(text) != "" {
						s.mu.Lock()
						s.committed = joinVoiceText(s.committed, strings.TrimSpace(text))
						s.tail = ""
						s.mu.Unlock()
					}
				}
			}
		}
		c, t := s.Text()
		final = joinVoiceText(c, t)
		s.mu.Lock()
		s.result = final
		s.mu.Unlock()
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.result
}

// Cancel 立即中止录音与所有在飞转写，不写最终文本。可重复调用。
func (s *LiveSession) Cancel() {
	s.mu.Lock()
	s.cancelled = true
	s.mu.Unlock()
	s.cancel()
	s.stopOnce.Do(func() { close(s.stop) })
	if s.rec != nil {
		_, _, _, _ = s.rec.Stop()
	}
}

// levelToDB 把峰值幅度映射到 0..1：-50 dBFS 以下为 0，-10 dBFS 以上为 1
// （-50 dBFS 以下为 0，-10 dBFS 以上为 1）。
func levelToDB(peak float64) float64 {
	if peak <= 0 {
		return 0
	}
	db := 20 * math.Log10(peak)
	return math.Min(1, math.Max(0, (db+50)/40))
}

// joinVoiceText 拼接两段语音文本：中文直接连，西文单词边界补空格。
func joinVoiceText(a, b string) string {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	last, _ := utf8.DecodeLastRuneInString(a)
	first, _ := utf8.DecodeRuneInString(b)
	lastLatin := (unicode.IsLetter(last) || unicode.IsDigit(last)) && !unicode.Is(unicode.Han, last)
	firstLatin := (unicode.IsLetter(first) || unicode.IsDigit(first)) && !unicode.Is(unicode.Han, first)
	if lastLatin && firstLatin {
		return a + " " + b
	}
	return a + b
}
