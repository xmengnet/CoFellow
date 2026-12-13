package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/subagent"
)

var (
	subagentSearchQuery     string
	subagentFilterScope     string = "all" // "all" | "built-in" | "user" | "workspace"
	subagentFormOpen        bool
	subagentIsEditing       bool
	subagentFormError       string
	subagentFormName        string
	subagentFormDesc        string
	subagentFormPrompt      string
	subagentFormColor       string = "purple"
	subagentFormTools       string
	subagentFormMaxSteps    string = "15"
	subagentFormInjectMd    bool   = true
	subagentFormEditingPath string

	// 查看提示词面板
	subagentViewPromptOpen  bool
	subagentViewPromptTitle string
	subagentViewPromptBody  string

	// 内置模型覆盖面板
	subagentModelModalOpen    bool
	subagentModelTargetType   string
	subagentModelTargetName   string
	subagentModelProvider     string
	subagentModelID           string
	subagentModelReasoning    string
	subagentModelDropdownOpen bool
)

func (app *ChatApp) getSubagentStore() *subagent.Store {
	ws := ""
	if app != nil && app.CurrentSession != nil {
		ws = sessionWorkspacePath(app.CurrentSession)
	}
	return subagent.NewStore("", ws)
}

// reloadSubagentSpecs 让 Manager 重新读取磁盘上的规格。
//
// 设置页每次写盘（新建/编辑/删除/启停/模型覆盖）后都必须调用：Manager 在
// 构造/切工作区时缓存了一份规格快照，不重读的话新 Agent 在 Agent 工具里是
// 「unknown subagent type」，已删除/停用的还继续可派发——开关形同虚设。
func (app *ChatApp) reloadSubagentSpecs() {
	if app != nil && app.SubagentReload != nil {
		app.SubagentReload()
	}
}

func subagentColorTag(color string) display.TagColor {
	switch strings.ToLower(strings.TrimSpace(color)) {
	case "red":
		return display.TagRed
	case "blue":
		return display.TagBlue
	case "green":
		return display.TagGreen
	case "yellow":
		return display.TagGold
	case "purple":
		return display.TagPurple
	case "orange":
		return display.TagOrange
	case "cyan":
		return display.TagCyan
	case "pink":
		return display.TagMagenta
	default:
		return display.TagGray
	}
}

func subagentScopeBadge(scope string) (string, display.TagColor) {
	switch scope {
	case subagent.ScopeBuiltin:
		return "内置", display.TagGray
	case subagent.ScopeUser:
		return "用户自定义", display.TagBlue
	case subagent.ScopeWorkspace:
		return "工作区", display.TagGreen
	default:
		return scope, display.TagGray
	}
}

