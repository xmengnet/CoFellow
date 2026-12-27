package ui

import (
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// 本文件渲染侧栏「文件」页签（file-manager）：目录树 + 预览双栏容器。
//
// 布局口径：
//   - 顶栏高 40px：[目录开关] | 面包屑（根目录 › 各级目录 › 文件名） | [打开 ▾]
//   - 目录栏默认宽 192px（夹 [160, 60%]），可折叠、可拖宽；窄于 384px 时选中文件临时收起目录
//   - 右侧预览：.md 默认渲染 Markdown（可切源码），代码带行号/自动换行，图片/SVG 沿用既有预览器

const (
	fileManagerHeaderHeight = 40
	fileManagerRowHeight    = 28
	fileManagerMinNavWidth  = 160
	fileManagerDefaultNav   = 192
	fileManagerNarrowWidth  = 384
	fileManagerDefaultSide  = 420
)

// renderFileManagerView 是 SidePaneTabFileManager 的分发入口。
func (app *ChatApp) renderFileManagerView(c *ui.Context, tab *SidePaneTab) {
	tk := themeutil.Of(c)
	data, ok := tab.Data.(*FileManagerTabData)
	if !ok || data == nil {
		display.Text(c, locales.SidePaneNoFileData(), display.TextProps{Type: display.TextSecondary, FontSize: FontBody})
		return
	}

	// 帧首执行后台读盘回包（全部在 UI 线程），再读取状态渲染。
	data.drainPending()

	// 同步页签标题：未选文件时显示「文件」，选中后显示文件名。
	wantTitle := locales.SidePaneSurfaceFile()
	if data.Preview != nil && data.Preview.Path != "" {
		wantTitle = sidePaneTabTitle(data.Preview.Path)
	} else if data.tree.selectedPath != "" {
		wantTitle = sidePaneTabTitle(data.tree.selectedPath)
	}
	if tab.Title != wantTitle {
		tab.Title = wantTitle
	}

	data.requestMissingExpandedDirs(app)
	data.watchTick(app)

	innerW := app.fileManagerInnerWidth(c)
	narrow := innerW < fileManagerNarrowWidth
	// 窄屏临时覆盖只在窄屏下生效；恢复宽屏后继续使用工作区的显隐偏好。
	navVisible := data.NavOpen
	if narrow && data.navOverride != nil {
		navVisible = *data.navOverride
	}

	ui.Column(c).Fill().Children(func() {
		app.renderFileManagerHeader(c, tk, tab, data, narrow, navVisible)

		body := ui.Row(c).FillWidth().Grow(1).Basis(0).MinHeight(0).AlignItems(ui.Stretch)
		body.Children(func() {
			if navVisible {
				navW := clampFileManagerNavWidth(data.NavWidth, innerW)
				navCol := ui.Column(c).Width(navW).Shrink(0).FillHeight().
					BorderWidth(0, 1, 0, 0).BorderColor(tk.BorderSecondary)
				navCol.Children(func() {
					app.renderFileTreePane(c, tk, data, narrow)
				})

				// 目录与预览之间的拖拽把手：贴住分隔线，不额外占列。
				handle := ui.Box(c).Width(3).FillHeight().Shrink(0).
					Cursor(ui.CursorResizeEW).Role(ui.RoleSplitter).Label("Resize directory")
				if dx, _, held := handle.Dragged(); held {
					data.NavWidth = clampFileManagerNavWidth(navW+dx, innerW)
					if dx != 0 {
						app.saveFileManagerNavPref(data.Root, true, data.NavWidth)
					}
				}
				if handle.DoubleClicked() {
					data.NavWidth = fileManagerDefaultNav
				}
			}
			app.renderFileManagerPreview(c, tk, data, innerW)
		})
	})
}

func (app *ChatApp) fileManagerInnerWidth(c *ui.Context) float32 {
	w := app.sidePaneWidth(c)
	// sidePane 顶层容器与标签条之间没有额外内边距，innerW 即面板宽。
	if w <= 0 {
		winW, _ := c.Size()
		return max(winW*0.45, fileManagerDefaultSide)
	}
	return w
}

func clampFileManagerNavWidth(w, innerW float32) float32 {
	hi := innerW * 0.6
	if hi < fileManagerMinNavWidth {
		hi = innerW
	}
	return min(max(w, fileManagerMinNavWidth), max(hi, fileManagerMinNavWidth))
}

// fileManagerBreadcrumbSegments 计算面包屑段（label, absPath, isDir, isLast）。
type fileManagerBreadcrumb struct {
	label  string
	path   string
	isDir  bool
	isRoot bool
}

func buildFileManagerBreadcrumbs(root, filePath string) []fileManagerBreadcrumb {
	rootName := sidePaneTabTitle(root)
	out := []fileManagerBreadcrumb{{label: rootName, path: root, isDir: true, isRoot: true}}
	if filePath == "" || !strings.HasPrefix(filePath, root) {
		return out
	}
	rel, err := filepath.Rel(root, filePath)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return out
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	cur := root
	for i, p := range parts {
		cur = filepath.Join(cur, p)
		out = append(out, fileManagerBreadcrumb{label: p, path: cur, isDir: i < len(parts)-1})
	}
	return out
}

func (app *ChatApp) renderFileManagerHeader(c *ui.Context, tk *theme.Tokens, tab *SidePaneTab, data *FileManagerTabData, narrow, navVisible bool) {
	ui.Row(c).FillWidth().Height(fileManagerHeaderHeight).Shrink(0).
		Padding(0, 10, 0, 8).AlignItems(ui.Center).Gap(6).
		BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
		// 目录开关：点击在显隐之间切换，并持久化到工作区偏好。
		toggleProps := iconButtonProps{
			Label: locales.FileManagerToggleTree(), Tip: locales.FileManagerToggleTree(),
			Size: iconBtnSmall, Active: navVisible,
		}
		toggleBtn := iconButton(c, lucide.Folders(), toggleProps).Shrink(0)
		if toggleBtn.Clicked() {
			next := !navVisible
			data.NavOpen = next
			if narrow {
				v := next
				data.navOverride = &v
			} else {
				data.navOverride = nil
			}
			app.saveFileManagerNavPref(data.Root, next, data.NavWidth)
		}
		// 目录开关右侧短竖分割线（12px 高）。
		ui.Box(c).Width(1).Height(12).Shrink(0).Background(tk.BorderSecondary).Margin(0, 2)

		// 面包屑：只有中间区可以收缩/横向滚动。
		filePath := ""
		if data.Preview != nil {
			filePath = data.Preview.Path
		}
		crumbs := buildFileManagerBreadcrumbs(data.Root, filePath)
		scrollState := app.fileManagerBreadcrumbScroll(tab.ID)
		// 切换文件时把面包屑滚到最右，保证当前文件名可见。
		if data.lastBreadcrumbPath != filePath {
			data.lastBreadcrumbPath = filePath
			scrollState.X = math.MaxFloat32
		}
		ui.ScrollHorizontal(c).Grow(1).Basis(0).MinWidth(0).Height(36).
			TrackScroll(scrollState).ScrollbarAxes(false, false).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Height(36).Gap(2).Children(func() {
				for i, seg := range crumbs {
					s := seg
					isLast := i == len(crumbs)-1
					chip := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
						Variant: action.Text, Size: theme.Small,
					}).Gap(4).Label(s.label).Tooltip(s.path)
					chip.Children(func() {
						if isLast && !s.isDir {
							renderFileTypeIcon(c, s.path, fileIconSizeTab)
						} else {
							display.Icon(c, lucide.Folder(), display.IconProps{Size: 13}).
								TextColor(tk.TextTertiary).Shrink(0)
						}
						fg := tk.TextTertiary
						if isLast {
							fg = tk.Text
						}
						display.Text(c, s.label, display.TextProps{
							FontSize: FontSmall, Strong: isLast, Rows: 1,
						}).TextColor(fg).Shrink(0)
					})
					if chip.Clicked() {
						if s.isRoot {
							// 点面包屑根节点：在目录栏中定位根并确保展开。
							data.tree.expanded[data.Root] = true
							if narrow {
								v := true
								data.navOverride = &v
							}
						} else if s.isDir {
							data.revealDirectory(app, s.path)
						}
					}
					if !isLast {
						display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: 12}).
							TextColor(tk.TextQuaternary).Shrink(0)
					}
				}
			})
		})

		// 右侧「打开」下拉：外部打开、定位、另存、复制路径、视图选项统一入口。
		app.renderFileManagerOpenMenu(c, tk, data)
	})
}

