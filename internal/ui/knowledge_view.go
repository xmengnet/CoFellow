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

	"zcode-go/internal/knowledge"
)

// knowledgeContentWidth 与插件市场同轴：所有页面落在一条居中内容列内。
const knowledgeContentWidth float32 = 1000

// maxKnowledgeRenderText 检索片段 / 内联预览的渲染上限。
// 渲染整段 4KB 文本会让一帧构建出上千个文字节点；这里只画开头，
// 完整内容由 Agent 的 kb_read 工具读取。
const maxKnowledgeRenderText = 320

// renderKnowledgeMainView 是知识库主视图入口：列表页 / 条目页。
func (app *ChatApp) renderKnowledgeMainView(c *ui.Context) {
	tk := theme.TokensOf(c)

	ui.Column(c).Fill().Background(tk.BgLayout).Children(func() {
		scroll := ui.Scroll(c).Vertical().Fill()
		scroll.Children(func() {
			ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(knowledgePagePaddingY, knowledgePagePaddingX, 32, knowledgePagePaddingX).Children(func() {
				ui.Column(c).FillWidth().MaxWidth(knowledgeContentWidth).Gap(16).Children(func() {
					// 服务缺席时不渲染任何写操作入口：按钮点了也不会有结果。
					if app.Knowledge == nil {
						display.Text(c, "知识库", display.TextProps{FontSize: FontPage, Strong: true})
						app.renderKnowledgeEmpty(c, "知识库不可用",
							"知识库数据库未能初始化，请检查应用数据目录权限后重启应用。")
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
	app.renderKnowledgeEmbeddingModal(c)
	app.renderKnowledgeRowMenuOverlay(c, theme.TokensOf(c))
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
				display.Icon(c, lucide.ChevronLeft(), display.IconProps{Size: display.IconSmall}).TextColor(theme.TokensOf(c).TextSecondary)
				display.Text(c, "知识库", display.TextProps{FontSize: FontBody, Type: display.TextSecondary})
			})
			if back.Clicked() {
				app.KnowledgePage.SelectedBaseID = ""
				app.KnowledgePage.Results = nil
				app.KnowledgePage.Searched = false
				app.KnowledgePage.resetNotice()
				// 列表页需要最新的库级信息（例如刚导入后的条目数）。
				app.ReloadKnowledgeBases()
			}
		} else {
			display.Text(c, "知识库", display.TextProps{FontSize: FontPage, Strong: true})
		}

		ui.Spacer(c)

		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			if inDetail {
				app.renderKnowledgeDetailActions(c)
				return
			}
			if app.pluginHeaderTextButton(c, "新建知识库", lucide.Plus(), true).Clicked() {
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
			display.Text(c, fmt.Sprintf("正在导入 %d 个文件…", app.KnowledgePage.Importing),
				display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})
		})
		return
	}
	// 「参数」不再挂顶栏按钮：它是详情页的第三个页签，放这里会和页签重复，
	// 而且 SlidersVertical 作为按钮前置图标时会被当成实心块渲染。
	if app.pluginHeaderTextButton(c, "笔记", lucide.FilePlus(), false).Clicked() {
		app.KnowledgePage.NoteOpen = true
	}
	if app.pluginHeaderTextButton(c, "导入文件", lucide.Upload(), true).Clicked() {
		app.pickKnowledgeFiles()
	}
}

// pickKnowledgeFiles 调起宿主文件选择器并导入选中的文本文件。
// 宿主未注入 OnPickKnowledgeFiles（无头测试/CLI）时给出明确提示，而不是静默无响应。
func (app *ChatApp) pickKnowledgeFiles() {
	if app.OnPickKnowledgeFiles == nil {
		app.KnowledgePage.Notice = "当前环境不支持系统文件选择器"
		app.KnowledgePage.NoticeIsError = true
		return
	}
	paths, err := app.OnPickKnowledgeFiles()
	if err != nil {
		app.KnowledgePage.Notice = fmt.Sprintf("选择文件失败：%v", err)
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
	tk := theme.TokensOf(c)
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
			Label: "Dismiss knowledge notice", Tip: "关闭提示", Size: iconBtnSmall,
		})
		if closeBtn.Clicked() {
			app.KnowledgePage.resetNotice()
		}
	})
}

