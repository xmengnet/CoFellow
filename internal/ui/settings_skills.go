package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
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
	"liyp.cc/cofellow/internal/skills"
	"liyp.cc/cofellow/locales"
)

var (
	skillSearchQuery    string
	skillFilterScope    string = "user" // "user" | "project"
	selectedProjectID   string          // 选中的项目 ID
	selectedProjectName string          // 选中的项目名称
	scopeMenuOpen       bool            // 顶部作用域下拉菜单是否展开
	projectSearchQuery  string          // 作用域下拉里的项目搜索词

	// skillDetailOpen/skillDetailItem 是技能详情弹窗的瞬时状态。
	// 技能正文已在 SkillCatalog 快照里，不需要再读盘。
	skillDetailOpen bool
	skillDetailItem SkillItem

	// skillDeleteOpen/skillDeleteItem 是删除确认弹窗的瞬时状态。
	skillDeleteOpen bool
	skillDeleteItem SkillItem
)

// SetSkillSearchQuery 设置搜索过滤关键字
func (app *ChatApp) SetSkillSearchQuery(q string) {
	skillSearchQuery = q
}

// SetSkillScope 设置当前作用域（"user" 或 "project"）
func (app *ChatApp) SetSkillScope(scope string, projectID, projectName string) {
	skillFilterScope = scope
	selectedProjectID = projectID
	selectedProjectName = projectName
	scopeMenuOpen = false
	if app != nil {
		app.InvalidateSkillsCache()
	}
}

// GetSkillScope 获取当前作用域信息
func (app *ChatApp) GetSkillScope() (scope, projectID, projectName string) {
	return skillFilterScope, selectedProjectID, selectedProjectName
}

// SetScopeMenuOpen 设置作用域下拉菜单展开状态
func (app *ChatApp) SetScopeMenuOpen(open bool) {
	scopeMenuOpen = open
}

// refreshSkillCatalog 重新扫描并让宿主刷新技能快照，不弹通用提示。
// 供「技能启停」这类需要自定义提示音的场景复用。
func (app *ChatApp) refreshSkillCatalog() {
	if app == nil {
		return
	}
	app.InvalidateSkillsCache()
	if app.OnSkillsReload != nil {
		app.OnSkillsReload()
	}
}

// ReloadSkills 重新扫描并刷新技能目录
func (app *ChatApp) ReloadSkills() {
	app.refreshSkillCatalog()
	app.StatusMessage = locales.SettingsSkillsRescanned()
	app.toast(feedback.ToastSuccess, locales.SettingsSkillsRescanned(), "")
}

// SetSkillEnabled 持久化单个技能的启停并立即刷新技能目录。
//
// 插件技能不提供单独开关（与原版一致）：它们随插件启停，避免出现
// 「插件已停用但技能还开着」或反过来的分裂状态。
func (app *ChatApp) SetSkillEnabled(item SkillItem, enabled bool) {
	if app == nil {
		return
	}
	if strings.TrimSpace(item.Path) == "" {
		return
	}
	if item.PluginName != "" {
		app.toast(feedback.ToastWarning, locales.SettingsSkillsPluginToggleTitle(),
			locales.SettingsSkillsPluginToggleDesc(item.PluginName))
		return
	}

	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = config.DefaultConfig()
	}
	if !cfg.SetSkillEnabled(item.Path, enabled) {
		return
	}
	if err := config.SaveConfig(cfg); err != nil {
		app.toast(feedback.ToastError, locales.SettingsSkillsSaveToggleFailed(), err.Error())
		return
	}
	// 优先把新配置快照直接交给宿主：Runtime.Config 此时可能还是旧指针，
	// 等监听器刷新会让「关掉开关后还能在 / 菜单里看到」持续近一秒。
	app.InvalidateSkillsCache()
	if app.OnSkillOverridesChanged != nil {
		app.OnSkillOverridesChanged(cfg)
	} else if app.OnSkillsReload != nil {
		app.OnSkillsReload()
	}
	if enabled {
		app.toast(feedback.ToastSuccess, locales.SettingsSkillsEnabled(), item.Name)
	} else {
		app.toast(feedback.ToastWarning, locales.SettingsSkillsDisabled(), item.Name)
	}
}

