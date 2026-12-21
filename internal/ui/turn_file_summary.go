package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	chatmodel "liyp.cc/cofellow/internal/chat/model"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

const maxCollapsedTurnFiles = 3

// renderTurnFileSummary 渲染每轮末尾的文件变更摘要（对齐原版 MessageChangeSummaryPanel）。
//
// 位置：最终正文之后、轮尾操作栏之前。摘要只代表本轮；不读取 app.Artifacts，
// 否则会把其它轮次（尤其是历史文件）混进当前轮。
func (app *ChatApp) renderTurnFileSummary(c *ui.Context, m *ChatMessageItem) {
	if m == nil || len(m.FileChanges) == 0 || !m.Done {
		return
	}
	tk := themeutil.Of(c)

	// 完整 ::visualize 引用对应的 HTML 已经作为交互视图展示，不再进文件摘要。
	changes := m.FileChanges
	if visualizePaths := chatmodel.CollectVisualizeSourcePaths(m.Text); len(visualizePaths) > 0 {
		filtered := make([]*TurnFileChange, 0, len(changes))
		for _, change := range changes {
			if change != nil && chatmodel.MatchesVisualizeSourcePath(change.Path, visualizePaths) {
				continue
			}
			filtered = append(filtered, change)
		}
		changes = filtered
	}
	if len(changes) == 0 {
		return
	}

	added, removed := turnFileTotals(changes)
	label := locales.TurnFileSummaryChangedFiles(len(changes))
	hasOverflow := len(changes) > maxCollapsedTurnFiles
	visibleCount := len(changes)
	if hasOverflow && !m.FileChangesOpen {
		visibleCount = maxCollapsedTurnFiles
	}

	card := ui.Column(c).FillWidth().Clip().Radius(tk.BorderRadiusLG).
		Background(tk.BgElevated).Border(1, tk.FillBorder())
	card.Children(func() {
		ui.Row(c).FillWidth().Padding(10, 14).AlignItems(ui.Center).Gap(12).Children(func() {
			ui.Row(c).Size(36, 36).Shrink(0).Radius(tk.BorderRadius).
				Background(tk.FillTertiary).Border(1, tk.FillBorder()).
				AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				display.Icon(c, lucide.Diff(), display.IconProps{Size: 16}).
					TextColor(tk.TextSecondary)
			})

			ui.Column(c).Gap(2).Children(func() {
				display.Text(c, label, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
				renderTurnDiffStats(c, tk, added, removed)
			})

			ui.Spacer(c)

			// 撤销：只在有写前快照时出现。确认框由根视图渲染，
			// 这里只登记请求，避免在行渲染里直接做破坏性磁盘操作。
			switch m.UndoState {
			case TurnUndoAvailable:
				undoBtn := action.Button(c, locales.TurnFileSummaryUndo(), action.ButtonProps{
					Variant: action.Default,
					Size:    theme.Small,
				}).Height(28).PaddingX(12).Radius(tk.BorderRadius)
				if undoBtn.Clicked() {
					app.RequestUndoTurn(m)
				}
			case TurnUndoDone:
				display.Text(c, locales.TurnFileSummaryUndone(), display.TextProps{FontSize: FontSmall, Rows: 1}).
					TextColor(tk.TextTertiary)
			}

			viewBtn := action.Button(c, locales.TurnFileSummaryViewChanges(), action.ButtonProps{
				Variant: action.Default,
				Size:    theme.Small,
			}).Height(28).PaddingX(12).Radius(tk.BorderRadius)
			if viewBtn.Clicked() {
				app.OpenTurnChangesTab(changes)
			}
		})

		ui.Box(c).FillWidth().Height(1).Background(tk.FillSecondary)

		ui.Column(c).FillWidth().Children(func() {
			for _, change := range changes[:visibleCount] {
				app.renderTurnFileChangeRow(c, tk, change)
			}
		})

		if hasOverflow {
			ui.Box(c).FillWidth().Height(1).Background(tk.FillSecondary)
			toggleLabel := locales.TurnFileSummaryShowMore(len(changes) - maxCollapsedTurnFiles)
			icon := lucide.ChevronDown()
			if m.FileChangesOpen {
				toggleLabel = locales.TurnFileSummaryCollapseFiles()
				icon = lucide.ChevronUp()
			}
			toggle := ui.ButtonBase(c).FillWidth().Height(36).Padding(0, 14).
				Cursor(ui.CursorPointer).Label(toggleLabel)
			textColor := tk.TextSecondary
			if toggle.Hovered() {
				toggle.Background(tk.FillQuaternary)
				textColor = tk.Text
			}
			toggle.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					display.Text(c, toggleLabel, display.TextProps{FontSize: FontSmall, Rows: 1}).
						TextColor(textColor)
					display.Icon(c, icon, display.IconProps{Size: display.IconInherit}).
						FontSize(FontSmall).TextColor(textColor)
				})
			})
			if toggle.Clicked() {
				m.FileChangesOpen = !m.FileChangesOpen
			}
		}
	})
}

