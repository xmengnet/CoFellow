package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"zcode-go/internal/tools"
)

// builtinSkillInfo 内置工具与技能元数据
type builtinSkillInfo struct {
	Name       string
	Category   string
	Desc       string
	Icon       func() *ui.SVG
	Badge      string
	BadgeColor display.TagColor
}

// resolveToolIcon 将工具元数据中声明的图标名称解析为对应的 Lucide 图标函数
func resolveToolIcon(icon string) func() *ui.SVG {
	switch icon {
	case "file-text":
		return lucide.FileText
	case "file-plus":
		return lucide.FilePlus
	case "file-pen", "pencil":
		return lucide.Pencil
	case "diff", "file-diff":
		return lucide.FileDiff
	case "terminal":
		return lucide.Terminal
	case "file-search", "folder-search":
		return lucide.FolderSearch
	case "search":
		return lucide.Search
	case "compass":
		return lucide.Compass
	case "check-circle", "check-check":
		return lucide.CheckCheck
	case "help-circle", "message-square-quote":
		return lucide.MessageSquareQuote
	case "list-todo":
		return lucide.ListTodo
	case "list-ordered", "check-square":
		return lucide.CheckSquare
	case "bot":
		return lucide.Bot
	case "message-square", "send":
		return lucide.Send
	case "circle-stop":
		return lucide.CircleStop
	case "clock":
		return lucide.Clock
	case "calendar-days":
		return lucide.CalendarDays
	case "calendar-x-2":
		return lucide.CalendarX2
	case "moon":
		return lucide.Moon
	case "globe":
		return lucide.Globe
	case "sparkles":
		return lucide.Sparkles
	default:
		return lucide.Wrench
	}
}

// deriveToolBadge 根据工具的只读/高危与名称特性派生徽章与颜色
func deriveToolBadge(meta tools.ToolMetadata) (string, display.TagColor) {
	switch meta.Name {
	case "bash":
		return "系统执行", display.TagError
	case "write":
		return "写入", display.TagWarning
	case "edit":
		return "修改", display.TagWarning
	case "EnterPlanMode":
		return "只读规划", display.TagProcessing
	case "ExitPlanMode":
		return "人机决策", display.TagWarning
	case "AskUserQuestion":
		return "交互提问", display.TagProcessing
	case "TodoWrite":
		return "状态跟踪", display.TagProcessing
	case "Agent":
		return "智能体派生", display.TagBlue
	case "SendMessage":
		return "协同通信", display.TagProcessing
	case "TaskStop":
		return "任务管控", display.TagWarning
	case "CronCreate":
		return "定时调度", display.TagProcessing
	case "CronDelete":
		return "任务删除", display.TagWarning
	case "OffPeakCreate":
		return "闲时调度", display.TagProcessing
	case "Skill":
		return "流程技能", display.TagSuccess
	default:
		if meta.ReadOnly {
			return "只读", display.TagSuccess
		}
		if meta.Destructive {
			return "高危写入", display.TagError
		}
		return "执行", display.TagWarning
	}
}

// getBuiltinToolList 从运行时或 DefaultBuiltinToolCatalog 反射获取当前内置工具与技能列表，杜绝 UI 硬编码
func (app *ChatApp) getBuiltinToolList() []builtinSkillInfo {
	var metaList []tools.ToolMetadata
	if app != nil && app.BuiltinToolCatalog != nil {
		metaList = app.BuiltinToolCatalog()
	}
	if len(metaList) == 0 {
		metaList = tools.DefaultBuiltinToolCatalog()
	}
	res := make([]builtinSkillInfo, 0, len(metaList))
	for _, m := range metaList {
		badge, color := deriveToolBadge(m)
		desc := m.Description
		if m.Name == "web_fetch" && !strings.HasPrefix(desc, "WebFetch") {
			desc = "WebFetch：" + desc
		}
		res = append(res, builtinSkillInfo{
			Name:       m.Name,
			Category:   m.Category,
			Desc:       desc,
			Icon:       resolveToolIcon(m.Icon),
			Badge:      badge,
			BadgeColor: color,
		})
	}
	return res
}

var (
	skillSearchQuery    string
	skillFilterScope    string = "user" // "user" | "project"
	selectedProjectID   string          // 选中的项目 ID
	selectedProjectName string          // 选中的项目名称
	scopeMenuOpen       bool            // 顶部作用域下拉菜单是否展开
	showProjectSubmenu  bool            // 是否展开右侧项目二级列表
	projectSearchQuery  string          // 项目二级搜索输入词
	disabledSkillsMap   = make(map[string]bool)
)

