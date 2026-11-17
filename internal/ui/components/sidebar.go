package components

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"zcode-go/internal/session"
)

// Sidebar 原生工作空间与历史会话侧边栏组件
func Sidebar(c *ui.Context, sessions []session.SessionMeta, currentID string, onSelect func(id string), onNew func(), onImport func()) {
	ui.Column(c).Width(240).FillHeight().Background(ColorSidebar).BorderWidth(0, 1, 0, 0).BorderColor(ColorBorder).Children(func() {
		// 1. 顶部 Branding 与新建按钮
		ui.Column(c).Padding(14, 16).Gap(10).BorderWidth(0, 0, 1, 0).BorderColor(ColorBorder).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "⚡ CoFellow").Bold().FontSize(FontTitle).TextColor(ColorText)
				ui.Spacer(c)
				Badge(c, "Pure Go", BadgeInfo)
			})

			ui.Row(c).Gap(6).Children(func() {
				if ui.PrimaryButton(c, "+ New Task").FontSize(FontCaption).Grow(1).Clicked() && onNew != nil {
					onNew()
				}
				if ui.Button(c, "Import").FontSize(FontCaption).Clicked() && onImport != nil {
					onImport()
				}
			})
		})

		// 2. 会话列表标题
		ui.Row(c).Padding(10, 16, 4, 16).Children(func() {
			ui.Text(c, fmt.Sprintf("TASKS (%d)", len(sessions))).FontSize(FontCaption).Bold().TextColor(ColorTextDim)
		})

		// 3. 会话条目列表
		ui.Column(c).Grow(1).Padding(4, 8).Gap(2).Children(func() {
			if len(sessions) == 0 {
				ui.Text(c, "No saved sessions").FontSize(FontCaption).TextColor(ColorTextDim).Padding(8, 8)
				return
			}

			for _, s := range sessions {
				sess := s
				isSelected := sess.ID == currentID

				bg := ui.RGBA(0, 0, 0, 0)
				textColor := ColorTextMuted
				if isSelected {
					bg = ColorSurface
					textColor = ColorText
				}

				title := sess.Title
				if strings.TrimSpace(title) == "" {
					title = "Untitled Task"
				}
				if len(title) > 22 {
					title = title[:20] + "..."
				}

				row := ui.Row(c).FillWidth().Padding(6, 10).Radius(6).Background(bg).AlignItems(ui.Center)
				if isSelected {
					row.Border(1, ColorBorderSubtle)
				}
				row.Children(func() {
					ui.Text(c, title).FontSize(FontSmall).TextColor(textColor).Bold()
					ui.Spacer(c)
					if isSelected {
						ui.Text(c, "•").FontSize(FontSmall).TextColor(ColorPrimary)
					}
				})

				if row.Clicked() && onSelect != nil {
					onSelect(sess.ID)
				}
			}
		})

		// 4. 底部系统状态
		ui.Row(c).Padding(10, 16).BorderWidth(1, 0, 0, 0).BorderColor(ColorBorder).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Ready | CGO_ENABLED=0").FontSize(FontCaption).TextColor(ColorTextDim)
		})
	})
}
