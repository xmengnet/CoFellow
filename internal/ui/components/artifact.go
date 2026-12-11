package components

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"liyp.cc/cofellow/internal/ui/themeutil"
)

// ArtifactItem 代表工作空间产出的代码文件、修改差异或生成的文档
type ArtifactItem struct {
	ID       string
	Path     string
	Type     string // "diff", "file", "markdown"
	Title    string
	Content  string
	DiffText string
}

// ArtifactViewer 原生代码变更与文档产物审查查看器。
//
// 左栏列表、右栏头部的表面与文字颜色都取当前主题令牌；mdTheme 仍由调用方
// 传入（会话正文用的是 MyGo Markdown 参数），为 nil 时用默认主题。
func ArtifactViewer(
	c *ui.Context,
	artifacts []*ArtifactItem,
	selectedID string,
	onSelect func(id string),
	mdTheme *markdown.Theme,
) {
	tk := themeutil.Of(c)

	if len(artifacts) == 0 {
		display.Empty(c, display.EmptyProps{
			Icon:        lucide.FileText(),
			Title:       "还没有产物",
			Description: "本轮会话尚未生成代码变更或文档产物。",
		})
		return
	}

	// 找到当前选中的产物
	var current *ArtifactItem
	for _, a := range artifacts {
		if a.ID == selectedID {
			current = a
			break
		}
	}
	if current == nil {
		current = artifacts[0]
	}

	ui.Row(c).Fill().Children(func() {
		// 1. 左侧产物文件列表
		ui.Column(c).Width(240).FillHeight().Background(tk.BgContainer).
			BorderWidth(0, 1, 0, 0).BorderColor(tk.BorderSecondary).Children(func() {
			ui.Row(c).Padding(10, 14).BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).
				Children(func() {
					display.Text(c, fmt.Sprintf("产物 (%d)", len(artifacts)), display.TextProps{
						FontSize: FontCaption, Strong: true, Type: display.TextSecondary,
					})
				})

			ui.Column(c).Grow(1).Padding(4, 6).Gap(2).Children(func() {
				for _, a := range artifacts {
					item := a
					isSelected := item.ID == current.ID

					bg := ui.Transparent
					textColor := tk.TextSecondary
					if isSelected {
						bg = tk.FillTertiary
						textColor = tk.Text
					}

					row := ui.ButtonBase(c).FillWidth().Padding(6, 10).Radius(tk.BorderRadiusSM).
						Background(bg).AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer)
					row.Children(func() {
						icon := lucide.FileText()
						tagColor := display.TagGray
						switch item.Type {
						case "diff":
							icon, tagColor = lucide.FileDiff(), display.TagWarning
						case "markdown":
							icon, tagColor = lucide.FileText(), display.TagInfo
						}
						display.Icon(c, icon, display.IconProps{Size: display.IconSmall}).
							TextColor(tk.TextTertiary)

						displayTitle := item.Title
						if displayTitle == "" {
							displayTitle = item.Path
						}
						if len(displayTitle) > 20 {
							displayTitle = displayTitle[:18] + "..."
						}
						display.Text(c, displayTitle, display.TextProps{
							FontSize: FontSmall, Strong: true, Rows: 1,
						}).TextColor(textColor)

						ui.Spacer(c)

						display.Tag(c, item.Type, display.TagProps{Size: theme.Small, Color: tagColor})
					})

					if row.Clicked() && onSelect != nil {
						onSelect(item.ID)
					}
				}
			})
		})

		// 2. 右侧产物内容详情面板
		ui.Column(c).Grow(1).FillHeight().Background(tk.BgLayout).Children(func() {
			// Header。收缩纪律与侧栏顶栏一致：路径是唯一可收缩项，
			// 行数/差异提示与复制按钮 Shrink(0)，窄宽度下不会折行或压扁。
			ui.Row(c).Padding(12, 20).BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).
				AlignItems(ui.Center).Gap(10).Shrink(0).Children(func() {
				display.Text(c, current.Path, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})

				ui.Spacer(c)

				if current.Type == "diff" {
					display.Text(c, "统一差异视图", display.TextProps{FontSize: FontCaption, Rows: 1}).
						TextColor(tk.TextTertiary).Shrink(0)
				} else {
					lines := len(strings.Split(current.Content, "\n"))
					display.Text(c, fmt.Sprintf("%d 行", lines), display.TextProps{FontSize: FontCaption, Rows: 1}).
						TextColor(tk.TextTertiary).Shrink(0)
				}

				// 复制当前产物路径；CopyButton 自带「已复制」反馈与 tooltip。
				action.CopyButton(c, current.Path, action.CopyButtonProps{
					Size: theme.Small, Variant: action.ActionIconBorderless,
				}).Shrink(0)
			})

			// Content Body
			ui.Column(c).Grow(1).Padding(16, 20).Children(func() {
				if current.Type == "diff" {
					DiffView(c, current.DiffText)
				} else if current.Type == "markdown" {
					opts := markdown.Options{}
					if mdTheme != nil {
						opts.Theme = mdTheme
					}
					markdown.View(c, current.Content, &opts)
				} else {
					// 纯文本/代码展示
					ui.Column(c).Fill().Padding(10, 14).Radius(tk.BorderRadiusSM).
						Background(tk.FillTertiary).Border(1, tk.BorderSecondary).Children(func() {
						lines := strings.Split(current.Content, "\n")
						for i, line := range lines {
							lineNum := i + 1
							lineText := line
							ui.Row(c).FillWidth().Gap(12).Children(func() {
								display.Text(c, fmt.Sprintf("%3d", lineNum), display.TextProps{
									FontSize: FontCaption, Code: true,
								}).TextColor(tk.TextTertiary)
								ui.Text(c, lineText).FontSize(FontCaption).TextColor(tk.Text).Selectable()
							})
						}
					})
				}
			})
		})
	})
}