// renderKnowledgeBaseList 列表页：每个知识库一行，显示名称、描述与条目数。
func (app *ChatApp) renderKnowledgeBaseList(c *ui.Context) {
	if len(app.KnowledgePage.Bases) == 0 {
		app.renderKnowledgeEmpty(c, "还没有知识库",
			"知识库用于存放你主动导入的手册、规范与笔记；模型检索时只读取你放进来的资料。")
		return
	}

	tk := theme.TokensOf(c)
	ui.Column(c).FillWidth().Gap(8).Children(func() {
		for _, base := range app.KnowledgePage.Bases {
			app.renderKnowledgeBaseRow(c, tk, base)
		}
	})
}

func (app *ChatApp) renderKnowledgeBaseRow(c *ui.Context, tk *theme.Tokens, base knowledge.Base) {
	id := base.ID
	row := layout.Block(c, layout.BlockProps{Variant: layout.BlockBorderless, Clickable: true}).
		Label("Knowledge base " + base.Name)
	row.Children(func() {
		ui.Row(c).FillWidth().Padding(12, 14).Radius(tk.BorderRadius).
			Background(tk.FillTertiary).AlignItems(ui.Center).Gap(10).Children(func() {
			display.Icon(c, lucide.Library(), display.IconProps{Size: display.IconSmall}).TextColor(tk.Primary)
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					display.Text(c, base.Name, display.TextProps{FontSize: FontBody, Strong: true})
					app.renderKnowledgeStatsTag(c, base.ID)
				})
				if base.Description != "" {
					display.Text(c, base.Description, display.TextProps{
						FontSize: FontSmall, Type: display.TextSecondary, Rows: 2,
					})
				}
				display.Text(c, knowledgeBaseMetaLine(base), display.TextProps{
					FontSize: FontCaption, Type: display.TextSecondary,
				})
			})
			display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextTertiary)
		})
	})
	if row.Clicked() {
		app.OpenKnowledgeBase(id)
	}
}

// knowledgeBaseMetaLine 一行元信息：条目相关参数都是用户可理解的检索口径。
func knowledgeBaseMetaLine(base knowledge.Base) string {
	parts := []string{
		fmt.Sprintf("分块 %d / 重叠 %d tokens", base.ChunkSize, base.ChunkOverlap),
		fmt.Sprintf("Top K %d", base.TopK),
	}
	if base.EmbeddingModel == "" {
		parts = append(parts, "全文检索")
	} else {
		parts = append(parts, "混合检索 · "+base.EmbeddingModel)
	}
	return strings.Join(parts, " · ")
}

// renderKnowledgeBaseDetail 条目页：条目列表 + 召回测试面板。
func (app *ChatApp) renderKnowledgeBaseDetail(c *ui.Context) {
	base := app.knowledgeBaseByID(app.KnowledgePage.SelectedBaseID)
	if base == nil {
		// 快照里没有该库：通常是被外部删除。渲染期不查库（否则每帧两次 SELECT），
		// 只提示用户返回列表；列表本身在返回时会重新加载。
		app.renderKnowledgeEmpty(c, "找不到该知识库", "它可能已被删除，返回列表重新选择。")
		return
	}

	tk := theme.TokensOf(c)
	ui.Column(c).FillWidth().Gap(10).Children(func() {
		display.Text(c, base.Name, display.TextProps{FontSize: FontTitle, Strong: true})
		if base.Description != "" {
			display.Text(c, base.Description, display.TextProps{
				FontSize: FontSmall, Type: display.TextSecondary, Rows: 2,
			})
		}
		display.Text(c, knowledgeBaseMetaLine(*base), display.TextProps{
			FontSize: FontCaption, Type: display.TextSecondary,
		})
		app.renderKnowledgeEmbeddingBar(c, tk)
	})

	// 三个页签而不是把三块内容竖着堆：条目多起来以后，召回测试会被挤到
	// 屏幕之外，用户要滚很久才能调参。
	tab := app.KnowledgePage.DetailTab
	nav.Tabs(c, &tab, nav.TabsProps{
		Variant: nav.TabsSquare,
		Size:    theme.Middle,
		Items: []nav.TabItem{
			{Label: fmt.Sprintf("资料（%d）", len(app.KnowledgePage.Items))},
			{Label: "召回测试", Icon: lucide.FlaskConical()},
			{Label: "参数", Icon: lucide.SlidersVertical()},
		},
	}, func(i int) {})
	app.KnowledgePage.DetailTab = tab

	switch app.KnowledgePage.DetailTab {
	case 1:
		app.renderKnowledgeRecallPanel(c, tk)
	case 2:
		app.renderKnowledgeSettingsPanel(c, tk)
	default:
		app.renderKnowledgeItems(c, tk)
	}
}