// renderSettingsSubagents 渲染子智能体分区。
func (app *ChatApp) renderSettingsSubagents(c *ui.Context, tk *theme.Tokens) {
	store := app.getSubagentStore()

	app.settingsScrollBody(c, func() {
		settingsPageIntro(c, "子智能体",
			"子智能体由 Agent 工具在运行时按任务动态派生，在隔离上下文中执行多步探索或研发，只把最终报告交回主对话。")

		// 1. 顶部操作栏与过滤
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Margin(0, 0, 10, 0).Children(func() {
			// 搜索框
			ui.Row(c).Width(280).Children(func() {
				field.Input(c, &subagentSearchQuery, field.InputProps{
					Placeholder: "搜索名称或描述...",
					Size:        theme.Middle,
				})
			})

			ui.Spacer(c)

			// 作用域标签
			scopes := []struct{ id, label string }{
				{"all", "全部"},
				{subagent.ScopeBuiltin, "内置"},
				{subagent.ScopeUser, "用户"},
				{subagent.ScopeWorkspace, "工作区"},
			}
			scopeLabels := make([]string, len(scopes))
			scopeSelected := 0
			for i, sc := range scopes {
				scopeLabels[i] = sc.label
				if subagentFilterScope == sc.id {
					scopeSelected = i
				}
			}
			action.Segmented(c, &scopeSelected, scopeLabels,
				action.SegmentedProps{Size: theme.Middle})
			if scopeSelected >= 0 && scopeSelected < len(scopes) {
				if id := scopes[scopeSelected].id; id != subagentFilterScope {
					subagentFilterScope = id
				}
			}

			// 新建按钮
			newBtn := action.Button(c, "+ 新建子智能体", action.ButtonProps{
				Size:    theme.Middle,
				Variant: action.Primary,
			})
			if newBtn.Clicked() {
				subagentFormOpen = true
				subagentIsEditing = false
				subagentFormError = ""
				subagentFormName = ""
				subagentFormDesc = ""
				subagentFormPrompt = ""
				subagentFormColor = "purple"
				subagentFormTools = ""
				subagentFormMaxSteps = "15"
				subagentFormInjectMd = true
				subagentFormEditingPath = ""
			}
		})

		// 5. 加载并过滤所有规格列表
		allSpecs, _ := store.LoadAll()
		var filtered []subagent.SubagentSpec
		q := strings.ToLower(strings.TrimSpace(subagentSearchQuery))
		for _, s := range allSpecs {
			if subagentFilterScope != "all" && s.Scope != subagentFilterScope {
				continue
			}
			if q != "" {
				if !strings.Contains(strings.ToLower(s.Name), q) && !strings.Contains(strings.ToLower(s.Description), q) {
					continue
				}
			}
			filtered = append(filtered, s)
		}

		settingsCardGroup(c, tk, fmt.Sprintf("已注册规格 (%d)", len(filtered)),
			"运行时可用子智能体清单；支持启停切换、指定模型与自定义配置。", func() {
				if len(filtered) == 0 {
					ui.Row(c).FillWidth().MinHeight(60).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						display.Text(c, "未找到匹配的子智能体规格", display.TextProps{
							Type: display.TextSecondary, FontSize: FontSmall,
						})
					})
					return
				}

				for i, item := range filtered {
					if i > 0 {
						settingsCardDivider(c, tk)
					}
					spec := item
					scopeLabel, scopeColor := subagentScopeBadge(spec.Scope)

					ui.Column(c).FillWidth().Gap(6).Padding(settingsRowPaddingY, settingsRowPaddingX).Children(func() {
						// 顶行：色块 + 名字 + 作用域 + (可启停切换 Switch)
						ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
								if spec.Color != "" {
									display.Tag(c, "●", display.TagProps{
										Size:  theme.Small,
										Color: subagentColorTag(spec.Color),
									})
								}
								display.Text(c, spec.Name, display.TextProps{FontSize: FontBody, Strong: true})
								display.Tag(c, scopeLabel, display.TagProps{Size: theme.Small, Color: scopeColor})
							})

							// 只有非内置（用户级）支持停用开关（对齐原版规则：内置与工作区不展示假开关）
							if spec.Scope == subagent.ScopeUser {
								enabledVal := spec.Enabled
								sw := choice.Switch(c, &enabledVal, choice.SwitchProps{Size: theme.Small})
								if sw.Changed() {
									if err := store.SetAgentEnabled(spec.ID, enabledVal); err == nil {
										app.reloadSubagentSpecs()
									}
								}
							}
						})

						// 描述文本
						display.Text(c, spec.Description, display.TextProps{
							Type: display.TextSecondary, FontSize: FontSmall,
						})

						// 标签行
						ui.Row(c).Gap(6).Wrap().Children(func() {
							toolsDesc := "继承父级全部安全工具"
							if len(spec.AllowedTools) > 0 {
								toolsDesc = strings.Join(spec.AllowedTools, ", ")
							}
							display.Tag(c, "工具: "+toolsDesc, display.TagProps{Size: theme.Small, Color: display.TagGray})
							display.Tag(c, fmt.Sprintf("提醒阈值: %d 步", spec.MaxSteps), display.TagProps{Size: theme.Small, Color: display.TagGray})

							if spec.ModelSelection != nil && (spec.ModelSelection.ModelID != "" || spec.ModelSelection.ProviderID != "") {
								modelLabel := spec.ModelSelection.ModelID
								if spec.ModelSelection.ProviderID != "" {
									modelLabel = spec.ModelSelection.ProviderID + "/" + modelLabel
								}
								display.Tag(c, "模型: "+modelLabel, display.TagProps{Size: theme.Small, Color: display.TagBlue})
							}
						})

						// 底部操作栏
						ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
							promptBtn := action.Button(c, "查看提示词", action.ButtonProps{Size: theme.Small})
							if promptBtn.Clicked() {
								subagentViewPromptOpen = true
								subagentViewPromptTitle = spec.Name
								subagentViewPromptBody = spec.SystemPrompt
							}

							if spec.Scope == subagent.ScopeBuiltin {
								modelBtn := action.Button(c, "配置模型", action.ButtonProps{Size: theme.Small})
								if modelBtn.Clicked() {
									subagentModelModalOpen = true
									subagentModelTargetType = string(spec.Type)
									subagentModelTargetName = spec.Name
									if spec.ModelSelection != nil {
										subagentModelProvider = spec.ModelSelection.ProviderID
										subagentModelID = spec.ModelSelection.ModelID
										subagentModelReasoning = spec.ModelSelection.Reasoning
									} else {
										subagentModelProvider = ""
										subagentModelID = ""
										subagentModelReasoning = ""
									}
								}
							} else if spec.Scope == subagent.ScopeUser {
								editBtn := action.Button(c, "编辑", action.ButtonProps{Size: theme.Small})
								if editBtn.Clicked() {
									subagentFormOpen = true
									subagentIsEditing = true
									subagentFormError = ""
									subagentFormName = spec.Name
									subagentFormDesc = spec.Description
									subagentFormPrompt = spec.SystemPrompt
									subagentFormColor = spec.Color
									subagentFormTools = strings.Join(spec.AllowedTools, ", ")
									subagentFormMaxSteps = strconv.Itoa(spec.MaxSteps)
									subagentFormInjectMd = spec.ShouldInjectAgentsMd()
									subagentFormEditingPath = spec.Path
								}

								delBtn := action.Button(c, "删除", action.ButtonProps{
									Size: theme.Small,
								})
								if delBtn.Clicked() {
									if err := store.DeleteUserAgent(spec.Name); err == nil {
										app.reloadSubagentSpecs()
									}
								}
							}
						})
					})
				}
			})

		// 6. 运行时行为卡片
		settingsCardGroup(c, tk, "运行时行为", "子代理执行期的可见性与上限。", func() {
			rows := []struct{ label, value string }{
				{"进度可见", "消息流里显示为一张子代理卡：状态、步数、最近工具；展开可看任务与最终报告。"},
				{"并行", "explore / code-search 与只读自定义 Agent 可并发执行；会写文件的规格串行执行。"},
				{"存活上限", "同时运行 16 个；已完成的保留最近 50 个，供 SendMessage 追问与 TaskOutput 读取。"},
				{"停止", "TaskStop 可停止指定后台子代理；「停止本轮」会级联取消全部后台子代理。"},
			}
			for i, row := range rows {
				if i > 0 {
					settingsCardDivider(c, tk)
				}
				ui.Column(c).FillWidth().Gap(3).Padding(settingsRowPaddingY, settingsRowPaddingX).Children(func() {
					display.Text(c, row.label, display.TextProps{FontSize: FontBody})
					display.Text(c, row.value, display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
				})
			}
		})
	})

	// 统一模态弹窗（居中浮层，不挤压主列表）
	app.renderSubagentFormModal(c, tk, store)
	app.renderSubagentViewPromptModal(c, tk)
	app.renderSubagentModelModal(c, tk, store)
}

