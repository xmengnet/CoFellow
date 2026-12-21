package ui

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/form"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/nav"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/knowledge"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// knowledgeContentWidth 与插件市场同轴：所有页面落在一条居中内容列内。
const knowledgeContentWidth float32 = 1000

// maxKnowledgeRenderText 检索片段 / 内联预览的渲染上限。
// 渲染整段 4KB 文本会让一帧构建出上千个文字节点；这里只画开头，
// 完整内容由 Agent 的 kb_read 工具读取。
const maxKnowledgeRenderText = 320

// renderKnowledgeMainView 是知识库主视图入口：列表页 / 条目页。
func (app *ChatApp) renderKnowledgeMainView(c *ui.Context) {
	tk := themeutil.Of(c)

	// 页面底色跟随会话列 / 侧栏（BgContainer），不要再铺 BgLayout。
	ui.Column(c).Fill().Background(tk.BgContainer).Children(func() {
		// 滚动位置由页面状态持有：切页签/进出详情页时能主动回到顶部，
		// 否则用户会停在上一页的半截位置（例如从长表格切到参数页）。
		scroll := ui.Scroll(c).Vertical().Fill().TrackScroll(&app.KnowledgePage.Scroll)
		scroll.Children(func() {
			ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(knowledgePagePaddingY, knowledgePagePaddingX, 32, knowledgePagePaddingX).Children(func() {
				ui.Column(c).FillWidth().MaxWidth(knowledgeContentWidth).Gap(16).Children(func() {
					// 服务缺席时不渲染任何写操作入口：按钮点了也不会有结果。
					if app.Knowledge == nil {
						display.Text(c, locales.KnowledgeViewTitle(), display.TextProps{FontSize: FontPage, Strong: true})
						app.renderKnowledgeEmpty(c, locales.KnowledgeViewUnavailableTitle(),
							locales.KnowledgeViewUnavailableDesc())
						return
					}
					app.renderKnowledgeHeader(c)
					app.renderKnowledgeNotice(c)
					if app.KnowledgePage.SelectedBaseID == "" {
						app.renderKnowledgeBaseList(c)
					} else {
						app.renderKnowledgeBaseDetail(c)
					}
				})
			})
		})
	})

	if app.Knowledge == nil {
		return
	}
	app.renderKnowledgeCreateModal(c)
	app.renderKnowledgeNoteModal(c)
	app.renderKnowledgeDeleteConfirm(c)
	app.renderKnowledgeBaseDeleteConfirm(c)
}

// renderKnowledgeHeader 标题与动作栏（在内容列内，与列表同轴）。
func (app *ChatApp) renderKnowledgeHeader(c *ui.Context) {
	inDetail := app.KnowledgePage.SelectedBaseID != ""

	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		if inDetail {
			back := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
				Variant: action.Text, Size: theme.Small,
			}).Justify(ui.Start).Label("Back to knowledge bases")
			back.Children(func() {
				display.Icon(c, lucide.ChevronLeft(), display.IconProps{Size: display.IconSmall}).TextColor(themeutil.Of(c).TextSecondary)
				display.Text(c, locales.KnowledgeViewTitle(), display.TextProps{FontSize: FontBody, Type: display.TextSecondary})
			})
			if back.Clicked() {
				app.KnowledgePage.SelectedBaseID = ""
				app.KnowledgePage.Results = nil
				app.KnowledgePage.Searched = false
				app.KnowledgePage.Scroll.Y = 0
				app.KnowledgePage.resetNotice()
				// 列表页需要最新的库级信息（例如刚导入后的条目数）。
				app.ReloadKnowledgeBases()
			}
		} else {
			display.Text(c, locales.KnowledgeViewTitle(), display.TextProps{FontSize: FontPage, Strong: true})
		}

		ui.Spacer(c)

		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			if inDetail {
				app.renderKnowledgeDetailActions(c)
				return
			}
			if app.pluginHeaderTextButton(c, locales.KnowledgeViewNewBase(), lucide.Plus(), true).Clicked() {
				app.KnowledgePage.CreateOpen = true
			}
		})
	})
}

// renderKnowledgeDetailActions 条目页动作：导入文件 / 新建笔记。
func (app *ChatApp) renderKnowledgeDetailActions(c *ui.Context) {
	if app.KnowledgePage.Busy {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			display.Skeleton(c, display.SkeletonProps{Width: 90, Height: 24, Animation: display.SkeletonSweep})
			display.Text(c, locales.KnowledgeViewImportingFiles(app.KnowledgePage.Importing),
				display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})
		})
		return
	}
	// 「参数」不再挂顶栏按钮：它是详情页的第三个页签，放这里会和页签重复，
	// 而且 SlidersVertical 作为按钮前置图标时会被当成实心块渲染。
	if app.pluginHeaderTextButton(c, locales.KnowledgeViewNote(), lucide.FilePlus(), false).Clicked() {
		app.KnowledgePage.NoteOpen = true
	}
	if app.pluginHeaderTextButton(c, locales.KnowledgeViewImportFiles(), lucide.Upload(), true).Clicked() {
		app.pickKnowledgeFiles()
	}
	// 库级删除：仅详情页提供（列表页没有单库操作入口）。危险操作走二次确认。
	// 与相邻的「笔记 / 导入文件」同形（图标 + 文字按钮），只把前景改成危险色：
	// 单独挂一个图标会与两个文本按钮明显不协调。
	if app.knowledgeDangerTextButton(c, themeutil.Of(c), locales.CommonDelete(), lucide.Trash2()).Clicked() {
		app.KnowledgePage.DeleteBaseID = app.KnowledgePage.SelectedBaseID
	}
}

// knowledgeDangerTextButton 危险动作的文本按钮：外形与 pluginHeaderTextButton 一致
// （Filled 底 + 图标 + 文字），仅前景色换成危险色，用于紧挨主按钮但又需提示后果的删除操作。
func (app *ChatApp) knowledgeDangerTextButton(c *ui.Context, tk *theme.Tokens, label string, icon *ui.SVG) ui.Element {
	btn := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
		Variant: action.Filled, Size: theme.Middle,
	}).Label(label)
	btn.Children(func() {
		display.Text(c, label, display.TextProps{FontSize: FontBody}).TextColor(tk.Error)
		if icon != nil {
			display.Icon(c, icon, display.IconProps{Size: display.IconSmall}).TextColor(tk.Error)
		}
	})
	return btn
}

// pickKnowledgeFiles 调起宿主文件选择器并导入选中的文本文件。
// 宿主未注入 OnPickKnowledgeFiles（无头测试/CLI）时给出明确提示，而不是静默无响应。
func (app *ChatApp) pickKnowledgeFiles() {
	if app.OnPickKnowledgeFiles == nil {
		app.KnowledgePage.Notice = locales.KnowledgeViewNoFilePicker()
		app.KnowledgePage.NoticeIsError = true
		return
	}
	paths, err := app.OnPickKnowledgeFiles()
	if err != nil {
		app.KnowledgePage.Notice = locales.KnowledgeViewPickFilesFailed(err.Error())
		app.KnowledgePage.NoticeIsError = true
		return
	}
	if len(paths) == 0 {
		return
	}
	app.ImportKnowledgeFiles(paths)
}