// renderKnowledgeEmbeddingBar 向量索引状态条：配置嵌入模型、重建、查看进度。
//
// 不做成「导入时静默失败」：用户必须能一眼看出当前是纯 BM25 还是混合检索，
// 以及已索引多少分块——否则「为什么搜不到」无从排查。
func (app *ChatApp) renderKnowledgeEmbeddingBar(c *ui.Context, tk *theme.Tokens) {
	state := app.KnowledgePage.EmbeddingState
	configured := app.KnowledgePage.EmbeddingAvailable

	label := "全文检索（未配置嵌入模型）"
	if configured {
		label = fmt.Sprintf("混合检索 · %s · 已索引 %d/%d", state.Model, state.Indexed, state.Total)
		if state.Model == "" {
			label = "混合检索 · 等待首次索引"
		}
	} else if state.Model != "" {
		label = fmt.Sprintf("全文检索 · 历史向量 %s（%d 条，已停用）", state.Model, state.Indexed)
	}

	ui.Row(c).FillWidth().Padding(8, 10).Radius(tk.BorderRadiusSM).
		Background(tk.FillSecondary).AlignItems(ui.Center).Gap(8).Children(func() {
		display.Icon(c, lucide.Sparkles(), display.IconProps{Size: display.IconSmall}).TextColor(tk.Primary)
		display.Text(c, label, display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})
		ui.Spacer(c)

		if app.KnowledgePage.EmbedBusy {
			display.Text(c, "处理中…", display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
			return
		}
		if configured && state.Total > 0 && state.Indexed < state.Total {
			if app.pluginSmallButton(c, "重建索引", "Rebuild knowledge embeddings").Clicked() {
				app.RebuildKnowledgeEmbeddings()
			}
		}
		if app.pluginSmallButton(c, "嵌入模型", "Configure knowledge embedding model").Clicked() {
			app.OpenKnowledgeEmbeddingModal()
		}
	})
}

// renderKnowledgeItems 条目表格：名称 / 类型 / 状态 / 更新时间。
//
// 用表格而不是卡片：知识库会有几十到上百条资料，卡片会把每条的元信息摊成
// 两行，滚动成本高；Cherry Studio 的做法是一行一条、状态列直接给出进度。
func (app *ChatApp) renderKnowledgeItems(c *ui.Context, tk *theme.Tokens) {
	items := app.KnowledgePage.Items
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		display.Text(c, "资料", display.TextProps{FontSize: FontTitle, Strong: true})
		ui.Spacer(c)
		display.Text(c, fmt.Sprintf("%d 条", len(items)), display.TextProps{
			FontSize: FontCaption, Type: display.TextSecondary,
		})
	})

	if len(items) == 0 {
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
			Title:       "还没有资料",
			Description: "用右上角「导入文件」导入文档，或点「笔记」手写一条。",
		})
		return
	}

	// 表头
	ui.Row(c).FillWidth().Padding(6, 10).BorderWidth(0, 0, 1, 0).
		BorderColor(tk.BorderSecondary).AlignItems(ui.Center).Gap(10).Children(func() {
		ui.Box(c).Width(knowledgeColIcon).Shrink(0)
		colHeader(c, tk, "名称", 3)
		colFixedHeader(c, tk, "类型", knowledgeColKind)
		colFixedHeader(c, tk, "状态", knowledgeColStatus)
		colFixedHeader(c, tk, "更新时间", knowledgeColTime)
		ui.Box(c).Width(knowledgeColMenu).Shrink(0)
	})

	ui.Column(c).FillWidth().Children(func() {
		for _, item := range items {
			app.renderKnowledgeItemRow(c, tk, item)
		}
	})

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

