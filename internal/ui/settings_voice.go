package ui

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/voice"
	"liyp.cc/cofellow/locales"
)

// VoiceSettingsUIState 是「设置 → 语音」的瞬时状态：
// 供应商切换后的候选模型、测试中的进度、失败原因。
//
// 真正写盘的字段在 SettingsDraft.Voice（config.VoiceConfig），
// 两者分开是因为候选列表来自磁盘上的模型目录，不该混进一份可持久化的草稿。
type VoiceSettingsUIState struct {
	// Providers 是当前可选供应商的快照：设置页每帧渲染都不重新读盘。
	Providers  []config.ProviderConfig
	ProviderID string
	// Candidates 是该供应商里被标记为语音识别的模型。
	Candidates []config.ModelSpec
	Model      string
	// MicDeviceID 是麦克风设备下拉的草稿值（空=跟随系统默认）。
	// 与 Model 不同，它在选择时就写盘：换设备是即时生效的偏好，
	// 不像模型那样需要先探活。
	MicDeviceID string
	// lastProviderID 用于检测供应商切换后是否要重算候选。
	lastProviderID string
	// Discovering 表示正在拉取该供应商的远端模型目录。
	Discovering bool
	// DiscoverHint 是最近一次拉取的结果说明：远端是否声明了语音模型。
	// 网关上常见「远端不列语音模型」，这时必须明确告诉用户去手填，
	// 否则「获取列表」点了没变化，看起来像按钮坏了。
	DiscoverHint string
	// Busy 表示正在做一次「测试并保存」；Error 是它的失败原因。
	Busy  bool
	Error string

	// Microphones 是打开这一页时枚举到的输入设备。
	// 空 ID 表示「跟随系统默认」，所以设备列表里没有它。
	Microphones []voice.InputDevice
	// MicDevicesError 是枚举设备失败的原因（无音频后端、权限问题）。
	MicDevicesError string
	// MicTesting 表示正在测电平；MicError 是测试失败或设备中途失效的原因。
	MicTesting bool
	MicError   string
	// lastMicDeviceID 用于检测下拉切换后是否需要保存并重开测试。
	lastMicDeviceID string
	// micMonitor 是当前的电平监测器：只在 MicTesting 时非空。
	// 由设置页持有，关闭设置页/切分区时必须释放（麦克风不能悬着）。
	micMonitor *voice.Monitor
	// micTestGen 让「正在打开设备」的异步结果失效：用户点了测试又立刻
	// 关掉设置页/切分区时，设备可能晚一步才打开——没有这个代号，
	// 回调会把已关闭页面重新标成「测试中」，麦克风就悬在后台开着。
	micTestGen int
	// candidatesSig 是上一轮候选模型 ID 集合的签名，用于每帧廉价判断
	// 「设置草稿里的供应商目录变了吗」。
	candidatesSig string
}

// newVoiceSettingsUIState 从配置装配一屏新的语音设置状态。
//
// 供应商兜底顺序与知识库一致：配置里选中的不可用就落到第一个可用供应商，
// 这样用户第一次打开这一页时下拉里已经有值，不必先猜「该选哪个」。
func newVoiceSettingsUIState(cfg *config.AppConfig) VoiceSettingsUIState {
	st := VoiceSettingsUIState{}
	if cfg != nil {
		st.Providers = cfg.Providers
		st.ProviderID = strings.TrimSpace(cfg.Voice.ProviderID)
		if st.ProviderID == "" {
			st.ProviderID = strings.TrimSpace(cfg.Selection.ProviderID)
		}
		st.Model = strings.TrimSpace(cfg.Voice.Model)
		st.Candidates = withCurrentVoiceModel(voiceCandidates(cfg, st.ProviderID), st.Model)
		st.candidatesSig = voiceCandidatesSignature(
			providerTranscriptionModels(cfg.Providers, st.ProviderID))
	}
	if st.ProviderID == "" || !knowledgeProviderUsable(st.Providers, st.ProviderID) {
		st.ProviderID = knowledgeFirstUsableProvider(st.Providers)
	}
	st.lastProviderID = st.ProviderID
	if cfg != nil {
		st.MicDeviceID = strings.TrimSpace(cfg.Voice.InputDeviceID)
	}
	st.lastMicDeviceID = st.MicDeviceID
	if devs, err := voice.Devices(); err != nil {
		// 枚举失败不是致命错误：用户仍可保存模型配置，只是看不到设备列表。
		// 真正的打开失败会在「测试麦克风」时给出更具体的原因。
		st.MicDevicesError = err.Error()
	} else {
		st.Microphones = devs
	}
	return st
}

