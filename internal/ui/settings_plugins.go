package ui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/plugin"
	"liyp.cc/cofellow/locales"
)

// 本文件是「设置 → 插件」页的真实列表实现（对齐原版 PluginsSection：
// 「已安装 N」+「内置 M」两组卡片，每行带启用开关、更新与卸载）。
//
// 过去这个页面只有一个「打开插件市场」按钮，用户在市场里勾选插件后回到这里
// 仍然一片空白——启用态是真实存在的（enabled_plugins.json / installed_plugins.json），
// 只是没有渲染。插件能力的启停是「Agent 能力」组里最需要一眼看清的事实，
// 因此这里用与技能页一致的卡片行呈现，而不是再让用户跳去市场页找。

// searchPluginName 是内置联网搜索插件的名字。
const searchPluginName = "cofellow-search"

// renderSettingsPlugins 插件分区：已安装与内置两组 + 运行诊断。
func (app *ChatApp) renderSettingsPlugins(c *ui.Context, tk *theme.Tokens) {
	// 列表数据来自 plugin.Store 的 EffectivePlugins：真实安装记录 + 内置 cachePath。
	// 必须先初始化，否则从未打开过市场时 store/catalogs 都是空的，
	// 页面会显示「没有插件」而实际已装了好几个（这也是旧版空白的根因之一）。
	// 用**只读本地**初始化：设置页不该在打开时联网拉市场目录。
	app.initPluginStoreLocal()

	app.settingsScrollBody(c, func() {
		settingsPageIntro(c, locales.SettingsPlugin(),
			locales.SettingsPluginsIntro())

		if app.PluginStore == nil {
			app.renderPluginSettingsActions(c, tk)
			settingsCardGroup(c, tk, locales.SettingsPlugin(), locales.SettingsPluginsStoreUninitialized(), func() {
				app.renderPluginSettingsEmpty(c, locales.SettingsPluginsReinitHint())
			})
			return
		}

		installed, builtin := app.pluginSettingsGroups()
		app.renderPluginScopeToolbar(c, tk, len(installed)+len(builtin))
		app.renderPluginSettingsActions(c, tk)

		// 两组都为空时才显示「还没有插件」的空态；只要任一组有条目就只渲染有内容的组
		// （原版同样省略空的「内置」组，避免出现一个「内置 0」的噪声区块）。
		if len(installed) == 0 && len(builtin) == 0 {
			settingsCardGroup(c, tk, locales.SettingsPlugin(), locales.SettingsPluginsEmpty(), func() {
				app.renderPluginSettingsEmpty(c, locales.SettingsPluginsEmptyHint())
			})
		} else {
			app.renderPluginSettingsGroup(c, tk, locales.SettingsPluginsInstalled(), installed, false)
			app.renderPluginSettingsGroup(c, tk, locales.SettingsPluginsBuiltin(), builtin, true)
		}

		// 运行诊断：投影失败、缺依赖、缺必填配置都按插件 ID 列在这里，
		// 与市场详情页共用同一份事实（host 注入的 PluginDiagnostics）。
		if app.PluginDiagnostics != nil {
			if app.pluginScopeDiagnosticsAvailable() {
				if diags := app.PluginDiagnostics(); len(diags) > 0 {
					app.renderPluginDiagnostics(c, diags, true)
				}
			} else {
				ui.Row(c).FillWidth().Padding(4, settingsRowPaddingX).Children(func() {
					display.Text(c, locales.SettingsPluginsDiagnosticsScopeHint(), display.TextProps{
						Type: display.TextSecondary, FontSize: FontSmall,
					})
				})
			}
		}
	})

	app.renderSearchPluginConfigModal(c, tk)
}