// renderKnowledgeNotice 页面内联提示（错误常驻，成功走 Toast）。
func (app *ChatApp) renderKnowledgeNotice(c *ui.Context) {
	notice := app.KnowledgePage.Notice
	if notice == "" {
		return
	}
	tk := themeutil.Of(c)
	icon := lucide.Info()
	iconColor := tk.TextTertiary
	if app.KnowledgePage.NoticeIsError {
		icon = lucide.AlertCircle()
		iconColor = tk.Error
	}

	ui.Row(c).FillWidth().Padding(6, 10).Radius(tk.BorderRadius).
		Background(tk.FillTertiary).AlignItems(ui.Center).Gap(8).Children(func() {
		display.Icon(c, icon, display.IconProps{Size: 13}).TextColor(iconColor)
		display.Text(c, notice, display.TextProps{FontSize: FontSmall, Type: display.TextSecondary, Rows: 3})
		ui.Spacer(c)
		closeBtn := iconButton(c, lucide.X(), iconButtonProps{
			Label: "Dismiss knowledge notice", Tip: locales.KnowledgeViewDismissTip(), Size: iconBtnSmall,
		})
		if closeBtn.Clicked() {
			app.KnowledgePage.resetNotice()
		}
	})
}

// renderKnowledgeBaseList 列表页：卡片网格，每张卡是一个知识库。
//
// 用 Grid 而不是单列长条：知识库通常只有几个到十几个，卡片能同时展示
// 名称、描述、条目数与检索口径，扫读成本比一行一条低；单列长条在宽窗口里
// 会留下大片空白，看起来像没做完的表格。
func (app *ChatApp) renderKnowledgeBaseList(c *ui.Context) {
	if len(app.KnowledgePage.Bases) == 0 {
		app.renderKnowledgeEmpty(c, locales.KnowledgeViewNoBasesTitle(),
			locales.KnowledgeViewNoBasesDesc())
		return
	}

	grid := layout.Grid(c, layout.GridProps{MaxItemWidth: 320, MaxColumns: 3, Gap: 12})
	grid.Children(func() {
		for _, base := range app.KnowledgePage.Bases {
			app.renderKnowledgeBaseCard(c, base)
		}
	})
}

// renderKnowledgeBaseCard 单张知识库卡片。
func (app *ChatApp) renderKnowledgeBaseCard(c *ui.Context, base knowledge.Base) {
	tk := themeutil.Of(c)
	id := base.ID

	card := layout.Block(c, layout.BlockProps{Variant: layout.BlockOutlined, Clickable: true}).
		Label("Knowledge base " + base.Name)
	card.Children(func() {
		ui.Column(c).FillWidth().Padding(16).Gap(10).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
				// 图标底板：主色淡底 + 主色图标，比裸图标更像「一个库」。
				ui.Box(c).Size(32, 32).Radius(tk.BorderRadiusSM).Shrink(0).
					Background(tk.FillSecondary).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					display.Icon(c, lucide.Library(), display.IconProps{Size: display.IconSmall}).TextColor(tk.Primary)
				})
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
					display.Text(c, base.Name, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
					display.Text(c, knowledgeBaseKindLabel(base), display.TextProps{
						FontSize: FontCaption, Type: display.TextSecondary, Rows: 1,
					})
				})
				display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextTertiary)
			})

			// 描述固定两行高：卡片高度一致，网格才不会参差。
			desc := base.Description
			if strings.TrimSpace(desc) == "" {
				desc = locales.KnowledgeViewNoDescription()
			}
			display.Text(c, desc, display.TextProps{
				FontSize: FontSmall, Type: display.TextSecondary, Rows: 2,
			})

			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				app.renderKnowledgeStatsTag(c, base.ID)
				ui.Spacer(c)
				display.Text(c, fmt.Sprintf("Top K %d", base.TopK), display.TextProps{
					FontSize: FontCaption, Type: display.TextSecondary,
				})
			})
		})
	})
	if card.Clicked() {
		app.OpenKnowledgeBase(id)
	}
}

// knowledgeBaseKindLabel 卡片副标题：检索方式 + 分块口径。
func knowledgeBaseKindLabel(base knowledge.Base) string {
	if base.EmbeddingModel == "" {
		return locales.KnowledgeViewKindFullTextChunk(base.ChunkSize)
	}
	return locales.KnowledgeViewKindHybrid(base.EmbeddingModel)
}

// knowledgeBaseMetaLine 一行元信息：条目相关参数都是用户可理解的检索口径。
func knowledgeBaseMetaLine(base knowledge.Base) string {
	parts := []string{
		locales.KnowledgeViewMetaChunk(base.ChunkSize, base.ChunkOverlap),
		fmt.Sprintf("Top K %d", base.TopK),
	}
	if base.EmbeddingModel == "" {
		parts = append(parts, locales.KnowledgeViewFullText())
	} else {
		parts = append(parts, locales.KnowledgeViewKindHybrid(base.EmbeddingModel))
	}
	return strings.Join(parts, " · ")
}

// renderKnowledgeBaseDetail 条目页：信息卡 + 三个页签。
func (app *ChatApp) renderKnowledgeBaseDetail(c *ui.Context) {
	base := app.knowledgeBaseByID(app.KnowledgePage.SelectedBaseID)
	if base == nil {
		// 快照里没有该库：通常是被外部删除。渲染期不查库（否则每帧两次 SELECT），
		// 只提示用户返回列表；列表本身在返回时会重新加载。
		app.renderKnowledgeEmpty(c, locales.KnowledgeViewBaseNotFoundTitle(), locales.KnowledgeViewBaseNotFoundDesc())
		return
	}

	tk := themeutil.Of(c)
	app.renderKnowledgeDetailHeader(c, tk, *base)

	// 三个页签而不是把三块内容竖着堆：条目多起来以后，召回测试会被挤到
	// 屏幕之外，用户要滚很久才能调参。
	tab := app.KnowledgePage.DetailTab
	nav.Tabs(c, &tab, nav.TabsProps{
		Variant: nav.TabsSquare,
		Size:    theme.Middle,
		Items: []nav.TabItem{
			{Label: locales.KnowledgeViewTabItems(len(app.KnowledgePage.Items))},
			{Label: locales.KnowledgeViewTabRecall(), Icon: lucide.FlaskConical()},
			{Label: locales.KnowledgeViewTabSettings(), Icon: lucide.SlidersVertical()},
		},
	}, func(i int) {})
	if tab != app.KnowledgePage.DetailTab {
		// 切页签回到顶部：三个页签内容高度差很大，保留旧位置会停在半截。
		app.KnowledgePage.DetailTab = tab
		app.KnowledgePage.Scroll.Y = 0
	}

	switch app.KnowledgePage.DetailTab {
	case 1:
		app.renderKnowledgeRecallPanel(c, tk)
	case 2:
		app.renderKnowledgeSettingsPanel(c, tk)
	default:
		app.renderKnowledgeItems(c, tk)
	}
}