// syncVoiceCandidates 用设置草稿里的供应商目录重算语音页候选。
//
// 模型设置页的「勾选语音识别模型」修改的是 SettingsDraft.Providers，
// 而语音页的 Candidates 是打开设置页时从磁盘算的快照。不同步的话，
// 用户必须关掉设置页再打开，才能在语音页下拉里看到刚勾的模型。
func (app *ChatApp) syncVoiceCandidates() {
	app.mu.Lock()
	defer app.mu.Unlock()
	st := &app.SettingsDraft.VoiceUI
	// 供应商下拉也跟草稿走：模型设置里可能刚新增/停用了供应商。
	st.Providers = app.SettingsDraft.Providers

	models := providerTranscriptionModels(app.SettingsDraft.Providers, st.ProviderID)
	sig := voiceCandidatesSignature(models)
	if sig == st.candidatesSig {
		return
	}
	st.candidatesSig = sig
	st.Candidates = withCurrentVoiceModel(models, st.Model)
}

// providerTranscriptionModels 从供应商列表里取某家的语音识别模型。
func providerTranscriptionModels(providers []config.ProviderConfig, providerID string) []config.ModelSpec {
	for _, p := range providers {
		if p.ID == providerID {
			return p.EnabledTranscriptionModels()
		}
	}
	return nil
}

// voiceCandidatesSignature 把候选模型的 ID 拼成签名，用于廉价比较。
func voiceCandidatesSignature(models []config.ModelSpec) string {
	if len(models) == 0 {
		return ""
	}
	var b strings.Builder
	for _, m := range models {
		b.WriteString(m.ID)
		b.WriteByte('\x00')
	}
	return b.String()
}

// voiceCandidates 返回某供应商里启用的语音识别模型。
func voiceCandidates(cfg *config.AppConfig, providerID string) []config.ModelSpec {
	if cfg == nil {
		return nil
	}
	p, ok := cfg.FindProvider(providerID)
	if !ok {
		return nil
	}
	return p.EnabledTranscriptionModels()
}

// withCurrentVoiceModel 保证已保存的模型出现在候选里：
// 用户可能删掉了模型目录里的条目，但配置仍指向它——此时必须能显示、
// 也能重新保存，而不是下拉里空一格、看起来像「什么都没配」。
func withCurrentVoiceModel(candidates []config.ModelSpec, current string) []config.ModelSpec {
	current = strings.TrimSpace(current)
	if current == "" {
		return candidates
	}
	for _, m := range candidates {
		if m.ID == current {
			return candidates
		}
	}
	return append(append([]config.ModelSpec(nil), candidates...), config.ModelSpec{
		ID: current, Kind: config.ModelKindTranscription,
	})
}