// skillAvailable 判断当前技能目录是否真的注册了指定技能。
// 技能来自工作区/用户目录，也可能被插件停用，不能仅凭硬编码命令假定存在。
func (app *ChatApp) skillAvailable(name string) bool {
	if app == nil || app.SkillCatalog == nil {
		return false
	}
	for _, item := range app.SkillCatalog() {
		if item.Name == name && !item.Disabled {
			return true
		}
	}
	return false
}

// skillCreatorAvailable 判断当前技能目录是否真的注册了 skill-creator。
func (app *ChatApp) skillCreatorAvailable() bool {
	return app.skillAvailable("skill-creator")
}

// OpenSkillCreator 进入新建技能会话草稿流（对齐原版图二）
func (app *ChatApp) OpenSkillCreator() {
	if app == nil {
		return
	}
	if !app.skillCreatorAvailable() {
		app.StatusMessage = locales.SettingsSkillsCreatorDisabled()
		app.toast(feedback.ToastWarning, locales.SettingsSkillsCreatorDisabled(), locales.SettingsSkillsCreatorDisabledDesc())
		return
	}
	app.CloseSettings()
	if selectedProjectID != "" {
		p := app.GetProject(selectedProjectID)
		if p != nil {
			app.NewTaskWithProject(p.ID, p.Name, p.Path)
		} else {
			app.NewTask()
		}
	} else {
		app.NewTask()
	}
	app.Input = "$skill-creator "
	app.pendingCaret = len(app.Input)
	app.pendingCaretSet = true
	app.StatusMessage = locales.SettingsSkillsCreatorStatus()
	app.toast(feedback.ToastInfo, locales.SettingsSkillsCreatorOpened(), locales.SettingsSkillsCreatorOpenedDesc())
}

// skillMatchesFilter 过滤辅助函数：名称或说明包含搜索词
func skillMatchesFilter(name, desc, query string) bool {
	if query == "" {
		return true
	}
	q := strings.ToLower(strings.TrimSpace(query))
	return strings.Contains(strings.ToLower(name), q) || strings.Contains(strings.ToLower(desc), q)
}

// skillSourceLabel 返回技能来源的人类可读标签；插件技能由分组标题承载插件名。
func skillSourceLabel(item SkillItem) string {
	if item.PluginName != "" {
		return skills.SourcePlugin.Label()
	}
	return skills.Source(item.Source).Label()
}

// skillMatchesScope 过滤辅助函数：按技能来源的作用域过滤。
//
// 插件技能在两种作用域下都展示：它既不属于用户目录也不属于项目目录，
// 隐藏它会让用户误以为「插件装了但技能没加载」。
// Source 为空（旧快照/测试）时保持可见，避免升级后技能页突然空白。
func (app *ChatApp) skillMatchesScope(item SkillItem) bool {
	itemScope := skills.Source(item.Source).Scope()
	if itemScope == "" || itemScope == "plugin" {
		return true
	}
	switch skillFilterScope {
	case "project":
		if selectedProjectID != "" {
			p := app.GetProject(selectedProjectID)
			if p != nil && p.Path != "" && itemScope == "project" {
				// worktree 会话的项目技能落在 worktree cwd 下，不在源仓库路径里；
				// 两处都认，避免「在 worktree 里新建的项目技能在技能页看不见」。
				if strings.HasPrefix(item.Path, p.Path) {
					return true
				}
				if bound := strings.TrimSpace(app.resolveCurrentWorkspaceRoot()); bound != "" {
					return strings.HasPrefix(item.Path, bound)
				}
				return false
			}
			return itemScope == "project"
		}
		return itemScope == "project"
	default: // 用户级
		return itemScope == "user"
	}
}