// renderSearchPluginConfigModal 是内置插件「CoFellow 联网搜索」的配置弹窗。
//
// 复用 WebSearch 设置页的来源列表与行为卡片：搜索来源、总开关、回退顺序、
// MCP 兜底与域名过滤都在这里，避免出现两套配置入口。
func (app *ChatApp) renderSearchPluginConfigModal(c *ui.Context, tk *theme.Tokens) {
	state := &app.SettingsDraft.WebSearchUI
	if !state.SearchModalOpen {
		return
	}
	d := &app.SettingsDraft
	tabs := []string{locales.SettingsPluginsSearchTabSources(), locales.SettingsPluginsSearchTabFetch()}
	tab := state.SearchModalTab
	if tab < 0 || tab >= len(tabs) {
		tab = 0
	}

	appModal(c, &state.SearchModalOpen, 820, func() {
		ui.Column(c).FillWidth().Gap(12).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Start).Justify(ui.SpaceBetween).Gap(12).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
					display.Text(c, locales.SettingsPluginsSearchTitle(), display.TextProps{FontSize: FontTitle, Strong: true})
					display.Text(c, locales.SettingsPluginsSearchDescription(),
						display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})
				})
				closeBtn := iconButton(c, lucide.X(), iconButtonProps{
					Label: locales.SettingsPluginsCloseSearchConfig(), Tip: locales.CommonClose(), Size: iconBtnSmall,
				})
				if closeBtn.Clicked() {
					state.SearchModalOpen = false
				}
			})

			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(12).Children(func() {
				action.Segmented(c, &tab, tabs, action.SegmentedProps{Size: theme.Middle})
				display.Text(c, locales.SettingsPluginsSearchFetchIndependent(), display.TextProps{
					FontSize: FontCaption, Type: display.TextSecondary,
				})
			})
			if tab != state.SearchModalTab {
				state.SearchModalTab = tab
			}

			layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical}, func() {
				ui.Column(c).FillWidth().Gap(12).Children(func() {
					if tab == 1 {
						app.renderWebFetchSettingsCard(c, tk, d)
						return
					}
					app.renderWebSearchProviderList(c, tk, d)
					app.renderWebSearchBehaviorCard(c, tk, d)
				})
			}).MaxHeight(560)

			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				display.Text(c, locales.SettingsPluginsCredentialsLocal(), display.TextProps{
					FontSize: FontCaption, Type: display.TextSecondary,
				})
				if action.Button(c, locales.CommonClose(), action.ButtonProps{
					Variant: action.Default, Size: theme.Middle,
				}).Clicked() {
					state.SearchModalOpen = false
				}
			})
		})
	})
}

// pluginSettingsGroups 把有效插件拆成「用户安装」与「随应用分发」两组。
//
// 内置插件不写 installed_plugins.json（见 plugin.Store.EffectivePlugins），
// 但同样可以启停，因此两组都用同一行渲染，只有「卸载」在用户插件上出现。
func (app *ChatApp) pluginSettingsGroups() (installed, builtin []plugin.EffectivePlugin) {
	if app.PluginStore == nil {
		return nil, nil
	}
	for _, p := range app.PluginStore.EffectivePluginsForWorkspace(app.pluginScopeKey()) {
		if p.Builtin {
			builtin = append(builtin, p)
			continue
		}
		installed = append(installed, p)
	}
	sort.SliceStable(installed, func(i, j int) bool { return installed[i].Name < installed[j].Name })
	sort.SliceStable(builtin, func(i, j int) bool { return builtin[i].Name < builtin[j].Name })
	return installed, builtin
}

// pluginScopeIsProject 报告设置页当前是否在查看某个项目。
func (app *ChatApp) pluginScopeIsProject() bool {
	return app.pluginScopeKind == "project" && strings.TrimSpace(app.pluginScopeProjectPath) != ""
}

// pluginScopeKey 是当前 Scope 对应的项目级覆盖键；用户 Scope 返回空。
func (app *ChatApp) pluginScopeKey() string {
	if !app.pluginScopeIsProject() {
		return ""
	}
	return plugin.NormalizeWorkspaceKey(app.pluginScopeProjectPath)
}

func (app *ChatApp) pluginScopeLabel() string {
	if app.pluginScopeIsProject() {
		name := strings.TrimSpace(app.pluginScopeProjectName)
		if name == "" {
			name = app.pluginScopeProjectPath
		}
		return locales.SettingsPluginsScopeLocal() + name
	}
	return locales.SettingsPluginsScopeLocalUser()
}

// activePluginScopeKey 是「当前显示的会话」所属项目的键。
//
// P4：正式会话的工作区在创建时固定，app.boundProjectPath 只是最近一次
// UI 重绑的目录；切会话后两者可能短暂不一致，展示与启停都应以当前会话为准。
func (app *ChatApp) activePluginScopeKey() string {
	// 草稿态没有 CurrentSession，但用户可能已经选了项目/工作区；
	// 插件诊断与启停应跟随草稿目标，而不是退回默认目录。
	if app.CurrentSession == nil {
		if app.DraftProjectID != "" {
			if p := app.GetProject(app.DraftProjectID); p != nil && strings.TrimSpace(p.Path) != "" {
				return plugin.NormalizeWorkspaceKey(p.Path)
			}
		}
		if ws := strings.TrimSpace(app.DraftWorkspacePath); ws != "" && ws != "." {
			return plugin.NormalizeWorkspaceKey(ws)
		}
	}
	return plugin.NormalizeWorkspaceKey(app.resolveCurrentProjectRoot())
}