func (app *ChatApp) fileManagerBreadcrumbScroll(tabID string) *ui.ScrollState {
	if app.sidePaneScrolls == nil {
		app.sidePaneScrolls = make(map[string]*ui.ScrollState)
	}
	key := app.sidePaneOwnerKey + "|fm-breadcrumb:" + tabID
	st := app.sidePaneScrolls[key]
	if st == nil {
		st = &ui.ScrollState{}
		app.sidePaneScrolls[key] = st
	}
	return st
}

func (data *FileManagerTabData) revealDirectory(app *ChatApp, target string) {
	rel, err := filepath.Rel(data.Root, target)
	if err != nil {
		return
	}
	dirs := append(fileTreeRevealDirs(data.Root, filepath.ToSlash(rel)), target)
	for _, d := range dirs {
		data.tree.expanded[d] = true
	}
	// 让目录可见：确保目录栏打开。
	data.NavOpen = true
	v := true
	data.navOverride = &v
	data.requestLoadDirs(app, dirs)
}

func (app *ChatApp) renderFileManagerOpenMenu(c *ui.Context, tk *theme.Tokens, data *FileManagerTabData) {
	hasPath := data.Preview != nil && data.Preview.Path != ""
	menuBtn := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
		Variant: action.Filled, Size: theme.Small,
	}).Shrink(0).Gap(5).Label(locales.FileManagerOpen())
	menuBtn.Children(func() {
		display.Icon(c, lucide.FolderOpen(), display.IconProps{Size: 14}).TextColor(tk.TextSecondary).Shrink(0)
		display.Text(c, locales.FileManagerOpen(), display.TextProps{FontSize: FontSmall}).Shrink(0)
		display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: 12}).TextColor(tk.TextTertiary).Shrink(0)
	})

	menuBtn.PopoverMenuButton(func(m *ui.Menu) {
		if hasPath {
			p := data.Preview.Path
			if m.Item(locales.FileManagerOpenDefault()).Chosen() {
				openFileInDefaultApp(p)
			}
			if m.Item(locales.FileManagerRevealInFileManager()).Chosen() {
				openInFileManager(p)
			}
			if m.Item(locales.FileManagerSaveAs()).Chosen() {
				app.saveFileManagerCopy(data, p, c)
			}
			if m.Item(locales.FileManagerCopyPath()).Chosen() {
				c.WriteClipboard(p)
				app.StatusMessage = locales.FileManagerPathCopied()
			}

			hasViewGroup := false
			if isMarkdownPath(p) {
				m.Separator()
				hasViewGroup = true
				if m.Item(locales.FileManagerMarkdownPreview()).Radio(data.markdownPreviewActive()).Chosen() {
					f := false
					data.MarkdownSource = &f
				}
				if m.Item(locales.FileManagerMarkdownSource()).Radio(!data.markdownPreviewActive()).Chosen() {
					t := true
					data.MarkdownSource = &t
				}
			}
			if isSVGPath(p) {
				m.Separator()
				hasViewGroup = true
				preview := !data.Preview.SVGSource
				if m.Item(locales.SidePaneSVGPreviewLabel()).Radio(preview).Chosen() {
					data.Preview.SVGSource = false
				}
				if m.Item(locales.FileManagerMarkdownSource()).Radio(!preview).Chosen() {
					data.Preview.SVGSource = true
				}
			}
			if isHTMLPath(p) && app.htmlPreviewEnabled() {
				if !hasViewGroup {
					m.Separator()
				}
				preview := data.MarkdownSource == nil || !*data.MarkdownSource
				if m.Item(locales.FileManagerMarkdownPreview()).Radio(preview).Chosen() {
					f := false
					data.MarkdownSource = &f
				}
				if m.Item(locales.FileManagerMarkdownSource()).Radio(!preview).Chosen() {
					t := true
					data.MarkdownSource = &t
				}
			}
			if !data.PreviewBinary && data.Preview.Image == nil && !isSVGPath(p) {
				if !(isMarkdownPath(p) && data.markdownPreviewActive()) {
					m.Separator()
					if m.Item(locales.FileManagerWrapLines()).Checked(data.wrapLinesActive()).Chosen() {
						v := !data.wrapLinesActive()
						data.WrapLines = &v
					}
				}
			}
		}
	}, ui.PopoverMenuButtonOptions{
		At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd, Open: &data.OpenMenuOpen,
	})
}