// renderSettingsSkills 技能分区：只列技能，不再把运行时工具清单混进来。
//
// 对齐原版 ZCode 的技能页（SkillsSection：一个「已安装」组 + 按插件名分组）。
// 过去这里把 Registry 全量（含插件 MCP 工具）渲染成「内置工具」，装几个插件就
// 80+ 条——既不是技能，也不是用户能操作的对象。工具的归属与启停在「插件」与
// 「MCP 服务器」两页，本页只回答「我有哪些技能」。
func (app *ChatApp) renderSettingsSkills(c *ui.Context, tk *theme.Tokens) {
	app.settingsScrollBody(c, func() {
		settingsPageIntro(c, locales.SettingsSkillsTitle(), locales.SettingsSkillsIntro())

		// 收集已加载的外部技能（优先从快照缓存取，避免每帧重复重排与内存分配）
		var allCustomSkills []SkillItem
		if app.skillsCacheValid && app.cachedCustomSkills != nil {
			allCustomSkills = app.cachedCustomSkills
		} else {
			if app.SkillCatalog != nil {
				for _, s := range app.SkillCatalog() {
					if app.skillMatchesScope(s) {
						allCustomSkills = append(allCustomSkills, s)
					}
				}
			}
			sort.SliceStable(allCustomSkills, func(i, j int) bool {
				return allCustomSkills[i].Name < allCustomSkills[j].Name
			})
			if app != nil {
				app.cachedCustomSkills = allCustomSkills
				app.skillsCacheValid = true
			}
		}

		// 按归属拆分：PluginName 为空的是用户/工作区直装技能，
		// 其余按插件名成组（与原版 skill.scope=plugin 的分组同构）。
		var installedSkills []SkillItem
		pluginSkills := map[string][]SkillItem{}
		for _, s := range allCustomSkills {
			if s.PluginName == "" {
				installedSkills = append(installedSkills, s)
				continue
			}
			pluginSkills[s.PluginName] = append(pluginSkills[s.PluginName], s)
		}
		pluginNames := make([]string, 0, len(pluginSkills))
		for name := range pluginSkills {
			pluginNames = append(pluginNames, name)
		}
		sort.Strings(pluginNames)

		// 1. 顶栏：作用域切换 + 技能总数 + 搜索输入框。
		app.renderSkillToolbar(c, tk, len(allCustomSkills))

		// 2. 技能扫描目录（保留工作区、工作区私有、用户级路径与复制功能）
		app.renderSkillDirectoriesGroup(c, tk)

		// 3. 已安装技能列表 (Installed Skills)
		app.renderSkillCategoryGroup(c, tk, locales.SettingsSkillsInstalled(), installedSkills, true)

		// 4. 插件技能：每个插件一组，标题用市场里的展示名（缺失时回落插件名）。
		for _, name := range pluginNames {
			app.renderSkillCategoryGroup(c, tk, app.pluginDisplayName(name), pluginSkills[name], false)
		}
	})

	// 详情弹窗挂在滚动区之外：它是 overlay 层，不能跟着列表滚动。
	app.renderSkillDetailModal(c)
	app.renderSkillDeleteConfirm(c)
}

// renderSkillDeleteConfirm 删除非插件技能的二次确认。
func (app *ChatApp) renderSkillDeleteConfirm(c *ui.Context) {
	if !skillDeleteOpen {
		return
	}
	item := skillDeleteItem
	appConfirm(c, &skillDeleteOpen, 440, appConfirmProps{
		Title:        locales.SettingsSkillsDeleteTitle(),
		Description:  locales.SettingsSkillsDeleteConfirm(item.Name, filepath.Dir(item.Path)),
		ConfirmLabel: locales.SettingsSkillsDelete(),
		Danger:       true,
		OnConfirm: func() {
			if app.OnSkillDelete == nil {
				app.toast(feedback.ToastError, locales.SettingsSkillsDeleteFailed(), locales.SettingsSkillsDeleteUnsupported())
				return
			}
			if err := app.OnSkillDelete(item.Name, item.Path); err != nil {
				app.toast(feedback.ToastError, locales.SettingsSkillsDeleteFailed(), err.Error())
				return
			}
			app.InvalidateSkillsCache()
			if skillDetailOpen && skillDetailItem.Name == item.Name {
				skillDetailOpen = false
			}
			app.toast(feedback.ToastSuccess, locales.SettingsSkillsDeleted(), item.Name)
		},
	})
}

