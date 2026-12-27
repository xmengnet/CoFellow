package ui

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/markdown"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/knowledge"
	"liyp.cc/cofellow/internal/ui/themeutil"

	"liyp.cc/cofellow/internal/ui/components"
	"liyp.cc/cofellow/locales"
)

// sidePane 右侧面板顶层渲染函数（三栏中的第三栏）
// 宽度由 sidePaneWidth(c) 换算（用户偏好 SidePaneWidth 经窗口上限收敛），收起时不渲染。
// 左缘叠加 4px 拖拽把手（见 side_pane_resize.go），与会话列右边界同源。
func (app *ChatApp) sidePane(c *ui.Context) {
	width := app.sidePaneWidth(c)
	if width <= 0 {
		return
	}
	tk := themeutil.Of(c)

	ui.Column(c).Width(width).Shrink(0).FillHeight().Clip().
		Background(tk.BgContainer).BorderWidth(0, 0, 0, 1).BorderColor(tk.BorderSecondary).Children(func() {
		// 1. 顶部 48px Tab 标签条（与会话区 Header 严格等高）
		app.sidePaneTabStrip(c)

		// 2. 标签页内容主体
		app.sidePaneContent(c)

		// 3. 左缘拖拽把手（覆盖在面板最左 4px 上，不额外占列）
		app.sidePaneResizeHandle(c)
	})
}

// 页签宽度上下限对齐原版 ZCode（packages/ui/src/app-shell/SidePaneTabTrigger.tsx:
// flex-[1_1_9.75rem] min-w-15 max-w-39）：
// 每个页签先按 156px 等宽排布，空间不足时平均收缩到 60px，
// 只有最小宽度之和仍超出可视区时才由 tab 条横向滚动承接。
//
// 为什么必须有上限：页签此前按内容自撑，一个 Windows 长路径就能把它撑到
// 400px+，后面的页签整枚被挤出面板（连同关闭按钮），用户看到的就是
// 「手动拉窄之后关闭按钮没了」。
const (
	sidePaneTabMaxWidth float32 = 156
	sidePaneTabMinWidth float32 = 60
	sidePaneTabGap      float32 = 4
	// sidePaneTabActionsWidth 是右侧动作组（+ 与收起面板两枚 24px 图标 + gap）占的宽度。
	sidePaneTabActionsWidth float32 = 2*24 + 4 + 8
)

// sidePaneHeaderRow 是侧栏内容区各视图顶栏的统一骨架：定高一行、左右内边距
// 一致、底部分隔线，且不参与纵向收缩（列里上方是固定头，下方才是滚动区）。
//
// 横向收缩纪律（与 sidePaneTabStrip 里那段注释同一套）：
//   - 标题/路径是唯一允许收缩的一项，用 Rows:1 让它在窄面板下省略；
//   - 图标、状态药丸、行数、动作按钮一律包 sidePaneHeaderChip（Shrink(0)）。
//
// 为什么必须显式写：mygo 的 flex 默认 shrink=1，按内容宽度分摊收缩量。
// 不写 Shrink(0) 时面板一窄，语言药丸会被压到 2px（肉眼几乎看不见），
// 行数没设单行还会断成「31」上「行」下两行，顶栏就成了一排碎片。
func sidePaneHeaderRow(c *ui.Context, tk *theme.Tokens) ui.Element {
	return ui.Row(c).FillWidth().Shrink(0).Padding(10, 16).AlignItems(ui.Center).Gap(8).
		BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary)
}

// sidePaneHeaderMeta 渲染顶栏元信息文字（行数、尺寸、步数、时长等）：
// 单行 + 不收缩，避免窄面板下被折行或压扁。
func sidePaneHeaderMeta(c *ui.Context, s string, p display.TextProps) ui.Element {
	if p.Rows == 0 {
		p.Rows = 1
	}
	return display.Text(c, s, p).Shrink(0)
}

// sidePaneHeaderTitle 渲染顶栏里唯一可收缩的标题/路径文本。
//
// 不加 Grow：右侧靠 ui.Spacer（Grow(1)、base 0）吸走剩余空间；
// 收缩时 Spacer 的 shrink 也是 0，压力只落在这段文字上。
func sidePaneHeaderTitle(c *ui.Context, s string, p display.TextProps) ui.Element {
	if p.Rows == 0 {
		p.Rows = 1
	}
	return display.Text(c, s, p)
}

// sidePaneHeaderChip 标记顶栏里必须保持原宽的元素（图标、药丸、按钮）。
func sidePaneHeaderChip(e ui.Element) ui.Element { return e.Shrink(0) }

// 侧栏内容区正文的统一尺度。所有视图的 body 都必须走 sidePaneBody，不得自己
// 拼 Padding/ScrollArea——此前就是各视图各写一套（8/12、10/14、12/16 三种
// 左右内边距 + Both/Vertical 两种滚动方向混用），才有「同一个面板里换页签，
// 正文左右边距和卡片宽度都在跳」的观感。
const (
	// sidePaneBodyPaddingY 是正文上下内边距。
	sidePaneBodyPaddingY float32 = 10
	// sidePaneBodyPaddingX 是正文左右内边距，与顶栏 Padding(10, 16) 的左右对齐。
	sidePaneBodyPaddingX float32 = 16
)