// DiscoverVoiceModels 拉取供应商的远端模型目录，并把其中声明为语音转写的
// 模型并入本地目录。
//
// 与知识库的 DiscoverEmbeddingModels 同一条链路（fetchRemoteModels +
// mergeDiscoveredModels），区别是这里明确告诉用户「远端有没有语音模型」：
// 很多网关的 /models 只返回对话模型，拉完列表看起来毫无变化，
// 不给提示会让用户以为按钮坏了。
func (app *ChatApp) DiscoverVoiceModels(providerID string) {
	providerID = strings.TrimSpace(providerID)
	app.mu.Lock()
	st := &app.SettingsDraft.VoiceUI
	if providerID == "" || st.Discovering {
		app.mu.Unlock()
		return
	}
	st.Discovering = true
	st.DiscoverHint = ""
	app.mu.Unlock()

	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		app.finishVoiceDiscover("", locales.SettingsVoiceLoadConfigFailed())
		return
	}
	provider, ok := cfg.FindProvider(providerID)
	if !ok || strings.TrimSpace(provider.BaseURL) == "" {
		app.finishVoiceDiscover("", locales.SettingsVoiceProviderNoBaseURL())
		return
	}

	modelCfg := config.ModelConfig{
		BaseURL: provider.BaseURL, APIKey: provider.APIKey, Protocol: provider.Protocol,
	}
	run := func() ([]config.ModelSpec, error) { return fetchRemoteModels(modelCfg) }
	apply := func(remote []config.ModelSpec, ferr error) {
		if ferr != nil {
			app.finishVoiceDiscover("", locales.SettingsVoiceFetchFailed(ferr.Error()))
			return
		}
		cfg, cfgErr := config.LoadConfig()
		if cfgErr != nil || cfg == nil {
			app.finishVoiceDiscover("", locales.SettingsVoiceLoadConfigFailed())
			return
		}
		p, ok := cfg.FindProvider(providerID)
		if !ok {
			app.finishVoiceDiscover("", locales.SettingsVoiceProviderDeleted())
			return
		}
		merged := mergeDiscoveredModels(p, remote)
		cfg.UpsertProvider(merged)
		if saveErr := config.SaveConfig(cfg); saveErr != nil {
			app.finishVoiceDiscover("", locales.SettingsVoiceSaveConfigFailed(saveErr.Error()))
			return
		}
		candidates := voiceCandidates(cfg, providerID)
		hint := ""
		if len(candidates) == 0 {
			hint = locales.SettingsVoiceDiscoverNoTranscriptionModels(len(remote))
		} else {
			hint = locales.SettingsVoiceDiscoverFound(len(remote), len(candidates))
		}
		app.mu.Lock()
		if draft := app.SettingsDraft.ProviderByID(providerID); draft != nil {
			draft.Models = merged.Models
		}
		app.SettingsDraft.VoiceUI.Candidates = withCurrentVoiceModel(candidates, app.SettingsDraft.VoiceUI.Model)
		app.SettingsDraft.VoiceUI.Discovering = false
		app.SettingsDraft.VoiceUI.DiscoverHint = hint
		app.mu.Unlock()
	}

	if !app.asyncDispatcher {
		remote, ferr := run()
		apply(remote, ferr)
		return
	}
	go func() {
		remote, ferr := run()
		app.Dispatcher(func() { apply(remote, ferr) })
	}()
}

// finishVoiceDiscover 结束一次拉取并把失败原因写进提示。
func (app *ChatApp) finishVoiceDiscover(hint, errText string) {
	app.mu.Lock()
	st := &app.SettingsDraft.VoiceUI
	st.Discovering = false
	if hint != "" {
		st.DiscoverHint = hint
	}
	if errText != "" {
		st.DiscoverHint = errText
	}
	app.mu.Unlock()
}

// renderSettingsVoice 「设置 → 语音」整页。
func (app *ChatApp) renderSettingsVoice(c *ui.Context, tk *theme.Tokens) {
	// 语音页的候选与供应商列表是打开设置页时的快照；用户在「模型设置」
	// 里刚勾上「语音识别模型」再切过来，必须立刻能在下拉里选到。
	// 每帧只做一次签名比较，目录没变时不分配。
	app.syncVoiceCandidates()

	app.settingsScrollBody(c, func() {
		settingsPageIntro(c, locales.SettingsVoice(),
			locales.SettingsVoiceIntro())

		app.renderVoiceModelGroup(c, tk)
		app.renderVoiceBehaviorGroup(c, tk)
	})
}