// renderKnowledgeDetailHeader 详情页信息卡：库名、描述、检索口径与向量状态。
//
// 用一张带边框的卡把「这个库是什么」收在一起：原先标题、描述、元信息、
// 状态条四行平铺，视觉上没有层级，也分不清哪些是信息、哪些是操作。
func (app *ChatApp) renderKnowledgeDetailHeader(c *ui.Context, tk *theme.Tokens, base knowledge.Base) {
	card := layout.Block(c, layout.BlockProps{Variant: layout.BlockOutlined})
	card.Children(func() {
		ui.Column(c).FillWidth().Padding(16).Gap(12).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
				ui.Box(c).Size(36, 36).Radius(tk.BorderRadiusSM).Shrink(0).
					Background(tk.FillSecondary).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					display.Icon(c, lucide.Library(), display.IconProps{Size: display.IconSmall}).TextColor(tk.Primary)
				})
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(3).Children(func() {
					display.Text(c, base.Name, display.TextProps{FontSize: FontTitle, Strong: true, Rows: 1})
					display.Text(c, knowledgeBaseMetaLine(base), display.TextProps{
						FontSize: FontCaption, Type: display.TextSecondary, Rows: 1,
					})
				})
				app.renderKnowledgeStatsTag(c, base.ID)
			})
			if base.Description != "" {
				display.Text(c, base.Description, display.TextProps{
					FontSize: FontSmall, Type: display.TextSecondary, Rows: 2,
				})
			}
			app.renderKnowledgeEmbeddingBar(c, tk)
		})
	})
}

// renderKnowledgeEmbeddingBar 向量索引状态条：配置嵌入模型、重建、查看进度。
//
// 不做成「导入时静默失败」：用户必须能一眼看出当前是纯 BM25 还是混合检索，
// 以及已索引多少分块——否则「为什么搜不到」无从排查。
func (app *ChatApp) renderKnowledgeEmbeddingBar(c *ui.Context, tk *theme.Tokens) {
	state := app.KnowledgePage.EmbeddingState
	configured := app.KnowledgePage.EmbeddingAvailable

	label := locales.KnowledgeViewFullTextNoEmbedding()
	switch {
	case configured:
		label = locales.KnowledgeViewEmbeddingHybrid(state.Model, state.Indexed, state.Total)
		if state.Stale > 0 {
			// 换模型后旧向量仍在库里但不参与检索：必须显式提示，
			// 否则用户会以为「已索引 N/N」就是当前模型在生效。
			label += locales.KnowledgeViewStaleVectors(state.Stale)
		}
	case state.Model != "":
		label = locales.KnowledgeViewLegacyVectors(state.Model, state.Indexed)
	}

	// 状态行不再自带底色：它已经在信息卡内部，再叠一层灰底会显得脏。
	// 用一条上边框把它与上方信息分开，视觉上像卡片的分区。
	ui.Row(c).FillWidth().Padding(10, 0, 0, 0).BorderWidth(1, 0, 0, 0).
		BorderColor(tk.BorderSecondary).AlignItems(ui.Center).Gap(8).Children(func() {
		display.Icon(c, lucide.Sparkles(), display.IconProps{Size: display.IconSmall}).TextColor(tk.Primary)
		display.Text(c, label, display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})
		ui.Spacer(c)

		if app.KnowledgePage.EmbedBusy {
			display.Text(c, locales.KnowledgeViewProcessing(), display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
			return
		}
		if configured && state.Total > 0 && state.Indexed < state.Total {
			if app.pluginSmallButton(c, locales.KnowledgeViewRebuildIndex(), "Rebuild knowledge embeddings").Clicked() {
				app.RebuildKnowledgeEmbeddings()
			}
		}
		if app.pluginSmallButton(c, locales.KnowledgeViewConfigure(), "Configure knowledge embedding model in settings").Clicked() {
			// 嵌入/重排等全局配置统一收在「设置 → 知识库」，知识库页只留内容操作。
			app.OpenSettings(SettingsSectionKnowledge)
		}
	})
}

// renderKnowledgeItems 条目表格：名称 / 类型 / 状态 / 更新时间。
//
// 用表格而不是卡片：知识库会有几十到上百条资料，卡片会把每条的元信息摊成
// 两行，滚动成本高；Cherry Studio 的做法是一行一条、状态列直接给出进度。
//
// 条目多时只渲染当前页：一次构建上千行会让每帧都变慢，而用户一次
// 也只看得到十几行。过滤词在本地匹配标题与路径，不查库。
func (app *ChatApp) renderKnowledgeItems(c *ui.Context, tk *theme.Tokens) {
	all := app.KnowledgePage.Items
	filtered := filterKnowledgeItems(all, app.KnowledgePage.ItemsQuery)

	// 页签已经写着「资料（N）」，这里不再重复标题：只留过滤框与计数，
	// 把垂直空间让给表格本身。
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Spacer(c)
		if len(all) > 0 {
			// 搜索框只在有条目时出现：空库挂一个搜索框没有意义。
			field.SearchBar(c, &app.KnowledgePage.ItemsQuery, field.SearchBarProps{
				Placeholder: locales.KnowledgeViewFilterByName(),
				Variant:     field.InputOutlined,
				Size:        theme.Small,
			}).Width(200)
		}
		display.Text(c, knowledgeItemsCountLabel(len(all), len(filtered)), display.TextProps{
			FontSize: FontCaption, Type: display.TextSecondary,
		})
	})

	if len(all) == 0 {
		if app.KnowledgePage.Busy {
			// 导入进行中：用骨架占住表格行，避免「空表 → 突然出现两行」的跳动。
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				for i := 0; i < 3; i++ {
					display.Skeleton(c, display.SkeletonProps{Height: 20, Animation: display.SkeletonFade})
				}
			})
			return
		}
		display.Empty(c, display.EmptyProps{
			Icon:        lucide.FileText(),
			Title:       locales.KnowledgeViewNoItemsTitle(),
			Description: locales.KnowledgeViewNoItemsDesc(),
		})
		return
	}
	if len(filtered) == 0 {
		display.Empty(c, display.EmptyProps{
			Icon:        lucide.Search(),
			Title:       locales.KnowledgeViewNoMatchTitle(),
			Description: locales.KnowledgeViewNoMatchDesc(),
		})
		return
	}

	page := app.KnowledgePage.ItemsPage
	if page < 1 {
		page = 1
	}
	start := (page - 1) * knowledgeItemsPageSize
	if start >= len(filtered) {
		// 过滤后页数变少：回到最后一页，而不是渲染一张空表。
		page = max(1, (len(filtered)+knowledgeItemsPageSize-1)/knowledgeItemsPageSize)
		app.KnowledgePage.ItemsPage = page
		start = (page - 1) * knowledgeItemsPageSize
	}
	end := min(start+knowledgeItemsPageSize, len(filtered))

	// 表格包进卡片：表头与数据行共享同一块底色与圆角，
	// 否则表头像是浮在页面上的另一块内容。
	table := layout.Block(c, layout.BlockProps{Variant: layout.BlockOutlined})
	table.Children(func() {
		ui.Column(c).FillWidth().Children(func() {
			// 表头
			ui.Row(c).FillWidth().Padding(8, 12).BorderWidth(0, 0, 1, 0).
				BorderColor(tk.BorderSecondary).AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Box(c).Width(knowledgeColIcon).Shrink(0)
				colHeader(c, tk, locales.KnowledgeViewColName(), 3)
				colFixedHeader(c, tk, locales.KnowledgeViewColKind(), knowledgeColKind)
				colFixedHeader(c, tk, locales.KnowledgeViewColStatus(), knowledgeColStatus)
				colFixedHeader(c, tk, locales.KnowledgeViewColUpdatedAt(), knowledgeColTime)
				ui.Box(c).Width(knowledgeColMenu).Shrink(0)
			})

			for i, item := range filtered[start:end] {
				app.renderKnowledgeItemRow(c, tk, item, i == end-start-1)
			}
		})
	})

	if len(filtered) > knowledgeItemsPageSize {
		nav.Pagination(c, &app.KnowledgePage.ItemsPage, nav.PaginationProps{
			Total:            len(filtered),
			PageSize:         knowledgeItemsPageSize,
			Size:             theme.Small,
			Align:            nav.AlignCenter,
			HideOnSinglePage: true,
			ShowTotal: func(total, from, to int) string {
				return fmt.Sprintf("%d–%d / %d", from, to, total)
			},
		})
	}
}

