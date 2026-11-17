package components

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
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

// ArtifactViewer 原生代码变更与文档产物审查查看器
func ArtifactViewer(
	c *ui.Context,
	artifacts []*ArtifactItem,
	selectedID string,
	onSelect func(id string),
	mdTheme *markdown.Theme,
) {
	if len(artifacts) == 0 {
		ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			ui.Text(c, "📄").FontSize(32)
			ui.Text(c, "No artifacts or file changes generated in this session").FontSize(FontBody).TextColor(ColorTextDim)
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
	if current == nil && len(artifacts) > 0 {
		current = artifacts[0]
	}

	ui.Row(c).Fill().Children(func() {
		// 1. 左侧产物文件列表
		ui.Column(c).Width(240).FillHeight().Background(ColorSidebar).BorderWidth(0, 1, 0, 0).BorderColor(ColorBorder).Children(func() {
			ui.Row(c).Padding(10, 14).BorderWidth(0, 0, 1, 0).BorderColor(ColorBorder).Children(func() {
				ui.Text(c, fmt.Sprintf("FILES & ARTIFACTS (%d)", len(artifacts))).Bold().FontSize(FontCaption).TextColor(ColorTextDim)
			})

			ui.Column(c).Grow(1).Padding(4, 6).Gap(2).Children(func() {
				for _, a := range artifacts {
					item := a
					isSelected := item.ID == current.ID

					bg := ui.RGBA(0, 0, 0, 0)
					textColor := ColorTextMuted
					if isSelected {
						bg = ColorSurface
						textColor = ColorText
					}

					row := ui.Row(c).FillWidth().Padding(6, 10).Radius(6).Background(bg).AlignItems(ui.Center).Gap(6)
					if isSelected {
						row.Border(1, ColorBorderSubtle)
					}
					row.Children(func() {
						icon := "📄"
						if item.Type == "diff" {
							icon = "±"
						} else if item.Type == "markdown" {
							icon = "📝"
						}
						ui.Text(c, icon).FontSize(FontCaption)

						displayTitle := item.Title
						if displayTitle == "" {
							displayTitle = item.Path
						}
						if len(displayTitle) > 20 {
							displayTitle = displayTitle[:18] + "..."
						}
						ui.Text(c, displayTitle).FontSize(FontSmall).TextColor(textColor).Bold()

						ui.Spacer(c)

						var badgeVar BadgeVariant
						switch item.Type {
						case "diff":
							badgeVar = BadgeWarning
						case "markdown":
							badgeVar = BadgeInfo
						default:
							badgeVar = BadgeNeutral
						}
						Badge(c, item.Type, badgeVar)
					})

					if row.Clicked() && onSelect != nil {
						onSelect(item.ID)
					}
				}
			})
		})

		// 2. 右侧产物内容详情面板
		ui.Column(c).Grow(1).FillHeight().Background(ColorBackground).Children(func() {
			// Header
			ui.Row(c).Padding(12, 20).BorderWidth(0, 0, 1, 0).BorderColor(ColorBorder).AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Text(c, current.Path).Bold().FontSize(FontBody).TextColor(ColorText)
				Badge(c, current.Type, BadgeInfo)

				ui.Spacer(c)

				if current.Type == "diff" {
					ui.Text(c, "Unified Myers Diff (LCS)").FontSize(FontCaption).TextColor(ColorTextDim)
				} else {
					lines := len(strings.Split(current.Content, "\n"))
					ui.Text(c, fmt.Sprintf("%d lines", lines)).FontSize(FontCaption).TextColor(ColorTextDim)
				}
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
					ui.Column(c).Fill().Padding(10, 14).Radius(8).Background(ui.RGB(10, 13, 18)).Border(1, ColorBorderSubtle).Children(func() {
						lines := strings.Split(current.Content, "\n")
						for i, line := range lines {
							lineNum := i + 1
							lineText := line
							ui.Row(c).FillWidth().Gap(12).Children(func() {
								ui.Text(c, fmt.Sprintf("%3d", lineNum)).FontSize(FontCaption).TextColor(ColorTextDim)
								ui.Text(c, lineText).FontSize(FontCaption).TextColor(ColorText).Selectable()
							})
						}
					})
				}
			})
		})
	})
}