// saveFileManagerCopy 弹出系统另存为对话框并把原文件复制到目标路径。
func (app *ChatApp) saveFileManagerCopy(data *FileManagerTabData, src string, c *ui.Context) {
	go func() {
		to, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Title:       locales.FileManagerSaveAs(),
			DefaultPath: filepath.Base(src),
		})
		if err != nil || to == "" {
			return
		}
		raw, err := os.ReadFile(src)
		if err == nil {
			err = os.WriteFile(to, raw, 0o644)
		}
		app.deliverFM(data, func() {
			if err != nil {
				app.StatusMessage = locales.FileManagerSaveFailed(err.Error())
			} else {
				app.StatusMessage = locales.FileManagerSavedAs(to)
			}
		})
	}()
	_ = c
}

// renderFileTreePane 渲染左侧目录栏（搜索框、根目录工具行、树列表）。
func (app *ChatApp) renderFileTreePane(c *ui.Context, tk *theme.Tokens, data *FileManagerTabData, narrow bool) {
	ui.Column(c).FillWidth().FillHeight().Children(func() {
		// 1. 搜索框（h=34，带放大镜与清除按钮）
		ui.Row(c).FillWidth().Shrink(0).Height(38).Padding(6, 8).AlignItems(ui.Center).Gap(6).
			BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
			display.Icon(c, lucide.Search(), display.IconProps{Size: 14}).TextColor(tk.TextTertiary).Shrink(0)
			in := ui.TextInput(c, &data.SearchQuery).Grow(1).Basis(0).MinWidth(0).Height(24).
				FontSize(FontSmall).TextColor(tk.Text).
				Placeholder(locales.FileManagerSearchPlaceholder()).PlaceholderColor(tk.TextPlaceholder)
			in.Label(locales.FileManagerSearchPlaceholder())
			if data.SearchQuery != data.lastSearchBuildQuery {
				data.lastSearchBuildQuery = data.SearchQuery
				if strings.TrimSpace(data.SearchQuery) != "" {
					data.refreshSearchIndex(app, false)
				}
			}
			if strings.TrimSpace(data.SearchQuery) != "" {
				if iconButton(c, lucide.X(), iconButtonProps{Size: iconBtnSmall, Tip: locales.FileManagerSearchEmpty()}).Clicked() {
					data.SearchQuery = ""
				}
			}
		})

		// 2. 根目录标题与工具行：名称 | ... 菜单 + Git 过滤 + 刷新
		ui.Row(c).FillWidth().Shrink(0).Height(32).Padding(0, 8, 0, 10).AlignItems(ui.Center).Gap(4).
			BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
			display.Text(c, data.WorkspaceName, display.TextProps{FontSize: FontSmall, Strong: true}).TextColor(tk.TextSecondary).
				Grow(1).Basis(0).MinWidth(0).SingleLine().Ellipsis("…").Tooltip(data.Root)

			moreBtn := iconButton(c, lucide.Ellipsis(), iconButtonProps{
				Size: iconBtnSmall, Tip: locales.FileManagerOpenWorkspaceRoot(),
				Label: locales.FileManagerOpen(),
			}).Shrink(0)
			moreBtn.PopoverMenuButton(func(m *ui.Menu) {
				if m.Item(locales.FileManagerOpenWorkspaceRoot()).Chosen() {
					openInFileManager(data.Root)
				}
				if m.Item(locales.FileManagerCopyWorkspacePath()).Chosen() {
					c.WriteClipboard(data.Root)
					app.StatusMessage = locales.FileManagerPathCopied()
				}
			}, ui.PopoverMenuButtonOptions{At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd, Open: &data.RootMenuOpen})

			if data.tree.git != nil && data.tree.git.IsRepo {
				filterBtn := iconButton(c, lucide.GitCommitVertical(), iconButtonProps{
					Size: iconBtnSmall, Tip: locales.FileManagerGitOnlyChanges(), Active: data.tree.onlyGit,
				}).Shrink(0)
				if filterBtn.Clicked() {
					data.tree.onlyGit = !data.tree.onlyGit
				}
			}
			refreshBtn := iconButton(c, lucide.RefreshCw(), iconButtonProps{
				Size: iconBtnSmall, Tip: locales.FileManagerRefresh(),
			}).Shrink(0)
			if refreshBtn.Clicked() {
				data.refreshTree(app)
			}
		})

		// 3. 列表区：搜索态显示搜索结果；非搜索态显示懒加载目录树。
		layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical, State: &data.TreeScroll}, func() {
			ui.Column(c).FillWidth().Padding(2, 0, 8, 0).Children(func() {
				if strings.TrimSpace(data.SearchQuery) != "" {
					hits := data.visibleSearchHits()
					if len(hits) == 0 {
						ui.Row(c).Padding(10, 12).Children(func() {
							display.Text(c, locales.FileManagerSearchEmpty(), display.TextProps{
								FontSize: FontSmall, Type: display.TextSecondary,
							})
						})
					}
					for _, h := range hits {
						app.renderFileTreeSearchRow(c, tk, data, h, narrow)
					}
					return
				}

				rows := flattenFileTreeRows(data.tree)
				for _, r := range rows {
					app.renderFileTreeRow(c, tk, data, r, narrow)
				}
				if data.gitLoading && len(rows) == 0 {
					// 初次加载中先展示轻量提示。
					ui.Row(c).Padding(8, 12).Children(func() {
						display.Icon(c, lucide.LoaderCircle(), display.IconProps{Size: 12, Spin: true}).TextColor(tk.TextTertiary)
					})
				}
			})
		}).FillWidth().Grow(1).Basis(0).MinHeight(0)
	})
}