// sidePaneBody 是侧栏各视图正文区的统一骨架：竖向滚动 + 内容列撑满宽度。
//
// 为什么必须竖向滚动而不是 Both：ScrollBoth/ScrollHorizontal 会把内容按
// **max-content** 排版（横向滚动的前提），于是内容列宽度等于最宽那一行的
// 自然宽度，短代码卡片就缩成文字宽的一条（实测 420px 面板里只剩 207px，
// 右边空出 200px）。竖向滚动下内容列按可用宽度排版，FillWidth 才真正撑满。
//
// 需要横向溢出的代码块自己带横向滚动（code.Highlighter / 终端），
// 所以外层不需要 Both。
func (app *ChatApp) sidePaneBody(c *ui.Context, content func()) ui.Element {
	// 滚动位置按「所有者会话 + 页签」保存：切会话/切页签再回来保持进度。
	// 不传 State 时容器按节点位置自持，重建内容（如切换会话后换了一组文件）
	// 就会回到顶部。
	var state *ui.ScrollState
	if tabID := app.sidePaneScrollTabID; tabID != "" {
		if app.sidePaneScrolls == nil {
			app.sidePaneScrolls = make(map[string]*ui.ScrollState)
		}
		key := app.sidePaneOwnerKey + "|" + tabID
		state = app.sidePaneScrolls[key]
		if state == nil {
			state = &ui.ScrollState{}
			app.sidePaneScrolls[key] = state
		}
	}
	return layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical, State: state}, func() {
		ui.Column(c).FillWidth().Padding(sidePaneBodyPaddingY, sidePaneBodyPaddingX).Children(content)
	}).FillWidth().Grow(1).Basis(0).MinHeight(0)
}

// sidePaneTabStrip 48px 顶部标签条（原版 docs/ui-reference/05-side-pane.md §5）
func (app *ChatApp) sidePaneTabStrip(c *ui.Context) {
	tk := themeutil.Of(c)

	// 页签可视区宽度：面板宽 − 左右 PaddingX(8) − 右侧动作组。
	// 必须显式算出来：mygo 的 ScrollHorizontal 会把主轴设成无限宽，而原版是
	// 「外层 overflow-x-auto + 内层 w-full」—— 先用有限宽度让页签收缩，
	// 只有最小宽度之和撑不下时才滚动。不给内容行有限宽度，页签就恒为 156px，
	// 窄面板下第二个页签会被整枚裁掉（连同关闭按钮）。
	viewport := max(app.sidePaneWidth(c)-2*8-sidePaneTabActionsWidth, sidePaneTabMinWidth)
	n := float32(len(app.SidePaneTabs))
	// 内容行宽度：视口足够宽时取视口宽（页签在 156→60 之间等分收缩），
	// 最小宽度之和撑不下时取最小之和，由 ScrollHorizontal 承接滚动。
	// 上限是每个页签都排满 156px 的宽度，再多就是空白而不是拉宽页签。
	contentWidth := max(viewport, n*sidePaneTabMinWidth+max(n-1, 0)*sidePaneTabGap)
	if n > 0 {
		contentWidth = min(contentWidth, n*(sidePaneTabMaxWidth+sidePaneTabGap))
	}

	ui.Row(c).Height(SidePaneTabHeight).Shrink(0).AlignItems(ui.Center).
		PaddingX(8).BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {

		// 左侧 Tabs 区域：溢出交给横向滚动，右侧操作按钮始终留在可视区。
		ui.ScrollHorizontal(c).Shrink(0).Width(viewport).Height(SidePaneTabHeight).
			ScrollbarAxes(true, false).Children(func() {
			ui.Row(c).Width(contentWidth).Height(SidePaneTabHeight).AlignItems(ui.Center).
				Gap(sidePaneTabGap).Children(func() {
				if len(app.SidePaneTabs) == 0 {
					display.Text(c, locales.SidePaneTitle(), display.TextProps{FontSize: FontBody, Strong: true})
					return
				}
				for _, t := range app.SidePaneTabs {
					tab := t
					isActive := tab.ID == app.ActiveSidePaneTabID

					bg := ui.RGBA(0, 0, 0, 0)
					textColor := tk.TextSecondary
					if isActive {
						bg = tk.FillSecondary
						textColor = tk.Text
					}

					// Shrink(1) 必须显式写：ui.ButtonBase 默认 Shrink(0)，
					// 页签不参与收缩，窄面板下就只能被裁切。
					tabBtn := ui.ButtonBase(c).Height(30).Grow(1).Shrink(1).Basis(sidePaneTabMaxWidth).
						MinWidth(sidePaneTabMinWidth).MaxWidth(sidePaneTabMaxWidth).PaddingX(8).
						Radius(tk.BorderRadiusSM).Background(bg).AlignItems(ui.Center).
						Justify(ui.Start).Clip().Cursor(ui.CursorPointer).Label(tab.Title).
						Tooltip(tab.Title)

					tabBtn.Children(func() {
						ui.Row(c).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Center).Gap(6).Children(func() {
							renderTabIcon(c, tk, tab, textColor)

							// 标题是唯一可收缩的部分：图标与关闭按钮 Shrink(0)，
							// 否则面板变窄时 flex 会先把它们压成 0 宽，页签就
							// 只剩一截被截断的标题，✕ 消失。
							title := display.Text(c, tab.Title, display.TextProps{
								FontSize: FontSmall,
								Strong:   isActive,
								Rows:     1,
							})
							title.Grow(1).Basis(0).MinWidth(0).SingleLine().Ellipsis("…")

							if tab.Closable {
								closeBtn := iconButton(c, lucide.X(), iconButtonProps{
									Label: "Close tab", Tip: locales.SidePaneCloseTab(), Size: iconBtnSmall,
								})
								closeBtn.Shrink(0)
								if closeBtn.Clicked() {
									app.CloseSidePaneTab(tab.ID)
								}
							}
						})
					})

					if tabBtn.Clicked() {
						app.ActivateSidePaneTab(tab.ID)
					}
				}
			})
		})

		// 右侧操作按钮组：+ 打开「打开一个视面」启动页、收起面板
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(4).Children(func() {
			if action.ActionIcon(c, lucide.Plus(), action.ActionIconProps{
				Size: theme.Small, Title: locales.SidePaneOpenSurface(),
			}).Clicked() {
				app.OpenSidePaneLauncher()
			}

			// 收起面板按钮
			if action.ActionIcon(c, lucide.PanelRightClose(), action.ActionIconProps{
				Size: theme.Small, Title: "Close side pane",
			}).Clicked() {
				app.CloseSidePane()
			}
		})
	})
}

