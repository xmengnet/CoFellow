package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// 轮末图片汇总：把本轮所有工具产生的图片（浏览器截图等）聚合成一个 gallery，
// 固定放在本轮正文/文件摘要之后、轮尾操作栏之前。
//
// 为什么单独做一层：工具卡在「已工作 N 秒」折叠区里，默认收起时用户看不到
// 截图；把图片提到轮末能一眼看到本轮产出了什么。数据仍来自
// ToolDisplayItem.Artifacts（与工具卡、历史回填同一份事实），不额外持久化。
//
// **只在轮次结束后渲染**：执行中的工具图片会随着工具结算逐张冒出来，
// gallery 一边长一边把正文顶走，观感像「图片抢先出现在对话末尾」。
// 轮末统一展示才符合「总结本轮产出」的语义；运行中要看图可以展开工具卡。
// 模型直出图片不走这里（见 renderGeneratedImages）。

const maxTurnMedia = 6

// 轮末图片网格的列数与整张网格的宽度上限。
//
// 列数固定 4 让每格约为列宽的 1/4；再给网格一个宽度上限，避免宽会话列里
// 每张缩略图被拉到几百像素（用户反馈「对话后的图片有点大」）。
const (
	turnMediaColumns      = 4
	turnMediaGridMaxWidth = 1000
)

// turnImageArtifacts 收集本轮 browser 工具产生的截图，按路径去重并按调用顺序返回。
//
// 对齐原版：轮末只自动展示 browser 轮次的截图；read 等普通工具读到的图片
// 留在工具卡里，不再在轮末重复一遍（否则同一张图会在工具卡、预览卡片、
// 轮末 gallery 里出现三次）。
func turnImageArtifacts(m *ChatMessageItem) []types.ToolArtifact {
	if m == nil {
		return nil
	}
	var out []types.ToolArtifact
	seen := make(map[string]bool)
	add := func(tool *ToolDisplayItem) {
		if tool == nil || tool.ToolName != "browser" {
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
	if m == nil || !m.Done {
		// 执行中不展示：图片随工具结算增量出现会把正文不断顶走。
		return
	}
	images := turnImageArtifacts(m)
	if len(images) == 0 {
		return
	}
	tk := themeutil.Of(c)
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
			display.Text(c, locales.TurnMediaTurnImages(), display.TextProps{
				FontSize: FontCaption, Strong: true,
			}).TextColor(tk.TextSecondary)
			display.Tag(c, fmt.Sprintf("%d", len(images)), display.TagProps{
				Size: theme.Small, Variant: display.TagBorderless,
			})
		})

		// 缩略图网格：4 列 + 单元格宽度上限。列数固定 4 让每格约为列宽的 1/4，
		// 再给整张网格一个宽度上限，避免宽会话列里每张图被拉到几百像素。
		ui.Grid(c).FillWidth().Columns(turnMediaColumns).MaxWidth(turnMediaGridMaxWidth).Gap(8).Children(func() {
			for _, artifact := range visible {
				app.renderTurnMediaCell(c, tk, artifact)
			}
		})

		if overflow > 0 {
			display.Text(c, locales.TurnMediaMoreInToolCards(overflow),
				display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
		}
	})
}

// maxGeneratedMedia 是正文下直接展示的生成图片上限；其余提示用户逐张查看。
const maxGeneratedMedia = 4

// renderGeneratedImages 渲染模型直出的图片，紧跟本轮正文之后。
//
// 与轮末工具图片汇总的区别：
//   - 归属不同：这些图是 assistant 消息的一部分（Artifacts 侧通道），
//     不是工具产物，因此不聚合到「本轮图片」里重复展示；
//   - 时机不同：它们是回复本身，轮次结束即出现，不受工具图延迟策略影响；
//   - 布局不同：两列等比展示、Contain 不裁切，单张图也能看清全貌。
func (app *ChatApp) renderGeneratedImages(c *ui.Context, m *ChatMessageItem, tk *theme.Tokens) {
	if m == nil || len(m.GeneratedImages) == 0 {
		return
	}
	visible := m.GeneratedImages
	overflow := 0
	if len(visible) > maxGeneratedMedia {
		overflow = len(visible) - maxGeneratedMedia
		visible = visible[:maxGeneratedMedia]
	}

	ui.Column(c).FillWidth().Gap(8).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
			display.Icon(c, lucide.Image(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextSecondary)
			display.Text(c, locales.TurnMediaGeneratedImages(), display.TextProps{
				FontSize: FontCaption, Strong: true,
			}).TextColor(tk.TextSecondary)
			display.Tag(c, fmt.Sprintf("%d", len(m.GeneratedImages)), display.TagProps{
				Size: theme.Small, Variant: display.TagBorderless,
			})
		})

		ui.Grid(c).FillWidth().Columns(2).Gap(8).Children(func() {
			for _, artifact := range visible {
				app.renderGeneratedImageCell(c, tk, artifact)
			}
		})

		if overflow > 0 {
			display.Text(c, locales.TurnMediaMoreInArtifacts(overflow),
				display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
		}
	})
}

func (app *ChatApp) renderGeneratedImageCell(c *ui.Context, tk *theme.Tokens, artifact types.ToolArtifact) {
	thumb := ui.ButtonBase(c).FillWidth().AspectRatio(1).Clip().Radius(tk.BorderRadius).
		Background(tk.FillTertiary).Border(1, tk.BorderSecondary).
		Cursor(ui.CursorPointer).Label(locales.TurnMediaPreviewGenerated())
	thumb.Children(func() {
		if bitmap := artifactThumbnail(artifact); bitmap != nil {
			// Contain：生成图常为非正方形，Cover 会裁掉边缘内容。
			ui.Image(c, bitmap).Fill().Fit(ui.Contain)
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
}

func (app *ChatApp) renderTurnMediaCell(c *ui.Context, tk *theme.Tokens, artifact types.ToolArtifact) {
	label := strings.TrimSpace(artifact.Label)
	if label == "" {
		label = strings.TrimSpace(artifact.Name)
	}
	if label == "" {
		label = locales.TurnMediaImageFallback()
	}

	ui.Column(c).Gap(4).Children(func() {
		thumb := ui.ButtonBase(c).FillWidth().AspectRatio(1).Clip().Radius(tk.BorderRadius).
			Background(tk.FillTertiary).Border(1, tk.BorderSecondary).
			Cursor(ui.CursorPointer).Label(locales.TurnMediaPreviewImage(label))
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
