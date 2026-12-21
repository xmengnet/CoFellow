package view

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	mmd "github.com/egoist/mygo/ui/markdown"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/xmengnet/go-mermaid"

	"liyp.cc/cofellow/locales"
)

// 本文件把正文里的 ```mermaid 代码块接到自研纯 Go Mermaid 渲染引擎（github.com/xmengnet/go-mermaid）。
//
// 改造前：未配置 Options.Code["mermaid"]，退化为默认代码块展示原始 Mermaid 脚本。
// 改造后：
//  1. 流式输出未结束时（b.Open == true），平滑保留高亮代码文本，避免闪烁；
//  2. 代码块闭合后，自动通过自研引擎完成排版并生成纯 SVG，交给 MyGo ui.Image 矢量渲染；
//  3. 图类型由引擎按首个有效行分派（v0.2.0 起覆盖 30 种，含 flowchart/sequence/
//     class/state/ER/pie/gantt/mindmap/timeline/kanban/sankey/xychart 等）；
//     未移植的类型或解析失败时，静默优雅降级为 Lobe 代码块，不破坏消息布局；
//  4. 带有轻量 LRU 内存缓存，避免重复帧对同一图表反复重新计算排版。
//
// 引擎完全纯 Go（不含 C 依赖），因此原生手机端走同一条代码路径——
// 这正是把它放进共享渲染层而不是留在桌面外壳的原因。

const defaultMermaidMaxHeight float32 = 360

type mermaidCacheEntry struct {
	svgImg    *ui.SVG
	plainText string
	layout    mermaid.TextLayout
	err       error
	width     float32
	height    float32
	lastUsed  time.Time
	expanded  bool
	sel       mermaidSelection
	scroll    ui.ScrollState
	hscroll   ui.ScrollState
}

// mermaidSelection is a drag selection over the diagram picture. The picture
// is an SVG image, not selectable text, so the card maps the pointer to the
// text runs extracted from the SVG and paints its own highlight.
type mermaidSelection struct {
	selecting bool
	ax, ay    float32
	cx, cy    float32
	text      string
	rects     []mermaidSelRect
}

type mermaidSelRect struct{ x, y, w, h float32 }

var (
	mermaidCacheMu sync.Mutex
	mermaidCache   = make(map[string]*mermaidCacheEntry)
)

