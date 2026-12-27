package ui

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/internal/voice"
	"liyp.cc/cofellow/locales"
)

// 语音输入状态机的阶段：空闲 / 开麦 / 录音 / 收尾定稿 / 失败。
type voicePhase int

const (
	voiceIdle voicePhase = iota
	voiceStarting     // 打开麦克风
	voiceRecording    // 边录边转，实时把文字写进输入框
	voiceTranscribing // 停止采集后等待最终定稿
	voiceFailed
)

// voiceState 是一次录音会话的全部状态。
//
// 文字区间模型：
//   - Start/End 是「语音文字」在 app.Input 中的 rune 区间 [Start, End)；
//   - CommittedLen 是其中已定稿前缀（committed）的 rune 长度，剩下的部分是
//     临时尾部（interim），用 TextRanges 画成浅色，与 Cherry 的 provisional 一致；
//   - LastWritten 是上一次写入该区间的内容；LastKnownInput 是我们最后一次
//     程序化写入后的整段 app.Input。两者配合区分「我们写的」与「用户手动改的」：
//     一旦 app.Input 偏离 LastKnownInput，就说明用户开始打字，停止实时改写。
type voiceState struct {
	Phase   voicePhase
	Started time.Time
	Seconds float64
	Error   string

	// Recorder 只在录音中持有（主要供麦克风异常检测，主链路在 Live 里）。
	Recorder *voice.Recorder
	// Live 是边录边转会话；非 nil 时表示正在实时听写。
	Live *voice.LiveSession

	cancel context.CancelFunc

	// 语音文字区间（rune 下标）。
	Active       bool
	Start        int
	End          int
	CommittedLen int
	LastWritten  string
	// LastKnownInput 是我们最后一次写入后的 app.Input 快照。
	LastKnownInput string
	// UserTookOver 表示用户已开始打字：停止实时改写，仅等待 final 替换/保留。
	UserTookOver bool
	// StartAnchor 是录音开始时的光标 rune 位置；AnchorPrefix 是当时光标前的文本，
	// 用于校验「起点之前的内容没被改动」，否则首个结果追加到末尾。
	StartAnchor  int
	AnchorPrefix string

	// Target 是本次录音的写入目标：nil 表示主输入框，非 nil 表示某个辅助对话 tab。
	// 语音文字写进 Target.Input 而不是 app.Input，光标用 tab 自己的 VoiceCaret 恢复。
	Target *SideChatTabData

	transcribingModel string
	Enabled           *bool
}

// voiceInput 返回当前语音写入目标的输入缓冲指针（主输入或辅助对话 tab）。
func (app *ChatApp) voiceInput() *string {
	if app.voice.Target != nil {
		return &app.voice.Target.Input
	}
	return &app.Input
}

// voiceSetCaret 把光标移到 n：主输入用 pendingCaret，辅助对话用 tab 的 VoiceCaret。
func (app *ChatApp) voiceSetCaret(n int) {
	if app.voice.Target != nil {
		app.voice.Target.VoiceCaret = n
		app.voice.Target.VoiceCaretSet = true
		return
	}
	app.composerCaret = n
	app.pendingCaret = n
	app.pendingCaretSet = true
	app.composerTokenSnap = nil
}

// voiceConfig 从磁盘读出当前语音配置；未配置时 ok=false。
func (app *ChatApp) voiceConfig() (voice.Config, bool) {
	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		return voice.Config{}, false
	}
	return voice.Resolve(cfg)
}

func (app *ChatApp) VoiceEnabled() bool {
	app.mu.Lock()
	enabled := app.voice.Enabled
	app.mu.Unlock()
	return enabled != nil && *enabled
}

func (app *ChatApp) refreshVoiceEnabled() {
	cfg, err := config.LoadConfig()
	enabled := err == nil && cfg != nil && cfg.Voice.Enabled()
	app.mu.Lock()
	app.voice.Enabled = &enabled
	app.mu.Unlock()
}