// pluginScopeDiagnosticsAvailable 只在查看当前运行项目时展示运行诊断；
// 其它项目还没被运行时投影，展示当前诊断会误导。
func (app *ChatApp) pluginScopeDiagnosticsAvailable() bool {
	if !app.pluginScopeIsProject() {
		return true
	}
	active := app.activePluginScopeKey()
	return active != "" && active == app.pluginScopeKey()
}

func (app *ChatApp) selectPluginScopeUser() {
	app.pluginScopeKind = "user"
	app.pluginScopeProjectID = ""
	app.pluginScopeProjectName = ""
	app.pluginScopeProjectPath = ""
	app.pluginScopeMenuOpen = false
	app.pluginScopeSearch = ""
}

func (app *ChatApp) selectPluginScopeProject(p *ProjectItem) {
	if p == nil {
		return
	}
	app.pluginScopeKind = "project"
	app.pluginScopeProjectID = p.ID
	app.pluginScopeProjectName = p.Name
	app.pluginScopeProjectPath = p.Path
	app.pluginScopeMenuOpen = false
	app.pluginScopeSearch = ""
}

// renderPluginScopeToolbar 是设置 → 插件页顶部的 Scope 选择器。
func (app *ChatApp) renderPluginScopeToolbar(c *ui.Context, tk *theme.Tokens, total int) {
	scopeLabel := app.pluginScopeLabel()
	scopeIcon := lucide.Monitor
	if app.pluginScopeIsProject() {
		scopeIcon = lucide.Folder
	}

	ui.Column(c).FillWidth().Gap(8).Padding(4, 0, 10, 0).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
			scopeBtn := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
				Variant: action.Filled, Size: theme.Middle,
			}).Label("Plugin Scope: " + scopeLabel)
			if app.pluginScopeMenuOpen {
				scopeBtn.Background(tk.FillSecondary)
			}
			scopeBtn.Children(func() {
				display.Icon(c, scopeIcon(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
				display.Text(c, scopeLabel, display.TextProps{FontSize: FontBody})
				chevron := display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: 12}).TextColor(tk.TextTertiary)
				if app.pluginScopeMenuOpen {
					chevron.Rotate(180)
				}
			})
			if scopeBtn.Clicked() {
				app.pluginScopeMenuOpen = !app.pluginScopeMenuOpen
			}
			ui.PopoverBase(c, scopeBtn, &app.pluginScopeMenuOpen, func(panel ui.Element) {
				panel.AttachTo(scopeBtn, ui.AnchorBottomStart, ui.AnchorTopStart).
					Margin(6, 0, 0, 0).AttachedOrigin()
				styleSettingsPopover(panel, tk, settingsPopoverStyle{})
				panel.Children(func() {
					app.renderPluginScopeDropdownContent(c, tk)
				})
			})

			ui.Box(c).Width(1).Height(14).Background(tk.BorderSecondary).Margin(0, 2)
			display.Text(c, locales.SettingsPluginsCount(total), display.TextProps{
				Type: display.TextSecondary, FontSize: FontBody,
			})
		})

		if app.pluginScopeIsProject() {
			display.Text(c, locales.SettingsPluginsProjectScopeHint(),
				display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
		}
	})
}

