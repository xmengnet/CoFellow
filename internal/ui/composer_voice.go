package ui

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/internal/voice"
	"liyp.cc/cofellow/locales"
)

// 语音输入状态机的阶段。
//
// 与 Cherry Studio 的 DictationPhase 对齐（starting/recording/stopping/
// transcribing/recorded/failed），但去掉了它的 streaming 增量转写：
// CoFellow 走一次性的 /audio/transcriptions，没有中间稿可显示，
// 多一个 recorded 阶段只会让「什么时候插入」变得含糊。
type voicePhase int

const (
	voiceIdle voicePhase = iota
	voiceStarting
	voiceRecording
	voiceTranscribing
	voiceFailed
)

// voiceState 是一次录音会话的全部状态。
//
// 放在 ChatApp 上而不是每个会话一个：麦克风是全局设备，同一时刻只该有
// 一次录音；切换会话时把状态清掉比让两个会话同时录音更合理。
type voiceState struct {
	Phase   voicePhase
	Started time.Time
	// Seconds 是录音计时（只用于渲染，避免每帧去锁 Recorder）。
	Seconds float64
	// Error 是失败原因的短文案，显示在按钮的悬停提示里。
	Error string
	// Recorder 是当前麦克风；只有 Phase 为 recording 时非空。
	Recorder *voice.Recorder
	// cancel 取消进行中的转写请求。
	cancel context.CancelFunc
	// transcribingModel 是本次转写用的模型名，用于失败提示。
	transcribingModel string
	// Enabled 是「是否配置了语音模型」的缓存投影：nil 表示还没读过配置。
	// 每帧读盘代价太高，所以由 refreshVoiceEnabled 在启动、设置保存、
	// 外部热更新时刷新。
	Enabled *bool
}

// voiceConfig 从磁盘读出当前语音配置；未配置时 ok=false。
//
// 每帧都读盘代价太高，所以只在按钮需要渲染或开始录音时调用；
// 设置页保存后通过 app.VoiceEnabled 的即时刷新生效。
func (app *ChatApp) voiceConfig() (voice.Config, bool) {
	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		return voice.Config{}, false
	}
	return voice.Resolve(cfg)
}

// VoiceEnabled 报告是否配置了语音模型：输入框据此决定是否画麦克风按钮。
//
// 这是「选了语音模型才显示」的唯一判据，与 Cherry Studio 的
// useDictationEnabled（model_id 为空或 off 即隐藏）同语义。
func (app *ChatApp) VoiceEnabled() bool {
	app.mu.Lock()
	enabled := app.voice.Enabled
	app.mu.Unlock()
	if enabled != nil {
		return *enabled
	}
	return false
}

// refreshVoiceEnabled 重新读一遍配置，投影出「是否显示麦克风」。
//
// 调用点：启动装配、设置页保存/关闭、外部热更新配置。
// 不用每帧读盘：config.LoadConfig 会读整个 JSON 并反序列化，
// 放进渲染循环会让输入区在低端机器上掉帧。
func (app *ChatApp) refreshVoiceEnabled() {
	cfg, err := config.LoadConfig()
	enabled := err == nil && cfg != nil && cfg.Voice.Enabled()
	app.mu.Lock()
	app.voice.Enabled = &enabled
	app.mu.Unlock()
}