// IsSkillEnabled 检查指定技能或工具是否处于开启状态（默认开启）
func (app *ChatApp) IsSkillEnabled(name string) bool {
	return !disabledSkillsMap[name]
}

// ToggleSkill 切换指定技能或工具的开启/停用状态
func (app *ChatApp) ToggleSkill(name string) {
	disabledSkillsMap[name] = !disabledSkillsMap[name]
}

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
	showProjectSubmenu = false
}

// GetSkillScope 获取当前作用域信息
func (app *ChatApp) GetSkillScope() (scope, projectID, projectName string) {
	return skillFilterScope, selectedProjectID, selectedProjectName
}

// SetScopeMenuOpen 设置作用域下拉菜单展开状态
func (app *ChatApp) SetScopeMenuOpen(open bool) {
	scopeMenuOpen = open
}

// ReloadSkills 重新扫描并刷新技能目录
func (app *ChatApp) ReloadSkills() {
	if app.OnSkillsReload != nil {
		app.OnSkillsReload()
	}
	app.StatusMessage = "技能目录已重新扫描"
}

// DeleteSkill 删除指定自定义技能
func (app *ChatApp) DeleteSkill(name, path string) {
	if app.OnSkillDelete != nil {
		if err := app.OnSkillDelete(name, path); err == nil {
			app.ReloadSkills()
			app.StatusMessage = "已删除技能: " + name
			return
		}
	}
	if path != "" {
		dir := filepath.Dir(path)
		if strings.HasSuffix(filepath.Base(path), "SKILL.md") && dir != "" && dir != "/" {
			_ = os.RemoveAll(dir)
			app.ReloadSkills()
			app.StatusMessage = "已删除技能: " + name
			return
		}
	}
	app.StatusMessage = "技能路径已复制: " + path
}

// OpenSkillCreator 进入新建技能会话草稿流（对齐原版图二）
func (app *ChatApp) OpenSkillCreator() {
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
	app.Input = "/skill-creator "
	app.pendingCaret = len(app.Input)
	app.pendingCaretSet = true
	app.StatusMessage = "使用 skill-creator 创建新技能"
}

// skillMatchesFilter 过滤辅助函数：名称或说明包含搜索词
func skillMatchesFilter(name, desc, query string) bool {
	if query == "" {
		return true
	}
	q := strings.ToLower(strings.TrimSpace(query))
	return strings.Contains(strings.ToLower(name), q) || strings.Contains(strings.ToLower(desc), q)
}

// skillMatchesScope 过滤辅助函数：匹配当前选定的作用域（用户 vs 项目）
func (app *ChatApp) skillMatchesScope(item SkillItem) bool {
	if skillFilterScope == "project" && selectedProjectID != "" {
		p := app.GetProject(selectedProjectID)
		if p != nil && p.Path != "" {
			// 项目级技能：路径必须属于该项目
			return strings.HasPrefix(item.Path, p.Path)
		}
		return false
	}
	// 默认用户级作用域：显示非特定项目内部路径或全局技能
	return true
}

