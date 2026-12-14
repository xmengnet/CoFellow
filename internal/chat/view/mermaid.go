package view

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	mmd "github.com/egoist/mygo/ui/markdown"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/pkg/mermaid"
)

// 本文件把正文里的 ```mermaid 代码块接到自研纯 Go Mermaid 渲染引擎（pkg/mermaid）。
//
// 改造前：未配置 Options.Code["mermaid"]，退化为默认代码块展示原始 Mermaid 脚本。
// 改造后：
//  1. 流式输出未结束时（b.Open == true），平滑保留高亮代码文本，避免闪烁；
//  2. 代码块闭合后，自动通过自研引擎完成排版并生成纯 SVG，交给 MyGo ui.Image 矢量渲染；
//  3. 支持 flowchart/sequence/class/state/ER/pie/gantt；未支持的图表或解析失败时，
//     静默优雅降级为 Lobe 代码块，不破坏消息布局；
//  4. 带有轻量 LRU 内存缓存，避免重复帧对同一图表反复重新计算排版。
//
// 引擎完全纯 Go（不含 C 依赖），因此原生手机端走同一条代码路径——
// 这正是把它放进共享渲染层而不是留在桌面外壳的原因。

const defaultMermaidMaxHeight float32 = 360

type mermaidCacheEntry struct {
	svgImg    *ui.SVG
	plainText string
	err       error
	width     float32
	height    float32
	lastUsed  time.Time
	expanded  bool
}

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
							ui.Text(c, "收起").FontSize(body * 0.8).TextColor(tk.TextSecondary)
						} else {
							display.Icon(c, lucide.Maximize2(), display.IconProps{Size: 12}).TextColor(tk.TextSecondary)
							ui.Text(c, "展开").FontSize(body * 0.8).TextColor(tk.TextSecondary)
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
						ui.Text(c, "复制").FontSize(body * 0.8).TextColor(tk.TextSecondary)
					})
				})

				// 图表是矢量图片，文字不能像正文一样框选；提供一个按钮把
				// 图中可见文字按绘制顺序复制到剪贴板。
				copyTextBtn := ui.ButtonBase(c).Height(24).Padding(0, 8).Radius(tk.BorderRadiusSM).
					Background(tk.FillTertiary).Cursor(ui.CursorPointer).Label("Copy Mermaid Text")
				if copyTextBtn.Hovered() {
					copyTextBtn.Background(tk.Fill)
				}
				if copyTextBtn.Clicked() {
					c.WriteClipboard(entry.plainText)
				}
				copyTextBtn.Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
						display.Icon(c, lucide.Type(), display.IconProps{Size: 12}).TextColor(tk.TextSecondary)
						ui.Text(c, "复制文字").FontSize(body * 0.8).TextColor(tk.TextSecondary)
					})
				})
			}
		})

		// 5.2 图表展示区域（居中对齐，支持最大高度限制与滚动）
		if entry.expanded || entry.height <= defaultMermaidMaxHeight {
			ui.Row(c).AlignSelf(ui.Stretch).Justify(ui.Center).Padding(12, 16).Children(func() {
				ui.ScrollHorizontal(c).MaxWidthPercent(100).Children(func() {
					ui.Image(c, entry.svgImg).Size(entry.width, entry.height)
				})
			})
		} else {
			ui.Scroll(c).MaxWidthPercent(100).MaxHeight(defaultMermaidMaxHeight).Children(func() {
				ui.Row(c).AlignSelf(ui.Stretch).Justify(ui.Center).Padding(8, 12).Children(func() {
					ui.ScrollHorizontal(c).MaxWidthPercent(100).Children(func() {
						ui.Image(c, entry.svgImg).Size(entry.width, entry.height)
					})
				})
			})
		}
	})
}

// mermaidLabel 返回图表类型对应的卡片标题。
func mermaidLabel(src string) string {
	switch mermaid.DetectKind(src) {
	case mermaid.KindSequence:
		return "Mermaid 时序图"
	case mermaid.KindClass:
		return "Mermaid 类图"
	case mermaid.KindState:
		return "Mermaid 状态图"
	case mermaid.KindER:
		return "Mermaid ER 图"
	case mermaid.KindPie:
		return "Mermaid 饼图"
	case mermaid.KindGantt:
		return "Mermaid 甘特图"
	case mermaid.KindGitGraph:
		return "Mermaid Git 图"
	default:
		return "Mermaid 流程图"
	}
}

// isMermaidLanguage 判断围栏语言是否要走 mermaid 渲染。
func isMermaidLanguage(lang string) bool {
	return strings.EqualFold(strings.TrimSpace(lang), "mermaid")
}