// renderPluginScopeDropdownContent 渲染 Scope 下拉：本机用户 + 项目列表。
// 视觉与技能页的项目选择器一致，但状态属于 ChatApp，不用包级全局变量。
func (app *ChatApp) renderPluginScopeDropdownContent(c *ui.Context, tk *theme.Tokens) {
	isUserSelected := !app.pluginScopeIsProject()

	ui.Column(c).Width(260).Gap(6).Children(func() {
		field.Input(c, &app.pluginScopeSearch, field.InputProps{
			Variant:     field.InputFilled,
			Size:        theme.Small,
			Placeholder: locales.SettingsPluginsSearchProject(),
			Prefix:      lucide.Search(),
		}).Label(locales.SettingsPluginsSearchProject())

		layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical}, func() {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				userRow := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
					Variant: action.Text, Size: theme.Middle,
				}).Justify(ui.SpaceBetween).Label("Plugin Scope: " + locales.SettingsPluginsScopeUser())
				if isUserSelected {
					userRow.Background(tk.FillTertiary)
				}
				userRow.Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						display.Icon(c, lucide.User(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
						display.Text(c, locales.SettingsPluginsScopeUser(), display.TextProps{FontSize: FontBody})
						display.Text(c, locales.SettingsPluginsScopeLocalLabel(), display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
					})
					if isUserSelected {
						display.Icon(c, lucide.Check(), display.IconProps{Size: display.IconSmall}).TextColor(tk.Primary)
					}
				})
				if userRow.Clicked() {
					app.selectPluginScopeUser()
				}

				layout.Divider(c, layout.DividerProps{}).Margin(2, 0)
				display.Text(c, locales.SettingsPluginsProjectsCount(len(app.Projects)), display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption,
				}).Padding(2, 8)

				matchCount := 0
				query := strings.ToLower(strings.TrimSpace(app.pluginScopeSearch))
				for _, p := range app.Projects {
					project := p
					if project == nil {
						continue
					}
					if query != "" && !strings.Contains(strings.ToLower(project.Name), query) {
						continue
					}
					matchCount++
					isCur := app.pluginScopeIsProject() && app.pluginScopeProjectID == project.ID
					pRow := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
						Variant: action.Text, Size: theme.Middle,
					}).Justify(ui.SpaceBetween).Label("ProjectItem:" + project.Name)
					if isCur {
						pRow.Background(tk.FillTertiary)
					}
					pRow.Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
							display.Icon(c, lucide.Folder(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
							display.Text(c, project.Name, display.TextProps{FontSize: FontSmall, Rows: 1})
						})
						if isCur {
							display.Icon(c, lucide.Check(), display.IconProps{Size: display.IconSmall}).TextColor(tk.Primary)
						}
					})
					if pRow.Clicked() {
						app.selectPluginScopeProject(project)
					}
				}
				if matchCount == 0 {
					display.Text(c, locales.SettingsPluginsNoMatchingProject(), display.TextProps{
						Type: display.TextSecondary, FontSize: FontSmall,
					}).Padding(4, 8)
				}
			})
		}).MaxHeight(260)
	})
}

// renderPluginSettingsActions 顶部动作行：进入市场 / 从外部 Agent 导入。
func (app *ChatApp) renderPluginSettingsActions(c *ui.Context, tk *theme.Tokens) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		browse := app.pluginSettingsButton(c, tk, locales.ShellPluginMarket(), lucide.Store, true)
		if browse.Clicked() {
			app.CloseSettings()
			app.OpenPluginStore()
		}
		importBtn := app.pluginSettingsButton(c, tk, locales.SettingsPluginsImportExternal(), lucide.Download, false)
		if importBtn.Clicked() {
			app.CloseSettings()
			app.OpenPluginStore()
			app.ScanExternalAgents()
		}
		ui.Spacer(c)
		refresh := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
			Variant: action.Filled, Size: theme.Middle,
		}).Label(locales.SettingsPluginsRefreshList())
		refresh.Children(func() {
			display.Icon(c, lucide.RefreshCw(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
			display.Text(c, locales.CommonRefresh(), display.TextProps{FontSize: FontSmall})
		})
		if refresh.Clicked() {
			// 重新读盘：外部工具改动安装记录/启用态后，本页要立刻反映真实状态。
			app.ReloadCatalogs()
			app.flashSuccess(locales.SettingsPluginsRefreshed(), "")
		}
	})
}

// pluginSettingsButton 页内主/次按钮（与插件市场顶栏保持同一视觉语言）。
func (app *ChatApp) pluginSettingsButton(c *ui.Context, tk *theme.Tokens, label string, icon func() *ui.SVG, primary bool) ui.Element {
	variant := action.Filled
	foreground := tk.Text
	if primary {
		variant = action.Primary
		foreground = tk.PrimaryForeground
	}
	btn := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
		Variant: variant, Size: theme.Middle,
	}).Label("Plugin action " + label)
	btn.Children(func() {
		if icon != nil {
			display.Icon(c, icon(), display.IconProps{Size: display.IconSmall}).TextColor(foreground)
		}
		display.Text(c, label, display.TextProps{FontSize: FontBody}).TextColor(foreground)
	})
	return btn
}