// renderVoiceModelGroup 语音模型分组：供应商 + 模型 + 语言 + 测试并保存/关闭。
func (app *ChatApp) renderVoiceModelGroup(c *ui.Context, tk *theme.Tokens) {
	st := &app.SettingsDraft.VoiceUI

	settingsCardGroup(c, tk, locales.SettingsVoiceModelGroup(),
		locales.SettingsVoiceModelGroupDescription(), func() {
			app.renderVoiceMicrophoneRow(c, tk)

			settingsCardDivider(c, tk)

			settingsCardRow(c, locales.SettingsVoiceProvider(),
				locales.SettingsVoiceProviderDescription(), func() {
					opts := make([]field.SelectOption, 0, len(st.Providers))
					for _, p := range st.Providers {
						if p.Disabled {
							continue
						}
						opts = append(opts, field.SelectOption{Value: p.ID, Label: p.Name})
					}
					field.Select(c, &st.ProviderID, field.SelectProps{
						Options: opts, Placeholder: locales.SettingsVoiceSelectProvider(),
						Variant: field.InputOutlined, Size: formFieldSize,
					}).Width(240)
					// 供应商切换后重算候选模型，并清空不属于新供应商的选择。
					// 本地没有候选时顺手拉一次远端目录（与知识库嵌入模型一致）：
					// 多数供应商的 /v1/models 会带类型声明，不必让用户手填。
					if st.ProviderID != st.lastProviderID {
						st.lastProviderID = st.ProviderID
						cfg, err := config.LoadConfig()
						if err == nil && cfg != nil {
							st.Candidates = voiceCandidates(cfg, st.ProviderID)
						} else {
							st.Candidates = nil
						}
						st.Model = ""
						st.DiscoverHint = ""
						if len(st.Candidates) == 0 {
							app.DiscoverVoiceModels(st.ProviderID)
						}
					}
				})

			settingsCardDivider(c, tk)

			settingsCardRow(c, locales.SettingsVoiceModel(),
				locales.SettingsVoiceModelDescription(), func() {
					candidates := withCurrentVoiceModel(st.Candidates, st.Model)
					opts := make([]field.AutoCompleteOption, 0, len(candidates))
					for _, m := range candidates {
						label := m.ID
						if name := strings.TrimSpace(m.Name); name != "" && name != m.ID {
							label = m.ID + "  (" + name + ")"
						}
						opts = append(opts, field.AutoCompleteOption{Value: m.ID, Label: label})
					}
					field.AutoComplete(c, &st.Model, field.AutoCompleteProps{
						Options: opts, Placeholder: locales.SettingsVoiceModelPlaceholder(),
						EmptyText: locales.SettingsVoiceModelEmptyText(),
						Variant:   field.InputOutlined, Size: formFieldSize,
					}).Width(260)
				})

			settingsCardDivider(c, tk)

			settingsCardRow(c, locales.SettingsVoiceLanguage(),
				locales.SettingsVoiceLanguageDescription(), func() {
					opts := []field.SelectOption{
						{Value: "", Label: locales.SettingsVoiceLanguageAuto()},
						{Value: "zh", Label: locales.SettingsVoiceLanguageChinese()},
						{Value: "en", Label: locales.SettingsVoiceLanguageEnglish()},
						{Value: "ja", Label: locales.SettingsVoiceLanguageJapanese()},
						{Value: "ko", Label: locales.SettingsVoiceLanguageKorean()},
						{Value: "de", Label: locales.SettingsVoiceLanguageGerman()},
						{Value: "fr", Label: locales.SettingsVoiceLanguageFrench()},
						{Value: "es", Label: locales.SettingsVoiceLanguageSpanish()},
						{Value: "ru", Label: locales.SettingsVoiceLanguageRussian()},
					}
					lang := &app.SettingsDraft.Voice.Language
					field.Select(c, lang, field.SelectProps{
						Options: opts, Placeholder: locales.SettingsVoiceLanguageAuto(),
						Variant: field.InputOutlined, Size: formFieldSize,
					}).Width(180)
				})

			settingsCardDivider(c, tk)

			settingsCardRow(c, locales.SettingsVoiceModelList(),
				locales.SettingsVoiceModelListDescription(), func() {
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						label := locales.SettingsVoiceFetchModelList()
						if st.Discovering {
							label = locales.SettingsVoiceFetching()
						}
						btn := action.Button(c, label, action.ButtonProps{Variant: action.Default, Size: theme.Middle})
						if st.Discovering || st.ProviderID == "" {
							btn.Disabled(true)
						}
						if btn.Clicked() {
							app.DiscoverVoiceModels(st.ProviderID)
						}
						if st.DiscoverHint != "" {
							display.Text(c, st.DiscoverHint, display.TextProps{
								Type: display.TextSecondary, FontSize: FontSmall, Rows: 2,
							})
						}
					})
				})

			settingsCardDivider(c, tk)

			settingsCardRow(c, locales.SettingsVoiceActions(),
				locales.SettingsVoiceActionsDescription(), func() {
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						save := action.Button(c, locales.SettingsVoiceTestAndSave(), action.ButtonProps{Variant: action.Primary, Size: theme.Middle})
						if st.Busy || strings.TrimSpace(st.Model) == "" {
							save.Disabled(true)
						}
						if save.Clicked() {
							app.SaveVoiceSettings()
						}
						if action.Button(c, locales.SettingsVoiceTurnOff(), action.ButtonProps{Variant: action.Text, Size: theme.Middle}).Clicked() {
							app.ClearVoiceSettings()
						}
					})
				})

			if st.Busy {
				settingsCardDivider(c, tk)
				settingsCardRow(c, locales.SettingsVoiceStatus(), locales.SettingsVoiceValidating(), func() {})
			}
			if st.Error != "" {
				settingsCardDivider(c, tk)
				settingsCardRow(c, locales.SettingsVoiceError(), st.Error, func() {})
			}
		})
}