// renderSettingsSkills 技能分区（原版 ZCode 1:1 对齐高保真界面）
func (app *ChatApp) renderSettingsSkills(c *ui.Context, tk *theme.Tokens) {
	app.settingsScrollBody(c, func() {
		// 页面大标题（原版图一简洁无副标题排版）
		settingsPageIntro(c, "技能", "")

		// 收集已加载的外部技能
		var allCustomSkills []SkillItem
		if app.SkillCatalog != nil {
			for _, s := range app.SkillCatalog() {
				if app.skillMatchesScope(s) {
					allCustomSkills = append(allCustomSkills, s)
				}
			}
		}

		// 区分「浏览器操作」与「已安装扩展」技能
		var browserSkills []SkillItem
		var installedSkills []SkillItem
		for _, s := range allCustomSkills {
			lowerName := strings.ToLower(s.Name)
			lowerDesc := strings.ToLower(s.Description)
			if strings.Contains(lowerName, "browser") || strings.Contains(lowerName, "web") ||
				strings.Contains(lowerDesc, "browser") || strings.Contains(lowerDesc, "chrome") {
				browserSkills = append(browserSkills, s)
			} else {
				installedSkills = append(installedSkills, s)
			}
		}

		// 计算当前可用总技能数量
		totalSkillCount := len(allCustomSkills)
		builtinTools := app.getBuiltinToolList()
		if skillFilterScope != "project" {
			totalSkillCount += len(builtinTools) + 1
		}

		// 1. 顶栏：作用域切换 + 技能总数计数 + 搜索输入框（原版图一布局）
		app.renderSkillToolbar(c, tk, totalSkillCount)

		// 2. 技能扫描目录（保留工作区、工作区私有、用户级路径与复制功能）
		app.renderSkillDirectoriesGroup(c, tk)

		// 3. 已安装技能列表 (Installed Skills)
		app.renderSkillCategoryGroup(c, tk, "已安装", installedSkills, true)

		// 4. 浏览器操作技能 (Browser Actions)
		if len(browserSkills) > 0 || app.matchesQuery("browser", "浏览器操作") {
			app.renderSkillCategoryGroup(c, tk, "浏览器操作", browserSkills, false)
		}

		// 5. 内置核心工具分类 (Built-in Skills & Tools)
		if skillFilterScope != "project" {
			app.renderBuiltinToolsGroup(c, tk)
		}

		// 6. 网络与信息检索（规划中）
		if skillFilterScope != "project" {
			app.renderPlannedWebToolsGroup(c, tk)
		}
	})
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

// renderSkillToolbar 渲染顶栏：[💻 本机 · 用户 ∨] 技能 49     [Q 搜索技能...]（图一布局与二级下拉）
func (app *ChatApp) renderSkillToolbar(c *ui.Context, tk *theme.Tokens, totalCount int) {
	scopeLabel := "💻 本机 · 用户"
	if skillFilterScope == "project" && selectedProjectName != "" {
		scopeLabel = "📁 项目 · " + selectedProjectName
	}

	ui.Column(c).FillWidth().Gap(8).Padding(4, 0, 10, 0).Children(func() {
		// 顶栏主行：左侧胶囊 + 统计，右侧搜索框
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(16).Children(func() {
			// 左侧：作用域胶囊下拉 + 数量统计
			ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
				scopeBtn := ui.ButtonBase(c).Height(30).Radius(15).Padding(0, 12).
					Background(tk.BgElevated).Border(1, tk.BorderSecondary).
					AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer).Label("Skill Scope: " + scopeLabel)
				if scopeBtn.Hovered() || scopeMenuOpen {
					scopeBtn.Background(tk.FillSecondary)
				}
				scopeBtn.Children(func() {
					display.Text(c, scopeLabel, display.TextProps{FontSize: FontBody})
					chevron := display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: 12}).TextColor(tk.TextTertiary)
					if scopeMenuOpen {
						chevron.Rotate(180)
					}
				})
				if scopeBtn.Clicked() {
					scopeMenuOpen = !scopeMenuOpen
					if !scopeMenuOpen {
						showProjectSubmenu = false
					}
				}

				// 竖线分隔符（1:1 对齐原版图一）
				ui.Box(c).Width(1).Height(14).Background(tk.BorderSecondary).Margin(0, 2)

				// 技能总数徽标
				display.Text(c, fmt.Sprintf("技能 %d", totalCount), display.TextProps{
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
						Placeholder: "搜索技能...",
						Prefix:      lucide.Search(),
					}).Label("搜索技能")
				})
			})
		})

		// 图一：作用域二级下拉选择菜单浮层 (本机·用户 vs 项目列表搜索)
		if scopeMenuOpen {
			app.renderScopeDropdownMenu(c, tk)
		}
	})
}