// renderComposerVoiceButton 输入框底部工具栏的麦克风按钮 / 录音波形胶囊。
func (app *ChatApp) renderComposerVoiceButton(c *ui.Context) {
	if !app.VoiceEnabled() {
		return
	}
	app.mu.Lock()
	phase := app.voice.Phase
	target := app.voice.Target
	errorText := app.voice.Error
	app.mu.Unlock()

	// 语音正写入辅助对话：主输入框不显示语音控件（避免两处同时出现录音态）。
	if phase != voiceIdle && target != nil {
		return
	}
	// 每帧检查用户是否开始打字：录音中一旦偏离我们上次写入的内容，就停止实时改写。
	if target == nil {
		app.checkVoiceUserEdit()
	}

	switch phase {
	case voiceStarting, voiceTranscribing:
		app.renderVoiceTranscribingButton(c)
	case voiceIdle:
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
		app.renderVoiceRecordingPill(c)
	}
}

// renderVoiceRecordingPill 录音中的浅蓝胶囊：左侧 10 根随音量起伏的圆头竖条
// （100ms 峰值，-50~-10 dBFS 映射），右侧停止方块，另给一个独立的 X 取消按钮。
//
// 颜色用 sky 系（蓝），不用红色警示色；文字实时出现在输入框
// 正文里，所以胶囊不再占宽度画计时数字。
func (app *ChatApp) renderVoiceRecordingPill(c *ui.Context) {
	tk := themeutil.Of(c)
	app.mu.Lock()
	live := app.voice.Live
	app.mu.Unlock()

	var levels [10]float64
	if live != nil {
		levels = live.Levels()
	}
	surface := tk.BlueFillTertiary
	wave := tk.BlueActive

	// 胶囊本体：点击停止并完成最终转写。
	pill := ui.ButtonBase(c).Height(composerControlHeight).Padding(0, 10).Radius(14).
		Background(surface).AlignItems(ui.Center).Gap(8).Cursor(ui.CursorPointer).
		Label(locales.ComposerVoiceStopRecording())
	if pill.Hovered() {
		pill.Background(tk.BlueFillQuaternary)
	}
	pill.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(3).Children(func() {
			for i := 0; i < 10; i++ {
				// 高度 3px（静音圆点）~14px，圆头竖条；新数据从右侧进入。
				h := float32(3 + 11*levels[i])
				ui.Box(c).Width(3).Height(h).Radius(2).Background(wave)
			}
		})
		ui.Box(c).Width(10).Height(10).Radius(3).Background(wave)
	})
	overlay.Tooltip(c, pill, locales.ComposerVoiceStopAndTranscribe(), overlay.TooltipProps{Placement: overlay.Top})
	if pill.Clicked() {
		app.StopVoiceRecording()
	}

	// 独立的取消按钮：取消并删除已写入的语音文字（等同 Escape）。
	cancelBtn := ui.ButtonBase(c).Size(composerControlHeight, composerControlHeight).Radius(14).
		AlignItems(ui.Center).Justify(ui.Center).Cursor(ui.CursorPointer).
		Label(locales.ComposerVoiceCancelLabel())
	if cancelBtn.Hovered() {
		cancelBtn.Background(tk.FillSecondary)
	}
	cancelBtn.Children(func() {
		display.Icon(c, lucide.X(), display.IconProps{Size: 14}).TextColor(tk.TextSecondary)
	})
	overlay.Tooltip(c, cancelBtn, locales.ComposerVoiceCancelTip(), overlay.TooltipProps{Placement: overlay.Top})
	if cancelBtn.Clicked() {
		app.CancelVoiceRecording()
	}
}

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

func formatVoiceDuration(seconds int) string {
	if seconds < 0 {
		seconds = 0
	}
	return (time.Duration(seconds) * time.Second).String()
}

// voiceInterimRange 返回临时尾部（interim）在输入框中的浅色高亮区间。
// 已定稿前缀保持正文色，只有还在变的尾部用次要色，让用户一眼看出「这段还会变」。
func (app *ChatApp) voiceInterimRange(tk *theme.Tokens) (ui.TextRange, bool) {
	app.mu.Lock()
	defer app.mu.Unlock()
	v := &app.voice
	if !v.Active || v.Phase != voiceRecording {
		return ui.TextRange{}, false
	}
	start := v.Start + v.CommittedLen
	if start >= v.End {
		return ui.TextRange{}, false
	}
	return ui.TextRange{Start: start, End: v.End, Color: tk.TextTertiary}, true
}