// filterKnowledgeItems 按标题与相对路径做大小写不敏感的子串匹配。
// 空查询返回原切片（不复制）。
func filterKnowledgeItems(items []knowledge.Item, query string) []knowledge.Item {
	query = strings.TrimSpace(query)
	if query == "" {
		return items
	}
	lower := strings.ToLower(query)
	out := make([]knowledge.Item, 0, len(items))
	for _, item := range items {
		if strings.Contains(strings.ToLower(item.Title), lower) ||
			strings.Contains(strings.ToLower(item.RelativePath), lower) {
			out = append(out, item)
		}
	}
	return out
}

// knowledgeItemsCountLabel 是表格右上角的计数文案。
func knowledgeItemsCountLabel(total, filtered int) string {
	if filtered == total {
		return locales.CommonItems(total)
	}
	return locales.KnowledgeViewItemsCountFiltered(filtered, total)
}

// colHeader 表格列标题。weight 与数据行的 Grow 比例保持一致。
func colHeader(c *ui.Context, tk *theme.Tokens, label string, weight float32) {
	display.Text(c, label, display.TextProps{
		FontSize: FontCaption, Type: display.TextSecondary, Rows: 1,
	}).Grow(weight).Basis(0).MinWidth(0)
}

// colFixedHeader 固定宽度列的标题。
func colFixedHeader(c *ui.Context, tk *theme.Tokens, label string, width float32) {
	display.Text(c, label, display.TextProps{
		FontSize: FontCaption, Type: display.TextSecondary, Rows: 1,
	}).Width(width).Shrink(0)
}

// renderKnowledgeItemRow 渲染一行资料。last 为 true 时不画底部分隔线，
// 避免卡片最后一行与卡片圆角之间多出一条线。
func (app *ChatApp) renderKnowledgeItemRow(c *ui.Context, tk *theme.Tokens, item knowledge.Item, last bool) {
	id := item.ID
	hovered := false

	row := ui.Row(c).FillWidth().Padding(knowledgeRowPaddingY, knowledgeRowPaddingX).Height(knowledgeRowHeight).
		AlignItems(ui.Center).Gap(10)
	if !last {
		row.BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary)
	}
	if row.Hovered() {
		row.Background(tk.FillTertiary)
		hovered = true
	}
	row.Children(func() {
		ui.Box(c).Width(knowledgeColIcon).Shrink(0)
		icon := lucide.FileText()
		if item.ItemType == knowledge.ItemTypeNote {
			icon = lucide.FilePlus()
		}
		display.Icon(c, icon, display.IconProps{Size: display.IconSmall}).
			TextColor(fileTypeColor(tk, item)).Shrink(0)

		ui.Column(c).Grow(3).Basis(0).MinWidth(0).Gap(1).Children(func() {
			display.Text(c, item.Title, display.TextProps{FontSize: FontBody, Rows: 1})
			display.Text(c, knowledgeItemMeta(item), display.TextProps{
				FontSize: FontCaption, Type: display.TextSecondary, Rows: 1,
			})
		})

		display.Text(c, knowledgeItemKind(item), display.TextProps{
			FontSize: FontSmall, Type: display.TextSecondary, Rows: 1,
		}).Width(knowledgeColKind).Shrink(0)

		app.renderKnowledgeItemStatus(c, tk, item)
		display.Text(c, formatKnowledgeAgo(item.UpdatedAt), display.TextProps{
			FontSize: FontCaption, Type: display.TextSecondary, Rows: 1,
		}).Width(knowledgeColTime).Shrink(0)

		// 更多操作：菜单按钮只在悬停时可见，避免每行都挂一条竖排按钮组。
		// 菜单必须锚在这一行的按钮上：用页面末尾的 0x0 隐形触发器会让
		// 弹层出现在页面底部，和用户点的行完全脱节。
		menuOpen := app.KnowledgePage.RowMenuItemID == id
		renderMenuButton := func(t ui.Element) {
			btn := t.Size(24, 24).Radius(tk.BorderRadiusSM).
				AlignItems(ui.Center).Justify(ui.Center).Cursor(ui.CursorPointer).
				Label("Knowledge item menu " + item.Title)
			if hovered || menuOpen {
				btn.Background(tk.FillSecondary)
			}
			btn.Children(func() {
				display.Icon(c, lucide.Ellipsis(), display.IconProps{Size: 14}).TextColor(tk.TextSecondary)
			})
		}
		if menuOpen {
			open := app.KnowledgePage.RowMenuOpen
			chosen := overlay.DropdownMenu(c, &open, overlay.DropdownMenuProps{
				Items: []overlay.MenuItem{
					{Key: "preview", Label: locales.KnowledgeViewMenuPreview(), Icon: lucide.BookOpen()},
					{Key: "chunks", Label: locales.KnowledgeViewMenuChunks(), Icon: lucide.Layers()},
					{Key: "reindex", Label: locales.KnowledgeViewMenuReindex(), Icon: lucide.RefreshCw()},
					{Key: "delete", Label: locales.CommonDelete(), Icon: lucide.Trash2(), Danger: true},
				},
			}, renderMenuButton)
			app.KnowledgePage.RowMenuOpen = open
			if chosen != "" {
				app.knowledgeItemRowMenuAction(id, chosen)
			} else if !open {
				// 点外部关闭：清掉目标，下一帧不再渲染菜单。
				app.KnowledgePage.RowMenuItemID = ""
			}
		} else {
			btn := ui.ButtonBase(c)
			renderMenuButton(btn)
			if btn.Clicked() {
				app.KnowledgePage.RowMenuItemID = id
				app.KnowledgePage.RowMenuOpen = true
			}
		}
	})
}