type availableSubagentModel struct {
	ProviderID      string
	ProviderName    string
	ModelID         string
	ModelName       string
	ReasoningLevels []string
}

func (app *ChatApp) getAvailableModels() []availableSubagentModel {
	var providers []config.ProviderConfig
	if app != nil && len(app.SettingsDraft.Providers) > 0 {
		providers = app.SettingsDraft.Providers
	} else if app != nil && len(app.MenuProviders) > 0 {
		providers = app.MenuProviders
	} else if cfg, err := config.LoadConfig(); err == nil {
		providers = cfg.Providers
	}

	var res []availableSubagentModel
	for _, p := range providers {
		if p.Disabled {
			continue
		}
		for _, m := range p.EnabledModels() {
			dispName := m.DisplayName()
			if dispName == "" {
				dispName = m.ID
			}
			res = append(res, availableSubagentModel{
				ProviderID:      p.ID,
				ProviderName:    p.Name,
				ModelID:         m.ID,
				ModelName:       dispName,
				ReasoningLevels: m.ReasoningLevels,
			})
		}
	}
	return res
}

// renderSubagentViewPromptModal 查看系统提示词统一弹窗
func (app *ChatApp) renderSubagentViewPromptModal(c *ui.Context, tk *theme.Tokens) {
	if !subagentViewPromptOpen {
		return
	}
	appModal(c, &subagentViewPromptOpen, 560, func() {
		ui.Column(c).FillWidth().Gap(14).Children(func() {
			ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					display.Icon(c, lucide.FileText(), display.IconProps{Size: display.IconSmall}).TextColor(tk.Primary)
					display.Text(c, "系统提示词: "+subagentViewPromptTitle, display.TextProps{
						FontSize: FontBody, Strong: true,
					})
				})
				closeIcon := action.ActionIcon(c, lucide.X(), action.ActionIconProps{
					Size:  theme.Small,
					Title: "关闭",
				})
				if closeIcon.Clicked() {
					subagentViewPromptOpen = false
				}
			})

			ui.Column(c).FillWidth().MaxHeight(360).Radius(8).
				Background(tk.FillQuaternary).Border(1, tk.BorderSecondary).Padding(12, 14).Children(func() {
				layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical}, func() {
					display.Text(c, subagentViewPromptBody, display.TextProps{
						FontSize: FontSmall,
					})
				})
			})

			ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
				copyBtn := action.Button(c, "复制提示词", action.ButtonProps{Size: theme.Small})
				if copyBtn.Clicked() {
					c.WriteClipboard(subagentViewPromptBody)
					app.toast(feedback.ToastSuccess, "已复制提示词到剪贴板", "")
				}
				closeBtn := action.Button(c, "关闭", action.ButtonProps{Size: theme.Small, Variant: action.Primary})
				if closeBtn.Clicked() {
					subagentViewPromptOpen = false
				}
			})
		})
	})
}