// sidePaneContent 内容区分发器
func (app *ChatApp) sidePaneContent(c *ui.Context) {
	if len(app.SidePaneTabs) == 0 || app.ActiveSidePaneTabID == "" {
		app.renderSidePaneEmptyState(c)
		return
	}

	var activeTab *SidePaneTab
	for _, t := range app.SidePaneTabs {
		if t.ID == app.ActiveSidePaneTabID {
			activeTab = t
			break
		}
	}

	if activeTab == nil {
		app.renderSidePaneEmptyState(c)
		return
	}

	// 本帧正在渲染的页签：sidePaneBody 据此取「所有者会话 + 页签」的滚动状态。
	// defer 清空，保证同一帧后续渲染（如主对话）不会误用面板的滚动状态。
	app.sidePaneScrollTabID = activeTab.ID
	defer func() { app.sidePaneScrollTabID = "" }()

	switch activeTab.Kind {
	case SidePaneTabChanges:
		app.renderChangesView(c, activeTab)
	case SidePaneTabDiff:
		app.renderDiffView(c, activeTab)
	case SidePaneTabFile:
		app.renderFileView(c, activeTab)
	case SidePaneTabFileManager:
		app.renderFileManagerView(c, activeTab)
	case SidePaneTabTerminal:
		app.renderTerminalView(c, activeTab)
	case SidePaneTabBashOutput:
		app.renderBashOutputView(c, activeTab)
	case SidePaneTabPlan:
		app.renderPlanView(c, activeTab)
	case SidePaneTabSubagent:
		app.renderSubagentView(c, activeTab)
	case SidePaneTabBuddyTask:
		app.renderBuddyTaskView(c, activeTab)
	case SidePaneTabSideChat:
		app.renderSideChatView(c, activeTab)
	case SidePaneTabTrace:
		app.renderTraceView(c, activeTab)
	case SidePaneTabKnowledgeChunks:
		app.renderKnowledgeChunksView(c, activeTab)
	case SidePaneTabBrowser:
		app.renderBrowserView(c, activeTab)
	default:
		app.renderSidePaneEmptyState(c)
	}
}

// surfaceEntry ZCode「Open a surface」启动页中的一个可打开面板条目。
// 对齐 docs/ui-reference/05-side-pane.md §6 与图六：左侧圆角图标块、标题、
// 说明文字，右侧快捷键键帽；不可用条目整体变暗且不响应点击。
type surfaceEntry struct {
	Title    string
	Desc     string
	Icon     *ui.SVG
	Key      string
	Disabled bool
	Open     func()
}