// knowledgeItemKind 资料类型的一列文本。
func knowledgeItemKind(item knowledge.Item) string {
	switch item.ItemType {
	case knowledge.ItemTypeFile:
		return locales.KnowledgeViewKindFile()
	case knowledge.ItemTypeNote:
		return locales.KnowledgeViewNote()
	case knowledge.ItemTypeURL:
		return locales.KnowledgeViewKindURL()
	default:
		return locales.KnowledgeViewKindText()
	}
}

// fileTypeColor 按资料类型给图标一点区分色。
func fileTypeColor(tk *theme.Tokens, item knowledge.Item) ui.Color {
	if item.ItemType == knowledge.ItemTypeNote {
		return tk.Primary
	}
	return tk.TextTertiary
}

// formatKnowledgeAgo 相对时间：表格里「3 分钟前」比绝对时间更好扫读。
func formatKnowledgeAgo(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return locales.CommonJustNow()
	case d < time.Hour:
		return locales.CommonMinutesAgo(int(d.Minutes()))
	case d < 24*time.Hour:
		return locales.CommonHoursAgo(int(d.Hours()))
	default:
		return t.Format("01-02 15:04")
	}
}

// knowledgeItemMeta 一行说明：类型、大小与入口来源。
func knowledgeItemMeta(item knowledge.Item) string {
	kind := locales.KnowledgeViewKindText()
	switch item.ItemType {
	case knowledge.ItemTypeFile:
		kind = locales.KnowledgeViewKindFile()
	case knowledge.ItemTypeNote:
		kind = locales.KnowledgeViewNote()
	case knowledge.ItemTypeURL:
		kind = locales.KnowledgeViewKindURL()
	}
	parts := []string{kind, formatKnowledgeSize(item.SizeBytes)}
	if item.RelativePath != "" && item.RelativePath != item.Title {
		parts = append(parts, filepath.Base(item.RelativePath))
	}
	if item.Error != "" {
		parts = append(parts, locales.KnowledgeViewMetaError(item.Error))
	}
	if item.EmbeddingError != "" {
		// 截断原因：嵌入服务的错误可能带整段响应体，一行放不下。
		parts = append(parts, locales.KnowledgeViewMetaEmbeddingError(truncateKnowledgeText(item.EmbeddingError, 80)))
	}
	return strings.Join(parts, " · ")
}

// renderKnowledgeRecallPanel 召回测试：固定问题 → 命中片段 → 排序与耗时。
// 它是调参的唯一可信依据，所以结果里带分数与来源片段号。
func (app *ChatApp) renderKnowledgeRecallPanel(c *ui.Context, tk *theme.Tokens) {
	// 页签已经写着「召回测试」，这里不再重复标题，只留一句用途说明。
	display.Text(c, locales.KnowledgeViewRecallHint(), display.TextProps{
		FontSize: FontSmall, Type: display.TextSecondary,
	})

	// 搜索框与按钮同一行：分两行会让「输入 → 检索」的动作被拆开。
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		// 用 field.SearchBar：搜索图标、清除按钮与回车行为都由组件负责，
		// 不必再手写高度/圆角/边框，也和其他页面的搜索框保持一致。
		in := field.SearchBar(c, &app.KnowledgePage.Query, field.SearchBarProps{
			Placeholder: locales.KnowledgeViewRecallPlaceholder(),
			Variant:     field.InputOutlined,
			Size:        theme.Middle,
			OnSearch:    func(string) { app.SearchKnowledge() },
		})
		in.Grow(1).Basis(0)
		if in.Submitted() {
			app.SearchKnowledge()
		}

		btn := action.Button(c, locales.KnowledgeViewSearch(), action.ButtonProps{Variant: action.Primary, Size: theme.Middle})
		if app.KnowledgePage.Searching {
			btn.Disabled(true)
		}
		if btn.Clicked() {
			app.SearchKnowledge()
		}
	})

	switch {
	case app.KnowledgePage.Searching:
		display.Text(c, locales.KnowledgeViewSearching(), display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
	case app.KnowledgePage.Searched:
		display.Text(c, locales.KnowledgeViewHitsSummary(len(app.KnowledgePage.Results), formatKnowledgeElapsed(app.KnowledgePage.SearchElapsed)),
			display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
	}

	if !app.KnowledgePage.Searched {
		return
	}
	if len(app.KnowledgePage.Results) == 0 {
		display.Empty(c, display.EmptyProps{
			Icon:        lucide.Search(),
			Title:       locales.KnowledgeViewNoHitsTitle(),
			Description: locales.KnowledgeViewNoHitsDesc(),
		})
		return
	}

	ui.Column(c).FillWidth().Gap(8).Children(func() {
		for i, hit := range app.KnowledgePage.Results {
			app.renderKnowledgeHitRow(c, tk, i, hit)
		}
	})
}

func (app *ChatApp) renderKnowledgeHitRow(c *ui.Context, tk *theme.Tokens, index int, hit knowledge.Hit) {
	// 命中卡片用带边框的 Block：与列表页/信息卡同一套表面，
	// 灰色填充块在深色主题下几乎看不出边界。
	card := layout.Block(c, layout.BlockProps{Variant: layout.BlockOutlined})
	card.Children(func() {
		ui.Column(c).FillWidth().Padding(12).Gap(6).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				// 排名用主色小方块强调：召回测试的核心就是「谁排第几」。
				ui.Box(c).Size(20, 20).Radius(6).Shrink(0).
					Background(tk.FillSecondary).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					display.Text(c, fmt.Sprintf("%d", index+1), display.TextProps{
						FontSize: FontCaption, Strong: true,
					})
				})
				display.Text(c, hit.Title, display.TextProps{FontSize: FontSmall, Strong: true, Rows: 1})
				if hit.Source != "" {
					// 来源标签是召回测试的核心信息：用户靠它判断「同一问题为什么换了排序」。
					display.Text(c, knowledgeSourceLabel(hit.Source), display.TextProps{
						FontSize: FontCaption, Type: display.TextSecondary,
					}).Padding(0, 4).Radius(4).Background(tk.FillTertiary)
				}
				if hit.Reranked {
					// 重排只改分数口径，不改召回来源：单独标一个「重排」，
					// 避免用户把 relevance 分数与 BM25 分数直接比较。
					display.Text(c, locales.KnowledgeViewReranked(), display.TextProps{
						FontSize: FontCaption, Type: display.TextSecondary,
					}).Padding(0, 4).Radius(4).Background(tk.FillTertiary)
				}
				ui.Spacer(c)
				// 分数口径随来源变化：RRF 融合分（~0.01）与 BM25 分（~0.5）
				// 量纲不同，统一叫「相关度」会让用户误以为可以横向比较。
				display.Text(c, locales.KnowledgeViewHitScore(hit.Index, knowledgeScoreLabel(hit)), display.TextProps{
					FontSize: FontCaption, Type: display.TextSecondary,
				})
			})
			display.Text(c, truncateKnowledgeText(hit.Text, maxKnowledgeRenderText), display.TextProps{
				FontSize: FontSmall, Type: display.TextSecondary, Rows: 4,
			})
		})
	})
}

