package ui

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	mmd "github.com/egoist/mygo/ui/markdown"
	"github.com/lobehub/lobe-mygo/pkg/code"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

const (
	sidePaneSVGMaxCacheEntries = 48
	maxMarkdownSVGCacheEntries = 64
	// MyGo 的 SVG 光栅化按单边 4096px 设上限；超过时整张图会不绘制，
	// 所以聊天里的原始尺寸必须先按这个上限等比缩小。
	svgMaxDrawSide = float32(4096)
	// 长图在聊天卡片里最多占 480px 高，其余部分交给横向滚动。
	markdownSVGMaxHeight = float32(480)
)

type sidePaneSVGEntry struct {
	svg      *ui.SVG
	err      error
	lastUsed time.Time
}

var (
	sidePaneSVGCacheMu sync.Mutex
	sidePaneSVGCache   = make(map[string]sidePaneSVGEntry)
	markdownSVGCache   = make(map[string]sidePaneSVGEntry)
)

// isSVGPath 判断预览是否应按 SVG 处理。
// 只认文件扩展名，避免把正文里恰好含 <svg> 的文档误判成矢量图。
func isSVGPath(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".svg")
}

// parseSidePaneSVG 解析并缓存侧栏 SVG。
// 缓存键包含路径与内容摘要：同一文件反复重绘不重复解析，
// 但文件改写后必须按新内容重新解析。
func parseSidePaneSVG(path, content string) (*ui.SVG, error) {
	return cachedSVG(sidePaneSVGCache, path, content, sidePaneSVGMaxCacheEntries)
}

// cachedSVG 是解析封装的唯一缓存写入路径；按容量淘汰最久未用项。
func cachedSVG(cache map[string]sidePaneSVGEntry, path, content string, limit int) (*ui.SVG, error) {
	key := sidePaneSVGKey(path, content)
	sidePaneSVGCacheMu.Lock()
	if entry, ok := cache[key]; ok {
		entry.lastUsed = time.Now()
		cache[key] = entry
		sidePaneSVGCacheMu.Unlock()
		return entry.svg, entry.err
	}
	sidePaneSVGCacheMu.Unlock()

	svg, err := ui.ParseSVG([]byte(content))
	sidePaneSVGCacheMu.Lock()
	if len(cache) >= limit {
		var oldestKey string
		var oldest time.Time
		for k, entry := range cache {
			if oldestKey == "" || entry.lastUsed.Before(oldest) {
				oldestKey, oldest = k, entry.lastUsed
			}
		}
		delete(cache, oldestKey)
	}
	cache[key] = sidePaneSVGEntry{svg: svg, err: err, lastUsed: time.Now()}
	sidePaneSVGCacheMu.Unlock()
	return svg, err
}

func parseMarkdownSVG(content string) (*ui.SVG, error) {
	return cachedSVG(markdownSVGCache, "markdown", content, maxMarkdownSVGCacheEntries)
}

func sidePaneSVGKey(path, content string) string {
	sum := sha256.Sum256([]byte(content))
	return path + "\x00" + hex.EncodeToString(sum[:])
}

// renderSVGFileView 渲染 SVG 预览与源码共用的文件视图。
// preview 为 true 时展示矢量图；解析失败或用户选择源码时展示高亮源码。
func (app *ChatApp) renderSVGFileView(c *ui.Context, data *FileTabData) {
	tk := themeutil.Of(c)
	webView := app.svgWebViewEnabled()
	// WebView 可用时，即使纯 Go 解析失败也允许预览：WebView 能渲染更多 SVG。
	preview := !data.SVGSource && (data.SVG != nil || webView)

	ui.Column(c).Fill().Children(func() {
		// 顶栏：文件路径 + SVG 标识 + 行数 + 预览/源码切换。只有路径可收缩。
		sidePaneHeaderRow(c, tk).Children(func() {
			sidePaneHeaderChip(display.Icon(c, lucide.Image(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.Primary))
			sidePaneHeaderTitle(c, data.Path, display.TextProps{FontSize: FontBody, Strong: true, Code: true, Rows: 1})
			ui.Spacer(c)
			sidePaneHeaderChip(display.Tag(c, "SVG", display.TagProps{Size: theme.Small, Color: display.TagProcessing}))
			sidePaneHeaderMeta(c, locales.SidePaneLineCount(data.LineCount), display.TextProps{
				Type: display.TextSecondary, FontSize: FontSmall,
			})
			if data.SVG != nil || webView {
				sidePaneHeaderChip(app.svgViewSwitch(c, data, preview))
			}
		})

		if preview {
			if webView {
				app.renderSVGWebViewPreview(c, data)
				return
			}
			app.renderSVGPreview(c, data)
			return
		}

		if data.SVGError != "" {
			ui.Row(c).Padding(6, 16).BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).
				Children(func() {
					display.Text(c, locales.SidePaneSVGParseFailed()+data.SVGError, display.TextProps{
						Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
					})
				})
		}
		app.renderFileSource(c, data, detectCodeLanguage(data.Path))
	})
}

