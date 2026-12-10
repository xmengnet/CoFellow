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
)

type hookEventMeta struct {
	Event string
	Label string
	Desc  string
}

var hookEventsMeta = []hookEventMeta{
	{Event: hooks.EventPreToolUse, Label: "工具前", Desc: "在工具执行前触发，可返回 deny 拦截或 updatedInput 改写参数"},
	{Event: hooks.EventPostToolUse, Label: "工具后", Desc: "在工具执行成功后触发，可追加 additionalContext 或记录审计日志"},
	{Event: hooks.EventPostToolUseFailure, Label: "失败后", Desc: "在工具执行失败后触发，可补充诊断上下文或告警"},
	{Event: hooks.EventUserPromptSubmit, Label: "提交前", Desc: "在用户发送提示词前触发，可返回 deny 阻断或注入上下文"},
	{Event: hooks.EventSessionStart, Label: "会话开始", Desc: "在会话首轮开始时触发一次，可用于环境检查或上下文注入"},
	{Event: hooks.EventStop, Label: "轮次结束", Desc: "在每轮执行结束或中断时触发，携带 stopReason"},
}

func hookEventInfo(ev string) hookEventMeta {
	for _, m := range hookEventsMeta {
		if m.Event == ev {
			return m
		}
	}
	return hookEventMeta{Event: ev, Label: ev}
}

type hookPreset struct {
	Title      string
	Desc       string
	Event      string
	Matcher    string
	Command    string
	TimeoutSec int
}