// voiceRegionIntactLocked 报告语音文字区间是否仍与上次写入完全一致
// （用户没有改到这段语音文字本身）。
func (app *ChatApp) voiceRegionIntactLocked() bool {
	v := &app.voice
	if !v.Active {
		return false
	}
	runes := []rune(*app.voiceInput())
	if v.Start < 0 || v.End > len(runes) || v.End < v.Start {
		return false
	}
	if v.End-v.Start != len([]rune(v.LastWritten)) {
		return false
	}
	return string(runes[v.Start:v.End]) == v.LastWritten
}

// writeVoiceRangeLocked 把 [committed, interim] 写入语音文字区间并恢复光标。
// 返回 false 表示区间已失效（用户改了语音文字开头或区间越界）。
func (app *ChatApp) writeVoiceRangeLocked(committed, interim string) bool {
	if app.voice.UserTookOver {
		return true
	}
	if app.voice.Active && !app.voiceRegionIntactLocked() {
		// 用户改到了语音文字本身：交给用户，不再覆盖（保留用户版本）。
		app.voice.UserTookOver = true
		return false
	}

	runes := []rune(*app.voiceInput())
	insert := committed + interim
	if !app.voice.Active {
		// 首个识别结果：插到录音开始时的光标位置（说话早于打字时不错位）。
		pos := app.voice.StartAnchor
		if pos < 0 || pos > len(runes) || string(runes[:pos]) != app.voice.AnchorPrefix {
			pos = len(runes)
		}
		// 只在两个西文词字符之间补空格；中文直接相连（与 joinVoiceText 同规则）。
		prefixSpace, suffixSpace := "", ""
		insertRunes := []rune(insert)
		if pos > 0 && len(insertRunes) > 0 && needsSpaceBetween(runes[pos-1], insertRunes[0]) {
			prefixSpace = " "
		}
		if pos < len(runes) && len(insertRunes) > 0 && needsSpaceBetween(insertRunes[len(insertRunes)-1], runes[pos]) {
			suffixSpace = " "
		}
		*app.voiceInput() = string(runes[:pos]) + prefixSpace + insert + suffixSpace + string(runes[pos:])
		app.voice.Start = pos + len([]rune(prefixSpace))
		app.voice.End = app.voice.Start + len(insertRunes)
	} else {
		*app.voiceInput() = string(runes[:app.voice.Start]) + insert + string(runes[app.voice.End:])
		app.voice.End = app.voice.Start + len([]rune(insert))
	}
	app.voice.CommittedLen = len([]rune(committed))
	app.voice.LastWritten = insert
	app.voice.LastKnownInput = *app.voiceInput()
	app.voice.Active = true

	// 光标跟随到语音文字末尾。
	app.voiceSetCaret(app.voice.End)
	return true
}

// clearVoiceRangeLocked 删除本次语音已写入的文字（用于 Escape / 取消）。
func (app *ChatApp) clearVoiceRangeLocked() {
	if app.voiceRegionIntactLocked() {
		runes := []rune(*app.voiceInput())
		*app.voiceInput() = string(runes[:app.voice.Start]) + string(runes[app.voice.End:])
		app.voiceSetCaret(app.voice.Start)
	}
	app.voice.Active = false
	app.voice.LastWritten = ""
	app.voice.LastKnownInput = *app.voiceInput()
}

// StartVoiceRecording 打开麦克风并立即启动边录边转（写入主输入框）。
func (app *ChatApp) StartVoiceRecording() { app.startVoiceRecordingFor(nil) }