// svgViewSwitch 在文件顶栏切换「预览 / 源码」。
// 状态写回 FileTabData，Tab 关闭前保持用户选择。
func (app *ChatApp) svgViewSwitch(c *ui.Context, data *FileTabData, preview bool) ui.Element {
	tk := themeutil.Of(c)
	options := []string{locales.SidePaneViewPreview(), locales.SidePaneViewSource()}
	selected := 1
	if preview {
		selected = 0
	}

	return ui.Row(c).Shrink(0).Height(24).PaddingX(3).Gap(2).Radius(tk.BorderRadiusSM).
		Background(tk.FillQuaternary).Border(1, tk.BorderSecondary).Children(func() {
		for i, label := range options {
			item := i
			button := ui.ButtonBase(c).Height(20).PaddingX(8).Radius(tk.BorderRadiusSM).
				Cursor(ui.CursorPointer).Label("SVG " + label)
			if i == selected {
				button.Background(tk.BgElevated)
			}
			button.Children(func() {
				textColor := tk.TextSecondary
				if i == selected {
					textColor = tk.Text
				}
				display.Text(c, label, display.TextProps{
					FontSize: FontCaption,
					Strong:   i == selected,
				}).TextColor(textColor)
			})
			if button.Clicked() {
				data.SVGSource = item == 1
				// 切到源码时销毁 WebView，释放 web 进程；切回预览按需重建。
				if data.SVGSource && data.SVGWebView != nil {
					data.SVGWebView.Destroy()
					data.SVGWebView = nil
				}
			}
		}
	})
}

// renderSVGPreview 在身体区域等比展示 SVG。
// 图像元素铺满可用区域再 Contain，行为对齐 Web 的 object-contain：
// 小图放大、大图缩小，始终完整可见且不拉伸。
func (app *ChatApp) renderSVGPreview(c *ui.Context, data *FileTabData) {
	tk := themeutil.Of(c)
	ui.Grid(c).Fill().Columns(1).RowTracks(ui.Fr(1)).Padding(24).Background(tk.BgLayout).
		JustifyItems(ui.Center).AlignItems(ui.Center).Children(func() {
		if plan := prepareSVGAnimation(data.Content); plan != nil {
			// 动画 SVG 走纯 Go 时间轴采样；静态 SVG 仍用一次性图片。
			svgAnimatedElement(c, plan, data.SVG, 0, 0, true, locales.SidePaneSVGPreviewLabel()+filepath.Base(data.Path), tk.BorderRadiusSM)
			return
		}
		// 网格单元格让图片既拿到确定的宽高，又不会反过来撑大预览区。
		ui.Image(c, data.SVG).Fill().Fit(ui.Contain).
			MaxWidthPercent(100).MaxHeightPercent(100).Radius(tk.BorderRadiusSM).
			Role(ui.RoleImage).Label(locales.SidePaneSVGPreviewLabel() + filepath.Base(data.Path))
	})
}