// renderSidePaneEmptyState 启动页：ZCode 风格「打开一个视面」面板清单。
// 面板为空且无激活 tab 时展示，用户可直接从清单里挑一个视面打开。
func (app *ChatApp) renderSidePaneEmptyState(c *ui.Context) {
	tk := themeutil.Of(c)

	entries := []surfaceEntry{
		{Title: locales.SidePaneSurfaceReview(), Desc: locales.SidePaneSurfaceReviewDesc(), Icon: lucide.GitCompare(), Key: "D", Open: app.OpenChangesTab},
		{
			Title: locales.SidePaneSurfaceGitGraph(), Desc: locales.SidePaneSurfaceGitGraphDesc(), Icon: lucide.GitGraph(), Key: "G",
			Open: app.OpenGitGraph,
		},
		{
			Title: locales.SidePaneSurfaceFile(), Desc: locales.SidePaneSurfaceFileDesc(), Icon: lucide.FolderOpen(), Key: "F",
			Disabled: app.composerWorkspaceRoot() == "",
			Open: func() {
				app.OpenFileManager()
			},
		},
		{
			Title: locales.SidePaneSurfaceTerminal(), Desc: locales.SidePaneSurfaceTerminalDesc(), Icon: lucide.SquareTerminal(), Key: "T",
			Open: func() {
				// 不再只是打开一个空抽屉：真的起一个 PTY shell，直接可用。
				app.EnsureTerminalSession()
				app.StatusMessage = locales.SidePaneTerminalStarted()
			},
		},
		{
			Title: locales.SidePaneSurfacePlan(), Desc: locales.SidePaneSurfacePlanDesc(), Icon: lucide.ListTodo(), Key: "P",
			Disabled: app.currentPlanCtrlLocked() == nil || !app.currentPlanCtrlLocked().IsInPlanMode(),
			Open: func() {
				if ctrl := app.currentPlanCtrlLocked(); ctrl != nil {
					planText, _, status := ctrl.GetPlan()
					app.OpenPlanTab(planText, string(status))
				}
			},
		},
	}
	// 调用轨迹只在有已落盘会话时可用：草稿态还没有模型调用。
	if app.CurrentSession != nil {
		entries = append(entries, surfaceEntry{
			Title: locales.SidePaneSurfaceTrace(), Desc: locales.SidePaneSurfaceTraceDesc(), Icon: lucide.Route(),
			Open: app.OpenCurrentTraceTab,
		})
	}
	// 辅助对话入口只在有可继承的父会话时出现（草稿态与辅助对话自身都隐藏）。
	if entry, ok := app.sideChatSurfaceEntry(); ok {
		entries = append(entries, entry)
	}

	layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical}, func() {
		ui.Column(c).FillWidth().Padding(28, 24).Gap(20).AlignItems(ui.Center).Children(func() {
			// 内容列必须是「撑满 + 上限 360」，不能固定 Width(360)：
			// 面板最窄可到 240px，固定宽度会左右同时溢出，被外层裁掉后
			// 标题与列表只剩中间一截（现场：拉窄面板后文字左半截被切）。
			// FillWidth 让它在窄面板里跟着收缩，MaxWidth 保住宽面板下的
			// 阅读宽度；居中由父列的 AlignItems(Center) 负责。
			ui.Column(c).FillWidth().MaxWidth(360).Gap(6).Children(func() {
				display.Text(c, locales.SidePaneOpenSurface(), display.TextProps{FontSize: FontTitle, Strong: true})
				display.Text(c, locales.SidePaneLauncherHint(), display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall,
				})
			})

			ui.Column(c).FillWidth().MaxWidth(360).Gap(2).Children(func() {
				for _, entry := range entries {
					e := entry
					row := ui.Row(c).FillWidth().MinHeight(40).Padding(4, 8).Radius(tk.BorderRadius).
						AlignItems(ui.Center).Gap(10)
					if !e.Disabled {
						row.Cursor(ui.CursorPointer)
						if row.Hovered() {
							row.Background(tk.FillTertiary)
						}
					}

					row.Children(func() {
						// 图标块：32px 圆角方块
						iconBox := ui.Row(c).Size(32, 32).Shrink(0).Radius(tk.BorderRadius).
							AlignItems(ui.Center).Justify(ui.Center).Background(tk.FillTertiary)
						iconBox.Children(func() {
							color := tk.Text
							if e.Disabled {
								color = tk.TextQuaternary
							}
							display.Icon(c, e.Icon, display.IconProps{Size: display.IconSmall}).TextColor(color)
						})

						ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
							titleColor, descColor := tk.Text, tk.TextSecondary
							if e.Disabled {
								titleColor, descColor = tk.TextQuaternary, tk.TextQuaternary
							}
							ui.Text(c, e.Title).FontSize(FontBody).TextColor(titleColor)
							ui.Text(c, e.Desc).FontSize(FontCaption).TextColor(descColor).SingleLine()
						})

						// 右侧快捷键键帽
						if e.Key != "" {
							keyBox := ui.Row(c).Size(20, 20).Shrink(0).Radius(4).
								AlignItems(ui.Center).Justify(ui.Center).Background(tk.FillTertiary)
							keyBox.Children(func() {
								keyColor := tk.TextTertiary
								if e.Disabled {
									keyColor = tk.TextQuaternary
								}
								ui.Text(c, e.Key).FontSize(FontCaption).TextColor(keyColor)
							})
						}
					})

					if !e.Disabled && e.Open != nil && row.Clicked() {
						e.Open()
					}
				}
			})
		})
	}).Fill()
}

// renderChangesView 全量代码变更列表与审查 (Review) - 类似 GitHub Pull Request / 原版 Review 视面
//
// itemPathOrTitle 取用于判定文件类型的路径：优先完整路径（带扩展名），
// 缺失时退回标题——变更项来自不同上游，两者总有一个可用。
func itemPathOrTitle(item *components.ArtifactItem) string {
	if item == nil {
		return ""
	}
	if strings.TrimSpace(item.Path) != "" {
		return item.Path
	}
	return item.Title
}