// mermaidBlock 是 MyGo 的 Options.Code["mermaid"] 回调。
func mermaidBlock(c *ui.Context, b *mmd.CodeBlockView, opts Options) {
	// 1. 流式未结束时：保持代码展示，避免每次新字符都触发重绘与报错
	if b.Open || !isMermaidLanguage(b.Language) {
		codeBlock(c, b, opts)
		return
	}

	src := strings.TrimSpace(b.Code())
	if src == "" {
		codeBlock(c, b, opts)
		return
	}

	tk := theme.TokensOf(c)
	fontSize := float64(opts.bodySize())
	cacheKey := fmt.Sprintf("%s|dark:%v|fs:%.1f", src, tk.Dark, fontSize)

	// 2. 检查渲染缓存
	mermaidCacheMu.Lock()
	entry, ok := mermaidCache[cacheKey]
	if ok {
		entry.lastUsed = time.Now()
	}
	mermaidCacheMu.Unlock()

	if !ok {
		// 3. 执行纯 Go 排版与渲染
		themeOpts := mermaid.DefaultThemeOptions(tk.Dark)
		themeOpts.FontSize = fontSize

		svgStr, err := mermaid.Render(src, themeOpts)
		newEntry := &mermaidCacheEntry{lastUsed: time.Now()}

		if err == nil {
			parsed, parseErr := ui.ParseSVG([]byte(svgStr))
			if parseErr == nil && parsed != nil {
				newEntry.svgImg = parsed
				w, h := ui.ImageSize(parsed)
				newEntry.width = w
				newEntry.height = h
			} else {
				newEntry.err = parseErr
			}
		} else {
			newEntry.err = err
		}

		mermaidCacheMu.Lock()
		// 简单容量防膨胀：超出 128 条时清理早期条目
		if len(mermaidCache) > 128 {
			for k := range mermaidCache {
				delete(mermaidCache, k)
				if len(mermaidCache) <= 96 {
					break
				}
			}
		}
		mermaidCache[cacheKey] = newEntry
		entry = newEntry
		mermaidCacheMu.Unlock()
	}

	// 4. 解析失败或非流程图：优雅降级为 Lobe 代码块
	if entry.err != nil || entry.svgImg == nil {
		codeBlock(c, b, opts)
		return
	}

	body := opts.bodySize()

	// 5. 渲染图表卡片
	card := ui.Column(c).AlignSelf(ui.Stretch).Radius(tk.BorderRadius).
		Background(tk.FillSecondary).Border(1, tk.BorderSecondary).Clip()

	card.Children(func() {
		// 5.1 头部工具栏
		ui.Row(c).AlignItems(ui.Center).Padding(6, 12).
			BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
			// 图标 + 标题
			ui.Row(c).AlignItems(ui.Center).Gap(6).Grow(1).Children(func() {
				display.Icon(c, lucide.Workflow(), display.IconProps{Size: 14}).TextColor(tk.TextSecondary)
				ui.Text(c, mermaidLabel(src)).FontSize(body * 0.85).TextColor(tk.TextSecondary)
			})

			// 展开/收起完整高度切换（仅当图表超出限制高度时展示）
			if entry.height > defaultMermaidMaxHeight && !opts.HideInteractive {
				toggleBtn := ui.ButtonBase(c).Height(24).Padding(0, 8).Radius(tk.BorderRadiusSM).
					Background(tk.FillTertiary).Cursor(ui.CursorPointer).Label("Toggle Height")
				if toggleBtn.Hovered() {
					toggleBtn.Background(tk.Fill)
				}
				if toggleBtn.Clicked() {
					mermaidCacheMu.Lock()
					entry.expanded = !entry.expanded
					mermaidCacheMu.Unlock()
				}
				toggleBtn.Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
						if entry.expanded {
							display.Icon(c, lucide.Minimize2(), display.IconProps{Size: 12}).TextColor(tk.TextSecondary)
							ui.Text(c, locales.MermaidCollapse()).FontSize(body * 0.8).TextColor(tk.TextSecondary)
						} else {
							display.Icon(c, lucide.Maximize2(), display.IconProps{Size: 12}).TextColor(tk.TextSecondary)
							ui.Text(c, locales.MermaidExpand()).FontSize(body * 0.8).TextColor(tk.TextSecondary)
						}
					})
				})
			}

			// 复制源码按钮：分享图片里没有交互，省掉它。
			if !opts.HideInteractive {
				copyBtn := ui.ButtonBase(c).Height(24).Padding(0, 8).Radius(tk.BorderRadiusSM).
					Background(tk.FillTertiary).Cursor(ui.CursorPointer).Label("Copy Mermaid")
				if copyBtn.Hovered() {
					copyBtn.Background(tk.Fill)
				}
				if copyBtn.Clicked() {
					c.WriteClipboard(src)
				}
				copyBtn.Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
						display.Icon(c, lucide.Copy(), display.IconProps{Size: 12}).TextColor(tk.TextSecondary)
						ui.Text(c, locales.MermaidCopy()).FontSize(body * 0.8).TextColor(tk.TextSecondary)
					})
				})

			}
		})

		// 5.2 图表展示区域（居中对齐，支持最大高度限制与滚动）
		if entry.expanded || entry.height <= defaultMermaidMaxHeight {
			ui.Row(c).AlignSelf(ui.Stretch).Justify(ui.Center).Padding(12, 16).Children(func() {
				ui.ScrollHorizontal(c).TrackScroll(&entry.hscroll).MaxWidthPercent(100).Children(func() {
					mermaidImage(c, entry, tk)
				})
			})
		} else {
			ui.Scroll(c).TrackScroll(&entry.scroll).MaxWidthPercent(100).MaxHeight(defaultMermaidMaxHeight).Children(func() {
				ui.Row(c).AlignSelf(ui.Stretch).Justify(ui.Center).Padding(8, 12).Children(func() {
					ui.ScrollHorizontal(c).TrackScroll(&entry.hscroll).MaxWidthPercent(100).Children(func() {
						mermaidImage(c, entry, tk)
					})
				})
			})
		}
	})
}

