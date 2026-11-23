package ui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"zcode-go/internal/core/hooks"
)

// renderSettingsHooks 渲染「设置 → 钩子 (Hooks)」可视化管理面板
func (app *ChatApp) renderSettingsHooks(c *ui.Context, tk *theme.Tokens) {
	d := &app.SettingsDraft
	if d.HooksConfig.Hooks == nil {
		d.HooksConfig.Hooks = make(map[string][]hooks.HookDefinition)
	}

	app.settingsScrollBody(c, func() {
		// 1. 页面标题与简述
		settingsPageIntro(c, "工具执行钩子 (Hooks)",
			"在工具执行前后或会话生命周期事件触发时执行外部脚本或命令，实现安全审计、参数改写或上下文注入。")

		// 2. 顶部快捷操作栏：搜索 + 事件类型筛选 + 新增钩子
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
			// 搜索框
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				field.Input(c, &d.HooksManager.SearchQuery, field.InputProps{
					Placeholder: "搜索钩子命令、匹配规则或事件...",
					Size:        formFieldSize,
				})
			})

			// 添加钩子按钮
			addBtn := ui.ButtonBase(c).Height(32).Padding(0, 12).Radius(tk.BorderRadius).
				Background(tk.Primary).AlignItems(ui.Center).Justify(ui.Center).
				Cursor(ui.CursorPointer).Label("Add Hook")
			addBtn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					display.Icon(c, lucide.Plus(), display.IconProps{Size: 14}).TextColor(tk.PrimaryForeground)
					display.Text(c, "添加钩子", display.TextProps{
						FontSize: FontBody, Strong: true,
					}).TextColor(tk.PrimaryForeground)
				})
			})
			if addBtn.Clicked() {
				d.HooksManager.EditModalOpen = true
				d.HooksManager.IsNew = true
				d.HooksManager.EditingID = ""
				d.HooksManager.DraftEvent = hooks.EventPreToolUse
				d.HooksManager.DraftMatcher = "*"
				d.HooksManager.DraftCommand = ""
				d.HooksManager.DraftTimeout = 10
				d.HooksManager.DraftDisabled = false
				d.HooksManager.FormError = ""
			}

			// 快速预设按钮
			presetBtn := ui.ButtonBase(c).Height(32).Padding(0, 12).Radius(tk.BorderRadius).
				Background(tk.FillTertiary).Border(1, tk.BorderSecondary).
				AlignItems(ui.Center).Justify(ui.Center).Cursor(ui.CursorPointer).Label("Quick Preset")
			if presetBtn.Hovered() {
				presetBtn.Background(tk.FillSecondary)
			}
			presetBtn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					display.Icon(c, lucide.Sparkles(), display.IconProps{Size: 14}).TextColor(tk.Text)
					display.Text(c, "常用预设", display.TextProps{FontSize: FontBody})
				})
			})
			if presetBtn.Clicked() {
				// 自动注入一个经典 PreToolUse 审计钩子
				newHook := hooks.HookDefinition{
					ID:         fmt.Sprintf("hook_%d", time.Now().UnixNano()),
					Event:      hooks.EventPreToolUse,
					Matcher:    "bash|write",
					Command:    "echo '{\"decision\":\"continue\"}'",
					TimeoutSec: 10,
					Disabled:   false,
				}
				d.HooksConfig.Hooks[hooks.EventPreToolUse] = append(d.HooksConfig.Hooks[hooks.EventPreToolUse], newHook)
				_ = hooks.SaveHooks(&d.HooksConfig)
				if app.HooksRunner != nil {
					app.HooksRunner.UpdateConfig(&d.HooksConfig)
				}
				app.toast(feedback.ToastSuccess, "已添加预设钩子", "已添加 PreToolUse 示例钩子")
			}
		})

		// 3. 事件类型选项卡筛选 (All, PreToolUse, PostToolUse...)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			allEvents := append([]string{""}, hooks.AllEvents...)
			for _, ev := range allEvents {
				label := "全部事件"
				if ev != "" {
					label = ev
				}
				isSelected := d.HooksManager.SelectedEvent == ev

				pill := ui.ButtonBase(c).Height(26).Padding(0, 10).Radius(tk.BorderRadiusSM).
					AlignItems(ui.Center).Justify(ui.Center).Cursor(ui.CursorPointer).Label(label)
				if isSelected {
					pill.Background(tk.Primary).TextColor(tk.PrimaryForeground)
				} else {
					pill.Background(tk.FillTertiary).TextColor(tk.TextSecondary)
					if pill.Hovered() {
						pill.Background(tk.FillSecondary)
					}
				}
				pill.Children(func() {
					display.Text(c, label, display.TextProps{FontSize: FontSmall, Strong: isSelected})
				})
				if pill.Clicked() {
					d.HooksManager.SelectedEvent = ev
				}
			}
		})

		// 4. 汇总并过滤当前所有 Hooks
		type hookItem struct {
			Event string
			Index int
			Def   hooks.HookDefinition
		}
		var list []hookItem
		query := strings.ToLower(strings.TrimSpace(d.HooksManager.SearchQuery))
		filterEv := d.HooksManager.SelectedEvent

		for ev, defs := range d.HooksConfig.Hooks {
			if filterEv != "" && ev != filterEv {
				continue
			}
			for idx, def := range defs {
				if query != "" {
					matchContent := strings.ToLower(ev + " " + def.Matcher + " " + def.Command)
					if !strings.Contains(matchContent, query) {
						continue
					}
				}
				list = append(list, hookItem{Event: ev, Index: idx, Def: def})
			}
		}

		sort.Slice(list, func(i, j int) bool {
			if list[i].Event != list[j].Event {
				return list[i].Event < list[j].Event
			}
			return list[i].Def.ID < list[j].Def.ID
		})

		settingsCardGroup(c, tk, fmt.Sprintf("已配置钩子 (%d)", len(list)),
			"符合条件的事件发生时，Runner 将按序执行命令。修改将即时保存并生效。", func() {
				if len(list) == 0 {
					ui.Row(c).FillWidth().MinHeight(80).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						display.Text(c, "暂无匹配的钩子规则（点击上方「添加钩子」或「常用预设」创建）", display.TextProps{
							Type: display.TextSecondary, FontSize: FontSmall,
						})
					})
					return
				}

				for i, item := range list {
					if i > 0 {
						settingsCardDivider(c, tk)
					}
					curItem := item
					def := curItem.Def

					ui.Row(c).FillWidth().Padding(settingsRowPaddingX, settingsRowPaddingY).
						AlignItems(ui.Center).Gap(12).Children(func() {
						// 图标徽标
						ui.Row(c).Size(36, 36).Radius(tk.BorderRadius).Background(tk.FillTertiary).
							AlignItems(ui.Center).Justify(ui.Center).Children(func() {
							display.Icon(c, lucide.Zap(), display.IconProps{Size: display.IconSmall}).
								TextColor(tk.TextSecondary)
						})

						// 信息列
						ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
								// 事件类型标签
								display.Text(c, curItem.Event, display.TextProps{
									FontSize: FontBody, Strong: true,
								})

								// 匹配工具标签
								matcherLabel := def.Matcher
								if matcherLabel == "" || matcherLabel == "*" {
									matcherLabel = "所有工具 (*)"
								}
								ui.Row(c).Padding(2, 6).Radius(tk.BorderRadiusSM).Background(tk.FillSecondary).Children(func() {
									display.Text(c, matcherLabel, display.TextProps{
										FontSize: FontSmall, Type: display.TextSecondary,
									})
								})

								// 启用/停用状态徽标
								if def.Disabled {
									ui.Row(c).Padding(2, 6).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).Children(func() {
										display.Text(c, "已停用", display.TextProps{
											FontSize: FontSmall, Type: display.TextSecondary,
										})
									})
								} else {
									ui.Row(c).Padding(2, 6).Radius(tk.BorderRadiusSM).Background(tk.SuccessFill).Children(func() {
										display.Text(c, "已启用", display.TextProps{
											FontSize: FontSmall, Type: display.TextSuccess,
										})
									})
								}
							})

							// 命令行代码块展示
							ui.Row(c).FillWidth().Padding(4, 8).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).Children(func() {
								display.Text(c, def.Command, display.TextProps{
									FontSize: FontSmall, Code: true,
								}).TextColor(tk.TextSecondary)
							})
						})

						// 右侧操作按钮组：启停开关 + 编辑 + 删除
						ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
							// 启停开关
							enabledVal := !def.Disabled
							prevEnabled := enabledVal
							choice.Switch(c, &enabledVal, choice.SwitchProps{Size: theme.Small})
							if enabledVal != prevEnabled {
								d.HooksConfig.Hooks[curItem.Event][curItem.Index].Disabled = !enabledVal
								_ = hooks.SaveHooks(&d.HooksConfig)
								if app.HooksRunner != nil {
									app.HooksRunner.UpdateConfig(&d.HooksConfig)
								}
							}

							// 编辑按钮
							editBtn := action.ActionIcon(c, lucide.Pencil(), action.ActionIconProps{
								Size:  theme.Small,
								Title: "编辑钩子配置",
							})
							if editBtn.Clicked() {
								d.HooksManager.EditModalOpen = true
								d.HooksManager.IsNew = false
								d.HooksManager.EditingID = def.ID
								d.HooksManager.DraftEvent = curItem.Event
								d.HooksManager.DraftMatcher = def.Matcher
								d.HooksManager.DraftCommand = def.Command
								d.HooksManager.DraftTimeout = def.TimeoutSec
								if d.HooksManager.DraftTimeout <= 0 {
									d.HooksManager.DraftTimeout = 10
								}
								d.HooksManager.DraftDisabled = def.Disabled
								d.HooksManager.FormError = ""
							}

							// 删除按钮
							delBtn := action.ActionIcon(c, lucide.Trash2(), action.ActionIconProps{
								Size:   theme.Small,
								Title:  "删除钩子",
								Danger: true,
							})
							if delBtn.Clicked() {
								d.HooksManager.DeleteConfirm = def.ID
							}
						})
					})
				}
			})
	})

	// 5. 编辑/新建弹窗
	if d.HooksManager.EditModalOpen {
		app.renderHookEditModal(c, tk)
	}

	// 6. 删除确认弹窗
	if d.HooksManager.DeleteConfirm != "" {
		app.renderHookDeleteConfirm(c, tk)
	}
}

