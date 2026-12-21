package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/locales"
	"liyp.cc/cofellow/pkg/shell"
)

// 本文件承担「设置 → 行为与工具 → 终端」分组：集成终端使用哪个 shell。
//
// 为什么需要这个开关：默认的自动选择已经覆盖大多数机器（Windows 上
// Git Bash → PowerShell → cmd，其它平台 $SHELL → bash → sh），但用户可能
// 想固定用某个 shell（例如装了 PowerShell 7 想用 pwsh 而不是 Git Bash）。
// 原版 ZCode 的 Phase 2 也是同一需求。
//
// 行为边界（与其它偏好一致）：
//   - 选择只影响**之后新建**的终端标签，已在跑的 shell 不重启；
//   - 选中的 shell 被卸载/换盘后静默回落到自动选择，终端照常能开；
//   - 存的是稳定 ID（"git-bash" / "pwsh" / "zsh" …）而不是绝对路径，
//     路径变化不会让选择失效。

// terminalShellLabel 返回某个 shell ID 的展示名；
// 不认识的值原样显示，便于手改配置的排障。
func terminalShellLabel(id string) string {
	if id == "" || id == shell.AutoID {
		return locales.SettingsTerminalAutoSelect()
	}
	for _, opt := range shell.List() {
		if opt.ID == id {
			return opt.Label
		}
	}
	return id
}

// renderTerminalSettings 渲染「终端」分组。
func (app *ChatApp) renderTerminalSettings(c *ui.Context, tk *theme.Tokens) {
	app.mu.Lock()
	selected := app.SettingsDraft.TerminalShell
	activePath := ""
	if tab := app.ActiveTerminalSession(); tab != nil {
		activePath = tab.ShellPath
	}
	app.mu.Unlock()
	if selected == "" {
		selected = shell.AutoID
	}

	options := shell.List()
	// 已选中的值必须出现在下拉里，否则控件显示为空、用户无法取消：
	// 选择来自另一台机器（配置同步）或该 shell 已被卸载时都会走到这里。
	found := false
	for _, opt := range options {
		if opt.ID == selected {
			found = true
			break
		}
	}
	if !found {
		options = append(options, shell.Option{
			ID:    selected,
			Label: locales.SettingsTerminalUnavailable(terminalShellLabel(selected)),
		})
	}

	settingsCardGroup(c, tk, locales.SettingsTerminalGroupTitle(),
		locales.SettingsTerminalGroupDescription(), func() {
			settingsCardRow(c, locales.SettingsTerminalShellRow(),
				locales.SettingsTerminalShellRowDescription(), func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						// mygo 的 OnChange 无参数：值已经写进绑定变量，这里用
						// 「保存前快照」判断是否真的变了，避免每帧重复写盘。
						before := app.SettingsDraft.TerminalShell
						field.Select(c, &app.SettingsDraft.TerminalShell, field.SelectProps{
							Variant: field.InputOutlined, Size: formFieldSize,
							// 下拉存的是 ID；"auto" 是显式选项，保存时会归一成空串。
							Options: selectOptionsFromShell(options),
						}).Width(220).OnChange(func() {
							if app.SettingsDraft.TerminalShell != before {
								app.SetTerminalShell(app.SettingsDraft.TerminalShell)
							}
						})
					})
				})

			if activePath != "" {
				settingsCardDivider(c, tk)
				settingsCardRow(c, locales.SettingsTerminalCurrentSession(),
					locales.SettingsTerminalCurrentSessionDescription(), func() {
						display.Text(c, activePath, display.TextProps{
							FontSize: FontSmall, Type: display.TextSecondary,
						})
					})
			}
		})
}

// selectOptionsFromShell 把选项列表转成下拉项。
func selectOptionsFromShell(options []shell.Option) []field.SelectOption {
	out := make([]field.SelectOption, 0, len(options))
	for _, opt := range options {
		out = append(out, field.SelectOption{Value: opt.ID, Label: opt.Label})
	}
	return out
}

// SetTerminalShell 保存「集成终端 Shell」偏好。
//
// 与其它行为偏好同一顺序：先读盘上最新配置（只改本字段，避免覆盖
// 供应商/密钥等其它设置），写盘成功后才更新界面事实。
// 写盘失败时保持原值，不出现「界面已切、磁盘没变」的分裂。
func (app *ChatApp) SetTerminalShell(id string) {
	normalized := config.TerminalConfig{Shell: id}
	normalized.Normalize()
	value := normalized.ShellValue()

	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = config.DefaultConfig()
	}
	if value == cfg.Terminal.ShellValue() {
		app.mu.Lock()
		app.TerminalShell = value
		app.SettingsDraft.TerminalShell = value
		app.mu.Unlock()
		return
	}

	cfg.Terminal.Shell = value
	if err := config.SaveConfig(cfg); err != nil {
		app.toast(feedback.ToastError, locales.SettingsTerminalSaveFailed(), err.Error())
		return
	}

	app.mu.Lock()
	app.TerminalShell = cfg.Terminal.ShellValue()
	app.SettingsDraft.TerminalShell = cfg.Terminal.ShellValue()
	app.mu.Unlock()

	if value == "" {
		app.toast(feedback.ToastSuccess, locales.SettingsTerminalAutoTitle(),
			locales.SettingsTerminalAutoDescription())
		return
	}
	app.toast(feedback.ToastSuccess, locales.SettingsTerminalSetTitle(),
		locales.SettingsTerminalSetDescription())
}