// mermaidImage draws the diagram and its text-selection layer. Dragging over
// the picture selects whole text runs; right-click (or Cmd/Ctrl+C while over
// the picture) copies them, so diagram text can be copied like normal text.
func mermaidImage(c *ui.Context, entry *mermaidCacheEntry, tk *theme.Tokens) {
	img := ui.Image(c, entry.svgImg).Size(entry.width, entry.height)
	layout := entry.layout
	if layout.Width <= 0 || layout.Height <= 0 || len(layout.Spans) == 0 {
		return
	}
	scaleX := float64(entry.width) / layout.Width
	scaleY := float64(entry.height) / layout.Height

	x, y, over := img.PointerPosition()
	if img.PressedInside() && !entry.sel.selecting {
		entry.sel.selecting = true
		entry.sel.ax, entry.sel.ay = x, y
		entry.sel.cx, entry.sel.cy = x, y
	}
	if img.Pressed() {
		if entry.sel.selecting && over {
			entry.sel.cx, entry.sel.cy = x, y
			entry.updateSelection(scaleX, scaleY)
		}
	} else {
		entry.sel.selecting = false
	}

	if img.Hovered() && entry.sel.text != "" &&
		(c.Shortcut(ui.Cmd, ui.KeyC) || c.Shortcut(ui.Ctrl, ui.KeyC)) {
		c.WriteClipboard(entry.sel.text)
	}
	img.ContextMenu(func(m *ui.Menu) {
		if entry.sel.text != "" {
			if m.Item(locales.MermaidCopySelected()).Chosen() {
				c.WriteClipboard(entry.sel.text)
			}
			return
		}
		if entry.plainText != "" {
			if m.Item(locales.MermaidCopyAll()).Chosen() {
				c.WriteClipboard(entry.plainText)
			}
		}
	})

	if len(entry.sel.rects) > 0 {
		b := img.Bounds()
		ui.Overlay(c, func() {
			for _, r := range entry.sel.rects {
				ui.Box(c).Absolute().Left(b.X+r.x).Top(b.Y+r.y).Size(r.w, r.h).
					Background(tk.Primary.Alpha(0.18)).IgnoreInput(true)
			}
		})
	}
}

// updateSelection turns the drag rectangle into whole text runs. A click with
// no drag selects the label under the pointer.
func (e *mermaidCacheEntry) updateSelection(scaleX, scaleY float64) {
	x0 := math.Min(float64(e.sel.ax), float64(e.sel.cx))
	x1 := math.Max(float64(e.sel.ax), float64(e.sel.cx))
	y0 := math.Min(float64(e.sel.ay), float64(e.sel.cy))
	y1 := math.Max(float64(e.sel.ay), float64(e.sel.cy))
	click := x1-x0 < 4 && y1-y0 < 4
	if click {
		x0, x1 = x0-2, x1+2
		y0, y1 = y0-2, y1+2
	}

	type hit struct {
		span mermaid.TextSpan
		rect mermaidSelRect
	}
	var hits []hit
	for _, sp := range e.layout.Spans {
		sx, sy := sp.X*scaleX, sp.Y*scaleY
		sw, sh := sp.W*scaleX, sp.H*scaleY
		if sx+sw <= x0 || sx >= x1 || sy+sh <= y0 || sy >= y1 {
			continue
		}
		hits = append(hits, hit{span: sp, rect: mermaidSelRect{
			x: float32(sx - 1), y: float32(sy - 1), w: float32(sw + 2), h: float32(sh + 2),
		}})
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if math.Abs(float64(hits[i].rect.y-hits[j].rect.y)) > 2 {
			return hits[i].rect.y < hits[j].rect.y
		}
		return hits[i].rect.x < hits[j].rect.x
	})
	texts := make([]string, 0, len(hits))
	rects := make([]mermaidSelRect, 0, len(hits))
	for _, h := range hits {
		texts = append(texts, h.span.Text)
		rects = append(rects, h.rect)
	}
	e.sel.text = strings.Join(texts, "\n")
	e.sel.rects = rects
}

// mermaidLabel 返回图表类型对应的卡片标题。
func mermaidLabel(src string) string {
	switch mermaid.DetectKind(src) {
	case mermaid.KindSequence:
		return locales.MermaidSequence()
	case mermaid.KindClass:
		return locales.MermaidClass()
	case mermaid.KindState:
		return locales.MermaidState()
	case mermaid.KindER:
		return locales.MermaidER()
	case mermaid.KindPie:
		return locales.MermaidPie()
	case mermaid.KindGantt:
		return locales.MermaidGantt()
	case mermaid.KindGitGraph:
		return locales.MermaidGit()
	default:
		return locales.MermaidFlowchart()
	}
}

// isMermaidLanguage 判断围栏语言是否要走 mermaid 渲染。
func isMermaidLanguage(lang string) bool {
	return strings.EqualFold(strings.TrimSpace(lang), "mermaid")
}