// renderVoiceMicrophoneRow 麦克风设备选择与「测试麦克风」。
//
// 对齐 Cherry Studio 的同一行：左侧标题，右侧「测试」按钮 + 设备下拉。
// 测试只测输入电平、不保存录音——用户要确认的是「设备选对了、
// 系统权限开了、麦克风没被静音」，而不是再录一段去转写。
func (app *ChatApp) renderVoiceMicrophoneRow(c *ui.Context, tk *theme.Tokens) {
	st := &app.SettingsDraft.VoiceUI

	settingsCardRow(c, locales.SettingsVoiceMicrophone(),
		locales.SettingsVoiceMicrophoneDescription(), func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				app.renderVoiceMicTestButton(c, tk)

				opts := make([]field.SelectOption, 0, len(st.Microphones)+1)
				opts = append(opts, field.SelectOption{Value: "", Label: locales.SettingsVoiceSystemDefault()})
				for _, d := range st.Microphones {
					label := d.Name
					if label == "" {
						label = locales.SettingsVoiceUnnamedDevice()
					}
					if d.Default {
						label += locales.SettingsVoiceSystemDefaultSuffix()
					}
					opts = append(opts, field.SelectOption{Value: d.ID, Label: label})
				}
				// 配置里的设备可能已经拔掉：补一个禁用项，让用户看得见
				// 「当前保存的是哪个设备」，而不是下拉里空一格像没配置。
				if st.MicDeviceID != "" && voice.DeviceName(st.Microphones, st.MicDeviceID) == "" {
					opts = append(opts, field.SelectOption{
						Value: st.MicDeviceID, Label: locales.SettingsVoiceDeviceUnavailable(), Disabled: true,
					})
				}
				field.Select(c, &st.MicDeviceID, field.SelectProps{
					Options: opts, Placeholder: locales.SettingsVoiceSystemDefault(),
					Variant: field.InputOutlined, Size: formFieldSize,
				}).Width(220)
				if st.MicDeviceID != st.lastMicDeviceID {
					st.lastMicDeviceID = st.MicDeviceID
					app.SetVoiceInputDevice(st.MicDeviceID)
				}
			})
		})

	// 测试中的说明与电平条：占满卡片宽度，而不是塞进右对齐的控件列。
	// 与 Cherry Studio 一致：提示文字在上、电平条在下。
	if st.MicTesting || st.MicError != "" || st.MicDevicesError != "" {
		settingsCardDivider(c, tk)
		ui.Column(c).FillWidth().Padding(settingsRowPaddingY, settingsRowPaddingX).
			Gap(8).Children(func() {
			text := ""
			switch {
			case st.MicTesting:
				text = locales.SettingsVoiceSpeakToCheck()
			case st.MicError != "":
				text = st.MicError
			default:
				text = locales.SettingsVoiceEnumerateFailed(st.MicDevicesError)
			}
			props := display.TextProps{Type: display.TextSecondary, FontSize: FontSmall, Rows: 2}
			if st.MicError != "" && !st.MicTesting {
				props.Type = display.TextDanger
			}
			display.Text(c, text, props)

			if st.MicTesting {
				app.renderVoiceMicLevel(c, tk)
			}
		})
	}
}