func truncateKnowledgeText(text string, limit int) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit]) + "…"
}

func formatKnowledgeElapsed(d time.Duration) string {
	if d < time.Millisecond {
		return "<1ms"
	}
	return fmt.Sprintf("%.0fms", float64(d)/float64(time.Millisecond))
}

// formatKnowledgeSize 小文件按字节显示：统一用 KB 会让短笔记都变成「0.0 KB」。
func formatKnowledgeSize(n int) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < 1024*1024 {
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
}

// formatKnowledgeScore 展示检索分数（越大越相关）。
// BM25 是负值取反后的相对量，小语料下会非常小；过小的值直接标注 <0.001，
// 避免界面上出现一长串 0 或科学计数法。
func formatKnowledgeScore(score float64) string {
	if score <= 0 {
		return "—"
	}
	if score < 0.001 {
		return "<0.001"
	}
	return strconv.FormatFloat(score, 'f', 3, 64)
}

// knowledgeScoreLabel 按来源给出带口径的分数文案。
//
// 三种口径不可横向比较：BM25 是相对量、余弦是 0~1 相似度、
// RRF 是排名倒数之和（量级 ~0.01）。标签里写明口径，用户才不会
// 拿「0.016」去和「0.5」比大小。
func knowledgeScoreLabel(hit knowledge.Hit) string {
	score := formatKnowledgeScore(hit.Score)
	switch {
	case hit.Reranked:
		return locales.KnowledgeViewScoreRerank(score)
	case hit.Source == "vector":
		return locales.KnowledgeViewScoreCosine(score)
	case hit.Source == "hybrid":
		return locales.KnowledgeViewScoreFusion(score)
	default:
		return "BM25 " + score
	}
}

// renderKnowledgeEmpty 统一空态：改用 lobe 的 display.Empty。
//
// 自己拼图标+标题+描述会漏掉它内置的次级文字色、最大宽度与居中规则；
// 页面级空态用 Page 变体（图标在左、大标题），局部空态用默认居中版。
func (app *ChatApp) renderKnowledgeEmpty(c *ui.Context, title, description string) {
	display.Empty(c, display.EmptyProps{
		Icon:        lucide.Library(),
		Title:       title,
		Description: description,
		Page:        true,
	})
}

// renderKnowledgeCreateModal 新建知识库弹窗。
func (app *ChatApp) renderKnowledgeCreateModal(c *ui.Context) {
	if !app.KnowledgePage.CreateOpen {
		return
	}
	appModal(c, &app.KnowledgePage.CreateOpen, 420, func() {
		display.Text(c, locales.KnowledgeViewNewBase(), display.TextProps{FontSize: FontTitle, Strong: true})
		display.Text(c, locales.KnowledgeViewCreateDesc(), display.TextProps{
			FontSize: FontSmall, Type: display.TextSecondary,
		})

		// 用 field.Input / field.TextArea：边框、聚焦环、占位符颜色都由
		// 组件统一，和设置页表单是同一个观感；手搓的 TextInput 在深色主题下
		// 边框几乎看不见。
		name := field.Input(c, &app.KnowledgePage.NewName, field.InputProps{
			Variant:     field.InputOutlined,
			Size:        theme.Middle,
			Placeholder: locales.KnowledgeViewCreateNamePlaceholder(),
		}).FillWidth().AutoFocus()
		if name.Submitted() {
			app.CreateKnowledgeBase()
		}

		field.TextArea(c, &app.KnowledgePage.NewDescription, field.TextAreaProps{
			Variant:     field.InputOutlined,
			Placeholder: locales.KnowledgeViewCreateDescPlaceholder(),
			MinRows:     3,
			MaxRows:     5,
		}).FillWidth()

		ui.Row(c).FillWidth().Justify(ui.End).Gap(10).Children(func() {
			if action.Button(c, locales.CommonCancel(), action.ButtonProps{Variant: action.Default, Size: theme.Middle}).Clicked() {
				app.KnowledgePage.CreateOpen = false
				app.KnowledgePage.NewName = ""
				app.KnowledgePage.NewDescription = ""
			}
			if action.Button(c, locales.KnowledgeViewCreate(), action.ButtonProps{Variant: action.Primary, Size: theme.Middle}).Clicked() {
				app.CreateKnowledgeBase()
			}
		})
	})
}

// renderKnowledgeNoteModal 新建笔记弹窗。
func (app *ChatApp) renderKnowledgeNoteModal(c *ui.Context) {
	if !app.KnowledgePage.NoteOpen {
		return
	}
	appModal(c, &app.KnowledgePage.NoteOpen, 560, func() {
		display.Text(c, locales.KnowledgeViewNewNote(), display.TextProps{FontSize: FontTitle, Strong: true})
		display.Text(c, locales.KnowledgeViewNoteDesc(), display.TextProps{
			FontSize: FontSmall, Type: display.TextSecondary,
		})

		field.Input(c, &app.KnowledgePage.NewNoteTitle, field.InputProps{
			Variant:     field.InputOutlined,
			Size:        theme.Middle,
			Placeholder: locales.KnowledgeViewNoteTitlePlaceholder(),
		}).FillWidth().AutoFocus()

		// 笔记正文是长文本：给足 12 行，超过后内部滚动，不把弹窗撑出屏幕。
		field.TextArea(c, &app.KnowledgePage.NewNoteContent, field.TextAreaProps{
			Variant:     field.InputOutlined,
			Placeholder: locales.KnowledgeViewNoteContentPlaceholder(),
			MinRows:     12,
			MaxRows:     12,
		}).FillWidth()

		ui.Row(c).FillWidth().Justify(ui.End).Gap(10).Children(func() {
			if action.Button(c, locales.CommonCancel(), action.ButtonProps{Variant: action.Default, Size: theme.Middle}).Clicked() {
				app.KnowledgePage.NoteOpen = false
				app.KnowledgePage.NewNoteTitle = ""
				app.KnowledgePage.NewNoteContent = ""
			}
			if action.Button(c, locales.KnowledgeViewImport(), action.ButtonProps{Variant: action.Primary, Size: theme.Middle}).Clicked() {
				app.ImportKnowledgeNote()
			}
		})
	})
}