func fileGitStatusColor(tk *theme.Tokens, s FileGitStatus) ui.Color {
	switch s {
	case FileGitModified:
		return tk.Warning
	case FileGitAdded, FileGitUntracked:
		return tk.Success
	case FileGitDeleted:
		return tk.Error
	case FileGitRenamed:
		return tk.Blue
	default:
		return tk.TextQuaternary
	}
}

func (app *ChatApp) renderFileTreeSearchRow(c *ui.Context, tk *theme.Tokens, data *FileManagerTabData, h fileTreeSearchEntry, narrow bool) {
	abs := filepath.Join(data.Root, filepath.FromSlash(h.Path))
	rel := h.Path
	dir := filepath.Dir(abs)
	selected := !h.IsDir && data.PreviewPath() == abs
	st, ignored := fileTreeStatusForRel(tk, data, rel, h.IsDir)

	row := ui.Row(c).FillWidth().Height(fileManagerRowHeight).Padding(0, 8).Gap(6).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).Radius(tk.BorderRadiusSM).
		Label(h.Path).Tooltip(abs)
	bg := tk.FillTertiary
	if selected {
		bg = tk.FillSecondary
	} else if !row.Hovered() {
		bg = ui.RGBA(0, 0, 0, 0)
	}
	row.Background(bg).Children(func() {
		if h.IsDir {
			display.Icon(c, lucide.Folder(), display.IconProps{Size: 14}).TextColor(tk.TextSecondary).Shrink(0)
		} else {
			renderFileTypeIcon(c, abs, fileIconSizeCard)
		}
		fg := tk.Text
		if ignored {
			fg = tk.TextQuaternary
		}
		name := filepath.Base(h.Path)
		display.Text(c, name, display.TextProps{FontSize: FontSmall, Rows: 1}).TextColor(fg).Shrink(0)
		display.Text(c, parentSlashOrDot(rel), display.TextProps{FontSize: FontCaption, Rows: 1}).TextColor(tk.TextTertiary).
			Grow(1).Basis(0).MinWidth(0).SingleLine().Ellipsis("…")
		if s := st; s != "" && !ignored {
			display.Text(c, string(s), display.TextProps{FontSize: FontCaption}).TextColor(fileGitStatusColor(tk, s)).Shrink(0)
		}
	})
	if row.Clicked() {
		data.openPreviewEntry(app, abs, h.IsDir, narrow)
	}
	row.ContextMenu(func(m *ui.Menu) {
		if !h.IsDir && m.Item(locales.FileManagerOpen()).Chosen() {
			data.openPreviewEntry(app, abs, false, narrow)
		}
		if m.Item(locales.FileManagerCopyPath()).Chosen() {
			c.WriteClipboard(abs)
			app.StatusMessage = locales.FileManagerPathCopied()
		}
		_ = dir
	})
}