// renderVoiceMicTestButton 「测试麦克风 / 停止测试」按钮。
func (app *ChatApp) renderVoiceMicTestButton(c *ui.Context, tk *theme.Tokens) {
	st := &app.SettingsDraft.VoiceUI
	label := locales.SettingsVoiceTestMicrophone()
	if st.MicTesting {
		label = locales.SettingsVoiceStopTest()
	}
	btn := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
		Variant: action.Default, Size: theme.Middle,
	}).Shrink(0).Label(label)
	btn.Children(func() {
		icon := lucide.Mic()
		if st.MicTesting {
			icon = lucide.Square()
		}
		display.Icon(c, icon, display.IconProps{Size: 13}).TextColor(tk.Text)
		display.Text(c, label, display.TextProps{FontSize: FontBody})
	})
	if btn.Clicked() {
		app.ToggleVoiceMicTest()
	}
}

// renderVoiceMicLevel 实时输入电平条。
//
// 用两个 Grow 比例分空间的 Box 而不是按像素算宽度：外层宽度由布局给出，
// 这里不需要知道具体像素值，也不会在第一帧拿到 0 宽度。
// 挂在条上的 Loop 负责在测试期间持续请求重绘——没有它，电平只在
// 用户碰鼠标时才会跳一下。
func (app *ChatApp) renderVoiceMicLevel(c *ui.Context, tk *theme.Tokens) {
	st := &app.SettingsDraft.VoiceUI
	level := float32(0)
	if st.micMonitor != nil {
		level = float32(st.micMonitor.Level())
	}
	if level < 0 {
		level = 0
	}
	if level > 1 {
		level = 1
	}

	bar := ui.Row(c).FillWidth().Height(6).Radius(3).Clip().Background(tk.FillSecondary)
	// Loop 只为在测试期间持续请求重绘：电平本身来自 monitor，
	// 不与动画进度混用（丢返回值）。
	bar.Loop("voice-mic-level", 100*time.Millisecond, ui.Linear)
	bar.Children(func() {
		if level > 0 {
			ui.Box(c).Height(6).Grow(level).Background(tk.Green)
		}
		if level < 1 {
			ui.Box(c).Height(6).Grow(1 - level)
		}
	})
}

// ToggleVoiceMicTest 开始或停止麦克风测试。
//
// 打开设备放到协程里：Linux 上 Pulse 连接、macOS 上首次权限弹窗都可能
// 花上百毫秒，不能卡住设置页的渲染帧。
func (app *ChatApp) ToggleVoiceMicTest() {
	app.mu.Lock()
	st := &app.SettingsDraft.VoiceUI
	if st.MicTesting {
		mon := st.micMonitor
		st.micMonitor = nil
		st.MicTesting = false
		st.MicError = ""
		st.micTestGen++
		app.mu.Unlock()
		// Close 可能等一次读的宽限；不持锁调用，避免阻塞其他 UI 操作。
		go mon.Close()
		return
	}
	deviceID := st.MicDeviceID
	st.MicError = ""
	st.micTestGen++
	gen := st.micTestGen
	app.mu.Unlock()

	go func() {
		mon, err := voice.StartMonitor(deviceID)
		app.dispatchUI(func() {
			app.mu.Lock()
			// 打开期间用户可能已停止测试、切了分区或关了设置页：
			// 这个结果作废，刚打开的麦克风立即释放。
			if app.SettingsDraft.VoiceUI.micTestGen != gen {
				app.mu.Unlock()
				go mon.Close()
				return
			}
			if err != nil {
				// 失败留在页面上，不只写 tooltip：无设备/权限被拒时
				// 用户需要知道为什么「点了没反应」。
				app.SettingsDraft.VoiceUI.MicTesting = false
				app.SettingsDraft.VoiceUI.MicError = voiceMicTestError(err)
				app.mu.Unlock()
				return
			}
			app.SettingsDraft.VoiceUI.micMonitor = mon
			app.SettingsDraft.VoiceUI.MicTesting = true
			app.mu.Unlock()
		})
	}()
}