// renderKnowledgeDeleteConfirm 删除条目二次确认。
func (app *ChatApp) renderKnowledgeDeleteConfirm(c *ui.Context) {
	id := app.KnowledgePage.DeleteItemID
	if id == "" {
		return
	}
	title := locales.KnowledgeViewThisItem()
	for _, item := range app.KnowledgePage.Items {
		if item.ID == id {
			title = item.Title
			break
		}
	}

	open := true
	appConfirm(c, &open, 400, appConfirmProps{
		Title:        locales.KnowledgeViewDeleteItemTitle(),
		Description:  locales.KnowledgeViewDeleteItemDesc(),
		Items:        []string{title},
		ConfirmLabel: locales.CommonDelete(),
		Danger:       true,
		OnConfirm:    func() { app.DeleteKnowledgeItem(id) },
	})
	// appConfirm 的取消只关闭它自己的局部状态；这里把页面的待删项一并清掉。
	if !open {
		app.KnowledgePage.DeleteItemID = ""
	}
}

// renderKnowledgeBaseDeleteConfirm 删除整个知识库的二次确认。
func (app *ChatApp) renderKnowledgeBaseDeleteConfirm(c *ui.Context) {
	id := app.KnowledgePage.DeleteBaseID
	if id == "" {
		return
	}
	name := locales.KnowledgeViewThisBase()
	itemCount := 0
	for _, base := range app.KnowledgePage.Bases {
		if base.ID == id {
			name = base.Name
			if st, ok := app.KnowledgePage.Stats[id]; ok {
				itemCount = st.Total
			}
			break
		}
	}

	desc := locales.KnowledgeViewDeleteBaseDesc()
	if itemCount > 0 {
		desc = locales.KnowledgeViewDeleteBaseDescCount(itemCount)
	}

	open := true
	appConfirm(c, &open, 420, appConfirmProps{
		Title:        locales.KnowledgeViewDeleteBaseTitle(),
		Description:  desc,
		Items:        []string{name},
		ConfirmLabel: locales.KnowledgeViewDeleteBaseTitle(),
		Danger:       true,
		OnConfirm:    func() { app.DeleteKnowledgeBase(id) },
	})
	if !open {
		app.KnowledgePage.DeleteBaseID = ""
	}
}

// knowledgeSourceLabel 把命中来源翻成中文短标签。
func knowledgeSourceLabel(source string) string {
	switch source {
	case "hybrid":
		return locales.KnowledgeViewSourceHybrid()
	case "vector":
		return locales.KnowledgeViewSourceVector()
	default:
		return locales.KnowledgeViewSourceFullText()
	}
}

// renderKnowledgeItemStatus 状态列：用 display.Tag 表达三种状态。
//
// 标签自带语义色阶与圆角，比自己叠图标+文字更一致；进度仍用文字，
// 因为它是连续量，做成标签反而读不出变化。
//
// 判定顺序：终态（失败/中断）优先于进度。嵌入失败时 progress 会停在
// 中间值，若先判进度，条目会永远显示「嵌入中 N%」而看不到失败原因。
func (app *ChatApp) renderKnowledgeItemStatus(c *ui.Context, tk *theme.Tokens, item knowledge.Item) {
	cell := ui.Row(c).Width(knowledgeColStatus).Shrink(0).AlignItems(ui.Center).Gap(4)
	cell.Children(func() {
		// 实时进度优先：进度回调比条目快照更新，重新索引时能立刻看到百分比。
		progress := item.Progress
		if p, ok := app.KnowledgePage.ItemProgress[item.ID]; ok {
			progress = p
		}
		reindexing := app.KnowledgePage.ReindexingItemID == item.ID

		switch {
		case item.Status == knowledge.StatusFailed:
			display.Tag(c, locales.KnowledgeViewStatusFailed(), display.TagProps{
				Variant: display.TagFilled, Color: display.TagError, Size: theme.Small,
			})
		case item.Status == knowledge.StatusInterrupted:
			display.Tag(c, locales.KnowledgeViewStatusInterrupted(), display.TagProps{
				Variant: display.TagFilled, Color: display.TagWarning, Size: theme.Small,
			})
		case item.EmbeddingError != "":
			// 全文仍可检索，所以不是「失败」而是「嵌入失败」：
			// 用警告色提示需要重建，但不暗示资料不可用。
			display.Tag(c, locales.KnowledgeViewStatusEmbeddingFailed(), display.TagProps{
				Variant: display.TagFilled, Color: display.TagWarning, Size: theme.Small,
			})
		case reindexing || (progress > 0 && progress < 100):
			// 与 Cherry Studio 一致：转圈图标 + 「嵌入中 N%」，
			// 让「正在动」这件事在状态列里一眼可见。
			display.Icon(c, lucide.LoaderCircle(), display.IconProps{Size: 12}).TextColor(tk.Warning)
			label := locales.KnowledgeViewStatusEmbedding(progress)
			if reindexing && progress == 0 {
				label = locales.KnowledgeViewStatusReindexing()
			}
			display.Text(c, label, display.TextProps{
				FontSize: FontCaption, Type: display.TextWarning, Rows: 1,
			})
		default:
			display.Tag(c, locales.KnowledgeViewStatusReady(), display.TagProps{
				Variant: display.TagFilled, Color: display.TagSuccess, Size: theme.Small,
			})
		}
	})
}

// renderKnowledgeSettingsPanel 详情页「参数」页签内的表单（不弹窗）。
func (app *ChatApp) renderKnowledgeSettingsPanel(c *ui.Context, tk *theme.Tokens) {
	if app.KnowledgePage.KnowledgeSettingsForm == nil {
		// 页签里直接展示表单：首次进入时把当前值装进草稿。
		app.OpenKnowledgeSettings()
	}
	form.View(c, app.KnowledgePage.KnowledgeSettingsForm, form.Props[struct{}]{
		Variant: form.Borderless,
		Layout:  form.Horizontal,
		Gap:     24,
		// 字段校验在 Field 上声明；这里只负责把提交收敛到同一个动作。
		OnSubmit: func(struct{}) error {
			app.SaveKnowledgeSettings()
			return nil
		},
	}, func() {
		display.Text(c, locales.KnowledgeViewSettingsHint(),
			display.TextProps{FontSize: FontSmall, Type: display.TextSecondary, Rows: 2})
		app.renderKnowledgeSettingsFields(c)
		ui.Row(c).FillWidth().Justify(ui.Start).Gap(10).Children(func() {
			if action.Button(c, locales.KnowledgeViewSaveSettings(), action.ButtonProps{Variant: action.Primary, Size: theme.Middle}).Clicked() {
				app.SaveKnowledgeSettings()
			}
			if action.Button(c, locales.KnowledgeViewReload(), action.ButtonProps{Variant: action.Default, Size: theme.Middle}).Clicked() {
				app.OpenKnowledgeSettings()
			}
		})
	})
}