func (app *ChatApp) renderKnowledgeItemRow(c *ui.Context, tk *theme.Tokens, item knowledge.Item) {
	id := item.ID
	hovered := false

	row := ui.Row(c).FillWidth().Padding(knowledgeRowPaddingY, knowledgeRowPaddingX).Height(knowledgeRowHeight).
		BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).
		AlignItems(ui.Center).Gap(10)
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
		btn := ui.ButtonBase(c).Size(24, 24).Radius(tk.BorderRadiusSM).
			AlignItems(ui.Center).Justify(ui.Center).Cursor(ui.CursorPointer).
			Label("Knowledge item menu " + item.Title)
		if hovered || app.KnowledgePage.RowMenuItemID == id {
			btn.Background(tk.FillSecondary)
		}
		btn.Children(func() {
			display.Icon(c, lucide.Ellipsis(), display.IconProps{Size: 14}).TextColor(tk.TextSecondary)
		})
		if btn.Clicked() {
			if app.KnowledgePage.RowMenuItemID == id {
				app.KnowledgePage.RowMenuItemID = ""
			} else {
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
		return "文件"
	case knowledge.ItemTypeNote:
		return "笔记"
	case knowledge.ItemTypeURL:
		return "网页"
	default:
		return "文本"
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
		return "刚刚"
	case d < time.Hour:
		return fmt.Sprintf("%d 分钟前", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d 小时前", int(d.Hours()))
	default:
		return t.Format("01-02 15:04")
	}
}

// knowledgeItemMeta 一行说明：类型、大小与入口来源。
func knowledgeItemMeta(item knowledge.Item) string {
	kind := "文本"
	switch item.ItemType {
	case knowledge.ItemTypeFile:
		kind = "文件"
	case knowledge.ItemTypeNote:
		kind = "笔记"
	case knowledge.ItemTypeURL:
		kind = "网页"
	}
	parts := []string{kind, formatKnowledgeSize(item.SizeBytes)}
	if item.RelativePath != "" && item.RelativePath != item.Title {
		parts = append(parts, filepath.Base(item.RelativePath))
	}
	if item.Error != "" {
		parts = append(parts, "错误："+item.Error)
	}
	return strings.Join(parts, " · ")
}

// renderKnowledgeRecallPanel 召回测试：固定问题 → 命中片段 → 排序与耗时。
// 它是调参的唯一可信依据，所以结果里带分数与来源片段号。
func (app *ChatApp) renderKnowledgeRecallPanel(c *ui.Context, tk *theme.Tokens) {
	display.Text(c, "召回测试", display.TextProps{FontSize: FontTitle, Strong: true})
	display.Text(c, "用真实问题验证检索是否命中；结果只读当前知识库。", display.TextProps{
		FontSize: FontSmall, Type: display.TextSecondary,
	})

	// 用 field.SearchBar：搜索图标、清除按钮与回车行为都由组件负责，
	// 不必再手写高度/圆角/边框，也和其他页面的搜索框保持一致。
	in := field.SearchBar(c, &app.KnowledgePage.Query, field.SearchBarProps{
		Placeholder: "输入一个真实问题，例如：差旅住宿标准是多少？",
		Variant:     field.InputOutlined,
		Size:        theme.Middle,
		OnSearch:    func(string) { app.SearchKnowledge() },
	})
	if in.Submitted() {
		app.SearchKnowledge()
	}

	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		if action.Button(c, "检索", action.ButtonProps{Variant: action.Primary, Size: theme.Small}).Clicked() {
			app.SearchKnowledge()
		}
		if app.KnowledgePage.Searched {
			display.Text(c, fmt.Sprintf("%d 条命中 · %s", len(app.KnowledgePage.Results), formatKnowledgeElapsed(app.KnowledgePage.SearchElapsed)),
				display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
		}
	})

	if !app.KnowledgePage.Searched {
		return
	}
	if len(app.KnowledgePage.Results) == 0 {
		display.Text(c, "没有命中。试试更短的关键词，或确认资料已成功导入。", display.TextProps{
			FontSize: FontSmall, Type: display.TextSecondary,
		})
		return
	}

	ui.Column(c).FillWidth().Gap(6).Children(func() {
		for i, hit := range app.KnowledgePage.Results {
			app.renderKnowledgeHitRow(c, tk, i, hit)
		}
	})
}

