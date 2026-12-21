package ui

import (
	"math"
	"os"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/tools/bash"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// bashOutputTailBytes 是输出面板一次回读的文件尾部上限。
//
// 后台命令的输出文件可能有几 GB：面板只需要「最近发生了什么」，
// 更大的历史用文件路径自行查看。32KB 在 12px 等宽字体下约 400 行。
const bashOutputTailBytes = 32 * 1024

// renderBashOutputView 渲染后台 bash 任务的实时输出。
//
// 每帧先刷新运行态与输出缓存：运行中由标题栏的旋转图标持续请求重绘，
// 输出文件一旦增长就在下一帧显示出来，不需要用户手动刷新。
func (app *ChatApp) renderBashOutputView(c *ui.Context, tab *SidePaneTab) {
	tk := themeutil.Of(c)
	data, _ := tab.Data.(*BashOutputTabData)
	if data == nil {
		display.Text(c, locales.BashOutputNoTaskOutput(), display.TextProps{Type: display.TextSecondary, FontSize: FontBody})
		return
	}
	app.refreshBashOutputTab(data)

	ui.Column(c).Fill().Children(func() {
		app.renderBashOutputHeader(c, tk, data)

		// 跟随最新输出：用户没往上翻时保持在底部，翻看历史后不再强行拽回。
		if data.Running && data.scroll.Y >= data.scroll.MaxY {
			data.scroll.Y = math.MaxFloat32
		}

		// 输出区：与终端标签页同一套深色等宽排版，保持「命令输出」的视觉语言。
		// 底色画在滚动容器本身，输出很短时也是一整块深色区域，而不是
		// 只在文字后面铺一条窄带。
		output := layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical, State: &data.scroll}, func() {
			ui.Column(c).FillWidth().Padding(10, 14).Children(func() {
				switch {
				case data.outputErr != "":
					display.Text(c, locales.BashOutputReadFailed(data.outputErr), display.TextProps{
						Type: display.TextSecondary, FontSize: FontCaption, Code: true,
					})
				case data.output == "":
					text := locales.BashOutputNoOutput()
					if data.Running {
						text = locales.BashOutputWaiting()
					}
					display.Text(c, text, display.TextProps{
						Type: display.TextSecondary, FontSize: FontCaption,
					})
				default:
					for _, line := range strings.Split(data.output, "\n") {
						ui.Text(c, line).Font("monospace").FontSize(12).LineHeight(1.45).
							TextColor(ui.RGB(210, 220, 240)).Selectable()
					}
				}
			})
		})
		// 尺寸用 Grow+Basis(0)：同列上方有固定高度的状态条与底部操作栏，
		// Fill 会把输出区撑成父容器 100% 高、底部被裁且滚不到最后几行。
		output.Grow(1).Basis(0).MinHeight(0).Background(ui.RGB(15, 17, 23))

		app.renderBashOutputFooter(c, tk, data)
	})
}

// renderBashOutputHeader 顶部状态条：任务标题 + 时长 + 状态 + 停止入口，
// 下有完整命令行（标签标题会被截断，长命令要看原文才能辨认）。
func (app *ChatApp) renderBashOutputHeader(c *ui.Context, tk *theme.Tokens, data *BashOutputTabData) {
	ui.Column(c).FillWidth().Shrink(0).BorderWidth(0, 0, 1, 0).
		BorderColor(tk.BorderSecondary).Children(func() {
		app.renderBashOutputTitleRow(c, tk, data)
		if data.Command != "" {
			ui.Row(c).FillWidth().Padding(0, 16, 8, 16).Children(func() {
				display.Text(c, "$ "+data.Command, display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Code: true, Rows: 1,
				})
			})
		}
	})
}