// renderPluginSettingsGroup 一组插件行；空组直接省略，不渲染「0 条」的空卡片。
func (app *ChatApp) renderPluginSettingsGroup(c *ui.Context, tk *theme.Tokens, title string, items []plugin.EffectivePlugin, builtin bool) {
	if len(items) == 0 {
		return
	}
	ui.Column(c).FillWidth().Gap(10).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Baseline).Gap(6).Children(func() {
			settingsGroupTitle(c, title)
			display.Text(c, fmt.Sprintf("%d", len(items)), display.TextProps{
				Type: display.TextSecondary, FontSize: FontBody,
			})
		})
		settingsPanel(c, tk, func() {
			for i, p := range items {
				if i > 0 {
					settingsCardDivider(c, tk)
				}
				app.renderPluginSettingsRow(c, tk, p, builtin)
			}
		})
	})
}

// renderPluginSettingsEmpty 空组占位：说明去哪装/为什么没有。
func (app *ChatApp) renderPluginSettingsEmpty(c *ui.Context, hint string) {
	ui.Row(c).FillWidth().MinHeight(72).Padding(14, settingsRowPaddingX).
		AlignItems(ui.Center).Children(func() {
		display.Text(c, hint, display.TextProps{
			Type: display.TextSecondary, FontSize: FontSmall,
		})
	})
}

// renderPluginSettingsRow 一行插件：图标 + 名称/版本/来源/描述 + 操作。
//
// 状态事实全部来自 plugin.EffectivePlugin（与投影层同一份），因此
// 「开关显示已启用」与「工具真的注册进 Registry」不会漂移。
func (app *ChatApp) renderPluginSettingsRow(c *ui.Context, tk *theme.Tokens, p plugin.EffectivePlugin, builtin bool) {
	ui.Row(c).FillWidth().MinHeight(pluginRowHeight).Padding(10, settingsRowPaddingX).
		AlignItems(ui.Center).Gap(12).Children(func() {
		// 图标底座：沿用市场的插件图标（异步下载，缺失时用首字母占位）。
		app.renderPluginSettingsIcon(c, tk, p)

		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				display.Text(c, app.pluginDisplayName(p.Name), display.TextProps{FontSize: FontBody, Strong: true})
				if p.Version != "" {
					display.Tag(c, p.Version, display.TagProps{Size: theme.Small, Color: display.TagGray})
				}
				if builtin {
					display.Tag(c, locales.SettingsPluginsBuiltin(), display.TagProps{Size: theme.Small, Variant: display.TagBorderless})
				} else if p.Marketplace != "" {
					display.Tag(c, p.Marketplace, display.TagProps{Size: theme.Small, Variant: display.TagBorderless})
				}
				if !p.Enabled {
					display.Tag(c, locales.SettingsPluginsDisabled(), display.TagProps{Size: theme.Small, Color: display.TagGray})
				}
				if app.pluginScopeIsProject() && p.EnabledSource == "workspace" {
					display.Tag(c, locales.SettingsPluginsProjectOverride(), display.TagProps{Size: theme.Small, Color: display.TagBlue})
				}
				if p.Name == searchPluginName {
					if app.SettingsDraft.WebSearch.Enabled {
						display.Tag(c, locales.SettingsPluginsSearchOn(), display.TagProps{Size: theme.Small, Color: display.TagGreen})
					} else {
						display.Tag(c, locales.SettingsPluginsSearchOff(), display.TagProps{Size: theme.Small, Color: display.TagGray})
					}
				}
			})
			desc := app.pluginSettingsDescription(p)
			if desc != "" {
				display.Text(c, desc, display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall, Rows: 1,
				})
			}
		})

		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
			// 联网搜索插件：用户 Scope 下真开关是 WebSearch 总开关，插件本身只承载
			// 技能与配置入口；项目 Scope 下不提供全局配置，改为走下面的插件启停覆盖。
			if p.Name == searchPluginName && !app.pluginScopeIsProject() {
				if app.pluginSettingsTextButton(c, tk, locales.SettingsPluginsConfigure(), "Configure "+p.Name).Clicked() {
					app.SettingsDraft.WebSearchUI.SearchModalOpen = true
				}
				enabled := app.SettingsDraft.WebSearch.Enabled
				sw := choice.Switch(c, &enabled, choice.SwitchProps{Size: theme.Middle}).
					Label(locales.SettingsPluginsToggleSearch())
				if sw.Changed() {
					app.SettingsDraft.WebSearch.Enabled = enabled
					app.SaveSettings()
				}
				return
			}

			// 项目级覆盖：提供恢复用户默认；安装/更新/卸载仍是全局动作。
			if app.pluginScopeIsProject() && p.EnabledSource == "workspace" {
				if app.pluginSettingsTextButton(c, tk, locales.SettingsPluginsRestoreDefault(), "Restore user default "+p.Name).Clicked() {
					app.ClearPluginWorkspaceOverride(p.ID)
				}
			}
			// 更新：只有目录里存在同名条目且版本更高时才出现。
			if entry, ok := app.pluginUpdateEntry(p); ok {
				if app.pluginSettingsTextButton(c, tk, locales.SettingsPluginsUpdate(), "Update "+p.Name).Clicked() {
					app.UpdatePlugin(entry)
				}
			}
			// 卸载只对用户安装的插件开放：内置插件随应用分发，删掉也在下次启动回来。
			if !builtin {
				if app.pluginSettingsTextButton(c, tk, locales.SettingsPluginsUninstall(), "Uninstall "+p.Name).Clicked() {
					app.UninstallPlugin(p.ID)
				}
			}
			enabled := p.Enabled
			sw := choice.Switch(c, &enabled, choice.SwitchProps{Size: theme.Middle}).
				Label(locales.SettingsPluginsTogglePlugin() + p.Name)
			if sw.Changed() || enabled != p.Enabled {
				if app.pluginScopeIsProject() {
					app.TogglePluginEnableForScope(p)
				} else {
					app.TogglePluginEnable(p.ID)
				}
			}
		})
	})
}