// SetVoiceInputDevice 保存麦克风设备选择（空=跟随系统默认）。
//
// 立即写盘：换设备是即时生效的偏好，和「识别语言」那种要随
// 「测试并保存」一起提交的表单字段不同。正在测试时用新设备重开，
// 否则用户切了设备却还在听旧的输入，会以为切换没生效。
func (app *ChatApp) SetVoiceInputDevice(deviceID string) {
	app.mu.Lock()
	restart := app.SettingsDraft.VoiceUI.MicTesting
	old := app.SettingsDraft.VoiceUI.micMonitor
	app.SettingsDraft.VoiceUI.micMonitor = nil
	app.SettingsDraft.VoiceUI.MicTesting = false
	app.SettingsDraft.VoiceUI.micTestGen++
	app.mu.Unlock()
	go old.Close()

	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		cfg = config.DefaultConfig()
	}
	cfg.Voice.InputDeviceID = strings.TrimSpace(deviceID)
	if err := config.SaveConfig(cfg); err != nil {
		app.mu.Lock()
		app.SettingsDraft.VoiceUI.MicError = locales.SettingsVoiceSaveMicFailed(err.Error())
		app.mu.Unlock()
		return
	}
	app.mu.Lock()
	app.SettingsDraft.Voice = cfg.Voice
	app.mu.Unlock()
	if restart {
		app.ToggleVoiceMicTest()
	}
}

// stopVoiceMicTest 释放测试中的麦克风（关闭设置页、切换分区时调用）。
// 调用方需持有 app.mu；Close 放到协程里，不在锁内等设备。
func (app *ChatApp) stopVoiceMicTestLocked() {
	st := &app.SettingsDraft.VoiceUI
	mon := st.micMonitor
	st.micMonitor = nil
	st.MicTesting = false
	st.MicError = ""
	st.micTestGen++
	if mon != nil {
		go mon.Close()
	}
}

// voiceMicTestError 把设备打开失败翻译成可执行的说明。
// 与录音路径共用同一套错误哨兵，文案保持一致。
func voiceMicTestError(err error) string {
	switch {
	case errors.Is(err, voice.ErrUnsupported):
		return locales.ComposerVoiceUnsupported()
	case errors.Is(err, voice.ErrNoDevice):
		return locales.SettingsVoiceMicNoDevice()
	case errors.Is(err, voice.ErrPermission):
		return locales.ComposerVoiceNoPermission()
	default:
		return locales.SettingsVoiceMicOpenFailed(err.Error())
	}
}

// renderVoiceBehaviorGroup 语音输入行为分组：录音上限与提示词。
func (app *ChatApp) renderVoiceBehaviorGroup(c *ui.Context, tk *theme.Tokens) {
	settingsCardGroup(c, tk, locales.SettingsVoicePromptGroup(),
		locales.SettingsVoicePromptGroupDescription(), func() {
			settingsCardRow(c, locales.SettingsVoicePrompt(),
				locales.SettingsVoicePromptDescription(), func() {
					field.Input(c, &app.SettingsDraft.Voice.Prompt, field.InputProps{
						Placeholder: locales.SettingsVoiceOptional(), Variant: field.InputOutlined, Size: formFieldSize,
					}).Width(240)
				})
		})
}