// startVoiceRecordingFor 启动语音输入，写入 target（nil=主输入框，非 nil=辅助对话 tab）。
func (app *ChatApp) startVoiceRecordingFor(target *SideChatTabData) {
	app.mu.Lock()
	if app.voice.Phase != voiceIdle {
		app.mu.Unlock()
		return
	}
	app.voice.Target = target
	var input string
	if target != nil {
		input = target.Input
	} else {
		input = app.Input
	}
	// 记录开始时的光标位置与光标前文本：首个结果出来前用户就算开始打字，也能插回这里。
	runes := []rune(input)
	anchor := len(runes)
	if target == nil && app.composerCaret >= 0 && app.composerCaret <= anchor {
		anchor = app.composerCaret
	}
	app.voice.Phase = voiceStarting
	app.voice.Error = ""
	app.voice.StartAnchor = anchor
	app.voice.AnchorPrefix = string(runes[:anchor])
	app.voice.Active = false
	app.voice.UserTookOver = false
	app.voice.LastWritten = ""
	app.voice.LastKnownInput = input
	app.voice.Start, app.voice.End = 0, 0
	app.voice.CommittedLen = 0
	app.mu.Unlock()
	app.RefreshFromAgent()

	go func() {
		cfg, _ := app.voiceConfig()
		rec := voice.NewRecorderOn(16000, 1, cfg.InputDeviceID)
		err := rec.Start()
		app.dispatchUI(func() {
			app.mu.Lock()
			if app.voice.Phase != voiceStarting {
				app.mu.Unlock()
				if err == nil {
					go func() { _, _, _, _ = rec.Stop() }()
				}
				return
			}
			if err != nil {
				app.voice.Phase = voiceIdle
				app.voice.Error = voiceDeviceError(err)
				app.mu.Unlock()
				app.RefreshFromAgent()
				return
			}

			live := voice.StartLiveSession(rec, cfg, voice.LiveConfig{}, voice.LiveCallbacks{
				OnText: func(committed, interim string) {
					app.dispatchUI(func() {
						app.applyLiveTranscript(committed, interim)
						app.RefreshFromAgent()
					})
				},
			})
			app.voice.Phase = voiceRecording
			app.voice.Started = time.Now()
			app.voice.Seconds = 0
			app.voice.Recorder = rec
			app.voice.Live = live
			app.mu.Unlock()
			go app.voiceTimer()
			app.RefreshFromAgent()
		})
	}()
}

func (app *ChatApp) applyLiveTranscript(committed, interim string) {
	app.mu.Lock()
	defer app.mu.Unlock()
	if app.voice.Phase != voiceRecording {
		return
	}
	if strings.TrimSpace(committed+interim) != "" {
		app.writeVoiceRangeLocked(committed, interim)
	}
}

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
			app.RefreshFromAgent()
		})
	}
}

// checkVoiceUserEdit 每帧调用：录音中若 app.Input 偏离我们上次写入的内容，
// 说明用户开始打字/粘贴/输入法上屏。此时停止实时改写并收尾，
// 之后到达的临时结果不再写入，最终结果只替换仍完整的语音文字段。
func (app *ChatApp) checkVoiceUserEdit() {
	app.mu.Lock()
	if app.voice.Phase != voiceRecording {
		app.mu.Unlock()
		return
	}
	if *app.voiceInput() == app.voice.LastKnownInput {
		app.mu.Unlock()
		return
	}
	// 用户开始输入：停止实时改写，进入收尾。
	app.voice.UserTookOver = true
	live := app.voice.Live
	app.voice.Live = nil
	app.voice.Recorder = nil
	app.voice.Phase = voiceTranscribing
	app.mu.Unlock()

	if live == nil {
		app.finishVoiceTakeover("")
		return
	}
	go func() {
		final := strings.TrimSpace(live.Finish())
		app.dispatchUI(func() { app.finishVoiceTakeover(final) })
	}()
}

// finishVoiceTakeover 在用户接管后落定最终文本：仅当语音文字段仍完整时替换它，
// 否则保留用户已编辑的内容（不覆盖用户文字）。
func (app *ChatApp) finishVoiceTakeover(final string) {
	app.mu.Lock()
	if app.voice.Phase != voiceTranscribing {
		app.mu.Unlock()
		return
	}
	if app.voiceRegionIntactLocked() {
		if final != "" {
			runes := []rune(*app.voiceInput())
			*app.voiceInput() = string(runes[:app.voice.Start]) + final + string(runes[app.voice.End:])
			app.voice.LastKnownInput = *app.voiceInput()
		} else {
			app.clearVoiceRangeLocked()
		}
	}
	app.voice.Phase = voiceIdle
	app.voice.Seconds = 0
	app.voice.Active = false
	app.voice.LastWritten = ""
	app.voice.UserTookOver = false
	app.voice.CommittedLen = 0
	app.voice.Target = nil
	app.mu.Unlock()
	app.RefreshFromAgent()
}