// renderSkillDetailModal 技能详情：名称/来源/路径/说明 + SKILL.md 正文。
//
// 正文来自 SkillCatalog 快照（加载时已读盘），因此打开详情不再做磁盘 IO；
// 用等宽字体 + 滚动区展示，避免长技能把弹窗撑出屏幕。
func (app *ChatApp) renderSkillDetailModal(c *ui.Context) {
	if !skillDetailOpen {
		return
	}
	item := skillDetailItem

	appModal(c, &skillDetailOpen, 720, func() {
		ui.Column(c).FillWidth().Gap(12).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Start).Justify(ui.SpaceBetween).Gap(12).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
					display.Text(c, item.Name, display.TextProps{FontSize: FontTitle, Strong: true})
					display.Text(c, item.Path, display.TextProps{
						FontSize: FontCaption, Type: display.TextSecondary, Code: true, Rows: 2,
					})
				})
				closeBtn := iconButton(c, lucide.X(), iconButtonProps{
					Label: locales.SettingsSkillsCloseDetail(), Tip: locales.SettingsSkillsClose(), Size: iconBtnSmall,
				})
				if closeBtn.Clicked() {
					skillDetailOpen = false
				}
			})

			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				if label := skillSourceLabel(item); label != "" {
					display.Tag(c, label, display.TagProps{Size: theme.Small, Variant: display.TagBorderless})
				}
				if item.PluginName != "" {
					display.Tag(c, item.PluginName, display.TagProps{Size: theme.Small, Color: display.TagGray})
					display.Tag(c, locales.SettingsSkillsFollowPlugin(), display.TagProps{Size: theme.Small, Color: display.TagGray})
				} else if !item.Disabled {
					display.Tag(c, locales.SettingsSkillsEnabled(), display.TagProps{Size: theme.Small, Color: display.TagGreen})
				} else {
					display.Tag(c, locales.SettingsSkillsDisabled(), display.TagProps{Size: theme.Small, Color: display.TagGray})
				}
			})

			if item.Description != "" {
				display.Text(c, item.Description, display.TextProps{
					FontSize: FontSmall, Type: display.TextSecondary,
				})
			}

			body := item.Content
			if strings.TrimSpace(body) == "" {
				body = locales.SettingsSkillsNoBody()
			}
			layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical}, func() {
				display.Text(c, body, display.TextProps{FontSize: FontSmall, Code: true})
			}).MaxHeight(420)

			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.End).Gap(10).Children(func() {
				if action.Button(c, locales.SettingsSkillsOpenDirectory(), action.ButtonProps{
					Variant: action.Default, Size: theme.Middle,
				}).Clicked() {
					openInFileManager(item.Path)
				}
				if action.Button(c, locales.SettingsSkillsClose(), action.ButtonProps{
					Variant: action.Default, Size: theme.Middle,
				}).Clicked() {
					skillDetailOpen = false
				}
			})
		})
	})
}