func parentSlashOrDot(rel string) string {
	d := parentSlashPath(rel)
	if d == "" {
		return "."
	}
	return d
}

func fileTreeStatusForRel(tk *theme.Tokens, data *FileManagerTabData, rel string, isDir bool) (FileGitStatus, bool) {
	if data.tree.git == nil || !data.tree.git.IsRepo {
		return "", false
	}
	if isDir {
		if data.tree.git.IsIgnored(rel) {
			return FileGitIgnored, true
		}
		s, ok := data.tree.git.DirStatus(rel)
		return s, ok
	}
	s, ok := data.tree.git.FileStatus(rel)
	return s, ok
}

func (app *ChatApp) renderFileTreeRow(c *ui.Context, tk *theme.Tokens, data *FileManagerTabData, r fileTreeRow, narrow bool) {
	rel := r.RelPath
	isIgnored := false
	if data.tree.git != nil && data.tree.git.IsRepo && data.tree.git.IsIgnored(rel) {
		isIgnored = true
	}
	s, hasStatus := fileTreeStatusForRel(tk, data, rel, r.IsDir)
	if isIgnored {
		s, hasStatus = FileGitIgnored, true
	}
	expanded := r.isExpanded(data.tree)
	selected := !r.IsDir && data.PreviewPath() == r.Path
	isDeleted := r.IsDir == false && s == FileGitDeleted

	row := ui.Row(c).FillWidth().Height(fileManagerRowHeight).AlignItems(ui.Center).
		Cursor(ui.CursorPointer).Label(r.Label).Tooltip(r.Path)
	bg := ui.RGBA(0, 0, 0, 0)
	if selected {
		bg = tk.FillSecondary
	} else if row.Hovered() {
		bg = tk.FillTertiary
	}
	row.Background(bg)

	row.Children(func() {
		// 左侧缩进与层级引导线区域：0.5rem(8px) 起始，每级 0.75rem(12px)。
		indent := float32(6 + r.Depth*12)
		if indent > 0 {
			ui.Row(c).Width(indent).Shrink(0).Height(fileManagerRowHeight).Children(func() {
				for lv := 0; lv < r.Depth; lv++ {
					ui.Box(c).Width(12).FillHeight().Padding(0, 5, 0, 0).Children(func() {
						ui.Box(c).Width(1).FillHeight().Background(tk.BorderSecondary)
					})
				}
			})
		}

		// 目录 chevron（文件用占位保持图标对齐）
		chev := ui.Row(c).Size(16, fileManagerRowHeight).Shrink(0).AlignItems(ui.Center).Justify(ui.Center)
		chev.Children(func() {
			if r.IsDir {
				ic := lucide.ChevronRight()
				if expanded {
					ic = lucide.ChevronDown()
				}
				display.Icon(c, ic, display.IconProps{Size: 12}).TextColor(tk.TextTertiary)
			}
		})

		if r.IsDir {
			folderIcon := lucide.Folder()
			if expanded {
				folderIcon = lucide.FolderOpen()
			}
			display.Icon(c, folderIcon, display.IconProps{Size: 15}).TextColor(tk.TextSecondary).Margin(0, 5, 0, 0).Shrink(0)
		} else {
			renderFileTypeIcon(c, r.Path, fileIconSizeCard)
		}

		fg := tk.Text
		if isIgnored {
			fg = tk.TextQuaternary
		}
		labelColor := fg
		display.Text(c, r.Label, display.TextProps{FontSize: FontSmall, Rows: 1}).TextColor(labelColor).
			Grow(1).Basis(0).MinWidth(0).SingleLine().Ellipsis("…")

		if hasStatus {
			if r.IsDir {
				// 目录聚合用 ● 圆点提示后代有变更。
				if s != FileGitIgnored {
					display.Text(c, "●", display.TextProps{FontSize: FontCaption}).TextColor(fileGitStatusColor(tk, s)).Shrink(0).Margin(0, 4)
				}
			} else if s != FileGitIgnored {
				display.Text(c, string(s), display.TextProps{FontSize: FontCaption}).TextColor(fileGitStatusColor(tk, s)).Shrink(0).Margin(0, 8, 0, 4)
			}
		} else {
			ui.Box(c).Width(8).Shrink(0)
		}
	})

	if row.Clicked() {
		if isDeleted {
			return
		}
		data.openPreviewEntry(app, r.Path, r.IsDir, narrow)
	}
	row.ContextMenu(func(m *ui.Menu) {
		if !r.IsDir {
			if m.Item(locales.FileManagerOpen()).Chosen() {
				data.openPreviewEntry(app, r.Path, false, narrow)
			}
		}
		if m.Item(locales.FileManagerCopyPath()).Chosen() {
			c.WriteClipboard(r.Path)
			app.StatusMessage = locales.FileManagerPathCopied()
		}
		if m.Item(locales.FileManagerRevealInFileManager()).Chosen() {
			openInFileManager(r.Path)
		}
	})
}