// SaveVoiceSettings 校验并保存语音配置：先探活，成功才写盘。
//
// 不先写盘再测：错误端点的配置一旦落盘，下一帧输入框就会冒出麦克风按钮，
// 用户按下去只会得到一次失败——先在设置页把问题挡住，按钮才值得信任。
func (app *ChatApp) SaveVoiceSettings() {
	app.mu.Lock()
	st := &app.SettingsDraft.VoiceUI
	draft := app.SettingsDraft.Voice
	model := strings.TrimSpace(st.Model)
	providerID := st.ProviderID
	app.mu.Unlock()

	if model == "" {
		app.ClearVoiceSettings()
		return
	}

	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		cfg = config.DefaultConfig()
	}

	// 解析连接信息：草稿里的供应商优先于配置文件里的旧值。
	probeCfg := *cfg
	probeCfg.Voice = draft
	probeCfg.Voice.ProviderID = providerID
	probeCfg.Voice.Model = model
	probeCfg.Voice.BaseURL = ""
	probeCfg.Voice.APIKey = ""
	if p, ok := cfg.FindProvider(providerID); ok {
		probeCfg.Voice.BaseURL = p.BaseURL
		probeCfg.Voice.APIKey = p.APIKey
	}
	baseURL, apiKey, _, _ := probeCfg.ResolveVoice()
	if strings.TrimSpace(baseURL) == "" {
		st.Error = locales.SettingsVoiceProviderNoBaseURLHint()
		return
	}

	st.Busy = true
	st.Error = ""
	client := voice.NewClient(voice.Config{
		BaseURL: baseURL, APIKey: apiKey, Model: model, Language: draft.Language,
	})

	run := func() error {
		return client.Probe(context.Background())
	}
	finish := func(perr error) {
		st.Busy = false
		if perr != nil {
			st.Error = locales.SettingsVoiceModelUnavailable(perr.Error())
			return
		}
		ensureTranscriptionModelInConfig(cfg, providerID, model)
		// 语言与提示词是表单字段，必须以界面草稿为准；cfg 是刚从磁盘读的，
		// 直接写 cfg.Voice.Language 会把用户刚选的语言丢掉。
		cfg.Voice = draft
		cfg.Voice.ProviderID = providerID
		cfg.Voice.Model = model
		cfg.Voice.BaseURL = baseURL
		cfg.Voice.APIKey = apiKey
		cfg.Voice.Language = strings.TrimSpace(draft.Language)
		cfg.Voice.Prompt = strings.TrimSpace(draft.Prompt)
		if err := config.SaveConfig(cfg); err != nil {
			st.Error = locales.SettingsVoiceSaveConfigFailed(err.Error())
			return
		}
		app.mu.Lock()
		app.SettingsDraft.Voice = cfg.Voice
		app.SettingsDraft.VoiceUI.Candidates = withCurrentVoiceModel(
			voiceCandidates(cfg, providerID), model)
		app.mu.Unlock()
		// 输入框的麦克风按钮读的是这个投影：不刷新就要重启应用才出现。
		app.refreshVoiceEnabled()
		app.toastSuccess(locales.SettingsVoiceEnabled())
		app.RefreshFromAgent()
	}

	if !app.asyncDispatcher {
		finish(run())
		return
	}
	go func() {
		perr := run()
		app.Dispatcher(func() { finish(perr) })
	}()
}

// ClearVoiceSettings 关闭语音输入：只清空语音字段，不动模型目录。
//
// 不顺手删掉模型上的 transcription 标记：那是用户在模型设置里的显式分类，
// 下次想重新启用时不必再标一次。
func (app *ChatApp) ClearVoiceSettings() {
	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		cfg = config.DefaultConfig()
	}
	cfg.Voice.ProviderID = ""
	cfg.Voice.BaseURL = ""
	cfg.Voice.APIKey = ""
	cfg.Voice.Model = ""
	if err := config.SaveConfig(cfg); err != nil {
		app.SettingsDraft.VoiceUI.Error = locales.SettingsVoiceSaveConfigFailed(err.Error())
		return
	}
	app.mu.Lock()
	app.SettingsDraft.Voice = cfg.Voice
	app.SettingsDraft.VoiceUI.Model = ""
	app.mu.Unlock()
	app.refreshVoiceEnabled()
	app.toastSuccess(locales.SettingsVoiceDisabled())
	app.RefreshFromAgent()
}

// ensureTranscriptionModelInConfig 保证被选中的语音模型确实带着 transcription 标记。
//
// 场景：用户在「模型设置」里删掉了某个模型，但语音配置仍指向它，
// 然后回到语音页重新保存。此时模型目录里没有它，下一次拉取远端列表也不会补，
// 输入框就再也找不到语音模型。这里把它登记回去，作为手填条目存在。
func ensureTranscriptionModelInConfig(cfg *config.AppConfig, providerID, modelID string) {
	if cfg == nil || strings.TrimSpace(modelID) == "" {
		return
	}
	for i := range cfg.Providers {
		p := &cfg.Providers[i]
		if p.ID != providerID {
			continue
		}
		if m, ok := p.ModelByID(modelID); ok {
			if m.Kind != config.ModelKindTranscription {
				m.Kind = config.ModelKindTranscription
				m.Disabled = false
				cfg.Providers[i] = withModel(*p, m)
			}
			return
		}
		p.Models = append(p.Models, config.ModelSpec{
			ID: modelID, Kind: config.ModelKindTranscription,
		})
		return
	}
}