// renderScopeDropdownMenu 渲染图一中的二级下拉菜单
func (app *ChatApp) renderScopeDropdownMenu(c *ui.Context, tk *theme.Tokens) {
	ui.Row(c).Radius(tk.BorderRadiusLG).Background(tk.BgElevated).
		Border(1, tk.BorderSecondary).Shadow(0, 6, 20, 0, ui.RGBA(0, 0, 0, 0.14)).
		Padding(6).Gap(0).Children(func() {
		// 左列：主菜单（本机标签、用户、项目）
		ui.Column(c).Width(160).Gap(2).Children(func() {
			display.Text(c, "本机", display.TextProps{
				Type:     display.TextSecondary,
				FontSize: FontCaption,
			}).Padding(4, 8)

			// 👤 用户
			isUserSelected := skillFilterScope == "user" || skillFilterScope == ""
			userRow := ui.ButtonBase(c).Height(34).Radius(tk.BorderRadiusSM).Padding(0, 8).
				AlignItems(ui.Center).Justify(ui.SpaceBetween).Cursor(ui.CursorPointer).Label("Scope: 用户")
			if isUserSelected {
				userRow.Background(tk.FillTertiary)
			} else if userRow.Hovered() {
				userRow.Background(tk.FillQuaternary)
			}
			userRow.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					display.Icon(c, lucide.User(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
					display.Text(c, "用户", display.TextProps{FontSize: FontBody})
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
				showProjectSubmenu = false
			}

			// 📁 项目
			isProjectActive := skillFilterScope == "project" || showProjectSubmenu
			projectCount := len(app.Projects)
			projectRow := ui.ButtonBase(c).Height(34).Radius(tk.BorderRadiusSM).Padding(0, 8).
				AlignItems(ui.Center).Justify(ui.SpaceBetween).Cursor(ui.CursorPointer).Label("Scope: 项目")
			if isProjectActive {
				projectRow.Background(tk.FillTertiary)
			} else if projectRow.Hovered() {
				projectRow.Background(tk.FillQuaternary)
			}
			projectRow.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					display.Icon(c, lucide.Folder(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
					display.Text(c, "项目", display.TextProps{FontSize: FontBody})
				})
				ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
					display.Text(c, fmt.Sprintf("%d", projectCount), display.TextProps{
						Type:     display.TextSecondary,
						FontSize: FontSmall,
					})
					display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: 12}).TextColor(tk.TextTertiary)
				})
			})
			if projectRow.Clicked() || projectRow.Hovered() {
				showProjectSubmenu = true
			}
		})

		// 右列：项目二级菜单（仅在展开项目时渲染）
		if showProjectSubmenu {
			ui.Box(c).Width(1).FillHeight().Background(tk.FillSecondary).Margin(0, 4)

			ui.Column(c).Width(220).Gap(6).Padding(4).Children(func() {
				// 搜索项目输入框
				field.Input(c, &projectSearchQuery, field.InputProps{
					Variant:     field.InputFilled,
					Size:        theme.Small,
					Placeholder: "搜索项目",
					Prefix:      lucide.Search(),
				}).Label("搜索项目")

				// 滚动项目列表
				ui.Scroll(c).Vertical().MaxHeight(220).Children(func() {
					ui.Column(c).FillWidth().Gap(2).Children(func() {
						matchCount := 0
						for _, p := range app.Projects {
							project := p
							if projectSearchQuery != "" && !strings.Contains(strings.ToLower(project.Name), strings.ToLower(projectSearchQuery)) {
								continue
							}
							matchCount++
							isCur := selectedProjectID == project.ID
							pRow := ui.ButtonBase(c).Height(32).Radius(tk.BorderRadiusSM).Padding(0, 8).
								AlignItems(ui.Center).Justify(ui.SpaceBetween).Cursor(ui.CursorPointer).Label("ProjectItem:" + project.Name)
							if isCur {
								pRow.Background(tk.FillTertiary)
							} else if pRow.Hovered() {
								pRow.Background(tk.FillQuaternary)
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
								showProjectSubmenu = false
							}
						}
						if matchCount == 0 {
							ui.Row(c).Padding(8, 6).Children(func() {
								display.Text(c, "未找到匹配项目", display.TextProps{
									Type: display.TextSecondary, FontSize: FontSmall,
								})
							})
						}
					})
				})
			})
		}
	})
}

