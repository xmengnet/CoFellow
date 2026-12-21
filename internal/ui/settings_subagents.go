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
	"liyp.cc/cofellow/locales"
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
	subagentModelQuery        string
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
		return locales.SettingsSubagentsScopeBuiltin(), display.TagGray
	case subagent.ScopeUser:
		return locales.SettingsSubagentsScopeUser(), display.TagBlue
	case subagent.ScopeWorkspace:
		return locales.SettingsSubagentsScopeWorkspace(), display.TagGreen
	default:
		return scope, display.TagGray
	}
}

// renderSettingsSubagents 渲染子智能体分区。
func (app *ChatApp) renderSettingsSubagents(c *ui.Context, tk *theme.Tokens) {
	store := app.getSubagentStore()

	app.settingsScrollBody(c, func() {
		settingsPageIntro(c, locales.SettingsSubagentsTitle(),
			locales.SettingsSubagentsIntro())

		// 1. 顶部操作栏与过滤
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Margin(0, 0, 10, 0).Children(func() {
			// 搜索框
			ui.Row(c).Width(280).Children(func() {
				field.Input(c, &subagentSearchQuery, field.InputProps{
					Placeholder: locales.SettingsSubagentsSearchPlaceholder(),
					Size:        theme.Middle,
				})
			})

			ui.Spacer(c)

			// 作用域标签
			scopes := []struct{ id, label string }{
				{"all", locales.SettingsSubagentsFilterAll()},
				{subagent.ScopeBuiltin, locales.SettingsSubagentsScopeBuiltin()},
				{subagent.ScopeUser, locales.SettingsSubagentsFilterUser()},
				{subagent.ScopeWorkspace, locales.SettingsSubagentsScopeWorkspace()},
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
			newBtn := action.Button(c, locales.SettingsSubagentsNew(), action.ButtonProps{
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

		settingsCardGroup(c, tk, locales.SettingsSubagentsRegisteredCount(len(filtered)),
			locales.SettingsSubagentsRegisteredDesc(), func() {
				if len(filtered) == 0 {
					ui.Row(c).FillWidth().MinHeight(60).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						display.Text(c, locales.SettingsSubagentsEmpty(), display.TextProps{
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
							toolsDesc := locales.SettingsSubagentsInheritTools()
							if len(spec.AllowedTools) > 0 {
								toolsDesc = strings.Join(spec.AllowedTools, ", ")
							}
							display.Tag(c, locales.SettingsSubagentsToolsLabel()+toolsDesc, display.TagProps{Size: theme.Small, Color: display.TagGray})
							display.Tag(c, locales.SettingsSubagentsMaxStepsTag(spec.MaxSteps), display.TagProps{Size: theme.Small, Color: display.TagGray})

							if spec.ModelSelection != nil && (spec.ModelSelection.ModelID != "" || spec.ModelSelection.ProviderID != "") {
								modelLabel := spec.ModelSelection.ModelID
								if spec.ModelSelection.ProviderID != "" {
									modelLabel = spec.ModelSelection.ProviderID + "/" + modelLabel
								}
								display.Tag(c, locales.SettingsSubagentsModelLabel()+modelLabel, display.TagProps{Size: theme.Small, Color: display.TagBlue})
							}
						})

						// 底部操作栏
						ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
							promptBtn := action.Button(c, locales.SettingsSubagentsViewPrompt(), action.ButtonProps{Size: theme.Small})
							if promptBtn.Clicked() {
								subagentViewPromptOpen = true
								subagentViewPromptTitle = spec.Name
								subagentViewPromptBody = spec.SystemPrompt
							}

							if spec.Scope == subagent.ScopeBuiltin {
								modelBtn := action.Button(c, locales.SettingsSubagentsConfigureModel(), action.ButtonProps{Size: theme.Small})
								if modelBtn.Clicked() {
									subagentModelModalOpen = true
									subagentModelQuery = ""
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
								editBtn := action.Button(c, locales.SettingsSubagentsEdit(), action.ButtonProps{Size: theme.Small})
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

								delBtn := action.Button(c, locales.SettingsSubagentsDelete(), action.ButtonProps{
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
		settingsCardGroup(c, tk, locales.SettingsSubagentsRuntimeBehavior(), locales.SettingsSubagentsRuntimeBehaviorDesc(), func() {
			rows := []struct{ label, value string }{
				{locales.SettingsSubagentsRuntimeProgress(), locales.SettingsSubagentsRuntimeProgressDesc()},
				{locales.SettingsSubagentsRuntimeParallel(), locales.SettingsSubagentsRuntimeParallelDesc()},
				{locales.SettingsSubagentsRuntimeLifetime(), locales.SettingsSubagentsRuntimeLifetimeDesc()},
				{locales.SettingsSubagentsRuntimeStop(), locales.SettingsSubagentsRuntimeStopDesc()},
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
	Model           config.ModelSpec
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
				Model:           m,
				ReasoningLevels: m.ReasoningLevels,
			})
		}
	}
	return res
}

// filterSubagentModels 按搜索词过滤模型（匹配供应商名/ID、模型 ID 与展示名）。
// 大小写不敏感，空查询原样返回。
func filterSubagentModels(models []availableSubagentModel, query string) []availableSubagentModel {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return models
	}
	out := make([]availableSubagentModel, 0, len(models))
	for _, m := range models {
		hay := strings.ToLower(m.ProviderName + " " + m.ProviderID + " " + m.ModelID + " " + m.ModelName)
		if strings.Contains(hay, q) {
			out = append(out, m)
		}
	}
	return out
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
					display.Text(c, locales.SettingsSubagentsSystemPromptTitle()+subagentViewPromptTitle, display.TextProps{
						FontSize: FontBody, Strong: true,
					})
				})
				closeIcon := action.ActionIcon(c, lucide.X(), action.ActionIconProps{
					Size:  theme.Small,
					Title: locales.SettingsSubagentsClose(),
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
				copyBtn := action.Button(c, locales.SettingsSubagentsCopyPrompt(), action.ButtonProps{Size: theme.Small})
				if copyBtn.Clicked() {
					c.WriteClipboard(subagentViewPromptBody)
					app.toast(feedback.ToastSuccess, locales.SettingsSubagentsPromptCopied(), "")
				}
				closeBtn := action.Button(c, locales.SettingsSubagentsClose(), action.ButtonProps{Size: theme.Small, Variant: action.Primary})
				if closeBtn.Clicked() {
					subagentViewPromptOpen = false
				}
			})
		})
	})
}

// subagentModelMenuMaxHeight 是模型下拉列表的可视高度上限（约 7 行卡片），
// 超出后列表内部滚动。限高必须加在 layout.ScrollArea 上——加在浮层
// 面板上只会按内容定高，超出部分照旧画到面板外面。
const subagentModelMenuMaxHeight float32 = 340

// renderSubagentModelModal 配置模型覆盖统一弹窗（支持下拉选择与思考档位）
func (app *ChatApp) renderSubagentModelModal(c *ui.Context, tk *theme.Tokens, store *subagent.Store) {
	if !subagentModelModalOpen {
		return
	}
	appModal(c, &subagentModelModalOpen, 620, func() {
		ui.Column(c).FillWidth().Gap(14).Children(func() {
			ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					display.Icon(c, lucide.Sparkles(), display.IconProps{Size: display.IconSmall}).TextColor(tk.Primary)
					display.Text(c, locales.SettingsSubagentsModelOverrideTitle()+subagentModelTargetName, display.TextProps{
						FontSize: FontBody, Strong: true,
					})
				})
				closeIcon := action.ActionIcon(c, lucide.X(), action.ActionIconProps{
					Size:  theme.Small,
					Title: locales.SettingsSubagentsClose(),
				})
				if closeIcon.Clicked() {
					subagentModelModalOpen = false
					subagentModelDropdownOpen = false
					subagentModelQuery = ""
				}
			})
			display.Text(c, locales.SettingsSubagentsModelOverrideDesc(), display.TextProps{
				FontSize: FontCaption, Type: display.TextSecondary,
			})

			availableList := app.getAvailableModels()
			currentLabel := locales.SettingsSubagentsInheritModelDefault()
			var currentModelSpec *availableSubagentModel
			for i := range availableList {
				m := &availableList[i]
				if m.ProviderID == subagentModelProvider && m.ModelID == subagentModelID {
					// 与模型设置/模型菜单同一条规则：主标签用模型 ID，
					// 展示名只作辅助说明，避免同一个模型在不同页面名字对不上。
					currentLabel = fmt.Sprintf("%s · %s", m.ProviderName, modelLabel(m.ModelID))
					currentModelSpec = m
					break
				}
			}
			if currentModelSpec == nil && (subagentModelProvider != "" || subagentModelID != "") {
				currentLabel = fmt.Sprintf("%s / %s", subagentModelProvider, subagentModelID)
			}

			// 模型选择下拉触发器
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				display.Text(c, locales.SettingsSubagentsExecutionModel(), display.TextProps{FontSize: FontSmall, Strong: true})

				trigger := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
					Variant: action.Filled, Size: theme.Middle,
				}).FillWidth().Justify(ui.SpaceBetween).Label(locales.SettingsSubagentsSelectModel() + currentLabel)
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
					if !subagentModelDropdownOpen {
						subagentModelQuery = ""
					}
				}

				// 浮层下拉面板
				//
				// 限高必须落在滚动容器上，而不是面板：面板只是绝对定位的层，
				// 给它 MaxHeight 只会按内容定高、超出部分照旧画出去
				// （2026-12-13 报障：模型一多，下拉越过弹窗边界且无法滚动）。
				// 与记忆项目选择器同一范式（settings_memory.go）。
				ui.PopoverBase(c, trigger, &subagentModelDropdownOpen, func(panel ui.Element) {
					styleSettingsPopover(panel, tk, settingsPopoverStyle{
						Width: 580,
					})

					panel.Children(func() {
						ui.Column(c).FillWidth().Gap(4).Children(func() {
							field.Input(c, &subagentModelQuery, field.InputProps{
								Variant:     field.InputFilled,
								Size:        theme.Small,
								Placeholder: locales.SettingsSubagentsSearchModelPlaceholder(),
								Prefix:      lucide.Search(),
							}).Label(locales.SettingsSubagentsSearchModel())

							matched := filterSubagentModels(availableList, subagentModelQuery)
							layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical}, func() {
								ui.Column(c).FillWidth().Gap(4).Children(func() {
									defSelected := subagentModelProvider == "" && subagentModelID == ""
									defRow := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
										Variant: action.Text, Size: theme.Middle,
									}).FillWidth().Justify(ui.SpaceBetween).Label(locales.SettingsSubagentsInheritModel())
									if defSelected {
										defRow.Background(tk.FillSecondary)
									}
									defRow.Children(func() {
										ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
											display.Icon(c, lucide.Layers(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextTertiary)
											display.Text(c, locales.SettingsSubagentsInheritModelDefault(), display.TextProps{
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
										subagentModelQuery = ""
									}

									if len(matched) > 0 {
										layout.Divider(c, layout.DividerProps{}).Margin(2, 0)
									} else if strings.TrimSpace(subagentModelQuery) != "" {
										display.Text(c, locales.SettingsSubagentsNoMatchingModel(), display.TextProps{
											Type: display.TextSecondary, FontSize: FontSmall,
										})
									}

									for _, item := range matched {
										mItem := item
										isSelected := subagentModelProvider == mItem.ProviderID && subagentModelID == mItem.ModelID
										// 与模型设置页的模型卡片同一套视觉：卡片描边 + 整行 hover、
										// ID 等宽主标签 + 能力图标（图标 + 悬停提示）。
										mRow := ui.ButtonBase(c).FillWidth().MinHeight(40).Padding(6, 10).
											Radius(tk.BorderRadius).Background(tk.BgElevated).
											Border(1, tk.BorderSecondary).AlignItems(ui.Center).
											Justify(ui.Start).Gap(8).Cursor(ui.CursorPointer).
											Label(locales.SettingsSubagentsSelectModelA11y() + mItem.ModelID)
										if mRow.Hovered() {
											mRow.Background(tk.FillTertiary)
										}
										if isSelected {
											mRow.Border(1, theme.Mix(tk.Border, tk.Primary, 0.45))
										}
										mRow.Children(func() {
											ui.Row(c).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Center).Gap(8).Children(func() {
												display.Tag(c, mItem.ProviderName, display.TagProps{Size: theme.Small, Color: display.TagGray})
												label, sub := modelLabelWithID(mItem.Model)
												display.Text(c, label, display.TextProps{
													FontSize: FontSmall, Code: true, Strong: isSelected, Rows: 1,
												})
												if sub != "" {
													display.Text(c, sub, display.TextProps{
														Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
													})
												}
											})
											modelCapabilityBadges(c, tk, mItem.Model)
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
											subagentModelQuery = ""
										}
									}
								})
							}).FillWidth().MaxHeight(subagentModelMenuMaxHeight)
						})
					})
				})
			})

			// 推理强度档位（按模型能力形态渲染，与聊天页同一套规则）
			if currentModelSpec != nil {
				renderSubagentReasoningSection(c, currentModelSpec.Model)
			}

			// 底部操作栏
			ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
				clearBtn := action.Button(c, locales.SettingsSubagentsRestoreDefault(), action.ButtonProps{Size: theme.Small})
				if clearBtn.Clicked() {
					_ = store.SetBuiltInModelOverride(subagentModelTargetType, subagent.ModelSelection{})
					app.reloadSubagentSpecs()
					subagentModelModalOpen = false
					subagentModelDropdownOpen = false
					subagentModelQuery = ""
				}

				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					cancelBtn := action.Button(c, locales.SettingsSubagentsCancel(), action.ButtonProps{Size: theme.Small})
					if cancelBtn.Clicked() {
						subagentModelModalOpen = false
						subagentModelDropdownOpen = false
						subagentModelQuery = ""
					}

					saveBtn := action.Button(c, locales.SettingsSubagentsSaveOverride(), action.ButtonProps{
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
						subagentModelQuery = ""
					}
				})
			})
		})
	})
}