// renderComposerVoiceButton 输入框底部工具栏的麦克风按钮。
//
// 只在配置了语音模型时出现（对齐 Cherry Studio 的 ComposerDictationButton）；
// 录音中变成红色脉冲 + 计时，转写中变成转圈，失败后悬停可看原因。
func (app *ChatApp) renderComposerVoiceButton(c *ui.Context) {
	if !app.VoiceEnabled() {
		return
	}
	app.mu.Lock()
	st := &app.voice
	phase := st.Phase
	errorText := st.Error
	app.mu.Unlock()

	switch phase {
	case voiceStarting, voiceTranscribing:
		// 开麦与转写都显示转圈：两者都是「等后台完成」的短暂态，
		// 用同一套视觉，用户点一下即可取消。
		app.renderVoiceTranscribingButton(c)
	case voiceIdle:
		// 常驻淡色实心圆与右侧发送键同尺寸、同半径：参考 Cherry Studio 的
		// 「中 + 麦克风圆钮 + 深色发送圆钮」那排，麦克风不是幽灵图标，
		// 否则在空输入框上几乎看不见，用户不知道有这个入口。
		tk := themeutil.Of(c)
		btn := ui.ButtonBase(c).Size(composerControlHeight, composerControlHeight).Radius(14).
			Background(tk.FillSecondary).
			AlignItems(ui.Center).Justify(ui.Center).Cursor(ui.CursorPointer).Label(locales.ComposerVoiceInput())
		if btn.Hovered() {
			btn.Background(tk.FillTertiary)
		}
		btn.Children(func() {
			display.Icon(c, lucide.Mic(), display.IconProps{Size: 15}).TextColor(tk.TextSecondary)
		})
		if errorText != "" {
			overlay.Tooltip(c, btn, locales.ComposerVoiceLastFailed(errorText), overlay.TooltipProps{Placement: overlay.Top})
		} else {
			overlay.Tooltip(c, btn, locales.ComposerVoiceStart(), overlay.TooltipProps{Placement: overlay.Top})
		}
		if btn.Clicked() {
			app.StartVoiceRecording()
		}
	case voiceRecording:
		app.renderVoiceRecordingButton(c)
	}
}

// renderVoiceRecordingButton 录音中的按钮：红色实心圆 + 内部方块，
// 与「点一下结束」的语义一致（不是停止符号之外的暂停）。
func (app *ChatApp) renderVoiceRecordingButton(c *ui.Context) {
	tk := themeutil.Of(c)
	app.mu.Lock()
	seconds := int(app.voice.Seconds)
	app.mu.Unlock()

	btn := ui.ButtonBase(c).Height(composerControlHeight).Padding(0, 9).Radius(14).
		Background(tk.ErrorFill).Border(1, tk.ErrorBorder).
		AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer).Label(locales.ComposerVoiceStopRecording())
	if btn.Hovered() {
		btn.Background(tk.Error)
	}
	btn.Children(func() {
		// 脉冲只用来提醒「麦克风正在开」；它不驱动布局，所以用 Loop 缩放图标即可。
		pulse := btn.Loop("voice-pulse", 1200*time.Millisecond, ui.EaseInOut)
		display.Icon(c, lucide.Square(), display.IconProps{Size: 11}).
			TextColor(tk.ErrorText).Opacity(0.65 + 0.35*pulse)
		display.Text(c, formatVoiceDuration(seconds), display.TextProps{
			FontSize: FontCaption, Strong: true,
		}).TextColor(tk.ErrorText)
	})
	overlay.Tooltip(c, btn, locales.ComposerVoiceStopAndTranscribe(), overlay.TooltipProps{Placement: overlay.Top})
	if btn.Clicked() {
		app.StopVoiceRecording()
	}
}

// renderVoiceTranscribingButton 转写中的按钮：转圈 + 可点击取消。
func (app *ChatApp) renderVoiceTranscribingButton(c *ui.Context) {
	tk := themeutil.Of(c)
	btn := ui.ButtonBase(c).Size(composerControlHeight, composerControlHeight).Radius(14).
		AlignItems(ui.Center).Justify(ui.Center).Cursor(ui.CursorPointer).Label(locales.ComposerVoiceTranscribing())
	if btn.Hovered() {
		btn.Background(tk.FillSecondary)
	}
	btn.Children(func() {
		angle := btn.Loop("voice-spin", 900*time.Millisecond, ui.Linear) * 360
		display.Icon(c, lucide.LoaderCircle(), display.IconProps{Size: 15}).
			TextColor(tk.TextSecondary).Rotate(angle)
	})
	overlay.Tooltip(c, btn, locales.ComposerVoiceTranscribingCancel(), overlay.TooltipProps{Placement: overlay.Top})
	if btn.Clicked() {
		app.CancelVoiceTranscription()
	}
}