func (app *ChatApp) renderKnowledgeHitRow(c *ui.Context, tk *theme.Tokens, index int, hit knowledge.Hit) {
	ui.Column(c).FillWidth().Padding(8, 10).Radius(tk.BorderRadiusSM).
		Background(tk.FillSecondary).Gap(3).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			display.Text(c, fmt.Sprintf("#%d", index+1), display.TextProps{
				FontSize: FontCaption, Strong: true, Type: display.TextSecondary,
			})
			display.Text(c, hit.Title, display.TextProps{FontSize: FontSmall, Strong: true, Rows: 1})
			if hit.Source != "" {
				// 来源标签是召回测试的核心信息：用户靠它判断「同一问题为什么换了排序」。
				display.Text(c, knowledgeSourceLabel(hit.Source), display.TextProps{
					FontSize: FontCaption, Type: display.TextSecondary,
				}).Padding(0, 4).Radius(4).Background(tk.FillTertiary)
			}
			ui.Spacer(c)
			display.Text(c, fmt.Sprintf("片段#%d · %s", hit.Index, formatKnowledgeScore(hit.Score)), display.TextProps{
				FontSize: FontCaption, Type: display.TextSecondary,
			})
		})
		display.Text(c, truncateKnowledgeText(hit.Text, maxKnowledgeRenderText), display.TextProps{
			FontSize: FontSmall, Type: display.TextSecondary, Rows: 4,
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
	tk := theme.TokensOf(c)
	appModal(c, &app.KnowledgePage.CreateOpen, 420, func() {
		display.Text(c, "新建知识库", display.TextProps{FontSize: FontTitle, Strong: true})
		display.Text(c, "一个知识库是一组相关资料；模型检索时只读取你导入的内容。", display.TextProps{
			FontSize: FontSmall, Type: display.TextSecondary,
		})

		name := ui.TextInput(c, &app.KnowledgePage.NewName).FillWidth().Height(36).
			Padding(0, 10).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).
			Border(1, tk.Border).Placeholder("名称，例如：员工手册").AutoFocus()
		if name.Submitted() {
			app.CreateKnowledgeBase()
		}

		ui.TextArea(c, &app.KnowledgePage.NewDescription).FillWidth().Height(72).MinHeight(72).
			Padding(8, 10).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).
			Border(1, tk.Border).Placeholder("描述（可选）")

		ui.Row(c).FillWidth().Justify(ui.End).Gap(10).Children(func() {
			if action.Button(c, "取消", action.ButtonProps{Variant: action.Default, Size: theme.Middle}).Clicked() {
				app.KnowledgePage.CreateOpen = false
				app.KnowledgePage.NewName = ""
				app.KnowledgePage.NewDescription = ""
			}
			if action.Button(c, "创建", action.ButtonProps{Variant: action.Primary, Size: theme.Middle}).Clicked() {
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
	tk := theme.TokensOf(c)
	appModal(c, &app.KnowledgePage.NoteOpen, 560, func() {
		display.Text(c, "新建笔记", display.TextProps{FontSize: FontTitle, Strong: true})
		display.Text(c, "支持 Markdown；导入后按标题与段落切分。", display.TextProps{
			FontSize: FontSmall, Type: display.TextSecondary,
		})

		ui.TextInput(c, &app.KnowledgePage.NewNoteTitle).FillWidth().Height(36).
			Padding(0, 10).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).
			Border(1, tk.Border).Placeholder("标题").AutoFocus()

		ui.TextArea(c, &app.KnowledgePage.NewNoteContent).FillWidth().Height(220).MinHeight(220).
			Padding(8, 10).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).
			Border(1, tk.Border).Placeholder("# 小节标题\n\n正文…")

		ui.Row(c).FillWidth().Justify(ui.End).Gap(10).Children(func() {
			if action.Button(c, "取消", action.ButtonProps{Variant: action.Default, Size: theme.Middle}).Clicked() {
				app.KnowledgePage.NoteOpen = false
				app.KnowledgePage.NewNoteTitle = ""
				app.KnowledgePage.NewNoteContent = ""
			}
			if action.Button(c, "导入", action.ButtonProps{Variant: action.Primary, Size: theme.Middle}).Clicked() {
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
	title := "该条目"
	for _, item := range app.KnowledgePage.Items {
		if item.ID == id {
			title = item.Title
			break
		}
	}

	open := true
	appConfirm(c, &open, 400, appConfirmProps{
		Title:        "删除资料",
		Description:  "删除后该条目的全文与检索索引会一起移除，无法恢复。",
		Items:        []string{title},
		ConfirmLabel: "删除",
		Danger:       true,
		OnConfirm:    func() { app.DeleteKnowledgeItem(id) },
	})
	// appConfirm 的取消只关闭它自己的局部状态；这里把页面的待删项一并清掉。
	if !open {
		app.KnowledgePage.DeleteItemID = ""
	}
}

// renderKnowledgeEmbeddingModal 「嵌入模型」弹窗：选供应商 + 填模型名 + 测试保存。
func (app *ChatApp) renderKnowledgeEmbeddingModal(c *ui.Context) {
	if !app.KnowledgePage.EmbedModelOpen {
		return
	}
	tk := theme.TokensOf(c)
	appModal(c, &app.KnowledgePage.EmbedModelOpen, 520, func() {
		display.Text(c, "嵌入模型", display.TextProps{FontSize: FontTitle, Strong: true})
		display.Text(c, "配置后知识库从纯全文检索升级为「BM25 + 向量」混合检索；不配置也能正常使用。",
			display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})

		// 每个下拉上方一行小标题。两项：供应商 + 模型——与 Cherry Studio 一致，
		// 目录刷新属于设置页，这里只从已配置供应商里挑选。
		display.Text(c, "供应商", display.TextProps{
			FontSize: FontCaption, Type: display.TextSecondary, Strong: true,
		})
		providerItems := make([]overlay.MenuItem, 0, len(app.KnowledgePage.EmbedProviders))
		providerLabel := "选择供应商"
		for _, p := range app.KnowledgePage.EmbedProviders {
			if p.Disabled {
				continue
			}
			providerItems = append(providerItems, overlay.MenuItem{Key: p.ID, Label: p.Name})
			if p.ID == app.KnowledgePage.EmbedProviderID {
				providerLabel = p.Name
			}
		}
		if chose := embedPicker(c, tk, providerLabel, providerItems,
			&app.KnowledgePage.EmbedProviderMenuOpen); chose != "" {
			app.SelectEmbeddingProvider(chose)
		}

		display.Text(c, "模型", display.TextProps{
			FontSize: FontCaption, Type: display.TextSecondary, Strong: true,
		})
		candidates := withCurrentEmbedding(app.KnowledgePage.EmbedCandidates, app.KnowledgePage.EmbedModel)
		modelItems := make([]overlay.MenuItem, 0, len(candidates))
		modelLabel := fmt.Sprintf("选择嵌入模型（%d 个可选）", len(candidates))
		for _, m := range candidates {
			label := m.ID
			if name := strings.TrimSpace(m.Name); name != "" && name != m.ID {
				label = m.ID + "  (" + name + ")"
			}
			modelItems = append(modelItems, overlay.MenuItem{Key: m.ID, Label: label})
			if m.ID == app.KnowledgePage.EmbedModel {
				modelLabel = label
			}
		}
		if chose := embedPicker(c, tk, modelLabel, modelItems,
			&app.KnowledgePage.EmbedModelMenuOpen); chose != "" {
			app.KnowledgePage.EmbedModel = chose
		}
		if len(candidates) == 0 {
			display.Text(c, "该供应商下还没有可用的嵌入模型。可以先到「模型设置」为模型勾上「嵌入模型」，再回来选择。",
				display.TextProps{FontSize: FontCaption, Type: display.TextSecondary, Rows: 2})
		}

		if app.KnowledgePage.EmbedError != "" {
			display.Text(c, app.KnowledgePage.EmbedError, display.TextProps{
				FontSize: FontSmall, Type: display.TextDanger, Rows: 3,
			})
		}
		if app.KnowledgePage.EmbedBusy {
			display.Text(c, "正在验证模型可用性…", display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})
		}

		ui.Row(c).FillWidth().Justify(ui.End).Gap(10).Children(func() {
			if action.Button(c, "关闭嵌入", action.ButtonProps{Variant: action.Text, Size: theme.Middle}).Clicked() {
				app.clearKnowledgeEmbedding()
			}
			if action.Button(c, "取消", action.ButtonProps{Variant: action.Default, Size: theme.Middle}).Clicked() {
				app.KnowledgePage.EmbedModelOpen = false
			}
			save := action.Button(c, "保存并验证", action.ButtonProps{Variant: action.Primary, Size: theme.Middle})
			if app.KnowledgePage.EmbedBusy {
				save.Disabled(true)
			}
			if save.Clicked() {
				app.SaveKnowledgeEmbedding()
			}
		})
	})
}

// embedPicker 渲染一个整宽下拉并返回本帧选中的 key（未选为空串）。
//
// 用 field.Select 而不是手拼 DropdownMenu + 按钮：触发器高度、内边距、
// 箭头与弹层定位都由组件统一，和设置页的下拉是同一个观感。
func embedPicker(c *ui.Context, tk *theme.Tokens, label string, items []overlay.MenuItem, open *bool) string {
	sel := ""
	// 把当前展示名反查成 value：Select 以 value 为输入源。
	for _, it := range items {
		if it.Label == label {
			sel = it.Key
			break
		}
	}
	opts := make([]field.SelectOption, 0, len(items))
	for _, it := range items {
		opts = append(opts, field.SelectOption{Value: it.Key, Label: it.Label, Icon: it.Icon})
	}
	if len(opts) == 0 {
		// 没有可选项时画一个禁用占位，避免「点了什么都没发生」。
		field.Select(c, &sel, field.SelectProps{
			Options:     nil,
			Placeholder: "暂无可选项",
			Variant:     field.InputOutlined,
			Size:        theme.Middle,
			Disabled:    true,
		}).FillWidth()
		return ""
	}
	field.Select(c, &sel, field.SelectProps{
		Options:     opts,
		Placeholder: label,
		Variant:     field.InputOutlined,
		Size:        theme.Middle,
	}).FillWidth()

	// Select 选中的是 value；把它换回 key 交给调用方。
	for _, it := range items {
		if it.Key == sel {
			return it.Key
		}
	}
	return ""
}

// knowledgeSourceLabel 把命中来源翻成中文短标签。
func knowledgeSourceLabel(source string) string {
	switch source {
	case "hybrid":
		return "混合"
	case "vector":
		return "向量"
	default:
		return "全文"
	}
}

// renderKnowledgeItemStatus 状态列：用 display.Tag 表达三种状态。
//
// 标签自带语义色阶与圆角，比自己叠图标+文字更一致；进度仍用文字，
// 因为它是连续量，做成标签反而读不出变化。
func (app *ChatApp) renderKnowledgeItemStatus(c *ui.Context, tk *theme.Tokens, item knowledge.Item) {
	cell := ui.Row(c).Width(knowledgeColStatus).Shrink(0).AlignItems(ui.Center).Gap(4)
	cell.Children(func() {
		switch {
		case item.Progress > 0 && item.Progress < 100:
			display.Text(c, fmt.Sprintf("嵌入中 %d%%", item.Progress), display.TextProps{
				FontSize: FontCaption, Type: display.TextWarning, Rows: 1,
			})
		case item.Status == knowledge.StatusFailed:
			display.Tag(c, "失败", display.TagProps{
				Variant: display.TagFilled, Color: display.TagError, Size: theme.Small,
			})
		case item.Status == knowledge.StatusInterrupted:
			display.Tag(c, "已中断", display.TagProps{
				Variant: display.TagFilled, Color: display.TagWarning, Size: theme.Small,
			})
		default:
			display.Tag(c, "就绪", display.TagProps{
				Variant: display.TagFilled, Color: display.TagSuccess, Size: theme.Small,
			})
		}
	})
}

// renderKnowledgeRowMenuOverlay 渲染行菜单：菜单由行尾按钮锚定，
// 用 DropdownMenu 的受控展开态实现，点选后由 knowledgeItemRowMenuAction 收敛。
func (app *ChatApp) renderKnowledgeRowMenuOverlay(c *ui.Context, tk *theme.Tokens) {
	if app.KnowledgePage.RowMenuItemID == "" {
		return
	}
	itemID := app.KnowledgePage.RowMenuItemID
	open := app.KnowledgePage.RowMenuOpen
	chosen := overlay.DropdownMenu(c, &open,
		overlay.DropdownMenuProps{Items: []overlay.MenuItem{
			{Key: "preview", Label: "预览原文", Icon: lucide.BookOpen()},
			{Key: "chunks", Label: "查看 Chunks", Icon: lucide.Layers()},
			{Key: "reindex", Label: "重新索引", Icon: lucide.RefreshCw()},
			{Key: "delete", Label: "删除", Icon: lucide.Trash2(), Danger: true},
		}},
		func(t ui.Element) {
			// 触发器不可见：菜单由行尾「…」按钮的点击置为展开。
			t.Width(0).Height(0).Opacity(0)
		})
	app.KnowledgePage.RowMenuOpen = open
	if chosen != "" {
		app.knowledgeItemRowMenuAction(itemID, chosen)
	}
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
		app.renderKnowledgeSettingsFields(c, tk)
		ui.Row(c).FillWidth().Justify(ui.Start).Gap(10).Children(func() {
			if action.Button(c, "保存参数", action.ButtonProps{Variant: action.Primary, Size: theme.Middle}).Clicked() {
				app.SaveKnowledgeSettings()
			}
			if action.Button(c, "重新载入", action.ButtonProps{Variant: action.Default, Size: theme.Middle}).Clicked() {
				app.OpenKnowledgeSettings()
			}
		})
	})
}

// renderKnowledgeSettingsFields 参数表单字段（弹窗与页签共用）。
//
// 用 form 包而不是手搓 label + 输入框：它统一处理标签列宽、分隔线、
// 必填与校验错误的展示，也与设置页其余表单同源。
func (app *ChatApp) renderKnowledgeSettingsFields(c *ui.Context, tk *theme.Tokens) {
	d := &app.KnowledgePage.SettingsDraft
	value := func(v string) any { return v }

	form.Group(c, app.KnowledgePage.KnowledgeSettingsForm, form.GroupProps{
		Title: "基本信息", Fixed: true,
	}, func() {
		form.Field(c, app.KnowledgePage.KnowledgeSettingsForm, form.FieldProps{
			Name: "name", Label: "名称", Value: value(d.Name), Required: true,
		}, func() {
			field.Input(c, &d.Name, field.InputProps{Variant: field.InputOutlined, Size: theme.Middle}).FillWidth()
		})

		form.Field(c, app.KnowledgePage.KnowledgeSettingsForm, form.FieldProps{
			Name: "desc", Label: "描述", Value: value(d.Description),
			Layout: form.Vertical,
		}, func() {
			ui.TextArea(c, &d.Description).FillWidth().Height(64).MinHeight(64).
				Padding(8, 10).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).
				Border(1, tk.Border)
		})

	})
	form.Group(c, app.KnowledgePage.KnowledgeSettingsForm, form.GroupProps{
		Title: "分块与检索", Desc: "只影响之后导入的资料", Fixed: true,
	}, func() {
		form.Field(c, app.KnowledgePage.KnowledgeSettingsForm, form.FieldProps{
			Name: "chunk", Label: "分块大小", Desc: "tokens，至少 64",
			Value: value(d.ChunkSize), MinWidth: 120,
			Validate: func() string {
				n, err := strconv.Atoi(strings.TrimSpace(d.ChunkSize))
				if err != nil || n < 64 {
					return "至少 64 tokens"
				}
				return ""
			},
		}, func() {
			field.Input(c, &d.ChunkSize, field.InputProps{Variant: field.InputOutlined, Size: theme.Middle}).FillWidth()
		})

		form.Field(c, app.KnowledgePage.KnowledgeSettingsForm, form.FieldProps{
			Name: "overlap", Label: "重叠", Desc: "tokens，须小于分块大小",
			Value: value(d.ChunkOverlap), MinWidth: 120,
			Validate: func() string {
				n, err := strconv.Atoi(strings.TrimSpace(d.ChunkOverlap))
				if err != nil || n < 0 {
					return "必须是非负整数"
				}
				size, _ := strconv.Atoi(strings.TrimSpace(d.ChunkSize))
				if size > 0 && n >= size {
					return "必须小于分块大小"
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
					return "必须是 1~50 的整数"
				}
				return ""
			},
		}, func() {
			field.Input(c, &d.TopK, field.InputProps{Variant: field.InputOutlined, Size: theme.Middle}).FillWidth()
		})

		form.Field(c, app.KnowledgePage.KnowledgeSettingsForm, form.FieldProps{
			Name: "threshold", Label: "相关性阈值", Desc: "0~1，0 表示不过滤",
			Value: value(d.Threshold), MinWidth: 120,
			Validate: func() string {
				f, err := strconv.ParseFloat(strings.TrimSpace(d.Threshold), 64)
				if err != nil || f < 0 || f > 1 {
					return "必须是 0~1 之间的数字"
				}
				return ""
			},
		}, func() {
			field.Input(c, &d.Threshold, field.InputProps{Variant: field.InputOutlined, Size: theme.Middle}).FillWidth()
		})

	})
	if f, _ := strconv.ParseFloat(strings.TrimSpace(d.Threshold), 64); f > 0 &&
		app.Knowledge != nil && app.Knowledge.Reranker() == nil {
		display.Text(c, "当前未配置重排模型，阈值不会生效（阈值只在重排后应用）。",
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
	label := fmt.Sprintf("%d 条", stats.Total)
	props := display.TagProps{Variant: display.TagFilled, Size: theme.Small, Color: display.TagGray}
	switch {
	case stats.Failed > 0:
		props.Color = display.TagError
		label = fmt.Sprintf("%d 条 · %d 失败", stats.Total, stats.Failed)
	case stats.Indexing > 0:
		props.Color = display.TagProcessing
		label = fmt.Sprintf("%d 条 · 索引中 %d", stats.Total, stats.Indexing)
	default:
		props.Color = display.TagSuccess
	}
	display.Tag(c, label, props)
}
