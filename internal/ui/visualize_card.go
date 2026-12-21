package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/chat/model"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// 本文件渲染正文里的 ::visualize 交互视图卡片。
//
// 对齐原版 ZCode 的内联 Gen UI：
//   - 卡片默认 240px 高，跟随内容高度，上限 10,000px；
//   - 展开后在正文里原地放一个 WebView，滚轮交给外层对话（ScrollToContainer）；
//   - 同一时间只展开一个；收起/切会话/进新任务时销毁 WebView；
//   - 测高用「内容几何」而不是 document.scrollHeight：后者包含视口高度，
//     会把 WebView 默认的窗口大小反馈成内容高度，越撑越大。
//
// 原版是 DOM iframe + PageAnchor，天然按内容撑开；mygo 是原生子视图，
// 必须显式把元素高度设成内容高度，所以这里用 Range/子节点几何测内容。

const (
	visualizeMinHeight = float32(240)
	visualizeMaxHeight = float32(10000)
	visualizeMeasure   = 500 * time.Millisecond
)

// expandedVisualizeState 是当前内联展开的交互视图。
type expandedVisualizeState struct {
	Key         string
	View        *mygo.WebView
	Height      float32
	Err         string
	LastMeasure time.Time
}

func visualizeKey(m *ChatMessageItem, ref model.VisualizeRef) string {
	return fmt.Sprintf("%d:%d", m.ID, ref.Offset)
}

// renderVisualizeCard 渲染一个完整的交互视图引用。
func (app *ChatApp) renderVisualizeCard(c *ui.Context, m *ChatMessageItem, ref model.VisualizeRef) {
	tk := themeutil.Of(c)
	title := strings.TrimSpace(ref.Title)
	if title == "" {
		title = filepath.Base(ref.Path)
	}
	supported := app.htmlPreviewEnabled()
	key := visualizeKey(m, ref)
	expanded := app.expandedVisualize != nil && app.expandedVisualize.Key == key

	ui.Column(c).FillWidth().Padding(12).Radius(tk.BorderRadiusLG).
		Background(tk.BgElevated).Border(1, tk.BorderSecondary).Gap(10).Children(func() {
		ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
			titleArea := ui.ButtonBase(c).Row().Grow(1).MinWidth(0).Gap(10).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).
				Label(locales.VisualizeCardTitle(title)).Tooltip(ref.Path)
			titleArea.Children(func() {
				ui.Row(c).Size(36, 36).Shrink(0).Radius(tk.BorderRadius).
					Background(tk.FillTertiary).Border(1, tk.FillBorder()).
					AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					display.Icon(c, lucide.Globe(), display.IconProps{Size: 18}).TextColor(tk.Primary)
				})
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						display.Text(c, title, display.TextProps{
							FontSize: FontBody, Strong: true, Rows: 1,
						}).TextColor(tk.Text)
						display.Tag(c, locales.VisualizeCardBadge(), display.TagProps{
							Size: theme.Small, Color: display.TagProcessing,
						})
					})
					subtitle := filepath.Base(ref.Path)
					if !supported {
						subtitle = locales.VisualizeCardUnsupported()
					}
					display.Text(c, subtitle, display.TextProps{
						FontSize: FontCaption, Rows: 1,
					}).TextColor(tk.TextTertiary)
				})
			})
			if titleArea.Clicked() && supported {
				if expanded {
					app.collapseExpandedVisualize()
				} else {
					app.expandVisualize(m, ref, tk)
				}
			}

			if supported {
				label := locales.VisualizeCardExpandPreview()
				if expanded {
					label = locales.VisualizeCardCollapse()
				}
				if action.Button(c, label, action.ButtonProps{
					Variant: action.Primary, Size: theme.Small,
				}).Clicked() {
					if expanded {
						app.collapseExpandedVisualize()
					} else {
						app.expandVisualize(m, ref, tk)
					}
				}
			}
			sideBtn := ui.ButtonBase(c).Size(28, 28).Shrink(0).Radius(tk.BorderRadiusSM).
				Cursor(ui.CursorPointer).Label(locales.VisualizeCardOpenInSidePane()).Tooltip(locales.VisualizeCardOpenInSidePane())
			sideBtn.Children(func() {
				display.Icon(c, lucide.PanelRight(), display.IconProps{Size: 16}).
					TextColor(tk.TextSecondary)
			})
			if sideBtn.Clicked() {
				app.openVisualizeInSidePane(ref)
			}
		})

		if expanded && app.expandedVisualize != nil {
			state := app.expandedVisualize
			if state.Err != "" {
				app.renderVisualizeStatus(c, locales.VisualizeCardPreviewUnavailable(state.Err), true)
			} else if state.View != nil {
				app.measureExpandedVisualize(state)
				ui.WebView(c, state.View).Height(state.Height).Radius(tk.BorderRadiusSM)
			}
		}
	})
}