// renderBashOutputTitleRow 标题行：图标、任务名、时长、状态与停止按钮。
// 只有任务名可收缩，图标/时长/状态徽标一律 Shrink(0)。
func (app *ChatApp) renderBashOutputTitleRow(c *ui.Context, tk *theme.Tokens, data *BashOutputTabData) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Padding(10, 16, 4, 16).Shrink(0).Children(func() {
		icon := lucide.Terminal()
		// 运行中图标自转：它同时负责让界面持续重绘，输出增长才能实时出现。
		if data.Running {
			icon = lucide.LoaderCircle()
		}
		sidePaneHeaderChip(display.Icon(c, icon, display.IconProps{Size: display.IconSmall, Spin: data.Running}).
			TextColor(tk.TextSecondary))

		label := data.Description
		if label == "" {
			label = data.Command
		}
		sidePaneHeaderTitle(c, truncateRunes(label, 40), display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
		ui.Spacer(c)

		elapsed := time.Since(data.StartedAt)
		if !data.Running && !data.FinishedAt.IsZero() {
			elapsed = data.FinishedAt.Sub(data.StartedAt)
		}
		sidePaneHeaderMeta(c, workingDurationLabel(elapsed), display.TextProps{
			Type: display.TextSecondary, FontSize: FontCaption,
		})

		switch {
		case data.Running:
			sidePaneHeaderChip(display.Tag(c, locales.BashOutputRunning(), display.TagProps{Size: theme.Small, Color: display.TagProcessing}))
			stopBtn := sidePaneHeaderChip(action.ActionIcon(c, lucide.Square(), action.ActionIconProps{
				Size: theme.Small, Title: locales.BashOutputStopTask(),
			}))
			if stopBtn.Clicked() {
				if app.BackgroundTasks != nil {
					if err := app.BackgroundTasks.Stop(data.TaskID); err != nil {
						app.toast(feedback.ToastError, locales.BashOutputStopFailed(), err.Error())
					}
				}
			}
		case data.Canceled:
			sidePaneHeaderChip(display.Tag(c, locales.BashOutputStopped(), display.TagProps{Size: theme.Small, Color: display.TagGray}))
		case data.ExitCode != 0:
			sidePaneHeaderChip(display.Tag(c, locales.BashOutputFailedExit(data.ExitCode), display.TagProps{
				Size: theme.Small, Color: display.TagError,
			}))
		default:
			sidePaneHeaderChip(display.Tag(c, locales.BashOutputDone(), display.TagProps{Size: theme.Small, Color: display.TagSuccess}))
		}
	})
}

// renderBashOutputFooter 底部信息条：完整输出文件路径与截断说明。
func (app *ChatApp) renderBashOutputFooter(c *ui.Context, tk *theme.Tokens, data *BashOutputTabData) {
	if data.OutputPath == "" {
		return
	}
	note := shortPath(data.OutputPath, 40)
	if data.truncated {
		note = locales.BashOutputTailNote(bashOutputTailBytes/1024, shortPath(data.OutputPath, 28))
	}
	ui.Row(c).FillWidth().Shrink(0).Padding(6, 16).AlignItems(ui.Center).Gap(6).
		BorderWidth(1, 0, 0, 0).BorderColor(tk.BorderSecondary).Children(func() {
		display.Text(c, note, display.TextProps{
			Type: display.TextSecondary, FontSize: FontCaption, Code: true, Rows: 1,
		})
	})
}

// shortPath 把过长路径省略中间部分，同时保留开头的目录与结尾的文件名。
// 面板里没有横向滚动，长路径必须在绘制前就截短，否则会被面板边缘硬切。
func shortPath(path string, max int) string {
	runes := []rune(path)
	if len(runes) <= max || max <= 1 {
		return path
	}
	head := max / 2
	tail := max - head - 1
	return string(runes[:head]) + "…" + string(runes[len(runes)-tail:])
}

// refreshBashOutputTab 把标签页同步到任务当前状态，并按需回读输出文件。
//
// 运行态每次都从 BackgroundManager 取：任务可能在面板打开期间结束或被停止。
// 输出正文按 (size, modTime) 缓存，文件没变时直接复用，避免每帧读盘。
func (app *ChatApp) refreshBashOutputTab(data *BashOutputTabData) {
	if snap, ok := app.backgroundTaskSnapshot(data.TaskID); ok {
		data.Command = snap.Command
		data.Description = snap.Description
		data.OutputPath = snap.OutputPath
		data.StartedAt = snap.StartedAt
		data.FinishedAt = snap.FinishedAt
		data.Running = snap.Running
		data.Canceled = snap.Canceled
		data.ExitCode = snap.ExitCode
	} else if data.Running {
		// 任务已被管理器清理（prune / 进程重启）：不再当作运行中，
		// 面板停在最后一次读到的输出上，而不是永远显示加载态。
		data.Running = false
	}

	if data.OutputPath == "" {
		return
	}
	info, err := os.Stat(data.OutputPath)
	if err != nil {
		data.outputErr = err.Error()
		return
	}
	if data.cached && info.Size() == data.outputSize && info.ModTime().Equal(data.outputMod) {
		return
	}
	text, size, truncated, err := bash.ReadOutputTail(data.OutputPath, bashOutputTailBytes)
	if err != nil {
		data.outputErr = err.Error()
		return
	}
	data.outputErr = ""
	data.cached = true
	data.output = text
	data.outputSize = size
	data.outputMod = info.ModTime()
	data.truncated = truncated
}