// renderKnowledgeSettingsFields 参数表单字段（弹窗与页签共用）。
//
// 用 form 包而不是手搓 label + 输入框：它统一处理标签列宽、分隔线、
// 必填与校验错误的展示，也与设置页其余表单同源。
func (app *ChatApp) renderKnowledgeSettingsFields(c *ui.Context) {
	d := &app.KnowledgePage.SettingsDraft
	value := func(v string) any { return v }

	form.Group(c, app.KnowledgePage.KnowledgeSettingsForm, form.GroupProps{
		Title: locales.KnowledgeViewGroupBasic(), Fixed: true,
	}, func() {
		form.Field(c, app.KnowledgePage.KnowledgeSettingsForm, form.FieldProps{
			Name: "name", Label: locales.KnowledgeViewColName(), Value: value(d.Name), Required: true,
		}, func() {
			field.Input(c, &d.Name, field.InputProps{Variant: field.InputOutlined, Size: theme.Middle}).FillWidth()
		})

		form.Field(c, app.KnowledgePage.KnowledgeSettingsForm, form.FieldProps{
			Name: "desc", Label: locales.KnowledgeViewFieldDescription(), Value: value(d.Description),
			Layout: form.Vertical,
		}, func() {
			field.TextArea(c, &d.Description, field.TextAreaProps{
				Variant: field.InputOutlined,
				MinRows: 3,
				MaxRows: 5,
			}).FillWidth()
		})

	})
	form.Group(c, app.KnowledgePage.KnowledgeSettingsForm, form.GroupProps{
		Title: locales.KnowledgeViewGroupChunking(), Desc: locales.KnowledgeViewGroupChunkingDesc(), Fixed: true,
	}, func() {
		form.Field(c, app.KnowledgePage.KnowledgeSettingsForm, form.FieldProps{
			Name: "chunk", Label: locales.KnowledgeViewFieldChunkSize(), Desc: locales.KnowledgeViewFieldChunkSizeDesc(),
			Value: value(d.ChunkSize), MinWidth: 120,
			Validate: func() string {
				n, err := strconv.Atoi(strings.TrimSpace(d.ChunkSize))
				if err != nil || n < 64 {
					return locales.KnowledgeViewErrChunkSize()
				}
				return ""
			},
		}, func() {
			field.Input(c, &d.ChunkSize, field.InputProps{Variant: field.InputOutlined, Size: theme.Middle}).FillWidth()
		})

		form.Field(c, app.KnowledgePage.KnowledgeSettingsForm, form.FieldProps{
			Name: "overlap", Label: locales.KnowledgeViewFieldOverlap(), Desc: locales.KnowledgeViewFieldOverlapDesc(),
			Value: value(d.ChunkOverlap), MinWidth: 120,
			Validate: func() string {
				n, err := strconv.Atoi(strings.TrimSpace(d.ChunkOverlap))
				if err != nil || n < 0 {
					return locales.KnowledgeViewErrOverlapNegative()
				}
				size, _ := strconv.Atoi(strings.TrimSpace(d.ChunkSize))
				if size > 0 && n >= size {
					return locales.KnowledgeViewErrOverlapTooLarge()
				}
				return ""
			},
		}, func() {
			field.Input(c, &d.ChunkOverlap, field.InputProps{Variant: field.InputOutlined, Size: theme.Middle}).FillWidth()
		})

		form.Field(c, app.KnowledgePage.KnowledgeSettingsForm, form.FieldProps{
			Name: "topk", Label: "Top K", Desc: "1~50", Value: value(d.TopK), MinWidth: 120,
			Validate: func() string {
				n, err := strconv.Atoi(strings.TrimSpace(d.TopK))
				if err != nil || n <= 0 || n > 50 {
					return locales.KnowledgeViewErrTopK()
				}
				return ""
			},
		}, func() {
			field.Input(c, &d.TopK, field.InputProps{Variant: field.InputOutlined, Size: theme.Middle}).FillWidth()
		})

		form.Field(c, app.KnowledgePage.KnowledgeSettingsForm, form.FieldProps{
			Name: "threshold", Label: locales.KnowledgeViewFieldThreshold(), Desc: locales.KnowledgeViewFieldThresholdDesc(),
			Value: value(d.Threshold), MinWidth: 120,
			Validate: func() string {
				f, err := strconv.ParseFloat(strings.TrimSpace(d.Threshold), 64)
				if err != nil || f < 0 || f > 1 {
					return locales.KnowledgeViewErrThreshold()
				}
				return ""
			},
		}, func() {
			field.Input(c, &d.Threshold, field.InputProps{Variant: field.InputOutlined, Size: theme.Middle}).FillWidth()
		})

	})
	if f, _ := strconv.ParseFloat(strings.TrimSpace(d.Threshold), 64); f > 0 &&
		app.Knowledge != nil && app.Knowledge.Reranker() == nil {
		display.Text(c, locales.KnowledgeViewThresholdNoReranker(),
			display.TextProps{FontSize: FontCaption, Type: display.TextWarning})
	}
	if d.Error != "" {
		display.Text(c, d.Error, display.TextProps{FontSize: FontSmall, Type: display.TextDanger})
	}
}

// settingsLabel 表单小标题。
func settingsLabel(c *ui.Context, tk *theme.Tokens, label string) {
	display.Text(c, label, display.TextProps{FontSize: FontCaption, Type: display.TextSecondary, Strong: true})
}

// renderKnowledgeStatsTag 列表页的条目数与状态徽标。
//
// 三种状态互斥呈现，不叠三个 tag：绿=全部就绪、蓝=有索引在进行、红=有失败。
// 一个都没有时不显示，避免空库挂一个「0 条」的灰标签。
func (app *ChatApp) renderKnowledgeStatsTag(c *ui.Context, baseID string) {
	stats, ok := app.KnowledgePage.Stats[baseID]
	if !ok || stats.Total == 0 {
		return
	}
	label := locales.CommonItems(stats.Total)
	props := display.TagProps{Variant: display.TagFilled, Size: theme.Small, Color: display.TagGray}
	switch {
	case stats.Failed > 0:
		props.Color = display.TagError
		label = locales.KnowledgeViewStatsFailed(stats.Total, stats.Failed)
	case stats.Indexing > 0:
		props.Color = display.TagProcessing
		label = locales.KnowledgeViewStatsIndexing(stats.Total, stats.Indexing)
	default:
		props.Color = display.TagSuccess
	}
	display.Tag(c, label, props)
}