var builtinHookPresets = []hookPreset{
	{
		Title:      "危险命令拦截",
		Desc:       "在执行 bash 前检测 rm -rf / 强推等高危命令并返回 deny 拦截。",
		Event:      hooks.EventPreToolUse,
		Matcher:    "bash",
		Command:    `python3 -c 'import sys,json; p=json.load(sys.stdin); bad=("rm -rf","git push --force"); print(json.dumps({"decision":"deny","reason":"命中高危命令拦截规则"} if any(k in p.get("toolInput","") for k in bad) else {"decision":"continue"}))'`,
		TimeoutSec: 5,
	},
	{
		Title:      "工具调用审计日志",
		Desc:       "每次工具执行成功后，将工具名称追加记录到 ~/.cofellow/hook-audit.log。",
		Event:      hooks.EventPostToolUse,
		Matcher:    "*",
		Command:    `sh -c 'echo "$(date "+%Y-%m-%d %H:%M:%S") [$ZCODE_EVENT] $ZCODE_TOOL_NAME" >> ~/.cofellow/hook-audit.log'`,
		TimeoutSec: 5,
	},
	{
		Title:      "最小放行模板",
		Desc:       "匹配 bash/write，返回标准 continue JSON，便于在此基础上修改脚本。",
		Event:      hooks.EventPreToolUse,
		Matcher:    "bash|write",
		Command:    `echo '{"decision":"continue"}'`,
		TimeoutSec: 10,
	},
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
		settingsPageIntro(c, "工具执行钩子 (Hooks)",
			"在工具执行前后或会话生命周期事件触发时执行外部脚本或命令，实现安全审计、危险拦截、参数改写或上下文注入。")

		// 2. 顶部工具栏：搜索框 + 常用预设 + 添加钩子（遵循 次按钮 → 主按钮 的 LobeUI 排列）
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				field.Input(c, &m.SearchQuery, field.InputProps{
					Variant:     field.InputFilled,
					Placeholder: "搜索钩子命令、匹配规则或事件...",
					Prefix:      lucide.Search(),
					Size:        formFieldSize,
				})
			})

			presetBtn := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
				Variant: action.Default,
				Size:    theme.Middle,
			}).Label("常用预设")
			presetBtn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					display.Icon(c, lucide.Sparkles(), display.IconProps{Size: 14}).TextColor(tk.TextSecondary)
					display.Text(c, "常用预设", display.TextProps{FontSize: FontBody})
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
			}).Label("添加钩子")
			addBtn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					display.Icon(c, lucide.Plus(), display.IconProps{Size: 14}).TextColor(tk.PrimaryForeground)
					display.Text(c, "添加钩子", display.TextProps{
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
						display.Text(c, "选择预设模板快速创建", display.TextProps{FontSize: FontSmall, Strong: true})
						if action.ActionIcon(c, lucide.X(), action.ActionIconProps{
							Size: theme.Small, Title: "收起预设",
						}).Clicked() {
							m.PresetMenuOpen = false
						}
					})
					for i, p := range builtinHookPresets {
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
							if action.Button(c, "添加", action.ButtonProps{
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
								app.toast(feedback.ToastSuccess, "已添加预设钩子", preset.Title)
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
		allLabel := "全部事件"
		if totalHooks > 0 {
			allLabel = fmt.Sprintf("全部 (%d)", totalHooks)
		}
		tabItems = append(tabItems, nav.TabItem{Label: allLabel})
		selectedTab := 0
		for i, meta := range hookEventsMeta {
			count := len(d.HooksConfig.Hooks[meta.Event])
			lbl := meta.Label
			if count > 0 {
				lbl = fmt.Sprintf("%s (%d)", meta.Label, count)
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

		settingsCardGroup(c, tk, fmt.Sprintf("已配置钩子 (%d)", len(list)),
			"符合条件的事件发生时，Runner 将按序执行命令；配置自动保存并热更新至 ~/.cofellow/hooks.json。", func() {
				if len(list) == 0 {
					ui.Column(c).FillWidth().Padding(24, 16).AlignItems(ui.Center).Children(func() {
						display.Empty(c, display.EmptyProps{
							Icon:        lucide.Anchor(),
							Title:       "暂无匹配的钩子规则",
							Description: "可点击「添加钩子」自定义拦截/审计脚本，或展开「常用预设」一键导入模板。",
							Action: func() {
								if action.Button(c, "添加第一条钩子", action.ButtonProps{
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
									matcherLabel = "所有工具 (*)"
								}
								display.Tag(c, matcherLabel, display.TagProps{
									Size: theme.Small, Color: display.TagBlue,
								})

								if def.Disabled {
									display.Tag(c, "已停用", display.TagProps{Size: theme.Small, Color: display.TagGray})
								} else {
									display.Tag(c, "已启用", display.TagProps{Size: theme.Small, Color: display.TagSuccess})
								}

								timeoutSec := def.TimeoutSec
								if timeoutSec <= 0 {
									timeoutSec = 10
								}
								display.Text(c, fmt.Sprintf("超时 %ds", timeoutSec), display.TextProps{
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
								Title: "编辑钩子配置",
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
								Title:  "删除钩子",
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

			// 1. 事件类型切换（与自动化定时/闲时同款 TabsSquare 组件）
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				display.Text(c, "触发事件 (Event)", display.TextProps{FontSize: FontSmall, Strong: true})
				evItems := make([]nav.TabItem, 0, len(hookEventsMeta))
				selectedEv := 0
				for i, meta := range hookEventsMeta {
					evItems = append(evItems, nav.TabItem{Label: meta.Label})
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
					display.Text(c, "工具匹配规则 (Matcher，支持正则或 | 分隔)", display.TextProps{FontSize: FontSmall, Strong: true})
					field.Input(c, &m.DraftMatcher, field.InputProps{
						Placeholder: "例如: bash|write 或 *",
						Size:        formFieldSize,
					})
				})
				ui.Column(c).Width(110).Shrink(0).Gap(6).Children(func() {
					display.Text(c, "超时 (秒)", display.TextProps{FontSize: FontSmall, Strong: true})
					field.Input(c, &m.DraftTimeoutIn, field.InputProps{
						Placeholder: "10",
						Size:        formFieldSize,
					})
				})
			})

			// 3. 执行命令 Command（多行输入，方便阅读完整脚本）
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				display.Text(c, "执行脚本或命令 (Command)", display.TextProps{FontSize: FontSmall, Strong: true})
				field.TextArea(c, &m.DraftCommand, field.TextAreaProps{
					Variant:     field.InputOutlined,
					Placeholder: "例如: python3 /path/to/verify.py 或 /scripts/audit.sh",
					MinRows:     3,
					MaxRows:     6,
				})
				display.Text(c, "stdin 接收事件 JSON；stdout 可输出 {\"decision\":\"allow|deny|continue\",\"reason\":\"...\"}。",
					display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
			})

			// 4. 启用开关
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				display.Text(c, "启用该钩子", display.TextProps{FontSize: FontBody})
				enabled := !m.DraftDisabled
				choice.Switch(c, &enabled, choice.SwitchProps{Size: theme.Small})
				m.DraftDisabled = !enabled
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
			app.hooksChanged()
			app.toast(feedback.ToastSuccess, "钩子已删除", "已成功移除该钩子规则")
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