// StopVoiceRecording 结束录音，把临时语音文字替换为最终定稿文本（不自动发送）。
// onDone（可选）在最终文本落定并写回输入框后的 UI 线程执行，用于「录音中按 Enter 发送」。
func (app *ChatApp) StopVoiceRecording(onDone ...func()) {
	app.mu.Lock()
	live := app.voice.Live
	if app.voice.Phase != voiceRecording || live == nil {
		app.mu.Unlock()
		return
	}
	app.voice.Phase = voiceTranscribing
	app.voice.Live = nil
	app.voice.Recorder = nil
	app.mu.Unlock()
	app.RefreshFromAgent()

	go func() {
		final := strings.TrimSpace(live.Finish())
		app.dispatchUI(func() {
			app.mu.Lock()
			// 用户在收尾期间切走了会话 / 取消了转写：不写入任何文本。
			if app.voice.Phase != voiceTranscribing {
				app.mu.Unlock()
				return
			}
			if app.voiceRegionIntactLocked() {
				if final != "" {
					runes := []rune(*app.voiceInput())
					*app.voiceInput() = string(runes[:app.voice.Start]) + final + string(runes[app.voice.End:])
					app.voice.LastKnownInput = *app.voiceInput()
					app.voiceSetCaret(app.voice.Start + len([]rune(final)))
				} else {
					// 最终为空则删掉临时文字，不留下半截错字。
					app.clearVoiceRangeLocked()
				}
			}
			app.voice.Phase = voiceIdle
			app.voice.Seconds = 0
			app.voice.Active = false
			app.voice.LastWritten = ""
			app.voice.UserTookOver = false
			app.voice.CommittedLen = 0
			app.voice.Target = nil
			app.mu.Unlock()
			app.RefreshFromAgent()
			for _, fn := range onDone {
				fn()
			}
		})
	}()
}

// CancelVoiceRecording 主动取消录音（取消按钮或 Escape）：删除已写入的临时语音文字。
func (app *ChatApp) CancelVoiceRecording() {
	app.mu.Lock()
	live := app.voice.Live
	phase := app.voice.Phase
	if phase == voiceStarting {
		app.voice.Phase = voiceIdle
		app.mu.Unlock()
		app.RefreshFromAgent()
		return
	}
	if phase != voiceRecording {
		app.mu.Unlock()
		return
	}
	app.clearVoiceRangeLocked()
	app.voice.Phase = voiceIdle
	app.voice.Live = nil
	app.voice.Recorder = nil
	app.voice.Seconds = 0
	app.voice.Error = ""
	app.voice.UserTookOver = false
	app.voice.Target = nil
	app.mu.Unlock()

	if live != nil {
		go live.Cancel()
	}
	app.RefreshFromAgent()
}

// abortVoiceLocked 收尾一切进行中的语音活动（调用方需持有 app.mu）。
// 切会话时保留当前临时文字，只取消未完成的转写。
func (app *ChatApp) abortVoiceLocked() {
	rec := app.voice.Recorder
	live := app.voice.Live
	cancel := app.voice.cancel
	app.voice.Recorder = nil
	app.voice.Live = nil
	app.voice.cancel = nil
	app.voice.Phase = voiceIdle
	app.voice.Seconds = 0
	app.voice.Active = false
	app.voice.LastWritten = ""
	app.voice.UserTookOver = false
	app.voice.Target = nil
	if live != nil {
		// 保留临时文字，仅取消后续在飞请求。
		go live.Cancel()
	} else if rec != nil {
		go func() { _, _, _, _ = rec.Stop() }()
	}
	if cancel != nil {
		cancel()
	}
}

// CancelVoiceTranscription 取消进行中的最终转写（转圈按钮点击）。
func (app *ChatApp) CancelVoiceTranscription() {
	app.mu.Lock()
	live := app.voice.Live
	cancel := app.voice.cancel
	rec := app.voice.Recorder
	app.voice.cancel = nil
	app.voice.Recorder = nil
	app.voice.Live = nil
	app.voice.Phase = voiceIdle
	app.voice.Active = false
	app.voice.LastWritten = ""
	app.voice.UserTookOver = false
	app.voice.Target = nil
	app.mu.Unlock()

	if live != nil {
		go live.Cancel()
	} else if rec != nil {
		go func() { _, _, _, _ = rec.Stop() }()
	}
	if cancel != nil {
		cancel()
	}
	app.RefreshFromAgent()
}