// pluginDisplayName 把插件名解析成市场里的展示名（"PDF" 而不是 "pdf"）。
//
// 目录快照可能还没载入（插件页从未打开过），因此必须有回落：
// 找不到展示名时直接显示插件名，绝不显示空标题。
func (app *ChatApp) pluginDisplayName(pluginName string) string {
	if pluginName == "" {
		return ""
	}
	// 内置插件不在市场目录里，但技能页的分组标题需要人类可读名称。
	if pluginName == "cofellow-guide" {
		return "CoFellow 使用指南"
	}
	if pluginName == "cofellow-search" {
		return "CoFellow 联网搜索"
	}
	if pluginName == "cofellow-plugin-creator" {
		return "CoFellow 插件生成器"
	}
	if pluginName == "cofellow-skill-creator" {
		return "CoFellow 技能生成器"
	}
	// 只读本地快照：分组标题只需要展示名，打开设置不该触发市场目录的网络拉取。
	app.initPluginStoreLocal()
	for _, cat := range app.PluginStoreState.Catalogs {
		for _, entry := range cat.Catalog.Plugins {
			if entry.Name != pluginName {
				continue
			}
			if display := displayNameOf(entry); display != "" {
				return display
			}
		}
	}
	return pluginName
}

// matchesQuery 检查是否命中当前搜索词
func (app *ChatApp) matchesQuery(words ...string) bool {
	q := strings.ToLower(strings.TrimSpace(skillSearchQuery))
	if q == "" {
		return true
	}
	for _, w := range words {
		if strings.Contains(strings.ToLower(w), q) {
			return true
		}
	}
	return false
}

// renderSkillToolbar 渲染顶栏：[本机 · 用户] 技能 49 [搜索技能]。
func (app *ChatApp) renderSkillToolbar(c *ui.Context, tk *theme.Tokens, totalCount int) {
	scopeLabel := locales.SettingsSkillsScopeLocalUser()
	scopeIcon := lucide.Monitor
	if skillFilterScope == "project" && selectedProjectName != "" {
		scopeLabel = locales.SettingsSkillsScopeLocalPrefix() + selectedProjectName
		scopeIcon = lucide.Folder
	}

	ui.Column(c).FillWidth().Gap(8).Padding(4, 0, 10, 0).Children(func() {
		// 顶栏主行：左侧胶囊 + 统计，右侧搜索框
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(16).Children(func() {
			// 左侧：作用域胶囊下拉 + 数量统计
			ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
				scopeBtn := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
					Variant: action.Filled, Size: theme.Middle,
				}).Label("Skill Scope: " + scopeLabel)
				if scopeMenuOpen {
					scopeBtn.Background(tk.FillSecondary)
				}
				scopeBtn.Children(func() {
					display.Icon(c, scopeIcon(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
					display.Text(c, scopeLabel, display.TextProps{FontSize: FontBody})
					chevron := display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: 12}).TextColor(tk.TextTertiary)
					if scopeMenuOpen {
						chevron.Rotate(180)
					}
				})
				if scopeBtn.Clicked() {
					scopeMenuOpen = !scopeMenuOpen
				}

				// 浮层弹窗：使用 ui.PopoverBase 锚定在 scopeBtn 下方悬浮弹出，不挤压主内容区域
				ui.PopoverBase(c, scopeBtn, &scopeMenuOpen, func(panel ui.Element) {
					panel.AttachTo(scopeBtn, ui.AnchorBottomStart, ui.AnchorTopStart).
						Margin(6, 0, 0, 0).AttachedOrigin()
					styleSettingsPopover(panel, tk, settingsPopoverStyle{})

					panel.Children(func() {
						app.renderScopeDropdownContent(c, tk)
					})
				})

				// 竖线分隔符（1:1 对齐原版图一）
				ui.Box(c).Width(1).Height(14).Background(tk.BorderSecondary).Margin(0, 2)

				// 技能总数徽标
				display.Text(c, locales.SettingsSkillsCount(totalCount), display.TextProps{
					Type:     display.TextSecondary,
					FontSize: FontBody,
				})
			})

			// 右侧：搜索技能输入框（对齐原版圆角搜索框）
			ui.Row(c).Shrink(0).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Width(240).Children(func() {
					field.Input(c, &skillSearchQuery, field.InputProps{
						Variant:     field.InputFilled,
						Size:        formFieldSize,
						Placeholder: locales.SettingsSkillsSearchPlaceholder(),
						Prefix:      lucide.Search(),
					}).Label(locales.SettingsSkillsSearch())
				})
			})
		})
	})
}