// renderChangesView 审查变更视图
func (app *ChatApp) renderChangesView(c *ui.Context, tab *SidePaneTab) {
	tk := themeutil.Of(c)
	changesData, _ := tab.Data.(*ChangesTabData)
	artifacts := app.Artifacts
	headerTitle := locales.SidePaneChangesTitle()
	emptyText := locales.SidePaneChangesEmpty()
	if changesData != nil && changesData.TurnScoped {
		artifacts = changesData.Items
		if changesData.Title != "" {
			headerTitle = changesData.Title
		} else {
			headerTitle = locales.SidePaneTurnChangesTitle()
		}
		emptyText = locales.SidePaneTurnChangesEmpty()
	}

	if changesData == nil {
		changesData = &ChangesTabData{
			ExpandedFiles: make(map[string]bool),
		}
		// 默认展开所有变更文件（文件数过多时展开前 5 个）
		for i, a := range artifacts {
			if i == 0 || len(artifacts) <= 5 {
				changesData.ExpandedFiles[a.ID] = true
			}
		}
		tab.Data = changesData
	} else if changesData.ExpandedFiles == nil {
		changesData.ExpandedFiles = make(map[string]bool)
	}

	totalAdd := 0
	totalDel := 0
	for _, a := range artifacts {
		add, del := calcDiffStats(a.DiffText)
		totalAdd += add
		totalDel += del
	}

	ui.Column(c).Fill().Children(func() {
		// 顶部统计栏：标题 + 增删统计 + 全部折叠/展开。只有标题可收缩。
		sidePaneHeaderRow(c, tk).Children(func() {
			sidePaneHeaderChip(display.Icon(c, lucide.GitCompare(), display.IconProps{Size: display.IconSmall}).TextColor(tk.Primary))
			sidePaneHeaderTitle(c, fmt.Sprintf("%s (%d)", headerTitle, len(artifacts)),
				display.TextProps{FontSize: FontBody, Strong: true})

			if totalAdd > 0 || totalDel > 0 {
				sidePaneHeaderChip(ui.Row(c).Gap(4)).Children(func() {
					if totalAdd > 0 {
						display.Text(c, fmt.Sprintf("+%d", totalAdd), display.TextProps{FontSize: FontCaption, Strong: true}).
							TextColor(tk.Success)
					}
					if totalDel > 0 {
						display.Text(c, fmt.Sprintf("-%d", totalDel), display.TextProps{FontSize: FontCaption, Strong: true}).
							TextColor(tk.Error)
					}
				})
			}

			ui.Spacer(c)

			// 全部展开 / 全部收起快捷按钮
			allExpanded := len(artifacts) > 0
			for _, a := range artifacts {
				if !changesData.ExpandedFiles[a.ID] {
					allExpanded = false
					break
				}
			}

			toggleBtnLabel := locales.SidePaneExpandAll()
			if allExpanded && len(artifacts) > 0 {
				toggleBtnLabel = locales.SidePaneCollapseAll()
			}
			toggleBtn := sidePaneHeaderChip(ui.ButtonBase(c).Height(24).PaddingX(8).Radius(tk.BorderRadiusSM).
				Background(tk.FillTertiary).Cursor(ui.CursorPointer).Label(toggleBtnLabel))
			toggleBtn.Children(func() {
				display.Text(c, toggleBtnLabel, display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
			})
			if toggleBtn.Clicked() {
				target := !allExpanded
				for _, a := range artifacts {
					changesData.ExpandedFiles[a.ID] = target
				}
			}
		})

		if len(artifacts) == 0 {
			ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(8).Children(func() {
				display.Icon(c, lucide.CheckCheck(), display.IconProps{Size: 28}).TextColor(tk.TextTertiary)
				display.Text(c, emptyText, display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
			})
			return
		}

		// 变更文件列表。
		app.sidePaneBody(c, func() {
			ui.Column(c).FillWidth().Gap(10).Children(func() {
				for _, a := range artifacts {
					item := a
					isExpanded := changesData.ExpandedFiles[item.ID]
					add, del := calcDiffStats(item.DiffText)

					// 卡片容器
					ui.Column(c).FillWidth().Radius(tk.BorderRadiusSM).
						Border(1, tk.BorderSecondary).Background(tk.BgContainer).Clip().Children(func() {
						// 卡片头（Sticky / 可点击展开）
						header := ui.ButtonBase(c).FillWidth().MinHeight(34).Padding(6, 10).
							Background(tk.FillQuaternary).AlignItems(ui.Center).Cursor(ui.CursorPointer).
							Label(locales.SidePaneToggleFile() + item.Title)

						header.Children(func() {
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
								// 彩色类型图标，与会话流里的工具卡同一套。
								renderFileTypeIcon(c, itemPathOrTitle(item), fileIconSizeTab)

								display.Text(c, item.Title, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})

								if item.Path != "" && item.Path != item.Title {
									display.Text(c, item.Path, display.TextProps{Type: display.TextSecondary, FontSize: FontCaption, Rows: 1})
								}

								ui.Spacer(c)

								if add > 0 || del > 0 {
									ui.Row(c).Gap(4).Children(func() {
										if add > 0 {
											display.Text(c, fmt.Sprintf("+%d", add), display.TextProps{FontSize: FontCaption, Strong: true}).
												TextColor(tk.Success)
										}
										if del > 0 {
											display.Text(c, fmt.Sprintf("-%d", del), display.TextProps{FontSize: FontCaption, Strong: true}).
												TextColor(tk.Error)
										}
									})
								}

								chevron := display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: 12}).
									TextColor(tk.TextTertiary)
								if isExpanded {
									chevron.Rotate(90)
								}
							})
						})

						if header.Clicked() {
							changesData.ExpandedFiles[item.ID] = !isExpanded
						}

						// 展开 Diff 内容
						if isExpanded {
							diffContent := item.DiffText
							if diffContent == "" && item.Content != "" {
								diffContent = item.Content
							}
							ui.Column(c).FillWidth().
								BorderWidth(1, 0, 0, 0).BorderColor(tk.BorderSecondary).Children(func() {
								components.DiffView(c, diffContent)
							})
						}
					})
				}
			})
		})
	})
}

// renderDiffView 单文件 Diff 视图
func (app *ChatApp) renderDiffView(c *ui.Context, tab *SidePaneTab) {
	tk := themeutil.Of(c)
	data, ok := tab.Data.(*DiffTabData)
	if !ok || data == nil {
		display.Text(c, locales.SidePaneNoDiffData(), display.TextProps{Type: display.TextSecondary, FontSize: FontBody})
		return
	}

	ui.Column(c).Fill().Children(func() {
		// 顶栏：文件路径 + 统计。只有路径可收缩。
		sidePaneHeaderRow(c, tk).Children(func() {
			renderFileTypeIcon(c, data.Path, fileIconSizeTab)
			sidePaneHeaderTitle(c, data.Path, display.TextProps{FontSize: FontBody, Strong: true, Code: true, Rows: 1})
			ui.Spacer(c)
			if data.AddCount > 0 {
				sidePaneHeaderChip(display.Tag(c, fmt.Sprintf("+%d", data.AddCount), display.TagProps{Size: theme.Small, Color: display.TagSuccess}))
			}
			if data.DelCount > 0 {
				sidePaneHeaderChip(display.Tag(c, fmt.Sprintf("-%d", data.DelCount), display.TagProps{Size: theme.Small, Color: display.TagError}))
			}
		})

		app.sidePaneBody(c, func() {
			components.DiffView(c, data.DiffText)
		})
	})
}