// subagentModelMenuMaxHeight 是模型下拉列表的可视高度上限（约 7 行），
// 超出后列表内部滚动。限高必须加在 layout.ScrollArea 上——加在浮层
// 面板上只会按内容定高，超出部分照旧画到面板外面。
const subagentModelMenuMaxHeight float32 = 260

// renderSubagentModelModal 配置模型覆盖统一弹窗（支持下拉选择与思考档位）
func (app *ChatApp) renderSubagentModelModal(c *ui.Context, tk *theme.Tokens, store *subagent.Store) {
	if !subagentModelModalOpen {
		return
	}
	appModal(c, &subagentModelModalOpen, 480, func() {
		ui.Column(c).FillWidth().Gap(14).Children(func() {
			ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					display.Icon(c, lucide.Sparkles(), display.IconProps{Size: display.IconSmall}).TextColor(tk.Primary)
					display.Text(c, "配置模型覆盖: "+subagentModelTargetName, display.TextProps{
						FontSize: FontBody, Strong: true,
					})
				})
				closeIcon := action.ActionIcon(c, lucide.X(), action.ActionIconProps{
					Size:  theme.Small,
					Title: "关闭",
				})
				if closeIcon.Clicked() {
					subagentModelModalOpen = false
					subagentModelDropdownOpen = false
				}
			})
			display.Text(c, "为该子智能体指定独立模型与推理级别；选择后子智能体执行将优先使用指定模型，留空则默认继承主会话模型。", display.TextProps{
				FontSize: FontCaption, Type: display.TextSecondary,
			})

			availableList := app.getAvailableModels()
			currentLabel := "继承主会话模型（默认）"
			var currentModelSpec *availableSubagentModel
			for i := range availableList {
				m := &availableList[i]
				if m.ProviderID == subagentModelProvider && m.ModelID == subagentModelID {
					currentLabel = fmt.Sprintf("%s · %s", m.ProviderName, m.ModelName)
					currentModelSpec = m
					break
				}
			}
			if currentModelSpec == nil && (subagentModelProvider != "" || subagentModelID != "") {
				currentLabel = fmt.Sprintf("%s / %s", subagentModelProvider, subagentModelID)
			}

			// 模型选择下拉触发器
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				display.Text(c, "执行模型 (Model)", display.TextProps{FontSize: FontSmall, Strong: true})

				trigger := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
					Variant: action.Filled, Size: theme.Middle,
				}).FillWidth().Justify(ui.SpaceBetween).Label("选择模型: " + currentLabel)
				if subagentModelDropdownOpen {
					trigger.Background(tk.FillSecondary)
				}
				trigger.Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						display.Icon(c, lucide.Box(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
						display.Text(c, currentLabel, display.TextProps{
							FontSize: FontSmall,
							Strong:   currentModelSpec != nil,
							Rows:     1,
						})
					})
					display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextTertiary)
				})
				if trigger.Clicked() {
					subagentModelDropdownOpen = !subagentModelDropdownOpen
				}

				// 浮层下拉面板
				//
				// 限高必须落在滚动容器上，而不是面板：面板只是绝对定位的层，
				// 给它 MaxHeight 只会按内容定高、超出部分照旧画出去
				// （2026-12-13 报障：模型一多，下拉越过弹窗边界且无法滚动）。
				// 与记忆项目选择器同一范式（settings_memory.go）。
				ui.PopoverBase(c, trigger, &subagentModelDropdownOpen, func(panel ui.Element) {
					styleSettingsPopover(panel, tk, settingsPopoverStyle{
						Width: 440,
					})

					panel.Children(func() {
						layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical}, func() {
							ui.Column(c).FillWidth().Gap(4).Children(func() {
								defSelected := subagentModelProvider == "" && subagentModelID == ""
								defRow := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
									Variant: action.Text, Size: theme.Middle,
								}).FillWidth().Justify(ui.SpaceBetween).Label("继承主会话模型")
								if defSelected {
									defRow.Background(tk.FillSecondary)
								}
								defRow.Children(func() {
									ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
										display.Icon(c, lucide.Layers(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextTertiary)
										display.Text(c, "继承主会话模型（默认）", display.TextProps{
											FontSize: FontSmall, Strong: defSelected,
										})
									})
									if defSelected {
										display.Icon(c, lucide.Check(), display.IconProps{Size: display.IconSmall}).TextColor(tk.Primary)
									}
								})
								if defRow.Clicked() {
									subagentModelProvider = ""
									subagentModelID = ""
									subagentModelReasoning = ""
									subagentModelDropdownOpen = false
								}

								if len(availableList) > 0 {
									layout.Divider(c, layout.DividerProps{}).Margin(2, 0)
								}

								for _, item := range availableList {
									mItem := item
									isSelected := subagentModelProvider == mItem.ProviderID && subagentModelID == mItem.ModelID
									mRow := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
										Variant: action.Text, Size: theme.Middle,
									}).FillWidth().Justify(ui.SpaceBetween).Label(mItem.ModelName)
									if isSelected {
										mRow.Background(tk.FillSecondary)
									}
									mRow.Children(func() {
										ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
											display.Tag(c, mItem.ProviderName, display.TagProps{Size: theme.Small, Color: display.TagGray})
											display.Text(c, mItem.ModelName, display.TextProps{
												FontSize: FontSmall, Strong: isSelected, Rows: 1,
											})
											if len(mItem.ReasoningLevels) > 0 {
												display.Tag(c, "思考", display.TagProps{Size: theme.Small, Color: display.TagBlue})
											}
										})
										if isSelected {
											display.Icon(c, lucide.Check(), display.IconProps{Size: display.IconSmall}).TextColor(tk.Primary)
										}
									})
									if mRow.Clicked() {
										subagentModelProvider = mItem.ProviderID
										subagentModelID = mItem.ModelID
										validReasoning := false
										for _, r := range mItem.ReasoningLevels {
											if strings.EqualFold(r, subagentModelReasoning) {
												validReasoning = true
												break
											}
										}
										if !validReasoning {
											subagentModelReasoning = ""
										}
										subagentModelDropdownOpen = false
									}
								}
							})
						}).FillWidth().MaxHeight(subagentModelMenuMaxHeight)
					})
				})
			})

			// 推理强度档位（根据模型能力动态切换）
			if currentModelSpec != nil && len(currentModelSpec.ReasoningLevels) > 0 {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					display.Text(c, "思考强度 (Reasoning Level)", display.TextProps{FontSize: FontSmall, Strong: true})
					levels := append([]string{""}, currentModelSpec.ReasoningLevels...)
					levelLabels := make([]string, len(levels))
					levelSelected := 0
					for i, lvl := range levels {
						levelLabels[i] = lvl
						if levelLabels[i] == "" {
							levelLabels[i] = "默认 (继承)"
						}
						if strings.EqualFold(subagentModelReasoning, lvl) {
							levelSelected = i
						}
					}
					action.Segmented(c, &levelSelected, levelLabels,
						action.SegmentedProps{Size: theme.Small})
					if levelSelected >= 0 && levelSelected < len(levels) {
						if lvl := levels[levelSelected]; !strings.EqualFold(subagentModelReasoning, lvl) {
							subagentModelReasoning = lvl
						}
					}
				})
			} else if currentModelSpec != nil {
				display.Text(c, "所选模型暂无独立思考强度档位，将以默认设置运行。", display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption,
				})
			}

			// 底部操作栏
			ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
				clearBtn := action.Button(c, "恢复默认", action.ButtonProps{Size: theme.Small})
				if clearBtn.Clicked() {
					_ = store.SetBuiltInModelOverride(subagentModelTargetType, subagent.ModelSelection{})
					app.reloadSubagentSpecs()
					subagentModelModalOpen = false
					subagentModelDropdownOpen = false
				}

				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					cancelBtn := action.Button(c, "取消", action.ButtonProps{Size: theme.Small})
					if cancelBtn.Clicked() {
						subagentModelModalOpen = false
						subagentModelDropdownOpen = false
					}

					saveBtn := action.Button(c, "保存覆盖", action.ButtonProps{
						Size:    theme.Small,
						Variant: action.Primary,
					})
					if saveBtn.Clicked() {
						_ = store.SetBuiltInModelOverride(subagentModelTargetType, subagent.ModelSelection{
							ProviderID: strings.TrimSpace(subagentModelProvider),
							ModelID:    strings.TrimSpace(subagentModelID),
							Reasoning:  strings.TrimSpace(subagentModelReasoning),
						})
						// Manager 在构造时缓存了规格快照；不重载的话，
						// 设置页写进去的模型覆盖要到下次重启才生效。
						app.reloadSubagentSpecs()
						subagentModelModalOpen = false
						subagentModelDropdownOpen = false
					}
				})
			})
		})
	})
}