// expandVisualize 展开一个交互视图；同一时间只保留一个。
func (app *ChatApp) expandVisualize(m *ChatMessageItem, ref model.VisualizeRef, tk *theme.Tokens) {
	key := visualizeKey(m, ref)
	if app.expandedVisualize != nil && app.expandedVisualize.Key == key {
		return
	}
	app.collapseExpandedVisualize()

	content := app.readHTMLSource(ref.Path)
	if strings.TrimSpace(content) == "" {
		app.expandedVisualize = &expandedVisualizeState{Key: key, Err: locales.VisualizeCardFileMissingOrEmpty()}
		return
	}
	baseURL := "file://" + filepath.Dir(app.resolveLocalPath(ref.Path)) + "/"
	view, err := app.newWebView(webViewArtifact, baseURL, true)
	if err != nil {
		app.expandedVisualize = &expandedVisualizeState{Key: key, Err: err.Error()}
		return
	}
	state := &expandedVisualizeState{Key: key, View: view, Height: visualizeMinHeight}
	view.Page().OnDidFailLoad(func(loadErr *mygo.LoadError) {
		state.Err = loadErr.Error()
		if app.WebViewWindow != nil {
			app.WebViewWindow.Invalidate()
		}
	})
	html := injectHTMLCSP(injectHTMLTheme(content, tk), artifactCSP)
	// 隐藏根滚动条：内容高度由宿主元素高度承接，滚动交给外层对话。
	html = injectAfterHead(html, `<style>html,body{overflow:hidden}</style>`)
	view.Page().LoadHTML(html, baseURL)
	app.expandedVisualize = state
}

// collapseExpandedVisualize 收起并销毁当前内联交互视图。
func (app *ChatApp) collapseExpandedVisualize() {
	if app == nil || app.expandedVisualize == nil {
		return
	}
	if app.expandedVisualize.View != nil {
		app.expandedVisualize.View.Destroy()
	}
	app.expandedVisualize = nil
}

// measureExpandedVisualize 每 500ms 读一次内容高度，更新内联 WebView 高度。
//
// 关键：测「内容几何」而不是 document.documentElement.scrollHeight。
// 后者包含视口高度；WebView 默认视口是窗口大小，会把窗口高度反馈成内容高度，
// 元素越撑越大（用户看到的「没有限制大小」）。
func (app *ChatApp) measureExpandedVisualize(state *expandedVisualizeState) {
	if state == nil || state.View == nil {
		return
	}
	if time.Since(state.LastMeasure) < visualizeMeasure {
		return
	}
	state.LastMeasure = time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	raw, err := state.View.Page().EvalContext(ctx, visualizeContentHeightJS)
	if err != nil {
		return
	}
	h := visualizeMinHeight
	switch v := raw.(type) {
	case float64:
		h = float32(v)
	case int:
		h = float32(v)
	case int64:
		h = float32(v)
	}
	if h < visualizeMinHeight {
		h = visualizeMinHeight
	}
	if h > visualizeMaxHeight {
		h = visualizeMaxHeight
	}
	state.Height = h
}

// visualizeContentHeightJS 对齐原版 genUi.ts 的 observeContentSize：
// 排除 script/style，纯文本用 Range，一个根节点用边界+scrollHeight，
// 多个根节点取最下方内容边界；body 上下 padding 只计一次。
const visualizeContentHeightJS = `(() => {
  const body = document.body;
  if (!body) return 0;
  const style = getComputedStyle(body);
  const top = parseFloat(style.paddingTop) || 0;
  const bottom = parseFloat(style.paddingBottom) || 0;
  const contentTop = body.getBoundingClientRect().top + top;
  const children = [...body.children].filter(
    (el) => el.tagName !== 'SCRIPT' && el.tagName !== 'STYLE'
  );
  let extent = 0;
  if (children.length === 0) {
    const range = document.createRange();
    range.selectNodeContents(body);
    extent = range.getBoundingClientRect().height;
  } else if (children.length === 1) {
    const child = children[0];
    const rect = child.getBoundingClientRect();
    extent = Math.max(child.scrollHeight, rect.height) + Math.max(0, rect.top - contentTop);
  } else {
    for (const child of children) {
      extent = Math.max(extent, child.getBoundingClientRect().bottom - contentTop);
    }
  }
  return Math.ceil(extent + top + bottom);
})()`

// pruneExpandedVisualize 在消息被删除/重试/编辑截断后收起内联视图，
// 避免 WebView 挂在一个已经不存在的消息上泄漏。
func (app *ChatApp) pruneExpandedVisualize() {
	if app == nil || app.expandedVisualize == nil {
		return
	}
	for _, m := range app.Messages {
		if m != nil && strings.HasPrefix(app.expandedVisualize.Key, fmt.Sprintf("%d:", m.ID)) {
			return
		}
	}
	app.collapseExpandedVisualize()
}

// openVisualizeInSidePane 在右侧面板打开交互视图（备选入口）。
func (app *ChatApp) openVisualizeInSidePane(ref model.VisualizeRef) {
	if stat, err := os.Stat(ref.Path); err != nil || stat.IsDir() {
		app.toast(feedback.ToastWarning, locales.VisualizeCardFileNotFound(), ref.Path)
		return
	}
	app.OpenFileTab(ref.Path, "")
}

// renderVisualizeStatus 渲染 pending / invalid / 预览失败状态卡。
func (app *ChatApp) renderVisualizeStatus(c *ui.Context, text string, invalid bool) {
	tk := themeutil.Of(c)
	ui.Row(c).FillWidth().Padding(8, 12).Radius(tk.BorderRadiusSM).
		Background(tk.FillTertiary).Border(1, tk.BorderSecondary).Gap(8).
		AlignItems(ui.Center).Children(func() {
		icon := lucide.LoaderCircle()
		if invalid {
			icon = lucide.CircleAlert()
		}
		display.Icon(c, icon, display.IconProps{
			Size: display.IconSmall,
			Spin: !invalid,
		}).TextColor(tk.TextTertiary)
		display.Text(c, text, display.TextProps{
			Type: display.TextSecondary, FontSize: FontCaption,
		})
	})
}
