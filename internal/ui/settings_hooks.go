package ui

import (
	"fmt"
	"sort"
	"strconv"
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
	"github.com/lobehub/lobe-mygo/pkg/nav"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/core/hooks"
	"liyp.cc/cofellow/locales"
)

type hookEventMeta struct {
	Event string
	Label string
	Desc  string
}

// hookEventsMeta 只保留事件顺序；标签与说明由 hookEventLabel / hookEventDesc
// 按当前界面语言解析——包级 var 会在 init 时把当时的语言固化下来。
var hookEventsMeta = []hookEventMeta{
	{Event: hooks.EventPreToolUse},
	{Event: hooks.EventPostToolUse},
	{Event: hooks.EventPostToolUseFailure},
	{Event: hooks.EventUserPromptSubmit},
	{Event: hooks.EventSessionStart},
	{Event: hooks.EventStop},
}

// hookEventLabel 返回事件在界面上的短标签。
func hookEventLabel(ev string) string {
	switch ev {
	case hooks.EventPreToolUse:
		return locales.SettingsHooksEventPreToolUse()
	case hooks.EventPostToolUse:
		return locales.SettingsHooksEventPostToolUse()
	case hooks.EventPostToolUseFailure:
		return locales.SettingsHooksEventPostToolUseFailure()
	case hooks.EventUserPromptSubmit:
		return locales.SettingsHooksEventUserPromptSubmit()
	case hooks.EventSessionStart:
		return locales.SettingsHooksEventSessionStart()
	case hooks.EventStop:
		return locales.SettingsHooksEventStop()
	}
	return ev
}

// hookEventDesc 返回事件的一句话说明。
func hookEventDesc(ev string) string {
	switch ev {
	case hooks.EventPreToolUse:
		return locales.SettingsHooksEventPreToolUseDesc()
	case hooks.EventPostToolUse:
		return locales.SettingsHooksEventPostToolUseDesc()
	case hooks.EventPostToolUseFailure:
		return locales.SettingsHooksEventPostToolUseFailureDesc()
	case hooks.EventUserPromptSubmit:
		return locales.SettingsHooksEventUserPromptSubmitDesc()
	case hooks.EventSessionStart:
		return locales.SettingsHooksEventSessionStartDesc()
	case hooks.EventStop:
		return locales.SettingsHooksEventStopDesc()
	}
	return ""
}

func hookEventInfo(ev string) hookEventMeta {
	return hookEventMeta{Event: ev, Label: hookEventLabel(ev), Desc: hookEventDesc(ev)}
}

type hookPreset struct {
	Title      string
	Desc       string
	Event      string
	Matcher    string
	Command    string
	TimeoutSec int
}

func builtinHookPresets() []hookPreset {
	return []hookPreset{
		{
			Title:      locales.SettingsHooksPresetDangerousCommand(),
			Desc:       locales.SettingsHooksPresetDangerousCommandDesc(),
			Event:      hooks.EventPreToolUse,
			Matcher:    "bash",
			Command:    `python3 -c 'import sys,json; p=json.load(sys.stdin); bad=("rm -rf","git push --force"); print(json.dumps({"decision":"deny","reason":"命中高危命令拦截规则"} if any(k in p.get("toolInput","") for k in bad) else {"decision":"continue"}))'`,
			TimeoutSec: 5,
		},
		{
			Title:      locales.SettingsHooksPresetAuditLog(),
			Desc:       locales.SettingsHooksPresetAuditLogDesc(),
			Event:      hooks.EventPostToolUse,
			Matcher:    "*",
			Command:    `sh -c 'echo "$(date "+%Y-%m-%d %H:%M:%S") [$ZCODE_EVENT] $ZCODE_TOOL_NAME" >> ~/.cofellow/hook-audit.log'`,
			TimeoutSec: 5,
		},
		{
			Title:      locales.SettingsHooksPresetMinimalAllow(),
			Desc:       locales.SettingsHooksPresetMinimalAllowDesc(),
			Event:      hooks.EventPreToolUse,
			Matcher:    "bash|write",
			Command:    `echo '{"decision":"continue"}'`,
			TimeoutSec: 10,
		},
	}
}

func hookEventShortHint(ev string) string {
	return hookEventInfo(ev).Label
}

func openNewHookModal(m *HooksManagerState) {
	m.PresetMenuOpen = false
	m.EditModalOpen = true
	m.IsNew = true
	m.EditingID = ""
	m.DraftEvent = hooks.EventPreToolUse
	m.DraftMatcher = "*"
	m.DraftCommand = ""
	m.DraftTimeout = 10
	m.DraftTimeoutIn = "10"
	m.DraftDisabled = false
	m.FormError = ""
}