// renderScopeDropdownContent 渲染作用域下拉：一条平铺列表（本机·用户 + 项目）。
//
// 旧实现是「左列主菜单 + hover 展开右列项目」的双栏面板：鼠标移到「项目」上
// 面板宽度会突然变宽，选中态只在左列用底色表示，看起来像「选了项目就变样」。
// 现在所有选项都在同一列里，选中统一用底色 + 勾；项目多时列表自身滚动。
func (app *ChatApp) renderScopeDropdownContent(c *ui.Context, tk *theme.Tokens) {
	isUserSelected := skillFilterScope == "user" || skillFilterScope == ""

	ui.Column(c).Width(260).Gap(6).Children(func() {
		field.Input(c, &projectSearchQuery, field.InputProps{
			Variant:     field.InputFilled,
			Size:        theme.Small,
			Placeholder: locales.SettingsSkillsSearchProject(),
			Prefix:      lucide.Search(),
		}).Label(locales.SettingsSkillsSearchProject())

		layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical}, func() {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				// 用户（本机）
				userRow := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
					Variant: action.Text, Size: theme.Middle,
				}).Justify(ui.SpaceBetween).Label(locales.SettingsSkillsScopeUserA11y())
				if isUserSelected {
					userRow.Background(tk.FillTertiary)
				}
				userRow.Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						display.Icon(c, lucide.User(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
						display.Text(c, locales.SettingsSkillsUser(), display.TextProps{FontSize: FontBody})
						display.Text(c, locales.SettingsSkillsLocal(), display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
					})
					if isUserSelected {
						display.Icon(c, lucide.Check(), display.IconProps{Size: display.IconSmall}).TextColor(tk.Primary)
					}
				})
				if userRow.Clicked() {
					skillFilterScope = "user"
					selectedProjectID = ""
					selectedProjectName = ""
					scopeMenuOpen = false
				}

				layout.Divider(c, layout.DividerProps{}).Margin(2, 0)

				display.Text(c, locales.SettingsSkillsProjectsCount(len(app.Projects)), display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption,
				}).Padding(2, 8)

				matchCount := 0
				query := strings.ToLower(strings.TrimSpace(projectSearchQuery))
				for _, p := range app.Projects {
					project := p
					if query != "" && !strings.Contains(strings.ToLower(project.Name), query) {
						continue
					}
					matchCount++
					isCur := skillFilterScope == "project" && selectedProjectID == project.ID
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
						skillFilterScope = "project"
						selectedProjectID = project.ID
						selectedProjectName = project.Name
						scopeMenuOpen = false
					}
				}
				if matchCount == 0 {
					display.Text(c, locales.SettingsSkillsNoMatchingProject(), display.TextProps{
						Type: display.TextSecondary, FontSize: FontSmall,
					}).Padding(4, 8)
				}
			})
		}).MaxHeight(260)
	})
}

