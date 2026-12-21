package ui

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/locales"
)

// renderSettingsShortcuts 渲染「键盘快捷键」设置分区。
// 对齐设置页统一的 Lobe 卡片层级：页面标题 > 分组卡片 > 条目行。
// 右侧采用 LobeUI 的 field.HotkeyInput 控件，提供键帽展示、键盘录制、冲突检测与一键恢复。
func (app *ChatApp) renderSettingsShortcuts(c *ui.Context, tk *theme.Tokens) {
	d := &app.SettingsDraft
	if d.Shortcuts == nil {
		d.Shortcuts = config.NormalizeShortcuts(app.Shortcuts)
	}

	commands := config.DefaultShortcutCommands()
	query := strings.TrimSpace(strings.ToLower(d.ShortcutQuery))

	categories := []struct {
		cat  config.ShortcutCategory
		desc string
	}{
		{
			cat:  config.ShortcutCategoryNavigation,
			desc: locales.SettingsShortcutsCategoryNavigationDescription(),
		},
		{
			cat:  config.ShortcutCategoryPanel,
			desc: locales.SettingsShortcutsCategoryPanelDescription(),
		},
		{
			cat:  config.ShortcutCategoryComposer,
			desc: locales.SettingsShortcutsCategoryComposerDescription(),
		},
	}

	app.settingsScrollBody(c, func() {
		ui.Column(c).FillWidth().Gap(16).Children(func() {
			settingsPageIntro(c, locales.SettingsShortcutsPageTitle(),
				locales.SettingsShortcutsPageIntro())

			// 顶部搜索过滤与恢复全部默认工具栏
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
					field.Input(c, &d.ShortcutQuery, field.InputProps{
						Variant:     field.InputFilled,
						Size:        formFieldSize,
						Placeholder: locales.SettingsShortcutsSearchPlaceholder(),
						Prefix:      lucide.Search(),
					}).Label(locales.SettingsShortcutsSearchLabel())
				})

				if action.Button(c, locales.SettingsShortcutsResetAll(), action.ButtonProps{
					Variant: action.Default,
					Size:    formFieldSize,
				}).Clicked() {
					app.ResetAllShortcuts()
					d.Shortcuts = config.DefaultShortcuts()
				}
			})

			totalVisible := 0

			// 按分类分组渲染
			for _, catMeta := range categories {
				// 筛选属于当前分类且命中搜索的命令
				var visibleCmds []config.ShortcutCommand
				for _, cmd := range commands {
					if cmd.Category != catMeta.cat {
						continue
					}
					currentBinding := d.Shortcuts[cmd.ID]
					if query != "" {
						matchTitle := strings.Contains(strings.ToLower(cmd.Title), query)
						matchDesc := strings.Contains(strings.ToLower(cmd.Description), query)
						matchID := strings.Contains(strings.ToLower(cmd.ID), query)
						matchKey := strings.Contains(strings.ToLower(currentBinding), query)
						if !matchTitle && !matchDesc && !matchID && !matchKey {
							continue
						}
					}
					visibleCmds = append(visibleCmds, cmd)
				}

				if len(visibleCmds) == 0 {
					continue
				}

				totalVisible += len(visibleCmds)

				settingsCardGroup(c, tk, string(catMeta.cat), catMeta.desc, func() {
					for idx, cmd := range visibleCmds {
						if idx > 0 {
							settingsCardDivider(c, tk)
						}

						currentVal := d.Shortcuts[cmd.ID]
						beforeVal := currentVal
						conflicts := app.otherShortcutBindings(cmd.ID)

						settingsCardRow(c, cmd.Title, cmd.Description, func() {
							field.HotkeyInput(c, &currentVal, field.HotkeyInputProps{
								Placeholder: locales.SettingsShortcutsRecordPlaceholder(),
								ResetValue:  cmd.Default,
								AllowClear:  true,
								Conflicts:   conflicts,
								Variant:     field.InputOutlined,
							})
						})

						// 键位变化（按键录制或撤销清空）：即时同步草稿并持久化生效
						if currentVal != beforeVal {
							d.Shortcuts[cmd.ID] = currentVal
							app.SaveShortcuts(d.Shortcuts)
						}
					}
				})
			}

			// 搜索无结果时呈现空态
			if totalVisible == 0 {
				ui.Column(c).FillWidth().Padding(40).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					display.Empty(c, display.EmptyProps{
						Description: locales.SettingsShortcutsNoMatch(d.ShortcutQuery),
					})
				})
			}
		})
	})
}
