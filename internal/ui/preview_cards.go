package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	chatmodel "liyp.cc/cofellow/internal/chat/model"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/locales"
)

// 助手正文的文件预览卡片：对齐原版 ZCode 的 AssistantPreviewCards。
//
// 为什么需要它：浏览器截图之所以能出现在会话里，是因为工具主动向
// ArtifactSink 登记了产物；而模型在 bash 里写出的文件（尤其 /tmp 下的
// png、log、html）从来没人登记，于是「正文提到了、文件也真实存在、
// 会话里却看不见」。原版不依赖工具登记，而是从回复正文反推路径；
// 这里实现同一机制。
//
// 与原版的差异：
//   - 白名单额外包含位图（png/jpg/webp/svg…），因为 CoFellow 的产物故事
//     以截图为主，/tmp 下的截图应该能点开；
//   - 不做异步 stat 校验，改成渲染时同步 os.Stat：只算本轮最多 10 条，
//     每条一次 stat 的代价远低于维护一套异步校验状态机；文件不存在就不出卡。

// previewCardLimit 是正文下实际渲染的卡片数上限（对齐原版 10 张）。
const previewCardLimit = 10

// maxPreviewCardText 是正文长度的上限保护：超长正文（大量日志）跳过反推，
// 避免每帧对几十万字符跑四遍正则。
const maxPreviewCardText = 200 * 1024

// renderPreviewCards 在助手正文之后渲染文件预览卡片。
//
// 只在轮次结束后渲染：执行中正文还在流式增长，卡片会反复出现/消失并
// 把正文顶走；轮末统一展示才符合「总结本轮产出」的语义。
func (app *ChatApp) renderPreviewCards(c *ui.Context, m *ChatMessageItem, tk *theme.Tokens) {
	if m == nil || !m.Done || strings.TrimSpace(m.Text) == "" {
		return
	}
	cards := app.previewCardsFor(m)
	if len(cards) == 0 {
		return
	}

	ui.Column(c).FillWidth().Gap(6).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
			display.Icon(c, lucide.Files(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextSecondary)
			display.Text(c, locales.PreviewCardsRelatedFiles(), display.TextProps{
				FontSize: FontCaption, Strong: true,
			}).TextColor(tk.TextSecondary)
			display.Tag(c, fmt.Sprintf("%d", len(cards)), display.TagProps{
				Size: theme.Small, Variant: display.TagBorderless,
			})
		})

		for _, card := range cards {
			app.renderPreviewCardRow(c, tk, card)
		}
	})
}

// previewCardFor 是一张已确认存在的预览卡片。
type previewCardFor struct {
	Path string
	Name string
	Kind chatmodel.PreviewKind
	// Subtitle 是卡片副标题（类型说明或目录）。
	Subtitle string
	// IsImage 时走缩略图。
	IsImage bool
}

// previewCardsFor 从本轮正文反推预览卡片：解析 → 去重 → 过滤不存在的文件 → 截断。
//
// 结果缓存进 ChatMessageItem：正文只在流式期间变化，而这里只在 Done 之后
// 计算一次；切回历史会话时 hydrate 重新建 item，缓存自然失效。
func (app *ChatApp) previewCardsFor(m *ChatMessageItem) []previewCardFor {
	// 运行中的轮次不计算：正文还在流式增长，卡片会反复出现/消失。
	// 守卫放在这里而不是只放渲染层，避免调用方绕过渲染直接触发计算。
	if m == nil || !m.Done || len(m.Text) > maxPreviewCardText {
		return nil
	}
	if m.previewCards != nil {
		return m.previewCards
	}

	// ChangedPaths 决定 md/html 是否有资格出卡（原版同一规则）。
	changed := make([]string, 0, len(m.FileChanges))
	for _, fc := range m.FileChanges {
		if fc != nil && fc.Path != "" {
			changed = append(changed, fc.Path)
		}
	}

	refs := chatmodel.ExtractPreviewReferences(m.Text, app.resolveCurrentWorkspaceRoot(), changed, "")
	if len(refs) == 0 {
		m.previewCards = []previewCardFor{}
		return m.previewCards
	}

	// 完整 ::visualize 引用已经作为交互视图卡片展示，不再重复出 HTML 文件卡。
	visualizePaths := chatmodel.CollectVisualizeSourcePaths(m.Text)

	cards := make([]previewCardFor, 0, len(refs))
	seen := make(map[string]bool, len(refs))
	for _, ref := range refs {
		if len(cards) >= previewCardLimit {
			break
		}
		if seen[ref.Path] {
			continue
		}
		if ref.Kind == chatmodel.PreviewHTML && chatmodel.MatchesVisualizeSourcePath(ref.Path, visualizePaths) {
			continue
		}
		stat, err := os.Stat(ref.Path)
		if err != nil || stat.IsDir() || stat.Size() == 0 {
			continue
		}
		seen[ref.Path] = true
		cards = append(cards, previewCardFor{
			Path:     ref.Path,
			Name:     filepath.Base(ref.Path),
			Kind:     ref.Kind,
			Subtitle: previewCardSubtitle(ref),
			IsImage:  ref.Kind == chatmodel.PreviewImage,
		})
	}
	m.previewCards = cards
	return cards
}