func renderTurnDiffStats(c *ui.Context, tk *theme.Tokens, added, removed int) {
	if added <= 0 && removed <= 0 {
		return
	}
	ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(6).Children(func() {
		if added > 0 {
			display.Text(c, fmt.Sprintf("+%d", added), display.TextProps{FontSize: FontSmall, Strong: true}).
				TextColor(tk.Success).FontFeatures("tnum")
		}
		if removed > 0 {
			display.Text(c, fmt.Sprintf("-%d", removed), display.TextProps{FontSize: FontSmall, Strong: true}).
				TextColor(tk.Error).FontFeatures("tnum")
		}
	})
}

func turnFileTotals(changes []*TurnFileChange) (int, int) {
	added, removed := 0, 0
	for _, change := range changes {
		if change == nil {
			continue
		}
		added += change.Added
		removed += change.Removed
	}
	return added, removed
}

func (app *ChatApp) renderTurnFileChangeRow(c *ui.Context, tk *theme.Tokens, change *TurnFileChange) {
	if change == nil {
		return
	}
	fileName := change.FileName
	if fileName == "" {
		fileName = filepath.Base(change.Path)
	}
	dir := filepath.Dir(change.Path)
	if dir == "." {
		dir = ""
	} else if !strings.HasSuffix(dir, "/") {
		dir += "/"
	}

	ui.Row(c).FillWidth().Height(36).Padding(0, 14).AlignItems(ui.Center).Gap(8).Children(func() {
		// 文件名区域整块可点，等价于「审查」：保留原先的行点击习惯。
		nameBtn := ui.ButtonBase(c).Grow(1).Basis(0).MinWidth(0).Height(32).Padding(0, 6).
			Radius(tk.BorderRadius).Cursor(ui.CursorPointer).Label(locales.TurnFileSummaryReviewHint() + change.Path)
		if nameBtn.Hovered() {
			nameBtn.Background(tk.FillQuaternary)
		}
		nameBtn.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
				spans := make([]ui.Span, 0, 2)
				if dir != "" {
					spans = append(spans, ui.Span{Text: dir, Color: tk.TextTertiary})
				}
				spans = append(spans, ui.Span{Text: fileName, Color: tk.Text})
				ui.RichText(c, spans...).FontSize(FontBody).SingleLine().TruncateStart().
					Grow(1).Basis(0).MinWidth(0)

				renderTurnDiffStats(c, tk, change.Added, change.Removed)
			})
		})
		if nameBtn.Clicked() {
			app.openTurnChangeReview(change)
		}

		app.renderTurnChangeAction(c, tk, locales.TurnFileSummaryReview(), locales.TurnFileSummaryReviewHint()+change.Path, func() {
			app.openTurnChangeReview(change)
		})
		app.renderTurnChangeAction(c, tk, locales.CommonOpen(), locales.TurnFileSummaryOpenHint()+change.Path, func() {
			app.openTurnChangeInSystem(change)
		})
	})
}

// renderTurnChangeAction 渲染摘要行尾的小按钮（审查 / 打开）。
func (app *ChatApp) renderTurnChangeAction(c *ui.Context, tk *theme.Tokens, label, hint string, onClick func()) {
	btn := action.Button(c, label, action.ButtonProps{
		Variant: action.Default,
		Size:    theme.Small,
	}).Height(26).PaddingX(10).Radius(tk.BorderRadius)
	btn.Label(hint)
	if btn.Clicked() {
		onClick()
	}
}

// openTurnChangeReview 打开单文件变更审查：有 unified diff 走 Myers 视图，
// 否则按当前磁盘内容生成只读预览（与摘要行原行为一致）。
func (app *ChatApp) openTurnChangeReview(change *TurnFileChange) {
	if change == nil {
		return
	}
	path := resolveTurnChangePath(app.resolveCurrentWorkspaceRoot(), change.Path)
	if isUnifiedDiff(change.Diff) {
		app.OpenDiffTab(path, change.Diff)
		return
	}
	app.OpenFileTab(path, "")
}

// openTurnChangeInSystem 用系统默认程序打开文件（原版「打开」的语义：
// 交给编辑器，而不是在应用内只读预览）。
func (app *ChatApp) openTurnChangeInSystem(change *TurnFileChange) {
	if change == nil {
		return
	}
	path := resolveTurnChangePath(app.resolveCurrentWorkspaceRoot(), change.Path)
	if _, err := os.Stat(path); err != nil {
		app.toast(feedback.ToastWarning, locales.TurnFileSummaryFileMissing(), path)
		return
	}
	openFileInDefaultApp(path)
}
