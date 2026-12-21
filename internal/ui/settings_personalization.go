package ui

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/locales"
)

// 本文件实现「设置 → 个性化」（用户自定义指令）：
//
//   - 唯一事实源是 {AppHome}/AGENTS.md，读取与原子写入都在 config 包；
//   - 编辑态归 ChatApp，切换分区/关闭设置不丢未保存草稿；
//   - 显式保存/取消 + Ctrl/Cmd+S，超 100 KiB 阻断保存；
//   - 保存成功后只更新「之后新建会话」的系统提示词，已存在会话保留旧 system message。

// PersonalizationState 是「个性化」分区的编辑态，不写 config.json。
type PersonalizationState struct {
	Loaded    bool   // 是否已尝试读取（失败也算已尝试，避免每帧重读）
	LoadError string // 读取失败原因；非空时编辑器禁用并给出重试
	FilePath  string // 唯一事实源路径（读取成功后回填）
	Baseline  string // 文件里的已保存内容
	Draft     string // 编辑器草稿
}

// dirty 表示草稿与基线不同（与是否超限无关，取消按钮按此启用）。
func (st *PersonalizationState) dirty() bool { return st.Draft != st.Baseline }

// usedBytes 是草稿的 UTF-8 字节数，与 Agent 读取上限同一口径。
func (st *PersonalizationState) usedBytes() int { return len([]byte(st.Draft)) }

// overLimit 表示草稿超过 100 KiB，保存会因「超出部分 Agent 静默不读」而阻断。
func (st *PersonalizationState) overLimit() bool {
	return st.usedBytes() > config.UserInstructionsMaxBytes
}

// canSave 是保存按钮与 Ctrl/Cmd+S 共用的门控：读取成功、脏态、未超限。
func (st *PersonalizationState) canSave() bool {
	return st.Loaded && st.LoadError == "" && st.dirty() && !st.overLimit()
}

// loadPersonalization 读取 AGENTS.md 并合并到编辑态。
//
// 冲突规则对齐原版：草稿有未保存修改且文件仍等于基线 → 保留草稿；否则文件优先
// （外部/其他工具改过文件时，不能让旧草稿在用户无感知时覆盖新内容）。
// 读取失败不建立空基线：UI 会禁用编辑并提示重试，避免用户输入无法安全保存。
func (app *ChatApp) loadPersonalization() {
	st := &app.Personalization
	st.Loaded = true

	instructions, err := config.LoadUserInstructions()
	if err != nil {
		st.LoadError = locales.SettingsPersonalizationLoadFailed(err.Error())
		return
	}

	st.LoadError = ""
	st.FilePath = instructions.FilePath
	resumeDraft := st.dirty() && instructions.Content == st.Baseline
	if !resumeDraft {
		st.Draft = instructions.Content
	}
	st.Baseline = instructions.Content
}

// savePersonalization 原子写回 AGENTS.md，成功后更新基线并通知宿主热更新提示词。
// 失败时草稿原样保留（可立即重试），并向用户给出真实错误。
func (app *ChatApp) savePersonalization() {
	st := &app.Personalization
	if !st.canSave() {
		return
	}

	if err := config.SaveUserInstructions(st.Draft); err != nil {
		app.toast(feedback.ToastError, locales.SettingsPersonalizationSaveFailed(), err.Error())
		return
	}

	st.Baseline = st.Draft
	st.FilePath = config.UserInstructionsPath()
	app.toast(feedback.ToastSuccess, locales.SettingsPersonalizationSavedTitle(),
		locales.SettingsPersonalizationSavedDescription())
	if app.OnUserInstructionsChanged != nil {
		app.OnUserInstructionsChanged()
	}
}