// renderFileSource 复用原有代码高亮渲染，供源码模式调用。
//
// 走 sidePaneBody 而不是自拼 ScrollArea(Both)：Both 按 max-content 排版，
// 短代码卡片会缩成文字宽；竖向下由 code.Highlighter 自己承接横向溢出。
func (app *ChatApp) renderFileSource(c *ui.Context, data *FileTabData, lang string) {
	app.sidePaneBody(c, func() {
		code.Highlighter(c, data.Content, code.HighlighterProps{
			Language: lang,
			FileName: filepath.Base(data.Path),
			FontSize: app.codeFontSize(),
			Wrap:     false,
		})
	})
}

// svgCodeBlock 渲染 Markdown 中的 ```svg 代码块。
// 流式期间保留源码，闭合后才解析；解析失败回退 Lobe 代码块，
// 与 Web 的 isLikelySvg + SvgBlock 行为对齐。
func (app *ChatApp) svgCodeBlock(c *ui.Context, b *mmd.CodeBlockView) {
	lang := strings.ToLower(strings.TrimSpace(b.Language))
	src := strings.TrimSpace(b.Code())
	if b.Open || lang != "svg" || src == "" {
		app.markdownCodeBlock(c, b)
		return
	}

	svg, err := parseMarkdownSVG(src)
	if err != nil || svg == nil {
		app.markdownCodeBlock(c, b)
		return
	}
	w, h := svg.Size()
	if w <= 0 || h <= 0 {
		app.markdownCodeBlock(c, b)
		return
	}

	tk := themeutil.Of(c)
	displayW, displayH := fitSVGSize(w, h, svgMaxDrawSide, markdownSVGMaxHeight)
	card := ui.Column(c).AlignSelf(ui.Stretch).Radius(tk.BorderRadius).
		Background(tk.FillSecondary).Border(1, tk.BorderSecondary).Clip()

	card.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Padding(6, 12).
			BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
			ui.Row(c).Grow(1).AlignItems(ui.Center).Gap(6).Children(func() {
				display.Icon(c, lucide.Image(), display.IconProps{Size: 14}).TextColor(tk.TextSecondary)
				ui.Text(c, locales.SidePaneSVGVector()).FontSize(app.chatFontSize() * 0.85).TextColor(tk.TextSecondary)
			})
			copyBtn := ui.ButtonBase(c).Height(24).Padding(0, 8).Radius(tk.BorderRadiusSM).
				Background(tk.FillTertiary).Cursor(ui.CursorPointer).Label("Copy SVG")
			if copyBtn.Hovered() {
				copyBtn.Background(tk.Fill)
			}
			if copyBtn.Clicked() {
				c.WriteClipboard(src)
			}
			copyBtn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
					display.Icon(c, lucide.Copy(), display.IconProps{Size: 12}).TextColor(tk.TextSecondary)
					ui.Text(c, locales.CommonCopy()).FontSize(app.chatFontSize() * 0.8).TextColor(tk.TextSecondary)
				})
			})
		})

		// 卡片内按原始宽高比展示，超过聊天列宽时缩到列宽；
		// 高度上限避免长图占满整屏，与 Web 的 max-height 480px 对齐。
		ui.Row(c).FillWidth().MaxWidthPercent(100).Justify(ui.Center).Padding(12, 16).
			Children(func() {
				chatW, _ := c.Size()
				displayW, displayH = fitSVGSize(displayW, displayH, chatW-120, markdownSVGMaxHeight)
				if plan := prepareSVGAnimation(src); plan != nil {
					svgAnimatedElement(c, plan, svg, displayW, displayH, false, locales.SidePaneSVGVector(), 0)
					return
				}
				ui.Image(c, svg).Size(displayW, displayH).Role(ui.RoleImage).Label(locales.SidePaneSVGVector())
			})
	})
}

// fitSVGSize 等比缩放图片，使宽高都不超过给定上限。
func fitSVGSize(w, h, maxW, maxH float32) (float32, float32) {
	if w <= 0 || h <= 0 {
		return 0, 0
	}
	scale := float32(1)
	if maxW > 0 && w > maxW {
		scale = min(scale, maxW/w)
	}
	if maxH > 0 && h > maxH {
		scale = min(scale, maxH/h)
	}
	return w * scale, h * scale
}