// detectCodeLanguage 根据文件路径解析代码语法高亮语言标识
func detectCodeLanguage(filePath string) string {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(filePath), "."))
	switch ext {
	case "go":
		return "go"
	case "ts", "typescript":
		return "typescript"
	case "tsx":
		return "tsx"
	case "js", "javascript":
		return "javascript"
	case "jsx":
		return "jsx"
	case "json":
		return "json"
	case "md", "markdown":
		return "markdown"
	case "yaml", "yml":
		return "yaml"
	case "sh", "bash", "zsh":
		return "bash"
	case "py", "python":
		return "python"
	case "rs", "rust":
		return "rust"
	case "html", "htm":
		return "html"
	case "css", "scss", "less":
		return "css"
	case "sql":
		return "sql"
	case "c", "h":
		return "c"
	case "cpp", "cc", "cxx", "hpp":
		return "cpp"
	case "java":
		return "java"
	case "xml":
		return "xml"
	case "toml":
		return "toml"
	case "diff", "patch":
		return "diff"
	default:
		base := strings.ToLower(filepath.Base(filePath))
		if base == "dockerfile" {
			return "dockerfile"
		} else if base == "makefile" {
			return "makefile"
		}
		return ext
	}
}

// renderTabIcon 画标签页图标：文件/差异页用原色文件类型图标（14px，对齐原版
// SidePaneTabTrigger 的 size={14}），其余页沿用各自的通用图标与当前配色。
func renderTabIcon(c *ui.Context, tk *theme.Tokens, tab *SidePaneTab, color ui.Color) {
	if tab == nil {
		return
	}
	switch data := tab.Data.(type) {
	case *FileTabData:
		if data != nil && data.Path != "" {
			renderFileTypeIcon(c, data.Path, fileIconSizeTab)
			return
		}
	case *DiffTabData:
		if data != nil && data.Path != "" {
			renderFileTypeIcon(c, data.Path, fileIconSizeTab)
			return
		}
	}
	display.Icon(c, tab.TabIcon(), display.IconProps{Size: display.IconSmall}).TextColor(color)
}