// renderHookEditModal 渲染 Hook 新增/编辑弹窗
func (app *ChatApp) renderHookEditModal(c *ui.Context, tk *theme.Tokens) {
	d := &app.SettingsDraft
	m := &d.HooksManager

	appModal(c, &m.EditModalOpen, 500, func() {
		ui.Column(c).FillWidth().Gap(14).Children(func() {
			title := "添加新钩子"
			if !m.IsNew {
				title = "编辑钩子"
			}
			display.Text(c, title, display.TextProps{FontSize: FontTitle, Strong: true})

			if m.FormError != "" {
				feedback.Alert(c, "无法保存钩子", feedback.AlertProps{
					Type:        feedback.Error,
					Variant:     feedback.Soft,
					Description: m.FormError,
					Selectable:  true,
				})
			}

			// 1. 事件类型单选组
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				display.Text(c, "触发事件 (Event)", display.TextProps{FontSize: FontSmall, Strong: true})
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					for _, ev := range hooks.AllEvents {
						isCur := m.DraftEvent == ev
						btn := ui.ButtonBase(c).Height(26).Padding(0, 8).Radius(tk.BorderRadiusSM).
							AlignItems(ui.Center).Justify(ui.Center).Cursor(ui.CursorPointer).Label("Event " + ev)
						if isCur {
							btn.Background(tk.Primary).TextColor(tk.PrimaryForeground)
						} else {
							btn.Background(tk.FillTertiary).TextColor(tk.TextSecondary)
						}
						btn.Children(func() {
							display.Text(c, ev, display.TextProps{FontSize: FontSmall, Strong: isCur})
						})
						if btn.Clicked() {
							m.DraftEvent = ev
						}
					}
				})
			})

			// 2. 工具匹配模式 Matcher
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				display.Text(c, "工具匹配规则 (Matcher，支持正则或 | 分隔，* 表示所有工具)", display.TextProps{FontSize: FontSmall, Strong: true})
				field.Input(c, &m.DraftMatcher, field.InputProps{
					Placeholder: "例如: bash|write 或 *",
					Size:        formFieldSize,
				})
			})

			// 3. 执行命令 Command
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				display.Text(c, "执行脚本或命令 (Command)", display.TextProps{FontSize: FontSmall, Strong: true})
				field.Input(c, &m.DraftCommand, field.InputProps{
					Placeholder: "例如: python3 /path/to/verify.py 或 /scripts/audit.sh",
					Size:        formFieldSize,
				})
			})

			// 4. 超时设置与启用开关
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					display.Text(c, "启用该钩子", display.TextProps{FontSize: FontBody})
					enabled := !m.DraftDisabled
					choice.Switch(c, &enabled, choice.SwitchProps{Size: theme.Small})
					m.DraftDisabled = !enabled
				})
			})

			layout.Divider(c, layout.DividerProps{})

			// 底部按钮栏
			ui.Row(c).FillWidth().Justify(ui.End).Gap(10).Children(func() {
				if action.Button(c, "取消", action.ButtonProps{
					Variant: action.Default, Size: theme.Middle,
				}).Clicked() {
					m.EditModalOpen = false
				}

				if action.Button(c, "保存钩子", action.ButtonProps{
					Variant: action.Primary, Size: theme.Middle,
				}).Clicked() {
					cmd := strings.TrimSpace(m.DraftCommand)
					if cmd == "" {
						m.FormError = "命令内容不能为空"
						return
					}
					ev := m.DraftEvent
					if ev == "" {
						ev = hooks.EventPreToolUse
					}
					matcher := strings.TrimSpace(m.DraftMatcher)
					if matcher == "" {
						matcher = "*"
					}
					timeout := m.DraftTimeout
					if timeout <= 0 {
						timeout = 10
					}

					if m.IsNew {
						newID := fmt.Sprintf("hook_%d", time.Now().UnixNano())
						h := hooks.HookDefinition{
							ID:         newID,
							Event:      ev,
							Matcher:    matcher,
							Command:    cmd,
							TimeoutSec: timeout,
							Disabled:   m.DraftDisabled,
						}
						d.HooksConfig.Hooks[ev] = append(d.HooksConfig.Hooks[ev], h)
					} else {
						// 编辑已有：先从旧事件列表中移除或就地更新
						found := false
						for oldEv, defs := range d.HooksConfig.Hooks {
							for idx, item := range defs {
								if item.ID == m.EditingID {
									if oldEv == ev {
										d.HooksConfig.Hooks[ev][idx].Matcher = matcher
										d.HooksConfig.Hooks[ev][idx].Command = cmd
										d.HooksConfig.Hooks[ev][idx].TimeoutSec = timeout
										d.HooksConfig.Hooks[ev][idx].Disabled = m.DraftDisabled
									} else {
										// 事件类型变了，先删后加
										d.HooksConfig.Hooks[oldEv] = append(defs[:idx], defs[idx+1:]...)
										d.HooksConfig.Hooks[ev] = append(d.HooksConfig.Hooks[ev], hooks.HookDefinition{
											ID:         m.EditingID,
											Event:      ev,
											Matcher:    matcher,
											Command:    cmd,
											TimeoutSec: timeout,
											Disabled:   m.DraftDisabled,
										})
									}
									found = true
									break
								}
							}
							if found {
								break
							}
						}
					}

					_ = hooks.SaveHooks(&d.HooksConfig)
					if app.HooksRunner != nil {
						app.HooksRunner.UpdateConfig(&d.HooksConfig)
					}
					m.EditModalOpen = false
					app.toast(feedback.ToastSuccess, "钩子已保存", "成功保存钩子配置")
				}
			})
		})
	})
}

// renderHookDeleteConfirm 删除钩子确认弹窗
func (app *ChatApp) renderHookDeleteConfirm(c *ui.Context, tk *theme.Tokens) {
	d := &app.SettingsDraft
	m := &d.HooksManager
	targetID := m.DeleteConfirm

	open := targetID != ""
	appConfirm(c, &open, 400, appConfirmProps{
		Title:        "确认删除钩子",
		Description:  "确定要删除此钩子规则吗？此操作将立即从配置文件中移除。",
		ConfirmLabel: "确认删除",
		Danger:       true,
		OnConfirm: func() {
			for ev, defs := range d.HooksConfig.Hooks {
				for idx, item := range defs {
					if item.ID == targetID {
						d.HooksConfig.Hooks[ev] = append(defs[:idx], defs[idx+1:]...)
						break
					}
				}
			}
			_ = hooks.SaveHooks(&d.HooksConfig)
			if app.HooksRunner != nil {
				app.HooksRunner.UpdateConfig(&d.HooksConfig)
			}
			app.toast(feedback.ToastSuccess, "钩子已删除", "已成功移除该钩子规则")
		},
	})
	if !open {
		m.DeleteConfirm = ""
	}
}