// renderSkillDirectoriesGroup 渲染技能扫描目录。
//
// 顺序必须与 Runtime 的 defaultSkillSources 完全一致：
// 项目私有 > 项目通用 > 用户私有 > 用户通用，插件技能优先级最低。
// 旧实现只列 3 个目录且文案声称「按优先级从高到低」，实际启动顺序是反的，
// 用户按这里的提示放技能会得到与预期相反的结果。
func (app *ChatApp) renderSkillDirectoriesGroup(c *ui.Context, tk *theme.Tokens) {
	if skillSearchQuery != "" && !app.matchesQuery("目录", "扫描", "directory", "scan", "workspace", "agents", "skills", "cofellow") {
		return
	}

	// 按「当前显示的会话」取工作区，而不是 app.boundWorkspacePath：后者是
	// 运行时最近一次成功重绑的目录；切换会话时若引擎正忙会被跳过，于是会
	// 显示上一个项目的扫描目录。
	workspace := strings.TrimSpace(app.resolveCurrentWorkspaceRoot())
	if workspace == "" {
		workspace = "<workspace>"
	}
	userCofellow := strings.TrimSpace(app.SettingsDraft.DataDir)
	if userCofellow == "" {
		userCofellow = "<AppHome>"
	}
	userAgents := "<home>/.agents/skills"
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		userAgents = filepath.Join(home, ".agents", "skills")
	}

	settingsCardGroup(c, tk, locales.SettingsSkillsScanDirs(),
		locales.SettingsSkillsScanDirsDesc(), func() {
			settingsCardInfoRow(c, tk, locales.SettingsSkillsDirProjectPrivate(), filepath.Join(workspace, ".cofellow", "skills"), func() {
				c.WriteClipboard(filepath.Join(workspace, ".cofellow", "skills"))
			})
			settingsCardDivider(c, tk)
			settingsCardInfoRow(c, tk, locales.SettingsSkillsDirProjectShared(), filepath.Join(workspace, ".agents", "skills"), func() {
				c.WriteClipboard(filepath.Join(workspace, ".agents", "skills"))
			})
			settingsCardDivider(c, tk)
			settingsCardInfoRow(c, tk, locales.SettingsSkillsDirUserPrivate(), filepath.Join(userCofellow, "skills"), func() {
				c.WriteClipboard(filepath.Join(userCofellow, "skills"))
			})
			settingsCardDivider(c, tk)
			settingsCardInfoRow(c, tk, locales.SettingsSkillsDirUserShared(), userAgents, func() {
				c.WriteClipboard(userAgents)
			})
		})
}

// renderSkillCategoryGroup 渲染自定义/扩展技能分类组（如已安装、浏览器操作等）
func (app *ChatApp) renderSkillCategoryGroup(c *ui.Context, tk *theme.Tokens, title string, items []SkillItem, showActions bool) {
	// 搜索过滤
	var filtered []SkillItem
	for _, item := range items {
		if skillMatchesFilter(item.Name, item.Description, skillSearchQuery) {
			filtered = append(filtered, item)
		}
	}
	if len(filtered) == 0 && skillSearchQuery != "" {
		return
	}

	// 标题行：左侧「分类名 数量」，右侧操作按钮栏 [⟳] [+ 新建]（对齐原版图一与图二）
	ui.Column(c).FillWidth().Gap(8).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Row(c).AlignItems(ui.Baseline).Gap(6).Children(func() {
				display.Text(c, title, display.TextProps{FontSize: FontTitle, Strong: true})
				display.Text(c, fmt.Sprintf("%d", len(filtered)), display.TextProps{
					Type: display.TextSecondary, FontSize: FontBody,
				})
			})

			if showActions {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					// 刷新按钮 (⟳)
					if action.ActionIcon(c, lucide.RefreshCw(), action.ActionIconProps{
						Size: theme.Small, Title: locales.SettingsSkillsRescan(),
					}).Clicked() {
						app.ReloadSkills()
					}

					// skill-creator 只有在当前 SkillCatalog 中真实存在时才展示入口，
					// 否则预填的 $skill-creator 会被当成普通文本发给模型。
					if app.skillCreatorAvailable() {
						newBtn := action.Button(c, locales.SettingsSkillsNew(), action.ButtonProps{
							Size:    theme.Small,
							Variant: action.Primary,
						})
						if newBtn.Clicked() {
							app.OpenSkillCreator()
						}
					}
				})
			}
		})

		// 卡片容器
		settingsPanel(c, tk, func() {
			if len(filtered) == 0 {
				ui.Column(c).FillWidth().Padding(settingsRowPaddingY, settingsRowPaddingX).Gap(4).Children(func() {
					display.Text(c, locales.SettingsSkillsCategoryEmpty(), display.TextProps{FontSize: FontBody})
					emptyHint := locales.SettingsSkillsCategoryEmptyHint()
					if app.skillCreatorAvailable() {
						emptyHint += locales.SettingsSkillsCategoryEmptyHintCreate()
					}
					display.Text(c, emptyHint, display.TextProps{
						Type: display.TextSecondary, FontSize: FontSmall,
					})
				})
				return
			}

			for i, item := range filtered {
				if i > 0 {
					settingsCardDivider(c, tk)
				}
				app.renderSkillItemRow(c, tk, item)
			}
		})
	})
}

