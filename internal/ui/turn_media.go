package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"zcode-go/internal/core/types"
)

// 轮末图片汇总：把本轮所有工具产生的图片（浏览器截图、生成的图片等）
// 聚合成一个 gallery，固定放在本轮正文/文件摘要之后、轮尾操作栏之前。
//
// 为什么单独做一层：工具卡在「已工作 N 秒」折叠区里，默认收起时用户看不到
// 截图；把图片提到轮末能一眼看到本轮产出了什么。数据仍来自
// ToolDisplayItem.Artifacts（与工具卡、历史回填同一份事实），不额外持久化。

const maxTurnMedia = 6

// turnImageArtifacts 收集本轮工具产生的图片产物，按路径去重并按调用顺序返回。
func turnImageArtifacts(m *ChatMessageItem) []types.ToolArtifact {
	if m == nil {
		return nil
	}
	var out []types.ToolArtifact
	seen := make(map[string]bool)
	add := func(tool *ToolDisplayItem) {
		if tool == nil {
			return
		}
		for _, artifact := range tool.Artifacts {
			if artifact.Kind != "image" || strings.TrimSpace(artifact.Path) == "" {
				continue
			}
			key := artifact.Path
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, artifact)
		}
	}
	for _, part := range m.Parts {
		if part.Kind == PartTool {
			add(part.Tool)
		}
	}
	// Parts 为空或尚未填充时的兼容路径；seen 保证不会重复。
	for _, tool := range m.Tools {
		add(tool)
	}
	return out
}

// renderTurnMedia 在轮末渲染图片缩略图网格。
func (app *ChatApp) renderTurnMedia(c *ui.Context, m *ChatMessageItem) {
	images := turnImageArtifacts(m)
	if len(images) == 0 {
		return
	}
	tk := theme.TokensOf(c)
	visible := images
	overflow := 0
	if len(visible) > maxTurnMedia {
		overflow = len(visible) - maxTurnMedia
		visible = visible[:maxTurnMedia]
	}

	ui.Column(c).FillWidth().Gap(8).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
			display.Icon(c, lucide.Image(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextSecondary)
			display.Text(c, "本轮图片", display.TextProps{
				FontSize: FontCaption, Strong: true,
			}).TextColor(tk.TextSecondary)
			display.Tag(c, fmt.Sprintf("%d", len(images)), display.TagProps{
				Size: theme.Small, Variant: display.TagBorderless,
			})
		})

		ui.Grid(c).FillWidth().Columns(3).Gap(8).Children(func() {
			for _, artifact := range visible {
				app.renderTurnMediaCell(c, tk, artifact)
			}
		})

		if overflow > 0 {
			display.Text(c, fmt.Sprintf("另有 %d 张图片，可在上方工具卡的产物中查看", overflow),
				display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
		}
	})
}

func (app *ChatApp) renderTurnMediaCell(c *ui.Context, tk *theme.Tokens, artifact types.ToolArtifact) {
	label := strings.TrimSpace(artifact.Label)
	if label == "" {
		label = strings.TrimSpace(artifact.Name)
	}
	if label == "" {
		label = "图片"
	}

	ui.Column(c).Gap(4).Children(func() {
		thumb := ui.ButtonBase(c).FillWidth().AspectRatio(1).Clip().Radius(tk.BorderRadius).
			Background(tk.FillTertiary).Border(1, tk.BorderSecondary).
			Cursor(ui.CursorPointer).Label("预览图片 " + label)
		thumb.Children(func() {
			if bitmap := artifactThumbnail(artifact); bitmap != nil {
				ui.Image(c, bitmap).Fill().Fit(ui.Cover)
				return
			}
			ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				display.Icon(c, lucide.ImageOff(), display.IconProps{Size: 18}).
					TextColor(tk.TextTertiary)
			})
		})
		if thumb.Clicked() {
			app.openArtifactImage(artifact)
		}

		display.Text(c, label, display.TextProps{
			Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
		})
	})
}