// renderSkillDirectoriesGroup 渲染技能扫描目录（保留原版目录展示与复制功能）
func (app *ChatApp) renderSkillDirectoriesGroup(c *ui.Context, tk *theme.Tokens) {
	if skillSearchQuery != "" && !app.matchesQuery("目录", "扫描", "workspace", "agents", "skills") {
		return
	}
	settingsCardGroup(c, tk, "技能扫描目录", "启动时自动加载的 SKILL.md 目录，按优先级从高到低依次扫描。", func() {
		settingsCardInfoRow(c, tk, "工作区", "<workspace>/.agents/skills", func() {
			c.WriteClipboard("<workspace>/.agents/skills")
		})
		settingsCardDivider(c, tk)
		settingsCardInfoRow(c, tk, "工作区私有", "<workspace>/.cofellow/skills", func() {
			c.WriteClipboard("<workspace>/.cofellow/skills")
		})
		settingsCardDivider(c, tk)
		userSkills := filepath.Join(app.SettingsDraft.DataDir, "skills")
		settingsCardInfoRow(c, tk, "用户级", userSkills, func() {
			c.WriteClipboard(userSkills)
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
					// 更多选项按钮（对齐原版图一 ...）
					action.ActionIcon(c, lucide.MoreHorizontal(), action.ActionIconProps{
						Size: theme.Small, Title: "更多选项",
					})

					// 刷新按钮 (⟳)
					if action.ActionIcon(c, lucide.RefreshCw(), action.ActionIconProps{
						Size: theme.Small, Title: "重新扫描技能目录",
					}).Clicked() {
						app.ReloadSkills()
					}

					// + 新建技能按钮（点击打开新会话并自动填充 /skill-creator，对齐原版图二）
					newBtn := action.Button(c, "+ 新建", action.ButtonProps{
						Size:    theme.Small,
						Variant: action.Primary,
					})
					if newBtn.Clicked() {
						app.OpenSkillCreator()
					}
				})
			}
		})

		// 卡片容器
		settingsPanel(c, tk, func() {
			if len(filtered) == 0 {
				ui.Column(c).FillWidth().Padding(settingsRowPaddingY, settingsRowPaddingX).Gap(4).Children(func() {
					display.Text(c, "未检测到该分类技能", display.TextProps{FontSize: FontBody})
					display.Text(c, "可在下方扫描目录中放置包含 SKILL.md 的技能文件夹，或点击右上角「+ 新建」让 Agent 自动创建。", display.TextProps{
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

// renderSkillItemRow 渲染单个技能条目：图标 + 标题/描述 + Switch 开关 + 删除/复制图标
func (app *ChatApp) renderSkillItemRow(c *ui.Context, tk *theme.Tokens, item SkillItem) {
	enabled := app.IsSkillEnabled(item.Name)
	path := item.Path
	desc := item.Description
	if desc == "" {
		desc = "暂无技能说明"
	}

	ui.Row(c).FillWidth().MinHeight(56).Padding(10, settingsRowPaddingX).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(14).Children(func() {
		// 左侧：浅灰圆角底座小图标 + 标题与说明
		ui.Row(c).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Center).Gap(12).Children(func() {
			// 34x34 圆角方形图标容器（对齐原版魔棒高光图标）
			ui.Box(c).Size(34, 34).Radius(8).Background(tk.FillTertiary).
				AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				iconColor := tk.TextSecondary
				if enabled {
					iconColor = tk.Primary
				}
				display.Icon(c, lucide.WandSparkles(), display.IconProps{Size: 16}).TextColor(iconColor)
			})

			// 标题与单行描述
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
				nameProps := display.TextProps{FontSize: FontBody, Strong: true, Rows: 1}
				if !enabled {
					nameProps.Type = display.TextSecondary
				}
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					display.Text(c, item.Name, nameProps)
					if !enabled {
						display.Tag(c, "已停用", display.TagProps{Size: theme.Small, Color: display.TagGray})
					}
				})

				display.Text(c, desc, display.TextProps{
					Type:     display.TextSecondary,
					FontSize: FontSmall,
					Rows:     1,
				})
			})
		})

		// 右侧操作区：Switch 开关 + 删除垃圾桶图标（对齐原版图一）
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(10).Children(func() {
			// Switch 开关控件（即时响应）
			swVal := enabled
			sw := choice.Switch(c, &swVal, choice.SwitchProps{Size: theme.Middle}).
				Label("切换 " + item.Name)
			if sw.Changed() {
				app.ToggleSkill(item.Name)
			}

			// 删除垃圾桶图标
			if path != "" {
				if action.ActionIcon(c, lucide.Trash2(), action.ActionIconProps{
					Size:  theme.Small,
					Title: "删除技能: " + item.Name,
				}).Clicked() {
					app.DeleteSkill(item.Name, path)
				}
			}
		})
	})
}