// renderSkillItemRow 渲染单个技能条目。
//
// 技能目录是只读来源，不提供假开关；但来源、正文与所在目录必须可查：
// 用户最常见的疑问是「这个技能从哪来」和「为什么改了不生效」。
func (app *ChatApp) renderSkillItemRow(c *ui.Context, tk *theme.Tokens, item SkillItem) {
	path := item.Path
	desc := item.Description
	if desc == "" {
		desc = locales.SettingsSkillsNoDescription()
	}

	ui.Row(c).FillWidth().MinHeight(56).Padding(10, settingsRowPaddingX).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(14).Children(func() {
		// 左侧：浅灰圆角底座小图标 + 标题与说明
		ui.Row(c).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Center).Gap(12).Children(func() {
			// 34x34 圆角方形图标容器（对齐原版魔棒高光图标）
			ui.Box(c).Size(34, 34).Radius(8).Background(tk.FillTertiary).
				AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				display.Icon(c, lucide.WandSparkles(), display.IconProps{Size: 16}).TextColor(tk.Primary)
			})

			// 标题与单行描述
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					display.Text(c, item.Name, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
					if label := skillSourceLabel(item); label != "" {
						display.Tag(c, label, display.TagProps{Size: theme.Small, Variant: display.TagBorderless})
					}
				})

				display.Text(c, desc, display.TextProps{
					Type:     display.TextSecondary,
					FontSize: FontSmall,
					Rows:     1,
				})
			})
		})

		// 右侧操作区：启停 / 查看详情 / 打开目录 / 复制路径。
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
			if item.PluginName != "" {
				// 插件技能没有单独开关：启停归属插件，避免与插件状态分裂。
				display.Text(c, locales.SettingsSkillsFollowPlugin(), display.TextProps{
					FontSize: FontCaption, Type: display.TextSecondary,
				})
			} else if path != "" {
				enabled := !item.Disabled
				prevEnabled := enabled
				choice.Switch(c, &enabled, choice.SwitchProps{Size: theme.Small}).
					Label(locales.SettingsSkillsToggleA11y() + item.Name)
				if enabled != prevEnabled {
					app.SetSkillEnabled(item, enabled)
				}
			}
			if action.ActionIcon(c, lucide.Eye(), action.ActionIconProps{
				Size:  theme.Small,
				Title: locales.SettingsSkillsViewA11y() + item.Name,
			}).Clicked() {
				skillDetailItem = item
				skillDetailOpen = true
			}
			if path != "" {
				if action.ActionIcon(c, lucide.FolderOpen(), action.ActionIconProps{
					Size:  theme.Small,
					Title: locales.SettingsSkillsOpenA11y() + item.Name,
				}).Clicked() {
					openInFileManager(path)
				}
				if action.ActionIcon(c, lucide.Copy(), action.ActionIconProps{
					Size:  theme.Small,
					Title: locales.SettingsSkillsCopyPathA11y() + item.Name,
				}).Clicked() {
					c.WriteClipboard(path)
					app.StatusMessage = locales.SettingsSkillsPathCopiedStatus() + path
					app.toast(feedback.ToastSuccess, locales.SettingsSkillsPathCopied(), path)
				}
				// 插件技能只能随插件停用/卸载；用户/项目技能允许删除目录。
				if item.PluginName == "" {
					if action.ActionIcon(c, lucide.Trash2(), action.ActionIconProps{
						Size:  theme.Small,
						Title: locales.SettingsSkillsDeleteA11y() + item.Name,
					}).Clicked() {
						skillDeleteItem = item
						skillDeleteOpen = true
					}
				}
			}
		})
	})
}