// renderSubagentReasoningSection 按模型能力形态渲染思考档位控件。
//
// 与聊天页 renderEffortSelector 同一条口径：
//   - toggle → 只有关闭/开启两档，不假装有强度分档
//   - always → 只读提示，不给可选项
//   - levels / budget → 依次列出档位（中文标签，按强度排序）
//   - none / 无档位 → 提示不支持
func renderSubagentReasoningSection(c *ui.Context, model config.ModelSpec) {
	mode := config.EffectiveReasoningMode(model)
	levels := config.ReasoningLevelsSorted(model.ReasoningLevels)
	if mode == config.ModelReasoningModeNone || len(levels) == 0 {
		subagentModelReasoning = ""
		display.Text(c, locales.SettingsSubagentsNoReasoningLevels(), display.TextProps{
			Type: display.TextSecondary, FontSize: FontCaption,
		})
		return
	}
	if mode == config.ModelReasoningModeAlways {
		subagentModelReasoning = ""
		display.Text(c, locales.SettingsSubagentsAlwaysThinking(), display.TextProps{
			Type: display.TextSecondary, FontSize: FontCaption,
		})
		return
	}
	if len(levels) == 1 && mode != config.ModelReasoningModeToggle {
		// 单一档位没有可调范围：不画控件，避免假装可调（对齐聊天页）。
		subagentModelReasoning = ""
		display.Text(c, locales.SettingsSubagentsFixedReasoningLevel(ReasoningLevelLabel(levels[0])), display.TextProps{
			Type: display.TextSecondary, FontSize: FontCaption,
		})
		return
	}

	// 已保存档位不在当前模型支持列表里时归零到「默认（继承）」，
	// 否则切换模型后可能把无效档位原样存进覆盖配置。
	selected := strings.TrimSpace(subagentModelReasoning)
	valid := selected == ""
	for _, lvl := range levels {
		if strings.EqualFold(lvl, selected) {
			selected = lvl
			valid = true
			break
		}
	}
	if !valid {
		selected = ""
		subagentModelReasoning = ""
	}

	ui.Column(c).FillWidth().Gap(6).Children(func() {
		display.Text(c, locales.SettingsSubagentsReasoningLevel(), display.TextProps{FontSize: FontSmall, Strong: true})
		options := append([]string{""}, levels...)
		labels := make([]string, len(options))
		selectedIdx := 0
		for i, lvl := range options {
			switch {
			case lvl == "":
				labels[i] = locales.SettingsSubagentsReasoningDefault()
			case mode == config.ModelReasoningModeToggle:
				labels[i] = reasoningToggleLabel(lvl)
			default:
				labels[i] = ReasoningLevelLabel(lvl)
			}
			if strings.EqualFold(selected, lvl) {
				selectedIdx = i
			}
		}
		action.Segmented(c, &selectedIdx, labels, action.SegmentedProps{Size: theme.Small})
		if selectedIdx >= 0 && selectedIdx < len(options) {
			if lvl := options[selectedIdx]; !strings.EqualFold(subagentModelReasoning, lvl) {
				subagentModelReasoning = lvl
			}
		}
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
			title := locales.SettingsSubagentsNewUserAgent()
			if subagentIsEditing {
				title = locales.SettingsSubagentsEditAgentTitle(subagentFormName)
			}
			ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
				display.Text(c, title, display.TextProps{FontSize: FontBody, Strong: true})
				closeIcon := action.ActionIcon(c, lucide.X(), action.ActionIconProps{
					Size:  theme.Small,
					Title: locales.SettingsSubagentsClose(),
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
				display.Text(c, locales.SettingsSubagentsNameLabel(), display.TextProps{FontSize: FontSmall, Strong: true})
				ui.Row(c).Width(320).Children(func() {
					if subagentIsEditing {
						display.Text(c, subagentFormName, display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})
					} else {
						field.Input(c, &subagentFormName, field.InputProps{
							Placeholder: locales.SettingsSubagentsNamePlaceholder(),
							Size:        theme.Small,
						})
					}
				})
			})

			// 描述 (必填)
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				display.Text(c, locales.SettingsSubagentsDescriptionLabel(), display.TextProps{FontSize: FontSmall, Strong: true})
				ui.Row(c).Width(320).Children(func() {
					field.Input(c, &subagentFormDesc, field.InputProps{
						Placeholder: locales.SettingsSubagentsDescriptionPlaceholder(),
						Size:        theme.Small,
					})
				})
			})

			// 颜色
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				display.Text(c, locales.SettingsSubagentsColorLabel(), display.TextProps{FontSize: FontSmall, Strong: true})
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
				display.Text(c, locales.SettingsSubagentsAllowedToolsLabel(), display.TextProps{FontSize: FontSmall})
				ui.Row(c).Width(320).Children(func() {
					field.Input(c, &subagentFormTools, field.InputProps{
						Placeholder: locales.SettingsSubagentsAllowedToolsPlaceholder(),
						Size:        theme.Small,
					})
				})
			})

			// 步数提醒阈值
			// 不是硬上限：超过后只往子代理上下文注入一次提醒，轮次继续跑
			// （对齐原版 ZCode 的「tool call 数量不设硬停止条件」）。
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				display.Text(c, locales.SettingsSubagentsMaxStepsLabel(), display.TextProps{FontSize: FontSmall})
				ui.Row(c).Width(320).Children(func() {
					field.Input(c, &subagentFormMaxSteps, field.InputProps{
						Placeholder: locales.SettingsSubagentsMaxStepsPlaceholder(),
						Size:        theme.Small,
					})
				})
			})

			// 注入工作区 AGENTS.md
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				display.Text(c, locales.SettingsSubagentsInjectAgentsMd(), display.TextProps{FontSize: FontSmall})
				choice.Switch(c, &subagentFormInjectMd, choice.SwitchProps{Size: theme.Small})
			})

			// 系统提示词
			display.Text(c, locales.SettingsSubagentsSystemPromptLabel(), display.TextProps{FontSize: FontSmall, Strong: true})
			field.TextArea(c, &subagentFormPrompt, field.TextAreaProps{
				Variant: field.InputOutlined,
				MinRows: 4,
				MaxRows: 10,
			}).FillWidth().Label(locales.SettingsSubagentsSystemPrompt())

			// 操作按钮
			ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
				cancelBtn := action.Button(c, locales.SettingsSubagentsCancel(), action.ButtonProps{Size: theme.Small})
				if cancelBtn.Clicked() {
					subagentFormOpen = false
					subagentFormError = ""
				}

				saveBtn := action.Button(c, locales.SettingsSubagentsSave(), action.ButtonProps{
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