// renderBuiltinToolsGroup 渲染内置核心工具分类列表
func (app *ChatApp) renderBuiltinToolsGroup(c *ui.Context, tk *theme.Tokens) {
	builtinTools := app.getBuiltinToolList()
	var filtered []builtinSkillInfo
	for _, tool := range builtinTools {
		if skillMatchesFilter(tool.Name, tool.Desc, skillSearchQuery) ||
			skillMatchesFilter(tool.Category, "", skillSearchQuery) {
			filtered = append(filtered, tool)
		}
	}
	if len(filtered) == 0 && skillSearchQuery != "" {
		return
	}

	ui.Column(c).FillWidth().Gap(8).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Baseline).Gap(6).Children(func() {
			display.Text(c, "内置技能与核心工具", display.TextProps{FontSize: FontTitle, Strong: true})
			display.Text(c, fmt.Sprintf("%d", len(filtered)), display.TextProps{
				Type: display.TextSecondary, FontSize: FontBody,
			})
		})

		settingsPanel(c, tk, func() {
			for i, tool := range filtered {
				if i > 0 {
					settingsCardDivider(c, tk)
				}
				app.renderBuiltinToolRow(c, tk, tool)
			}
		})
	})
}

// renderBuiltinToolRow 渲染单个内置工具行：带开关和分类标签
func (app *ChatApp) renderBuiltinToolRow(c *ui.Context, tk *theme.Tokens, tool builtinSkillInfo) {
	enabled := app.IsSkillEnabled(tool.Name)

	ui.Row(c).FillWidth().MinHeight(56).Padding(10, settingsRowPaddingX).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(14).Children(func() {
		ui.Row(c).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Center).Gap(12).Children(func() {
			// 左侧图标
			ui.Box(c).Size(34, 34).Radius(8).Background(tk.FillTertiary).
				AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				iconFn := tool.Icon
				if iconFn == nil {
					iconFn = lucide.Wrench
				}
				display.Icon(c, iconFn(), display.IconProps{Size: 16}).TextColor(tk.TextSecondary)
			})

			// 工具名称、类别标签与说明
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					nameProps := display.TextProps{FontSize: FontBody, Strong: true, Code: true}
					if !enabled {
						nameProps.Type = display.TextSecondary
					}
					display.Text(c, tool.Name, nameProps)
					display.Tag(c, tool.Category, display.TagProps{Size: theme.Small, Color: display.TagGray})
					if tool.Badge != "" {
						display.Tag(c, tool.Badge, display.TagProps{Size: theme.Small, Color: tool.BadgeColor})
					}
					if !enabled {
						display.Tag(c, "已停用", display.TagProps{Size: theme.Small, Color: display.TagGray})
					}
				})

				display.Text(c, tool.Desc, display.TextProps{
					Type:     display.TextSecondary,
					FontSize: FontSmall,
					Rows:     1,
				})
			})
		})

		// 右侧开关：内置工具同样可开关控制启用与停用！
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Children(func() {
			swVal := enabled
			sw := choice.Switch(c, &swVal, choice.SwitchProps{Size: theme.Middle}).
				Label("切换 " + tool.Name)
			if sw.Changed() {
				app.ToggleSkill(tool.Name)
			}
		})
	})
}

// renderPlannedWebToolsGroup 渲染规划中的网络能力（WebSearch）
func (app *ChatApp) renderPlannedWebToolsGroup(c *ui.Context, tk *theme.Tokens) {
	if skillSearchQuery != "" && !app.matchesQuery("web", "search", "网络", "搜索") {
		return
	}

	ui.Column(c).FillWidth().Gap(8).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Baseline).Gap(6).Children(func() {
			display.Text(c, "联网搜索（规划中）", display.TextProps{FontSize: FontTitle, Strong: true})
			display.Text(c, "1", display.TextProps{
				Type: display.TextSecondary, FontSize: FontBody,
			})
		})

		settingsPanel(c, tk, func() {
			// WebSearch
			ui.Row(c).FillWidth().MinHeight(56).Padding(10, settingsRowPaddingX).
				AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(14).Children(func() {
				ui.Row(c).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Center).Gap(12).Children(func() {
					ui.Box(c).Size(34, 34).Radius(8).Background(tk.FillTertiary).
						AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						display.Icon(c, lucide.Search(), display.IconProps{Size: 16}).TextColor(tk.TextTertiary)
					})
					ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
							display.Text(c, "WebSearch", display.TextProps{FontSize: FontBody, Strong: true, Code: true})
							display.Tag(c, "联网搜索", display.TagProps{Size: theme.Small, Color: display.TagGray})
							display.Tag(c, "规划中 (B3)", display.TagProps{Size: theme.Small, Color: display.TagInfo})
						})
						display.Text(c, "接入搜索引擎 API 或免 Key 搜索源，检索实时技术文档、依赖包发布信息与网页结果。", display.TextProps{
							Type: display.TextSecondary, FontSize: FontSmall, Rows: 1,
						})
					})
				})
			})
		})
	})
}