// formatVoiceDuration 把秒数格式化成 m:ss，录音计时用。
func formatVoiceDuration(seconds int) string {
	if seconds < 0 {
		seconds = 0
	}
	// 必须乘 time.Second：time.Duration 的单位是纳秒，
	// 直接 time.Duration(7) 是 7ns，截断到秒后恒为 0s。
	return (time.Duration(seconds) * time.Second).String()
}

// StartVoiceRecording 打开麦克风并进入录音态。
//
// 打开设备在网络化的音频后端上可能花几十毫秒，因此放到协程里做，
// 不阻塞渲染帧；这一小段窗口里按钮显示为转圈态（与转写共用），
// 用户点一下即可取消，不会因为「按了没反应」而连点。
//
// 打开失败（无设备、被占用、平台不支持）回到 idle 并把原因写进 Error，
// 按钮悬停可见——不弹 toast：失败是局部的、可重试的，不该打断正文。
func (app *ChatApp) StartVoiceRecording() {
	app.mu.Lock()
	if app.voice.Phase != voiceIdle {
		app.mu.Unlock()
		return
	}
	app.voice.Phase = voiceStarting
	app.voice.Error = ""
	app.mu.Unlock()
	app.RefreshFromAgent()

	go func() {
		// 设备选择来自设置 → 语音：空表示跟随系统默认（插耳机自动切）。
		cfg, _ := app.voiceConfig()
		rec := voice.NewRecorderOn(16000, 1, cfg.InputDeviceID)
		err := rec.Start()
		app.dispatchUI(func() {
			app.mu.Lock()
			defer app.mu.Unlock()
			if app.voice.Phase != voiceStarting {
				// 用户在这期间点击取消或切走了会话：把刚打开的麦克风关掉。
				if err == nil {
					go func() { _, _, _, _ = rec.Stop() }()
				}
				return
			}
			if err != nil {
				app.voice.Phase = voiceIdle
				app.voice.Error = voiceDeviceError(err)
				return
			}
			app.voice.Phase = voiceRecording
			app.voice.Started = time.Now()
			app.voice.Seconds = 0
			app.voice.Recorder = rec
			// 计时器：录音期间每 250ms 刷新一次秒数。用帧计数而不是每帧
			// 锁 Recorder：后者会让渲染循环与读协程抢同一把锁。
			go app.voiceTimer()
		})
		app.RefreshFromAgent()
	}()
}

// voiceTimer 在录音期间刷新计时，直到录音结束。
func (app *ChatApp) voiceTimer() {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for range ticker.C {
		app.mu.Lock()
		recording := app.voice.Phase == voiceRecording
		started := app.voice.Started
		app.mu.Unlock()
		if !recording {
			return
		}
		seconds := time.Since(started).Seconds()
		app.dispatchUI(func() {
			app.mu.Lock()
			if app.voice.Phase == voiceRecording {
				app.voice.Seconds = seconds
			}
			app.mu.Unlock()
		})
	}
}