// renderFileManagerPreview 渲染右侧预览区（未选文件引导、图片/SVG/HTML、Markdown、源码、二进制提示）。
func (app *ChatApp) renderFileManagerPreview(c *ui.Context, tk *theme.Tokens, data *FileManagerTabData, innerW float32) {
	// 包裹在 Grow(1) 容器里，并临时切换 paneRenderWidth 使 Markdown 按预览区实际宽度排版。
	col := ui.Column(c).Grow(1).Basis(0).MinWidth(0).FillHeight()
	col.Children(func() {
		// 若窄屏临时收起目录，提供一条细横条方便切回目录；通常通过顶栏目录开关切换即可。
		if data.PreviewErr != "" {
			app.renderFileTabNotice(c, "", locales.FileManagerFileReadFailed(data.PreviewErr))
			return
		}
		if data.PreviewBinary {
			app.renderFileTabNotice(c, data.Preview.Path, locales.FileManagerBinaryNotice())
			return
		}
		p := data.Preview
		if p == nil || p.Path == "" {
			// 引导空态：居中大图标 + 提示；若目录已选中但未加载完，稍后自动显示。
			ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(12).Padding(24).Children(func() {
				display.Icon(c, lucide.FolderOpen(), display.IconProps{Size: 32}).TextColor(tk.TextQuaternary)
				display.Text(c, locales.FileManagerEmptyPreview(), display.TextProps{FontSize: FontBody, Type: display.TextSecondary}).AlignSelf(ui.Center)
			})
			return
		}
		if p.Image != nil || p.ImageError != "" {
			app.renderImageFileView(c, p)
			return
		}
		app.renderFileManagerTextBody(c, tk, data, p, innerW)
	})
}