// renderFileView 单文件代码预览视图
func (app *ChatApp) renderFileView(c *ui.Context, tab *SidePaneTab) {
	tk := themeutil.Of(c)
	data, ok := tab.Data.(*FileTabData)
	if !ok || data == nil {
		display.Text(c, locales.SidePaneNoFileData(), display.TextProps{Type: display.TextSecondary, FontSize: FontBody})
		return
	}

	if isSVGPath(data.Path) {
		app.renderSVGFileView(c, data)
		return
	}

	// HTML：WebView 可用且设置开启时走预览/源码视图；否则保持源码。
	if isHTMLPath(data.Path) && app.htmlPreviewEnabled() {
		app.renderHTMLFileView(c, data)
		return
	}

	// 位图：侧栏直接预览，不再把二进制画成源码。
	if data.Image != nil {
		app.renderImageFileView(c, data)
		return
	}
	if data.ImageError != "" {
		app.renderFileTabNotice(c, data.Path, locales.SidePaneImagePreviewFailed()+data.ImageError)
		return
	}

	lang := detectCodeLanguage(data.Path)

	ui.Column(c).Fill().Children(func() {
		// 顶栏：文件路径 + 语言药丸 + 行数。只有路径可收缩，其余 Shrink(0)。
		sidePaneHeaderRow(c, tk).Children(func() {
			renderFileTypeIcon(c, data.Path, fileIconSizeTab)
			sidePaneHeaderTitle(c, data.Path, display.TextProps{FontSize: FontBody, Strong: true, Code: true, Rows: 1})
			ui.Spacer(c)
			if lang != "" {
				sidePaneHeaderChip(display.Tag(c, lang, display.TagProps{Size: theme.Small, Color: display.TagProcessing}))
			}
			sidePaneHeaderMeta(c, locales.SidePaneLineCount(data.LineCount),
				display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
		})

		// 代码展示区（带语法高亮）
		app.renderFileSource(c, data, lang)
	})
}

// imageTabDecodeSide 是侧栏图片预览的位图解码上限（像素）。
// 侧栏最宽也就一千多 DIP，按窗口长边 ×2 取再收到这个上限：4K 截图也能看清，
// 位图内存压在 ~23MB 以内，关闭标签页即释放。
const imageTabDecodeSide = 2400

// renderImageFileView 在侧栏预览位图：等比完整可见，可一键进弹窗缩放/保存。
func (app *ChatApp) renderImageFileView(c *ui.Context, data *FileTabData) {
	tk := themeutil.Of(c)
	img := data.Image

	winW, winH := c.Size()
	side := float32(max(int(max(winW, winH)), 640) * 2)
	if side > imageTabDecodeSide {
		side = imageTabDecodeSide
	}
	bmp := img.previewBitmapForView(side, 1)

	ui.Column(c).Fill().Children(func() {
		sidePaneHeaderRow(c, tk).Children(func() {
			renderFileTypeIcon(c, data.Path, fileIconSizeTab)
			sidePaneHeaderTitle(c, data.Path, display.TextProps{FontSize: FontBody, Strong: true, Code: true, Rows: 1})
			ui.Spacer(c)
			sidePaneHeaderMeta(c, attachmentDisplaySize(img.Size),
				display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
			openBtn := sidePaneHeaderChip(action.Button(c, locales.SidePaneOpenInDialog(), action.ButtonProps{Variant: action.Text, Size: theme.Middle}))
			if openBtn.Clicked() {
				app.openImagePreview(img)
			}
		})

		if bmp == nil {
			ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(8).Children(func() {
				display.Icon(c, lucide.ImageOff(), display.IconProps{Size: 24}).TextColor(tk.TextTertiary)
				display.Text(c, locales.SidePaneImageDecodeFailed(), display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
			})
			return
		}

		grid := ui.Grid(c).Fill().Columns(1).RowTracks(ui.Fr(1)).Padding(16).
			Background(tk.BgLayout).JustifyItems(ui.Center).AlignItems(ui.Center)
		grid.Children(func() {
			// 网格单元格给图片确定的宽高，Fill + Contain 保证不拉伸、完整可见。
			ui.Image(c, bmp).Fill().Fit(ui.Contain).MaxWidthPercent(100).MaxHeightPercent(100).
				Radius(tk.BorderRadiusSM).Role(ui.RoleImage).Label(locales.SidePaneImagePreviewLabel() + filepath.Base(data.Path))
		})
	})
}

// renderFileTabNotice 是文件标签页的居中提示（图片过大/无法读取等）：
// 明确说明读不出来的原因，而不是把二进制当源码画出来。
func (app *ChatApp) renderFileTabNotice(c *ui.Context, path, message string) {
	ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(8).Padding(24).Children(func() {
		renderFileTypeIcon(c, path, fileIconSizeNotice)
		display.Text(c, filepath.Base(path), display.TextProps{FontSize: FontBody, Strong: true})
		display.Text(c, message, display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
	})
}

// renderTerminalView 终端命令与任务输出视图
func (app *ChatApp) renderTerminalView(c *ui.Context, tab *SidePaneTab) {
	tk := themeutil.Of(c)
	data, ok := tab.Data.(*TerminalTabData)
	if !ok || data == nil {
		display.Text(c, locales.SidePaneNoTerminalData(), display.TextProps{Type: display.TextSecondary, FontSize: FontBody})
		return
	}

	ui.Column(c).Fill().Children(func() {
		// 顶栏：命令行 + 退出状态。只有命令行可收缩。
		sidePaneHeaderRow(c, tk).Children(func() {
			sidePaneHeaderChip(display.Icon(c, lucide.Terminal(), display.IconProps{Size: display.IconSmall}).TextColor(tk.Primary))
			sidePaneHeaderTitle(c, "$ "+data.Command, display.TextProps{FontSize: FontSmall, Code: true, Strong: true, Rows: 1})
			ui.Spacer(c)
			tagColor := display.TagSuccess
			if data.Status == "Running" {
				tagColor = display.TagProcessing
			} else if data.ExitCode != 0 || data.Status == "Failed" {
				tagColor = display.TagError
			}
			sidePaneHeaderChip(display.Tag(c, terminalStatusLabel(data.Status), display.TagProps{Size: theme.Small, Color: tagColor}))
		})

		// 输出区（终端等宽文本）。保留横向滚动（长命令不折行），但深色底
		// 必须画在滚动区根上而不是内容列上——画在内容列上时，输出很短就只
		// 在文字后面铺一条窄底的深色，下半截仍是面板底色。这与后台 bash
		// 输出视图是同一处理（那里的底色也在滚动根上）。
		output := layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Both}, func() {
			ui.Column(c).FillWidth().Padding(sidePaneBodyPaddingY, sidePaneBodyPaddingX).Children(func() {
				lines := strings.Split(data.Output, "\n")
				for _, l := range lines {
					lineText := l
					ui.Text(c, lineText).Font("monospace").FontSize(12).LineHeight(1.45).TextColor(ui.RGB(210, 220, 240)).Selectable()
				}
			})
		})
		output.FillWidth().Grow(1).Basis(0).MinHeight(0).Background(ui.RGB(15, 17, 23))
	})
}

// renderPlanView 计划模式详情视图
func (app *ChatApp) renderPlanView(c *ui.Context, tab *SidePaneTab) {
	tk := themeutil.Of(c)
	data, ok := tab.Data.(*PlanTabData)
	if !ok || data == nil {
		display.Text(c, locales.SidePaneNoPlanData(), display.TextProps{Type: display.TextSecondary, FontSize: FontBody})
		return
	}

	ui.Column(c).Fill().Children(func() {
		// 顶栏：计划模式标志
		sidePaneHeaderRow(c, tk).Children(func() {
			sidePaneHeaderChip(display.Icon(c, lucide.ListTodo(), display.IconProps{Size: display.IconSmall}).TextColor(tk.Warning))
			sidePaneHeaderTitle(c, locales.SidePanePlanSteps(), display.TextProps{FontSize: FontBody, Strong: true})
			ui.Spacer(c)
			sidePaneHeaderChip(display.Tag(c, data.Status, display.TagProps{Size: theme.Small, Color: display.TagWarning}))
		})

		// 计划正文 Markdown 渲染。
		app.sidePaneBody(c, func() {
			markdown.Markdown(c, data.Plan, markdown.MarkdownProps{
				Variant:  markdown.Chat,
				Animated: false,
			})
		})
	})
}

// terminalStatusLabel 把终端状态内部值翻成界面文案。
// 目前还没有 i18n 层，界面文案统一写中文，状态值本身仍是内部契约（Running/Failed/…）。
func terminalStatusLabel(status string) string {
	switch status {
	case "Running":
		return locales.SidePaneStatusRunning()
	case "Success", "Completed":
		return locales.SidePaneStatusDone()
	case "Failed":
		return locales.SidePaneStatusFailed()
	case "":
		return locales.SidePaneStatusUnknown()
	default:
		return status
	}
}

// renderKnowledgeChunksView 知识库条目的分块列表。
//
// 每块一张卡片：序号徽标 + token 数 + 正文。与 Cherry Studio 的分块视图一致，
// 用户能逐块核对切分质量（是否从半句开始、是否把表格切断），
// 也能单独复制某一块去调参。
func (app *ChatApp) renderKnowledgeChunksView(c *ui.Context, tab *SidePaneTab) {
	tk := themeutil.Of(c)
	data, ok := tab.Data.(*KnowledgeChunksTabData)
	if !ok || data == nil {
		display.Text(c, locales.SidePaneNoChunkData(), display.TextProps{Type: display.TextSecondary, FontSize: FontBody})
		return
	}

	ui.Column(c).Fill().Children(func() {
		// 顶栏：条目名 + 分块数
		sidePaneHeaderRow(c, tk).Children(func() {
			sidePaneHeaderChip(display.Icon(c, lucide.Layers(), display.IconProps{Size: display.IconSmall}).TextColor(tk.Primary))
			sidePaneHeaderTitle(c, data.ItemTitle, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
			ui.Spacer(c)
			sidePaneHeaderChip(display.Tag(c, locales.SidePaneChunkCount(len(data.Chunks)), display.TagProps{
				Size: theme.Small, Color: display.TagProcessing,
			}))
		})

		if len(data.Chunks) == 0 {
			display.Empty(c, display.EmptyProps{
				Icon:        lucide.Layers(),
				Title:       locales.SidePaneNoChunksTitle(),
				Description: locales.SidePaneNoChunksDesc(),
			})
			return
		}

		app.sidePaneBody(c, func() {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				for _, chunk := range data.Chunks {
					app.renderKnowledgeChunkCard(c, tk, data, chunk)
				}
			})
		})
	})
}

// renderKnowledgeChunkCard 单个分块卡片：序号 + token 数 + 正文预览。
//
// 正文默认限制为固定行数并以省略号截断（Rows），避免长分块把卡片撑成一整屏；
// 右上角箭头按块原位展开/收起本块全文，不会拿条目全文顶替这一块。
// 卡片其余区域仍可点击打开完整条目并在开头标注该分块，供核对上下文。
func (app *ChatApp) renderKnowledgeChunkCard(c *ui.Context, tk *theme.Tokens, data *KnowledgeChunksTabData, chunk knowledge.Chunk) {
	if data.Expanded == nil {
		data.Expanded = make(map[string]bool)
	}
	expanded := data.Expanded[chunk.ID]
	card := layout.Block(c, layout.BlockProps{Variant: layout.BlockOutlined, Clickable: true})
	card.Children(func() {
		ui.Column(c).FillWidth().Padding(10, 12).Gap(6).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				// 序号徽标：与召回测试的排名方块同一视觉语言。
				ui.Box(c).Size(20, 20).Radius(6).Shrink(0).
					Background(tk.FillSecondary).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					display.Text(c, fmt.Sprintf("%d", chunk.Index+1), display.TextProps{
						FontSize: FontCaption, Strong: true,
					})
				})
				display.Text(c, fmt.Sprintf("%d tokens", knowledge.EstimateTokens(chunk.Text)), display.TextProps{
					FontSize: FontCaption, Type: display.TextSecondary,
				})
				ui.Spacer(c)
				display.Text(c, locales.SidePaneByteRange(chunk.CharStart, chunk.CharEnd), display.TextProps{
					FontSize: FontCaption, Type: display.TextSecondary,
				})
				// 展开按钮：只切换这一块的全文；嵌套按钮是命中链最深节点，
				// 点击它不会同时触发卡片的「打开条目全文」。
				icon := lucide.Maximize2()
				tip := locales.SidePaneExpandChunk()
				if expanded {
					icon = lucide.Minimize2()
					tip = locales.SidePaneCollapseChunk()
				}
				btn := iconButton(c, icon, iconButtonProps{
					Label: "Toggle chunk expansion", Tip: tip, Size: iconBtnSmall, Active: expanded,
				})
				if btn.Clicked() {
					data.Expanded[chunk.ID] = !expanded
				}
			})
			rows := knowledgeChunkPreviewRows
			if expanded {
				rows = 0
			}
			display.Text(c, chunk.Text, display.TextProps{
				FontSize: FontSmall, Type: display.TextSecondary, Rows: rows,
			})
		})
	})
	if card.Clicked() {
		app.OpenKnowledgeCitation(chunk.ID)
	}
}

// knowledgeChunkPreviewRows 是分块卡片正文的最大预览行数：足够看出起始与切分边界，
// 又不至于让单张卡片占满整屏。
const knowledgeChunkPreviewRows = 5

// OpenSidePaneLauncher 打开右侧面板的「打开一个视面」启动页。
//
// 不清空已有 tab：只把激活页签置空，内容区回落到启动页清单；用户点清单
// 条目或上方任一页签即可回到具体面板。顶栏的 + 走这里，不再直接打开审查。
func (app *ChatApp) OpenSidePaneLauncher() {
	app.mu.Lock()
	defer app.mu.Unlock()
	app.SidePaneOpen = true
	app.restoreSidePaneWidthLocked()
	app.ActiveSidePaneTabID = ""
}