// renderSettingsHooks 渲染「设置 → 钩子 (Hooks)」可视化管理面板
func (app *ChatApp) renderSettingsHooks(c *ui.Context, tk *theme.Tokens) {
	d := &app.SettingsDraft
	if d.HooksConfig.Hooks == nil {
		d.HooksConfig.Hooks = make(map[string][]hooks.HookDefinition)
	}
	m := &d.HooksManager

	app.settingsScrollBody(c, func() {
		// 1. 页面标题与简述
		settingsPageIntro(c, locales.SettingsHooksTitle(),
			locales.SettingsHooksIntro())

		// 2. 顶部工具栏：搜索框 + 常用预设 + 添加钩子（遵循 次按钮 → 主按钮 的 LobeUI 排列）
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				field.Input(c, &m.SearchQuery, field.InputProps{
					Variant:     field.InputFilled,
					Placeholder: locales.SettingsHooksSearchPlaceholder(),
					Prefix:      lucide.Search(),
					Size:        formFieldSize,
				})
			})

			presetBtn := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
				Variant: action.Default,
				Size:    theme.Middle,
			}).Label(locales.SettingsHooksPresets())
			presetBtn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					display.Icon(c, lucide.Sparkles(), display.IconProps{Size: 14}).TextColor(tk.TextSecondary)
					display.Text(c, locales.SettingsHooksPresets(), display.TextProps{FontSize: FontBody})
					chevron := display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: 12}).TextColor(tk.TextTertiary)
					if m.PresetMenuOpen {
						chevron.Rotate(180)
					}
				})
			})
			if presetBtn.Clicked() {
				m.PresetMenuOpen = !m.PresetMenuOpen
			}

			addBtn := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
				Variant: action.Primary,
				Size:    theme.Middle,
			}).Label(locales.SettingsHooksAdd())
			addBtn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					display.Icon(c, lucide.Plus(), display.IconProps{Size: 14}).TextColor(tk.PrimaryForeground)
					display.Text(c, locales.SettingsHooksAdd(), display.TextProps{
						FontSize: FontBody, Strong: true,
					}).TextColor(tk.PrimaryForeground)
				})
			})
			if addBtn.Clicked() {
				openNewHookModal(m)
			}
		})

		// 常用预设展开面板（点击「常用预设」后展开，预览并一键导入）
		if m.PresetMenuOpen {
			settingsPanel(c, tk, func() {
				ui.Column(c).FillWidth().Padding(14, 16).Gap(10).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
						display.Text(c, locales.SettingsHooksPresetPick(), display.TextProps{FontSize: FontSmall, Strong: true})
						if action.ActionIcon(c, lucide.X(), action.ActionIconProps{
							Size: theme.Small, Title: locales.SettingsHooksPresetCollapse(),
						}).Clicked() {
							m.PresetMenuOpen = false
						}
					})
					for i, p := range builtinHookPresets() {
						if i > 0 {
							settingsCardDivider(c, tk)
						}
						preset := p
						ui.Row(c).FillWidth().Padding(4, 0).AlignItems(ui.Center).Gap(12).Children(func() {
							ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
								ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
									display.Text(c, preset.Title, display.TextProps{FontSize: FontBody, Strong: true})
									display.Tag(c, preset.Event, display.TagProps{Size: theme.Small, Color: display.TagBlue})
									display.Tag(c, preset.Matcher, display.TagProps{Size: theme.Small, Color: display.TagGray})
								})
								display.Text(c, preset.Desc, display.TextProps{
									FontSize: FontSmall, Type: display.TextSecondary, Rows: 2,
								})
							})
							if action.Button(c, locales.SettingsHooksAddPreset(), action.ButtonProps{
								Variant: action.Filled, Size: theme.Small,
							}).Clicked() {
								newHook := hooks.HookDefinition{
									ID:         fmt.Sprintf("hook_%d", time.Now().UnixNano()),
									Event:      preset.Event,
									Matcher:    preset.Matcher,
									Command:    preset.Command,
									TimeoutSec: preset.TimeoutSec,
									Disabled:   false,
								}
								d.HooksConfig.Hooks[preset.Event] = append(d.HooksConfig.Hooks[preset.Event], newHook)
								_ = hooks.SaveHooks(&d.HooksConfig)
								app.hooksChanged()
								m.PresetMenuOpen = false
								app.toast(feedback.ToastSuccess, locales.SettingsHooksPresetAdded(), preset.Title)
							}
						})
					}
				})
			})
		}

		// 3. 事件类型切换（复用与自动化页面一致的 nav.Tabs TabsSquare 组件）
		totalHooks := 0
		for _, defs := range d.HooksConfig.Hooks {
			totalHooks += len(defs)
		}
		tabItems := make([]nav.TabItem, 0, len(hookEventsMeta)+1)
		allLabel := locales.SettingsHooksAllEvents()
		if totalHooks > 0 {
			allLabel = locales.SettingsHooksAllEventsCount(totalHooks)
		}
		tabItems = append(tabItems, nav.TabItem{Label: allLabel})
		selectedTab := 0
		for i, meta := range hookEventsMeta {
			count := len(d.HooksConfig.Hooks[meta.Event])
			lbl := hookEventLabel(meta.Event)
			if count > 0 {
				lbl = locales.SettingsHooksEventCount(lbl, count)
			}
			tabItems = append(tabItems, nav.TabItem{Label: lbl})
			if m.SelectedEvent == meta.Event {
				selectedTab = i + 1
			}
		}
		beforeTab := selectedTab
		nav.Tabs(c, &selectedTab, nav.TabsProps{
			Items:   tabItems,
			Variant: nav.TabsSquare,
			Size:    theme.Middle,
		}, nil)
		if selectedTab != beforeTab {
			if selectedTab == 0 {
				m.SelectedEvent = ""
			} else if selectedTab-1 < len(hookEventsMeta) {
				m.SelectedEvent = hookEventsMeta[selectedTab-1].Event
			}
		}
		if m.SelectedEvent != "" {
			info := hookEventInfo(m.SelectedEvent)
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				display.Tag(c, info.Event, display.TagProps{Size: theme.Small, Color: display.TagBlue})
				display.Text(c, info.Desc, display.TextProps{
					FontSize: FontSmall, Type: display.TextSecondary, Rows: 1,
				})
			})
		}

		// 4. 汇总并过滤当前所有 Hooks
		type hookItem struct {
			Event string
			Index int
			Def   hooks.HookDefinition
		}
		var list []hookItem
		query := strings.ToLower(strings.TrimSpace(m.SearchQuery))
		filterEv := m.SelectedEvent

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

		settingsCardGroup(c, tk, locales.SettingsHooksConfiguredCount(len(list)),
			locales.SettingsHooksConfiguredDesc(), func() {
				if len(list) == 0 {
					ui.Column(c).FillWidth().Padding(24, 16).AlignItems(ui.Center).Children(func() {
						display.Empty(c, display.EmptyProps{
							Icon:        lucide.Anchor(),
							Title:       locales.SettingsHooksEmpty(),
							Description: locales.SettingsHooksEmptyDesc(),
							Action: func() {
								if action.Button(c, locales.SettingsHooksAddFirst(), action.ButtonProps{
									Variant: action.Default, Size: theme.Middle,
								}).Clicked() {
									openNewHookModal(m)
								}
							},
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

					ui.Row(c).FillWidth().Padding(settingsRowPaddingY, settingsRowPaddingX).
						AlignItems(ui.Center).Gap(12).Children(func() {
						// 图标徽标
						ui.Row(c).Size(36, 36).Shrink(0).Radius(tk.BorderRadiusLG).
							Background(tk.FillTertiary).Border(1, tk.BorderSecondary).
							AlignItems(ui.Center).Justify(ui.Center).Children(func() {
							display.Icon(c, lucide.Zap(), display.IconProps{Size: display.IconSmall}).
								TextColor(tk.TextSecondary)
						})

						// 信息列
						ui.Column(c).Grow(1).MinWidth(0).Gap(6).Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
								display.Text(c, curItem.Event, display.TextProps{
									FontSize: FontBody, Strong: true,
								})
								display.Tag(c, hookEventShortHint(curItem.Event), display.TagProps{
									Size: theme.Small, Color: display.TagGray,
								})

								matcherLabel := def.Matcher
								if matcherLabel == "" || matcherLabel == "*" {
									matcherLabel = locales.SettingsHooksAllTools()
								}
								display.Tag(c, matcherLabel, display.TagProps{
									Size: theme.Small, Color: display.TagBlue,
								})

								if def.Disabled {
									display.Tag(c, locales.SettingsHooksDisabled(), display.TagProps{Size: theme.Small, Color: display.TagGray})
								} else {
									display.Tag(c, locales.SettingsHooksEnabled(), display.TagProps{Size: theme.Small, Color: display.TagSuccess})
								}

								timeoutSec := def.TimeoutSec
								if timeoutSec <= 0 {
									timeoutSec = 10
								}
								display.Text(c, locales.SettingsHooksTimeout(timeoutSec), display.TextProps{
									FontSize: FontCaption, Type: display.TextSecondary,
								})
							})

							// 命令行代码块展示
							ui.Row(c).FillWidth().Padding(6, 10).Radius(tk.BorderRadiusSM).
								Background(tk.FillTertiary).Border(1, tk.BorderSecondary).Children(func() {
								display.Text(c, def.Command, display.TextProps{
									FontSize: FontSmall, Code: true, Rows: 2,
								}).TextColor(tk.TextSecondary)
							})
						})

						// 右侧操作按钮组：启停开关 + 编辑 + 删除
						ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(6).Children(func() {
							enabledVal := !def.Disabled
							prevEnabled := enabledVal
							choice.Switch(c, &enabledVal, choice.SwitchProps{Size: theme.Small})
							if enabledVal != prevEnabled {
								d.HooksConfig.Hooks[curItem.Event][curItem.Index].Disabled = !enabledVal
								_ = hooks.SaveHooks(&d.HooksConfig)
								app.hooksChanged()
							}

							editBtn := action.ActionIcon(c, lucide.Pencil(), action.ActionIconProps{
								Size:  theme.Small,
								Title: locales.SettingsHooksEdit(),
							})
							if editBtn.Clicked() {
								m.EditModalOpen = true
								m.IsNew = false
								m.EditingID = def.ID
								m.DraftEvent = curItem.Event
								m.DraftMatcher = def.Matcher
								m.DraftCommand = def.Command
								m.DraftTimeout = def.TimeoutSec
								if m.DraftTimeout <= 0 {
									m.DraftTimeout = 10
								}
								m.DraftTimeoutIn = strconv.Itoa(m.DraftTimeout)
								m.DraftDisabled = def.Disabled
								m.FormError = ""
							}

							delBtn := action.ActionIcon(c, lucide.Trash2(), action.ActionIconProps{
								Size:   theme.Small,
								Title:  locales.SettingsHooksDelete(),
								Danger: true,
							})
							if delBtn.Clicked() {
								m.DeleteConfirm = def.ID
							}
						})
					})
				}
			})
	})

	// 5. 编辑/新建弹窗
	if m.EditModalOpen {
		app.renderHookEditModal(c, tk)
	}

	// 6. 删除确认弹窗
	if m.DeleteConfirm != "" {
		app.renderHookDeleteConfirm(c, tk)
	}
}