// renderPluginSettingsIcon 34pt 图标底座。
//
// 图标来自市场目录条目（品牌图标 URL，异步下载 + 磁盘缓存，见 plugin_icon.go）；
// 没有目录快照时构造最小条目，让渲染路径回落到「分类图标 + 首字母」占位。
func (app *ChatApp) renderPluginSettingsIcon(c *ui.Context, tk *theme.Tokens, p plugin.EffectivePlugin) {
	entry, _ := app.catalogEntry(p.Marketplace, p.Name)
	if entry.Name == "" {
		entry = plugin.MarketplaceEntry{Name: p.Name, Version: p.Version}
	}
	app.renderPluginIcon(c, entry, 34, 8, 16)
}

// pluginSettingsDescription 读取插件描述：优先市场目录条目，其次来源与版本。
//
// 不每帧读插件清单：解析 plugin.json 是磁盘 IO，而列表最多十几行，
// 目录缺失时用「市场 · 版本」已足够定位。
func (app *ChatApp) pluginSettingsDescription(p plugin.EffectivePlugin) string {
	if p.Name == "cofellow-guide" {
		return locales.SettingsPluginsGuideDescription()
	}
	if p.Name == "cofellow-search" {
		return locales.SettingsPluginsSearchPluginDescription()
	}
	if p.Name == "cofellow-plugin-creator" {
		return locales.SettingsPluginsPluginCreatorDescription()
	}
	if p.Name == "cofellow-skill-creator" {
		return locales.SettingsPluginsSkillCreatorDescription()
	}
	if entry, ok := app.catalogEntry(p.Marketplace, p.Name); ok && entry.Description != "" {
		return entry.Description
	}
	if p.Marketplace != "" && p.Version != "" {
		return fmt.Sprintf("%s · %s", p.Marketplace, p.Version)
	}
	return p.Marketplace
}

// pluginUpdateEntry 判断该插件在目录里是否有更新，返回可用于更新的目录条目。
func (app *ChatApp) pluginUpdateEntry(p plugin.EffectivePlugin) (plugin.MarketplaceEntry, bool) {
	if _, ok := app.catalogEntry(p.Marketplace, p.Name); !ok {
		return plugin.MarketplaceEntry{}, false
	}
	record := plugin.InstalledPluginRecord{
		ID: p.ID, Name: p.Name, Version: p.Version, Marketplace: p.Marketplace,
	}
	return app.recordUpdateAvailable(record)
}

// pluginSettingsTextButton 行内文字按钮（次要动作，保持轻量）。
func (app *ChatApp) pluginSettingsTextButton(c *ui.Context, tk *theme.Tokens, label, accessibilityLabel string) ui.Element {
	btn := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
		Variant: action.Text, Size: theme.Small,
	}).Label(accessibilityLabel)
	btn.Children(func() {
		display.Text(c, label, display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})
	})
	return btn
}