// StopVoiceRecording 结束录音并在后台转写。
//
// 录音数据在 UI 线程上取出（Recorder.Stop 最多等一次 20ms 的读），
// 转写请求放到协程里发，避免一次慢请求卡住整帧。
func (app *ChatApp) StopVoiceRecording() {
	app.mu.Lock()
	rec := app.voice.Recorder
	if app.voice.Phase != voiceRecording || rec == nil {
		app.mu.Unlock()
		return
	}
	app.voice.Phase = voiceTranscribing
	app.voice.Recorder = nil
	app.mu.Unlock()

	samples, rate, channels, stopErr := rec.Stop()
	if stopErr != nil && len(samples) == 0 {
		app.finishVoiceFailure(locales.ComposerVoiceRecordFailed(stopErr.Error()))
		return
	}

	wav, err := voice.EncodeWAV(samples, rate, channels)
	if err != nil {
		app.finishVoiceFailure(err.Error())
		return
	}
	cfg, ok := app.voiceConfig()
	if !ok {
		app.finishVoiceFailure(locales.ComposerVoiceNoModel())
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	app.mu.Lock()
	app.voice.cancel = cancel
	app.voice.transcribingModel = cfg.Model
	app.mu.Unlock()
	app.RefreshFromAgent()

	go func() {
		client := voice.NewClient(cfg)
		text, terr := client.Transcribe(ctx, wav, "wav")
		cancel()
		app.dispatchUI(func() {
			app.mu.Lock()
			app.voice.cancel = nil
			app.mu.Unlock()
			if terr != nil {
				if errors.Is(terr, context.Canceled) {
					// 用户主动取消：静默回到 idle，不显示错误。
					app.mu.Lock()
					app.voice.Phase = voiceIdle
					app.mu.Unlock()
					app.RefreshFromAgent()
					return
				}
				app.finishVoiceFailure(terr.Error())
				return
			}
			app.finishVoiceSuccess(text)
		})
	}()
}

// abortVoiceLocked 收尾一切进行中的语音活动（调用方需持有 app.mu）。
//
// 用于切换会话与新建任务：麦克风开着却看不见录音指示是最糟的状态，
// 用户既不知道设备被占用，也没法停下来。转写请求同理，静默取消即可，
// 结果插不到别的会话的输入框里。
func (app *ChatApp) abortVoiceLocked() {
	rec := app.voice.Recorder
	cancel := app.voice.cancel
	app.voice.Recorder = nil
	app.voice.cancel = nil
	app.voice.Phase = voiceIdle
	app.voice.Seconds = 0
	if rec != nil {
		go func() { _, _, _, _ = rec.Stop() }()
	}
	if cancel != nil {
		cancel()
	}
}

// CancelVoiceTranscription 取消进行中的转写请求，或取消正在打开的麦克风。
func (app *ChatApp) CancelVoiceTranscription() {
	app.mu.Lock()
	cancel := app.voice.cancel
	app.voice.cancel = nil
	rec := app.voice.Recorder
	app.voice.Recorder = nil
	app.voice.Phase = voiceIdle
	app.mu.Unlock()
	if rec != nil {
		// 防御：转写途中的 Recorder 理论上已为空，真出现也关掉，别让设备悬着。
		go func() { _, _, _, _ = rec.Stop() }()
	}
	if cancel != nil {
		cancel()
	}
	app.RefreshFromAgent()
}

// finishVoiceSuccess 把转写文本插入输入框并回到 idle。
//
// 插入而不是直接发送（与 Cherry Studio 一致）：语音识别总有错字，
// 用户需要在发送前过一眼；直接发送会把一次识别错误变成一轮错误回答。
func (app *ChatApp) finishVoiceSuccess(text string) {
	text = strings.TrimSpace(text)
	app.mu.Lock()
	app.voice.Phase = voiceIdle
	app.voice.Seconds = 0
	app.voice.transcribingModel = ""
	if text != "" {
		// 已有内容时补一个空格，避免与上一句话粘在一起。
		if cur := strings.TrimSpace(app.Input); cur != "" && !strings.HasSuffix(app.Input, " ") {
			app.Input += " "
		}
		app.Input += text
		app.pendingCaret = len(app.Input)
		app.pendingCaretSet = true
	}
	app.focusComposerFrames = 2
	app.mu.Unlock()
	app.RefreshFromAgent()
}

// finishVoiceFailure 记录失败原因并回到 idle。
func (app *ChatApp) finishVoiceFailure(reason string) {
	app.mu.Lock()
	app.voice.Phase = voiceIdle
	app.voice.Seconds = 0
	app.voice.Error = reason
	app.mu.Unlock()
	app.toast(feedback.ToastError, locales.ComposerVoiceFailed(), reason)
	app.RefreshFromAgent()
}

// voiceDeviceError 把麦克风打开失败翻译成可执行的说明。
//
// 三种原因用户要做的事完全不同：换平台 / 插设备 / 去系统设置授权。
func voiceDeviceError(err error) string {
	switch {
	case errors.Is(err, voice.ErrUnsupported):
		return locales.ComposerVoiceUnsupported()
	case errors.Is(err, voice.ErrNoDevice):
		return locales.ComposerVoiceNoMic()
	case errors.Is(err, voice.ErrPermission):
		return locales.ComposerVoiceNoPermission()
	default:
		return locales.ComposerVoiceOpenFailed(err.Error())
	}
}