// renderSettingsPersonalization 渲染「个性化」分区正文。
// 版式对齐原版：说明 → 编辑器直接铺在页面背景上 → 计数 → 保存/取消，
// 不使用卡片包裹；自然语言指令也不用等宽字体。
func (app *ChatApp) renderSettingsPersonalization(c *ui.Context, tk *theme.Tokens) {
	st := &app.Personalization
	if app.personalizationReload || !st.Loaded {
		app.personalizationReload = false
		app.loadPersonalization()
	}

	app.settingsScrollBody(c, func() {
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			display.Text(c,
				locales.SettingsPersonalizationIntro(),
				display.TextProps{Type: display.TextSecondary, FontSize: FontBody})
			filePath := st.FilePath
			if filePath == "" {
				filePath = config.UserInstructionsPath()
			}
			display.Text(c, locales.SettingsPersonalizationLocation(filePath),
				display.TextProps{Type: display.TextSecondary, FontSize: FontCaption, Rows: 1})
		})

		if st.LoadError != "" {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
				feedback.Alert(c, locales.SettingsPersonalizationLoadErrorTitle(), feedback.AlertProps{
					Type:        feedback.Error,
					Variant:     feedback.Soft,
					Description: st.LoadError,
					Selectable:  true,
				}).Grow(1)
				if action.Button(c, locales.CommonRetry(), action.ButtonProps{
					Variant: action.Text, Size: theme.Middle,
				}).Clicked() {
					app.loadPersonalization()
				}
			})
		}

		// 编辑器：读取成功前禁用（没有基线就无法判定脏态）；Ctrl/Cmd+S 与保存按钮等价。
		editor := field.TextArea(c, &st.Draft, field.TextAreaProps{
			Variant:     field.InputOutlined,
			Placeholder: locales.SettingsPersonalizationPlaceholder(),
			MinRows:     12,
			MaxRows:     24,
		}).FillWidth().
			Label(locales.SettingsPersonalizationEditorLabel()).
			FontSize(FontBody).TextColor(tk.Text)
		editor.Disabled(st.LoadError != "" || !st.Loaded)
		editor.OnTextKey(func(k ui.TextKey) bool {
			if (k.Mods&ui.Ctrl != 0 || k.Mods&ui.Cmd != 0) && k.Key == ui.KeyS {
				// 不可保存时也吞掉按键：避免触发其它全局快捷键或输入字符。
				if st.canSave() {
					app.savePersonalization()
				}
				return true
			}
			return false
		})

		// 计数行：左侧超限提示，右侧「已用 / 上限」；与原版同一 100 KiB 口径。
		used := st.usedBytes()
		over := st.overLimit()
		if over {
			feedback.Alert(c, locales.SettingsPersonalizationOverLimitTitle(), feedback.AlertProps{
				Type:        feedback.Warning,
				Variant:     feedback.Soft,
				Description: locales.SettingsPersonalizationOverLimitDescription(),
			})
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Spacer(c)
			counterColor := tk.TextTertiary
			if over {
				counterColor = tk.Error
			}
			display.Text(c, fmt.Sprintf("%d KB / %d KB", kbCeil(used), kbCeil(config.UserInstructionsMaxBytes)),
				display.TextProps{FontSize: FontSmall, Rows: 1}).TextColor(counterColor)
		})

		// 操作区：保存（仅脏态且未超限）/ 取消（恢复基线）/ 未保存提示。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			save := action.Button(c, locales.CommonSave(), action.ButtonProps{
				Variant: action.Primary, Size: theme.Middle,
			})
			save.Disabled(!st.canSave())
			if save.Clicked() {
				app.savePersonalization()
			}

			cancel := action.Button(c, locales.CommonCancel(), action.ButtonProps{
				Variant: action.Text, Size: theme.Middle,
			})
			cancel.Disabled(!st.dirty())
			if cancel.Clicked() {
				st.Draft = st.Baseline
			}

			if st.dirty() && !over {
				display.Text(c, locales.SettingsPersonalizationUnsaved(),
					display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
			}
		})
	})
}

// kbCeil 把字节数换算成向上取整的 KB，与原版 formatKb 的展示一致。
func kbCeil(bytes int) int {
	return (bytes + 1023) / 1024
}