// renderHookEditModal 渲染 Hook 新增/编辑弹窗
func (app *ChatApp) renderHookEditModal(c *ui.Context, tk *theme.Tokens) {
	d := &app.SettingsDraft
	m := &d.HooksManager
	if strings.TrimSpace(m.DraftTimeoutIn) == "" {
		if m.DraftTimeout <= 0 {
			m.DraftTimeout = 10
		}
		m.DraftTimeoutIn = strconv.Itoa(m.DraftTimeout)
	}

	appModal(c, &m.EditModalOpen, 540, func() {
		ui.Column(c).FillWidth().Gap(14).Children(func() {
			title := locales.SettingsHooksNewTitle()
			if !m.IsNew {
				title = locales.SettingsHooksEditTitle()
			}
			display.Text(c, title, display.TextProps{FontSize: FontTitle, Strong: true})

			if m.FormError != "" {
				feedback.Alert(c, locales.SettingsHooksSaveFailed(), feedback.AlertProps{
					Type:        feedback.Error,
					Variant:     feedback.Soft,
					Description: m.FormError,
					Selectable:  true,
				})
			}

			// 1. 事件类型切换（与自动化定时/闲时同款 TabsSquare 组件）
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				display.Text(c, locales.SettingsHooksEventLabel(), display.TextProps{FontSize: FontSmall, Strong: true})
				evItems := make([]nav.TabItem, 0, len(hookEventsMeta))
				selectedEv := 0
				for i, meta := range hookEventsMeta {
					evItems = append(evItems, nav.TabItem{Label: hookEventLabel(meta.Event)})
					if m.DraftEvent == meta.Event {
						selectedEv = i
					}
				}
				beforeEv := selectedEv
				nav.Tabs(c, &selectedEv, nav.TabsProps{
					Items:   evItems,
					Variant: nav.TabsSquare,
					Size:    theme.Small,
				}, nil)
				if selectedEv != beforeEv && selectedEv >= 0 && selectedEv < len(hookEventsMeta) {
					m.DraftEvent = hookEventsMeta[selectedEv].Event
				}
				info := hookEventInfo(m.DraftEvent)
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					display.Tag(c, info.Event, display.TagProps{Size: theme.Small, Color: display.TagBlue})
					display.Text(c, info.Desc, display.TextProps{
						FontSize: FontCaption, Type: display.TextSecondary, Rows: 2,
					})
				})
			})

			// 2. 工具匹配模式 Matcher + 超时时间
			ui.Row(c).FillWidth().Gap(10).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(6).Children(func() {
					display.Text(c, locales.SettingsHooksMatcherLabel(), display.TextProps{FontSize: FontSmall, Strong: true})
					field.Input(c, &m.DraftMatcher, field.InputProps{
						Placeholder: locales.SettingsHooksMatcherPlaceholder(),
						Size:        formFieldSize,
					})
				})
				ui.Column(c).Width(110).Shrink(0).Gap(6).Children(func() {
					display.Text(c, locales.SettingsHooksTimeoutLabel(), display.TextProps{FontSize: FontSmall, Strong: true})
					field.Input(c, &m.DraftTimeoutIn, field.InputProps{
						Placeholder: "10",
						Size:        formFieldSize,
					})
				})
			})

			// 3. 执行命令 Command（多行输入，方便阅读完整脚本）
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				display.Text(c, locales.SettingsHooksCommandLabel(), display.TextProps{FontSize: FontSmall, Strong: true})
				field.TextArea(c, &m.DraftCommand, field.TextAreaProps{
					Variant:     field.InputOutlined,
					Placeholder: locales.SettingsHooksCommandPlaceholder(),
					MinRows:     3,
					MaxRows:     6,
				})
				display.Text(c, locales.SettingsHooksCommandHint(`{"decision":"allow|deny|continue","reason":"..."}`),
					display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
			})

			// 4. 启用开关
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				display.Text(c, locales.SettingsHooksEnable(), display.TextProps{FontSize: FontBody})
				enabled := !m.DraftDisabled
				choice.Switch(c, &enabled, choice.SwitchProps{Size: theme.Small})
				m.DraftDisabled = !enabled
			})

			layout.Divider(c, layout.DividerProps{})

			// 底部按钮栏
			ui.Row(c).FillWidth().Justify(ui.End).Gap(10).Children(func() {
				if action.Button(c, locales.SettingsHooksCancel(), action.ButtonProps{
					Variant: action.Default, Size: theme.Middle,
				}).Clicked() {
					m.EditModalOpen = false
				}

				if action.Button(c, locales.SettingsHooksSave(), action.ButtonProps{
					Variant: action.Primary, Size: theme.Middle,
				}).Clicked() {
					cmd := strings.TrimSpace(m.DraftCommand)
					if cmd == "" {
						m.FormError = locales.SettingsHooksCommandRequired()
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
					if parsed, err := strconv.Atoi(strings.TrimSpace(m.DraftTimeoutIn)); err == nil && parsed > 0 {
						timeout = parsed
					}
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
					app.hooksChanged()
					m.EditModalOpen = false
					app.toast(feedback.ToastSuccess, locales.SettingsHooksSaved(), locales.SettingsHooksSavedDesc())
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
		Title:        locales.SettingsHooksDeleteTitle(),
		Description:  locales.SettingsHooksDeleteDesc(),
		ConfirmLabel: locales.SettingsHooksConfirmDelete(),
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
			app.hooksChanged()
			app.toast(feedback.ToastSuccess, locales.SettingsHooksDeleted(), locales.SettingsHooksDeletedDesc())
		},
	})
	if !open {
		m.DeleteConfirm = ""
	}
}

// hooksChanged 把设置页刚保存的用户级 hooks 同步给运行时。
//
// 运行时按项目持有多个执行器（插件 hooks 带项目级启停）；只更新全局那份
// 会让各会话继续使用旧配置，或在保存用户 hooks 后丢掉插件 hooks。
func (app *ChatApp) hooksChanged() {
	if app.HooksRunner != nil {
		app.HooksRunner.UpdateConfig(&app.SettingsDraft.HooksConfig)
	}
	if app.OnHooksChanged != nil {
		app.OnHooksChanged()
	}
}