// finishVoiceSuccess 保留给不需要实时会话的一次性转写路径（含测试）。
func (app *ChatApp) finishVoiceSuccess(text string) {
	text = strings.TrimSpace(text)
	app.mu.Lock()
	app.voice.Phase = voiceIdle
	app.voice.Seconds = 0
	app.voice.transcribingModel = ""
	if text != "" {
		curRunes := []rune(*app.voiceInput())
		if len(curRunes) > 0 && curRunes[len(curRunes)-1] != ' ' && curRunes[len(curRunes)-1] != '\n' {
			*app.voiceInput() += " "
		}
		*app.voiceInput() += text
		caret := len([]rune(*app.voiceInput()))
		app.pendingCaret = caret
		app.composerCaret = caret
		app.pendingCaretSet = true
	}
	app.focusComposerFrames = 2
	app.mu.Unlock()
	app.RefreshFromAgent()
}

func (app *ChatApp) finishVoiceFailure(reason string) {
	app.mu.Lock()
	app.voice.Phase = voiceIdle
	app.voice.Seconds = 0
	app.voice.Error = reason
	app.mu.Unlock()
	app.toast(feedback.ToastError, locales.ComposerVoiceFailed(), reason)
	app.RefreshFromAgent()
}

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

// needsSpaceBetween 报告两个相邻字符之间是否需要补空格：仅当两侧都是
// 西文词字符（字母/数字且非汉字）时才补，中文与标点直接相连。
func needsSpaceBetween(a, b rune) bool {
	word := func(r rune) bool {
		return (unicode.IsLetter(r) || unicode.IsDigit(r)) && !unicode.Is(unicode.Han, r)
	}
	return word(a) && word(b)
}

// voiceRecordingActive 报告当前是否处于录音中（供发送键/Escape 判断）。
func (app *ChatApp) voiceRecordingActive() bool {
	app.mu.Lock()
	defer app.mu.Unlock()
	return app.voice.Phase == voiceRecording
}

// cancelVoiceIfRecording 录音中则取消并返回 true（供 Escape 使用）。
func (app *ChatApp) cancelVoiceIfRecording() bool {
	if !app.voiceRecordingActive() {
		return false
	}
	app.CancelVoiceRecording()
	return true
}

// submitAfterVoice 录音中按发送：先等最终定稿写回输入框，再按当时内容发送。
func (app *ChatApp) submitAfterVoice() {
	app.StopVoiceRecording(func() {
		app.mu.Lock()
		text := strings.TrimSpace(app.Input)
		if text == "" {
			app.mu.Unlock()
			return
		}
		app.Input = ""
		app.mu.Unlock()
		if app.isStreamingLocked() {
			app.SubmitSteerOrPrompt(text)
		} else {
			app.SubmitPrompt(text)
		}
		app.focusComposerFrames = 2
	})
}

// voiceTargetIs 报告当前语音录音是否正写入该辅助对话 tab。
func (app *ChatApp) voiceTargetIs(data *SideChatTabData) bool {
	app.mu.Lock()
	defer app.mu.Unlock()
	return app.voice.Target == data && app.voice.Phase == voiceRecording
}

// renderSideChatVoiceButton 辅助对话工具栏的语音按钮：复用主输入框的波形胶囊与转圈态，
// 只是把写入目标换成该 tab（startVoiceRecordingFor）。
func (app *ChatApp) renderSideChatVoiceButton(c *ui.Context, data *SideChatTabData) {
	if !app.VoiceEnabled() {
		return
	}
	// 语音正写入本 tab 时，检查用户是否开始打字（与主输入框同款接管逻辑）。
	if app.voiceTargetIs(data) {
		app.checkVoiceUserEdit()
	}
	app.mu.Lock()
	phase := app.voice.Phase
	target := app.voice.Target
	errorText := app.voice.Error
	app.mu.Unlock()
	// 别的目标正在录音：本 tab 不显示语音按钮，避免误操作。
	if phase != voiceIdle && target != data {
		return
	}
	switch phase {
	case voiceStarting, voiceTranscribing:
		app.renderVoiceTranscribingButton(c)
	case voiceIdle:
		tk := themeutil.Of(c)
		btn := ui.ButtonBase(c).Size(composerControlHeight, composerControlHeight).Radius(14).
			Background(tk.FillSecondary).AlignItems(ui.Center).Justify(ui.Center).
			Cursor(ui.CursorPointer).Label(locales.ComposerVoiceInput())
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
			app.startVoiceRecordingFor(data)
		}
	case voiceRecording:
		app.renderVoiceRecordingPill(c)
	}
}