// carryOverSubagentExtras 把磁盘上同路径规格里「表单未覆盖」的字段带回待保存规格。
// 找不到同路径规格（例如文件已被外部删除）时保持零值，交给 UpdateUserAgent 重建。
func carryOverSubagentExtras(store *subagent.Store, spec *subagent.SubagentSpec) {
	if store == nil || spec == nil || spec.Path == "" {
		return
	}
	specs, err := store.LoadAll()
	if err != nil {
		return
	}
	for _, existing := range specs {
		if existing.Path != spec.Path {
			continue
		}
		spec.DisallowedTools = existing.DisallowedTools
		spec.Skills = existing.Skills
		spec.PermissionMode = existing.PermissionMode
		spec.Background = existing.Background
		if existing.ModelSelection != nil {
			sel := *existing.ModelSelection
			spec.ModelSelection = &sel
		}
		return
	}
}

// renderSubagentFormModal 新建/编辑自定义子智能体统一弹窗
func (app *ChatApp) renderSubagentFormModal(c *ui.Context, tk *theme.Tokens, store *subagent.Store) {
	if !subagentFormOpen {
		return
	}
	appModal(c, &subagentFormOpen, 540, func() {
		ui.Column(c).FillWidth().Gap(12).Children(func() {
			title := "新建用户子智能体"
			if subagentIsEditing {
				title = fmt.Sprintf("编辑子智能体: %s", subagentFormName)
			}
			ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
				display.Text(c, title, display.TextProps{FontSize: FontBody, Strong: true})
				closeIcon := action.ActionIcon(c, lucide.X(), action.ActionIconProps{
					Size:  theme.Small,
					Title: "关闭",
				})
				if closeIcon.Clicked() {
					subagentFormOpen = false
					subagentFormError = ""
				}
			})

			if subagentFormError != "" {
				display.Text(c, subagentFormError, display.TextProps{
					FontSize: FontSmall,
				}).TextColor(tk.Error)
			}

			// 名称 (新建可编辑，编辑只读)
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				display.Text(c, "标识名称 (Name)", display.TextProps{FontSize: FontSmall, Strong: true})
				ui.Row(c).Width(320).Children(func() {
					if subagentIsEditing {
						display.Text(c, subagentFormName, display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})
					} else {
						field.Input(c, &subagentFormName, field.InputProps{
							Placeholder: "例如: code-reviewer, test-runner",
							Size:        theme.Small,
						})
					}
				})
			})

			// 描述 (必填)
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				display.Text(c, "功能描述 (Description)", display.TextProps{FontSize: FontSmall, Strong: true})
				ui.Row(c).Width(320).Children(func() {
					field.Input(c, &subagentFormDesc, field.InputProps{
						Placeholder: "简要概述子智能体的职责与交付成果",
						Size:        theme.Small,
					})
				})
			})

			// 颜色
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				display.Text(c, "标识颜色 (Color)", display.TextProps{FontSize: FontSmall, Strong: true})
				ui.Row(c).Width(320).Gap(6).Wrap().Children(func() {
					colors := []string{"red", "blue", "green", "yellow", "purple", "orange", "cyan", "pink"}
					for _, col := range colors {
						curCol := col
						isSel := strings.EqualFold(subagentFormColor, curCol)
						cBtn := ui.ButtonBase(c).Height(22).Padding(0, 6).Radius(tk.BorderRadiusSM).
							Cursor(ui.CursorPointer).Label(curCol)
						if isSel {
							cBtn.Background(tk.FillSecondary)
						}
						cBtn.Children(func() {
							display.Tag(c, curCol, display.TagProps{
								Size:  theme.Small,
								Color: subagentColorTag(curCol),
							})
						})
						if cBtn.Clicked() {
							subagentFormColor = curCol
						}
					}
				})
			})

			// 允许工具列表
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				display.Text(c, "允许工具 (留空继承全部安全工具)", display.TextProps{FontSize: FontSmall})
				ui.Row(c).Width(320).Children(func() {
					field.Input(c, &subagentFormTools, field.InputProps{
						Placeholder: "如: read, diff, grep",
						Size:        theme.Small,
					})
				})
			})

			// 步数提醒阈值
			// 不是硬上限：超过后只往子代理上下文注入一次提醒，轮次继续跑
			// （对齐原版 ZCode 的「tool call 数量不设硬停止条件」）。
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				display.Text(c, "步数提醒阈值 (MaxSteps)", display.TextProps{FontSize: FontSmall})
				ui.Row(c).Width(320).Children(func() {
					field.Input(c, &subagentFormMaxSteps, field.InputProps{
						Placeholder: "默认 15",
						Size:        theme.Small,
					})
				})
			})

			// 注入工作区 AGENTS.md
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				display.Text(c, "自动注入工作区 AGENTS.md", display.TextProps{FontSize: FontSmall})
				choice.Switch(c, &subagentFormInjectMd, choice.SwitchProps{Size: theme.Small})
			})

			// 系统提示词
			display.Text(c, "系统提示词 (System Prompt)", display.TextProps{FontSize: FontSmall, Strong: true})
			field.TextArea(c, &subagentFormPrompt, field.TextAreaProps{
				Variant: field.InputOutlined,
				MinRows: 4,
				MaxRows: 10,
			}).FillWidth().Label("系统提示词")

			// 操作按钮
			ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
				cancelBtn := action.Button(c, "取消", action.ButtonProps{Size: theme.Small})
				if cancelBtn.Clicked() {
					subagentFormOpen = false
					subagentFormError = ""
				}

				saveBtn := action.Button(c, "保存", action.ButtonProps{
					Size:    theme.Small,
					Variant: action.Primary,
				})
				if saveBtn.Clicked() {
					name := strings.TrimSpace(subagentFormName)
					desc := strings.TrimSpace(subagentFormDesc)
					prompt := strings.TrimSpace(subagentFormPrompt)
					maxSteps, _ := strconv.Atoi(strings.TrimSpace(subagentFormMaxSteps))
					if maxSteps <= 0 {
						maxSteps = 15
					}

					var toolsList []string
					if strings.TrimSpace(subagentFormTools) != "" {
						for _, t := range strings.Split(subagentFormTools, ",") {
							if trimmed := strings.TrimSpace(t); trimmed != "" {
								toolsList = append(toolsList, trimmed)
							}
						}
					}

					injectMd := subagentFormInjectMd
					spec := subagent.SubagentSpec{
						Name:           name,
						Description:    desc,
						SystemPrompt:   prompt,
						Color:          subagentFormColor,
						AllowedTools:   toolsList,
						MaxSteps:       maxSteps,
						InjectAgentsMd: &injectMd,
						Scope:          subagent.ScopeUser,
						Source:         subagent.SourceUser,
						Path:           subagentFormEditingPath,
					}

					var saveErr error
					if subagentIsEditing {
						// 表单没有编辑入口的 frontmatter 字段（disallowedTools / skills /
						// permissionMode / background / model）必须原样保留：直接序列化
						// 零值会把用户手写的配置清空。
						carryOverSubagentExtras(store, &spec)
						saveErr = store.UpdateUserAgent(spec)
					} else {
						saveErr = store.CreateUserAgent(spec)
					}

					if saveErr != nil {
						subagentFormError = saveErr.Error()
					} else {
						app.reloadSubagentSpecs()
						subagentFormOpen = false
						subagentFormError = ""
					}
				}
			})
		})
	})
}