func (app *ChatApp) renderFileManagerTextBody(c *ui.Context, tk *theme.Tokens, data *FileManagerTabData, p *FileTabData, innerW float32) {
	// SVG 预览：纯 Go 矢量图或 WebView。
	if isSVGPath(p.Path) && !p.SVGSource {
		if p.SVGError != "" {
			ui.Row(c).Padding(6, 16).BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
				display.Text(c, locales.SidePaneSVGParseFailed()+p.SVGError, display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
				})
			})
		} else if app.svgWebViewEnabled() {
			app.renderSVGWebViewPreview(c, p)
			return
		} else if p.SVG != nil {
			app.renderSVGPreview(c, p)
			return
		}
	}
	// HTML 预览：WebView 可用时渲染页面（页面自滚动）。
	if isHTMLPath(p.Path) && app.htmlPreviewEnabled() {
		previewHTML := data.MarkdownSource == nil || !*data.MarkdownSource
		p.HTMLPreview = previewHTML
		if previewHTML {
			app.renderHTMLPreviewBodyOnly(c, data, p, tk)
			return
		}
	}
	if data.PreviewTrunc {
		ui.Row(c).FillWidth().Shrink(0).Padding(5, 16).BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).
			Children(func() {
				display.Text(c, locales.FileManagerTruncatedNotice(p.LineCount), display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
			})
	}
	if data.markdownPreviewActive() {
		previewW := innerW - 32
		if data.NavOpen && innerW >= fileManagerNarrowWidth {
			previewW -= clampFileManagerNavWidth(data.NavWidth, innerW)
		}
		previewW = max(previewW, 120)
		app.sidePaneBody(c, func() {
			app.withPaneRenderWidth(previewW, func() {
				app.renderMarkdownInPane(c, p.Content, true, previewW)
			})
		})
		return
	}
	app.renderLineNumberedSource(c, data, p, data.wrapLinesActive())
}

// renderHTMLPreviewBodyOnly 复用 HTML WebView 加载逻辑但不重复画顶栏（本容器已有面包屑顶栏）。
func (app *ChatApp) renderHTMLPreviewBodyOnly(c *ui.Context, data *FileManagerTabData, p *FileTabData, tk *theme.Tokens) {
	if data.PreviewErr != "" {
		ui.Row(c).Padding(6, 16).BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
			display.Text(c, locales.SidePaneHTMLPreviewFailed()+data.PreviewErr, display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
			})
		})
	}
	if p.HTMLWebView == nil {
		baseURL := "file://" + filepath.Dir(p.Path) + "/"
		view, err := app.newWebView(webViewArtifact, baseURL, false)
		if err != nil {
			data.PreviewErr = err.Error()
			t := true
			data.MarkdownSource = &t
			app.renderLineNumberedSource(c, data, p, data.wrapLinesActive())
			return
		}
		p.HTMLWebView = view
		view.Page().OnDidFailLoad(func(loadErr *mygo.LoadError) {
			data.PreviewErr = loadErr.Error()
			if app.WebViewWindow != nil {
				app.WebViewWindow.Invalidate()
			}
		})
		view.Page().LoadHTML(injectHTMLCSP(injectHTMLTheme(p.Content, tk), artifactCSP), baseURL)
	}
	ui.Column(c).Grow(1).MinWidth(0).Children(func() {
		ui.WebView(c, p.HTMLWebView).Fill().Radius(tk.BorderRadiusSM)
	})
}