// previewCardSubtitle 生成卡片副标题：类型 + 所在目录（去掉家目录前缀）。
func previewCardSubtitle(ref chatmodel.PreviewFileReference) string {
	kindLabel := map[chatmodel.PreviewKind]string{
		chatmodel.PreviewMarkdown: "Markdown",
		chatmodel.PreviewHTML:     locales.PreviewCardsKindWeb(),
		chatmodel.PreviewPDF:      "PDF",
		chatmodel.PreviewImage:    locales.PreviewCardsKindImage(),
		chatmodel.PreviewText:     locales.PreviewCardsKindText(),
		chatmodel.PreviewOffice:   locales.PreviewCardsKindDocument(),
	}[ref.Kind]
	dir := compactDirPath(filepath.Dir(ref.Path))
	if dir == "" {
		return kindLabel
	}
	return kindLabel + " · " + dir
}

// renderPreviewCardRow 渲染一张卡片：左侧缩略图/类型图标，右侧文件名与副标题。
func (app *ChatApp) renderPreviewCardRow(c *ui.Context, tk *theme.Tokens, card previewCardFor) {
	label := locales.PreviewCardsOpenPreview() + card.Name
	row := ui.ButtonBase(c).Row().FillWidth().Height(56).Padding(6, 10).
		Radius(tk.BorderRadiusSM).Gap(10).AlignItems(ui.Center).
		Background(tk.FillQuaternary).Border(1, tk.BorderSecondary).
		Cursor(ui.CursorPointer).Label(label)
	row.Children(func() {
		if card.IsImage {
			if bitmap := previewThumb(card.Path); bitmap != nil {
				ui.Image(c, bitmap).Size(56, 44).Radius(4).Fit(ui.Cover)
			} else {
				previewCardIcon(c, tk, card)
			}
		} else {
			previewCardIcon(c, tk, card)
		}

		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			display.Text(c, card.Name, display.TextProps{
				FontSize: FontSmall, Strong: true, Rows: 1,
			}).TextColor(tk.Text)
			if card.Subtitle != "" {
				display.Text(c, card.Subtitle, display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
				}).TextColor(tk.TextTertiary)
			}
		})

		display.Icon(c, lucide.PanelRight(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextTertiary)
	})

	if row.Clicked() {
		app.OpenFileTab(card.Path, "")
	}
}

// previewCardIcon 画类型图标：图片走 Image 图标，其余走文件类型图标。
func previewCardIcon(c *ui.Context, tk *theme.Tokens, card previewCardFor) {
	ui.Row(c).Size(56, 44).Shrink(0).Radius(4).Background(tk.FillTertiary).
		AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		icon := lucide.FileText()
		switch card.Kind {
		case chatmodel.PreviewImage:
			icon = lucide.Image()
		case chatmodel.PreviewHTML:
			icon = lucide.Globe()
		case chatmodel.PreviewPDF, chatmodel.PreviewOffice:
			icon = lucide.FileText()
		}
		display.Icon(c, icon, display.IconProps{Size: 18}).TextColor(tk.TextSecondary)
	})
}

// previewThumb 解码正文引用图片的缩略图。
//
// 复用 artifactThumbnail：它已经按「路径 + mtime + size」缓存并按 128px
// 缩放解码（见 mygo 位图解码规则），这里只需要包一层 ToolArtifact 形状。
func previewThumb(path string) *ui.Bitmap {
	stat, err := os.Stat(path)
	if err != nil || stat.IsDir() {
		return nil
	}
	return artifactThumbnail(types.ToolArtifact{
		Kind:  "image",
		Path:  path,
		Name:  filepath.Base(path),
		Bytes: stat.Size(),
	})
}