// renderLineNumberedSource 渲染带行号槽的源码：代码不折行时支持横向滚动，开启 Wrap 时整行折行。
func (app *ChatApp) renderLineNumberedSource(c *ui.Context, data *FileManagerTabData, p *FileTabData, wrap bool) {
	lines := strings.Split(p.Content, "\n")
	if len(lines) > 1 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		lines = []string{""}
	}
	lineCount := len(lines)
	digits := len(strconv.Itoa(max(lineCount, 1)))
	gutterW := float32(22 + digits*8)

	fontSize := app.codeFontSize()
	lineH := float32(20)
	if fontSize*1.5 > lineH {
		lineH = fontSize * 1.5
	}
	lang := detectCodeLanguage(p.Path)
	highlight := lang != ""
	if isMarkdownPath(p.Path) || lang == "markdown" || lang == "plaintext" {
		highlight = false
	}

	hiStart, hiEnd := data.HighlightStart, data.HighlightEnd
	if hiStart <= 0 {
		hiStart, hiEnd = -1, -1
	}

	if data.pendingScrollLine > 0 {
		targetLine := data.pendingScrollLine
		data.pendingScrollLine = 0
		data.HighlightApplied = true
		// 按目标行高估算滚动偏移，并预留 4 行上方上下文。
		data.PreviewScroll.Y = max(float32(0), float32(targetLine-4)*lineH)
	}

	highlightBg := ui.RGBA(80, 140, 250, 34)
	tk := themeutil.Of(c)

	vs := ui.Scroll(c).FillWidth().Grow(1).Basis(0).MinHeight(0).TrackScroll(&data.PreviewScroll)
	vs.Children(func() {
		if wrap {
			ui.Column(c).FillWidth().Padding(6, 0, 12, 0).Children(func() {
				for i, line := range lines {
					ln := i + 1
					hl := hiStart > 0 && ln >= hiStart && ln <= hiEnd
					r := ui.Row(c).FillWidth().AlignItems(ui.Start)
					if hl {
						r.Background(highlightBg)
					}
					r.Children(func() {
						g := ui.Row(c).Width(gutterW).Shrink(0).Height(lineH).Padding(0, 8, 0, 0).Justify(ui.End)
						g.Children(func() {
							display.Text(c, strconv.Itoa(ln), display.TextProps{FontSize: fontSize, Code: true}).TextColor(tk.TextQuaternary)
						})
						app.renderHighlightedLine(c, data, line, fontSize, lineH, lang, highlight)
					})
				}
			})
			return
		}
		hs := ui.ScrollHorizontal(c).FillWidth().ScrollbarAxes(false, true)
		hs.Children(func() {
			ui.Row(c).AlignItems(ui.Start).Padding(6, 0, 16, 12).Children(func() {
				ui.Column(c).Width(gutterW).Shrink(0).Children(func() {
					for i := range lines {
						ln := i + 1
						hl := hiStart > 0 && ln >= hiStart && ln <= hiEnd
						g := ui.Row(c).FillWidth().Height(lineH).Padding(0, 8, 0, 0).Justify(ui.End).AlignItems(ui.Start)
						if hl {
							g.Background(highlightBg)
						}
						g.Children(func() {
							display.Text(c, strconv.Itoa(ln), display.TextProps{FontSize: fontSize, Code: true}).TextColor(tk.TextQuaternary)
						})
					}
				})
				ui.Column(c).Children(func() {
					for i, line := range lines {
						ln := i + 1
						hl := hiStart > 0 && ln >= hiStart && ln <= hiEnd
						row := ui.Box(c).Height(lineH).AlignSelf(ui.Stretch)
						if hl {
							row.Background(highlightBg)
						}
						row.Children(func() {
							app.renderHighlightedLine(c, data, line, fontSize, lineH, lang, highlight)
						})
					}
				})
			})
		})
	})
}

func (app *ChatApp) renderHighlightedLine(c *ui.Context, data *FileManagerTabData, line string, fontSize, lineH float32, lang string, highlight bool) {
	tk := themeutil.Of(c)
	lh := lineH / max(fontSize, 1)
	var rich ui.Element
	if highlight {
		spans := normalizeLineSpans(app.highlightCode(tk, lang, line), fontSize)
		if len(spans) == 0 {
			spans = []ui.Span{{Text: " ", Font: "monospace", Size: fontSize, Color: tk.Text}}
		}
		rich = ui.RichText(c, spans...)
	} else {
		content := line
		if content == "" {
			content = " "
		}
		rich = ui.RichText(c, ui.Span{Text: content, Font: "monospace", Size: fontSize, Color: tk.Text})
	}
	rich.Font("monospace").FontSize(fontSize).LineHeight(lh).Height(lineH)
	if !data.wrapLinesActive() {
		rich.NoWrap()
	}
}

func normalizeLineSpans(spans []ui.Span, size float32) []ui.Span {
	out := make([]ui.Span, 0, len(spans))
	for _, s := range spans {
		s.Font = "monospace"
		s.Size = size
		out = append(out, s)
	}
	return out
}
