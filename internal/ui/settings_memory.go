package ui

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/importer/zcode"
	"liyp.cc/cofellow/internal/memory/store"
	"liyp.cc/cofellow/locales"
)

// 本文件实现「设置 → 记忆」：
//   - 顶部的记忆总开关是真实开关：点击即写盘并热应用运行时，不做假控件；
//   - 开启时浏览本机按项目保存的记忆，目录扫描结果缓存在 MemoryManagerState，
//     由「刷新」显式重扫，避免每帧读盘；
//   - 浏览是只读的：只提供打开文件与定位目录，不提供删除/编辑（与原版边界一致）。

// MemoryManagerState 记忆设置页的临时浏览状态，不写配置。
type MemoryManagerState struct {
	Loaded            bool              // 目录快照是否已加载
	Catalog           []memoryWorkspace // 按项目聚合的记忆文件快照
	SelectedWorkspace string            // 当前选中的项目哈希
	Query             string            // 文件名/标题/描述搜索词
	PickerOpen        bool              // 项目选择弹层是否展开
	PickerQuery       string            // 项目选择弹层的搜索词
	LoadError         string            // 目录扫描失败
	Notice            string            // 开关持久化失败等操作反馈
}

// memoryWorkspace 一个项目记忆目录的快照。
type memoryWorkspace struct {
	Hash      string                 // ~/.cofellow/memories/projects/<hash>
	Label     string                 // 项目名；无法映射时为短哈希
	Path      string                 // 项目路径（未匹配项目清单时为空）
	MemoryDir string                 // .../<hash>/memory
	UpdatedAt time.Time              // 该目录内最新的文件时间
	Files     []store.MemoryFileInfo // 已按更新时间倒序
}

// selectedWorkspace 返回当前选中的项目；选中项失效时返回 nil。
func (st *MemoryManagerState) selectedWorkspace() *memoryWorkspace {
	for i := range st.Catalog {
		if st.Catalog[i].Hash == st.SelectedWorkspace {
			return &st.Catalog[i]
		}
	}
	return nil
}

// renderSettingsMemory 「设置 → 记忆」整页。
func (app *ChatApp) renderSettingsMemory(c *ui.Context, tk *theme.Tokens) {
	st := &app.SettingsDraft.MemoryManager
	// 关闭时不扫描目录（与原版一致）；开启后由 SetMemoryEnabled 把 Loaded 置 false 触发重扫。
	if app.MemoryEnabled && !st.Loaded {
		app.reloadMemoryCatalog(st)
	}

	app.settingsScrollBody(c, func() {
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			settingsPageIntro(c, locales.SettingsMemory(), locales.SettingsMemoryIntro())
			settingsPanel(c, tk, func() {
				settingsCardRow(c, locales.SettingsMemoryWorkspaceMemory(), locales.SettingsMemoryWorkspaceMemoryDescription(), func() {
					settingsToggle(c, tk, app.MemoryEnabled, locales.SettingsMemoryToggle(), func() {
						app.SetMemoryEnabled(!app.MemoryEnabled)
					})
				})
			})
		})

		if st.Notice != "" {
			feedback.Alert(c, locales.SettingsMemorySaveFailed(), feedback.AlertProps{
				Type:        feedback.Error,
				Variant:     feedback.Soft,
				Description: st.Notice,
				Selectable:  true,
			})
		}

		if !app.MemoryEnabled {
			display.Text(c,
				locales.SettingsMemoryDisabledNotice(),
				display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
		} else {
			app.renderMemoryViewer(c, tk, st)
		}

		settingsDivider(c, tk)

		settingsGroup(c, locales.SettingsMemoryStorageGroup(), locales.SettingsMemoryStorageGroupDescription(), func() {
			app.settingsInfoRow(c, tk, locales.SettingsMemoryRootDir(), config.MemoriesDir())

			openBtn := action.Button(c, locales.ShellOpenInFileManager(), action.ButtonProps{Size: theme.Middle}).
				AlignSelf(ui.Start)
			if openBtn.Clicked() {
				openInFileManager(config.MemoriesDir())
			}
		})
	})
}

// renderMemoryViewer 记忆浏览区：项目选择 + 搜索 + 刷新 + 文件列表。
func (app *ChatApp) renderMemoryViewer(c *ui.Context, tk *theme.Tokens, st *MemoryManagerState) {
	if st.LoadError != "" {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
			feedback.Alert(c, locales.SettingsMemoryReadDirFailed(), feedback.AlertProps{
				Type:        feedback.Error,
				Variant:     feedback.Soft,
				Description: st.LoadError,
				Selectable:  true,
			}).Grow(1)
			if action.Button(c, locales.CommonRetry(), action.ButtonProps{Variant: action.Text, Size: theme.Small}).Clicked() {
				app.reloadMemoryCatalog(st)
			}
		})
		return
	}

	settingsSectionHeading(c, locales.SettingsMemorySavedWorkspaces(), locales.SettingsMemorySavedWorkspacesDescription(), func() {
		if len(st.Catalog) == 0 {
			ui.Column(c).FillWidth().Radius(tk.BorderRadiusLG).
				Border(1, tk.BorderSecondary).Children(func() {
				display.Empty(c, display.EmptyProps{
					Icon:  lucide.Brain(),
					Title: locales.SettingsMemoryNoSavedWorkspaces(),
				})
			})
			return
		}

		ws := st.selectedWorkspace()
		if ws == nil {
			return
		}

		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
			app.renderMemoryWorkspacePicker(c, tk, st, ws)
			display.Text(c, locales.SettingsMemoryFileCount(len(ws.Files)), display.TextProps{
				Type: display.TextSecondary, FontSize: FontSmall,
			})
			ui.Spacer(c)
			ui.Column(c).Width(260).Children(func() {
				field.Input(c, &st.Query, field.InputProps{
					Variant:     field.InputFilled,
					Size:        formFieldSize,
					Placeholder: locales.SettingsMemorySearchFiles(),
					Prefix:      lucide.Search(),
				}).Label(locales.SettingsMemorySearchFiles())
			})
			if action.Button(c, locales.CommonRefresh(), action.ButtonProps{Size: theme.Small}).Clicked() {
				app.reloadMemoryCatalog(st)
			}
		})

		visible := filterMemoryFiles(ws.Files, st.Query)
		if len(visible) == 0 {
			ui.Column(c).FillWidth().Radius(10).
				Border(1, tk.BorderSecondary).Children(func() {
				display.Empty(c, display.EmptyProps{
					Icon:  lucide.FileSearch(),
					Title: locales.SettingsMemoryNoMatchingFiles(),
				})
			})
			return
		}

		now := time.Now()
		ui.Column(c).FillWidth().Radius(tk.BorderRadiusLG).Clip().Border(1, tk.BorderSecondary).
			Background(tk.BgElevated).Children(func() {
			ui.Row(c).FillWidth().Height(34).Padding(0, 12).AlignItems(ui.Center).Gap(10).Children(func() {
				display.Text(c, locales.SettingsMemoryColumnFile(), display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Strong: true,
				})
				ui.Spacer(c)
				projectColumnLabel(c, locales.SettingsMemoryColumnType(), 52)
				projectColumnLabel(c, locales.SettingsMemoryColumnUpdatedAt(), 110)
				ui.Box(c).Width(96)
			})

			for i := range visible {
				if i > 0 {
					layout.Divider(c, layout.DividerProps{})
				}
				app.renderMemoryFileRow(c, tk, visible[i], now)
			}
		})
	})
}

// memoryWorkspacePickerWidth 选择器触发器与弹层的尺寸。
//
// 触发器固定 220 宽（与原表单一致）；弹层可以更宽，因为项目名带长路径式
// 前缀时 220 不够读，但绝不能无限宽——曾经用 field.Select 时弹层宽度由
// 最长选项撑开，加上选项很多，直接把下面的「存储位置」整块盖住。
//
// 高度用 DIP 而不是「行数」：选项是两行文字（名称 + 路径），行高由字体
// 决定，按行数换算出来的上限会随字号漂移。
const (
	memoryWorkspacePickerWidth    float32 = 220
	memoryWorkspacePopupWidth     float32 = 320
	memoryWorkspacePopupMaxHeight float32 = 260
)

// renderMemoryWorkspacePicker 记忆项目选择器：触发器 + 可搜索、可滚动的弹层。
//
// 为什么不用 field.Select：它的弹层只设了 MaxHeight 而没有滚动容器，
// 选项一多就整片溢出面板（36 个项目时有 21 个落到窗口外，2026-11-26 报障）。
// 这里用 ui.PopoverBase 自建一层，显式给宽度上限、限高与 layout.ScrollArea，
// 再加一个只在弹层里出现的搜索框——项目多到需要滚的时候，滚动本身就不够用了。
func (app *ChatApp) renderMemoryWorkspacePicker(c *ui.Context, tk *theme.Tokens, st *MemoryManagerState, ws *memoryWorkspace) {
	trigger := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
		Variant: action.Filled, Size: theme.Middle,
	}).Width(memoryWorkspacePickerWidth).Label(locales.SettingsMemoryPickWorkspace())
	if st.PickerOpen {
		trigger.Background(tk.FillSecondary)
	}

	trigger.Children(func() {
		display.Icon(c, lucide.Folder(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextSecondary).Shrink(0)
		display.Text(c, ws.Label, display.TextProps{FontSize: FontBody, Rows: 1}).
			Grow(1).Basis(0).MinWidth(0)
		chevron := display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: 14}).
			TextColor(tk.TextSecondary).Shrink(0)
		if st.PickerOpen {
			chevron.Rotate(180)
		}
	})
	if trigger.Clicked() {
		st.PickerOpen = !st.PickerOpen
		if !st.PickerOpen {
			st.PickerQuery = ""
		}
	}

	ui.PopoverBase(c, trigger, &st.PickerOpen, func(panel ui.Element) {
		panel.AttachTo(trigger, ui.AnchorBottomStart, ui.AnchorTopStart).
			Margin(6, 0, 0, 0).AttachedOrigin()
		styleSettingsPopover(panel, tk, settingsPopoverStyle{
			Width: memoryWorkspacePopupWidth,
			Gap:   4,
		})

		panel.Children(func() {
			// 搜索框始终显示：按需出现会让弹层高度跳变，也让「找不到某项」更难发现。
			field.Input(c, &st.PickerQuery, field.InputProps{
				Variant:     field.InputFilled,
				Size:        theme.Small,
				Placeholder: locales.SettingsMemorySearchProjects(),
				Prefix:      lucide.Search(),
			}).Label(locales.SettingsMemorySearchMemoryProjects())

			matched := filterMemoryWorkspaces(st.Catalog, st.PickerQuery)
			if len(matched) == 0 {
				ui.Box(c).FillWidth().Padding(16, 8).Children(func() {
					display.Text(c, locales.SettingsMemoryNoMatchingProjects(), display.TextProps{
						Type: display.TextSecondary, FontSize: FontSmall,
					})
				})
				return
			}

			layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical}, func() {
				ui.Column(c).FillWidth().Gap(1).Children(func() {
					for _, item := range matched {
						app.renderMemoryWorkspaceOption(c, tk, st, item)
					}
				})
			}).FillWidth().MaxHeight(memoryWorkspacePopupMaxHeight)
		})
	})
}

// memoryWorkspacePopupRowHeight 弹层里单行项目的目标高度。
const memoryWorkspacePopupRowHeight float32 = 34

// renderMemoryWorkspaceOption 弹层里的一个项目选项。
func (app *ChatApp) renderMemoryWorkspaceOption(c *ui.Context, tk *theme.Tokens, st *MemoryManagerState, item memoryWorkspace) {
	chosen := item.Hash == st.SelectedWorkspace
	row := ui.ButtonBase(c).FillWidth().MinHeight(memoryWorkspacePopupRowHeight).Padding(6, 8).
		Radius(tk.BorderRadiusSM).AlignItems(ui.Center).Gap(8).
		Cursor(ui.CursorPointer).Label(locales.SettingsMemoryWorkspaceItemLabel(item.Label))
	switch {
	case row.Hovered():
		row.Background(tk.FillSecondary)
	case chosen:
		row.Background(tk.FillTertiary)
	}
	row.Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(1).Children(func() {
			display.Text(c, item.Label, display.TextProps{FontSize: FontSmall, Rows: 1})
			// 第二行给「项目路径或条目数」：用户靠它区分同名的不同工作区。
			display.Text(c, memoryWorkspaceOptionDetail(item), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
			})
		})
		if chosen {
			display.Icon(c, lucide.Check(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.Primary).Shrink(0)
		}
	})
	if row.Clicked() {
		st.SelectedWorkspace = item.Hash
		st.PickerOpen = false
		st.PickerQuery = ""
	}
}

// memoryWorkspaceOptionDetail 选项第二行：优先显示路径，没有路径时显示条目数。
func memoryWorkspaceOptionDetail(item memoryWorkspace) string {
	if item.Path != "" && item.Path != "." {
		return item.Path
	}
	return locales.SettingsMemoryFileCount(len(item.Files))
}

// filterMemoryWorkspaces 按名称与路径过滤项目，保持原有顺序（更新时间倒序）。
func filterMemoryWorkspaces(catalog []memoryWorkspace, query string) []memoryWorkspace {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return catalog
	}
	out := make([]memoryWorkspace, 0, len(catalog))
	for _, item := range catalog {
		if strings.Contains(strings.ToLower(item.Label), q) ||
			strings.Contains(strings.ToLower(item.Path), q) {
			out = append(out, item)
		}
	}
	return out
}

// renderMemoryFileRow 单条记忆：文件名/描述、类型、更新时间、打开与定位目录。
func (app *ChatApp) renderMemoryFileRow(c *ui.Context, tk *theme.Tokens, file store.MemoryFileInfo, now time.Time) {
	row := ui.Row(c).FillWidth().MinHeight(48).Padding(0, 12).AlignItems(ui.Center).Gap(10)
	if row.Hovered() {
		row.Background(tk.FillTertiary)
	}

	row.Children(func() {
		display.Icon(c, lucide.FileText(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextSecondary)
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(1).Children(func() {
			display.Text(c, file.Filename, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
			desc := file.Description
			if desc == "" {
				desc = file.Name
			}
			display.Text(c, desc, display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
			})
		})

		ui.Row(c).Width(52).Justify(ui.End).Children(func() {
			display.Tag(c, memoryTypeLabel(file.Type), display.TagProps{Size: theme.Small, Color: display.TagGray})
		})
		projectColumnValue(c, formatMemoryUpdatedAt(file.UpdatedAt, now), 110)

		ui.Row(c).Width(96).Justify(ui.End).Gap(2).Children(func() {
			if action.Button(c, locales.CommonOpen(), action.ButtonProps{Variant: action.Text, Size: theme.Small}).
				Label(locales.SettingsMemoryOpenFileLabel(file.Filename)).Clicked() {
				openFileInDefaultApp(file.Path)
			}
			if action.Button(c, locales.SettingsMemoryDir(), action.ButtonProps{Variant: action.Text, Size: theme.Small}).
				Label(locales.SettingsMemoryRevealFileLabel(file.Filename)).Clicked() {
				openInFileManager(file.Path)
			}
		})
	})
}

// reloadMemoryCatalog 重新扫描记忆目录并保持选中项有效。
// 优先选中当前工作区；它没有记忆时选中最近更新的项目。
func (app *ChatApp) reloadMemoryCatalog(st *MemoryManagerState) {
	st.Loaded = true

	catalog, err := app.scanMemoryCatalog()
	if err != nil {
		st.Catalog = nil
		st.SelectedWorkspace = ""
		st.LoadError = locales.SettingsMemoryScanFailed(err.Error())
		return
	}
	st.LoadError = ""
	st.Catalog = catalog

	if len(catalog) == 0 {
		st.SelectedWorkspace = ""
		return
	}
	if _, ok := memoryCatalogItem(catalog, st.SelectedWorkspace); ok {
		return
	}

	// 记忆库按项目主目录哈希；worktree 会话要回溯到源仓库，
	// 否则设置页会对每个 worktree 列出一份空白记忆。
	currentHash := store.ComputeProjectHash(app.resolveCurrentProjectRoot())
	if _, ok := memoryCatalogItem(catalog, currentHash); ok {
		st.SelectedWorkspace = currentHash
		return
	}
	st.SelectedWorkspace = catalog[0].Hash
}

// scanMemoryCatalog 扫描 ~/.cofellow/memories/projects，把目录哈希映射回项目名。
// 没有记忆文件的项目不进入列表（与原版一致）。
func (app *ChatApp) scanMemoryCatalog() ([]memoryWorkspace, error) {
	root := filepath.Join(config.MemoriesDir(), "projects")
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	resolver := app.newMemoryWorkspaceResolver()

	out := make([]memoryWorkspace, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		hash := entry.Name()
		memoryDir := filepath.Join(root, hash, "memory")
		info, err := os.Stat(memoryDir)
		if err != nil || !info.IsDir() {
			continue
		}

		memStore, err := store.NewMemoryStore(memoryDir)
		if err != nil {
			continue
		}
		files, err := memStore.ListFiles()
		if err != nil || len(files) == 0 {
			continue
		}

		item := memoryWorkspace{
			Hash:      hash,
			MemoryDir: memoryDir,
			UpdatedAt: files[0].UpdatedAt,
			Files:     files,
		}
		if name, path, ok := resolver.resolve(hash); ok {
			item.Label = name
			item.Path = path
		}
		if item.Label == "" {
			// 未匹配到已知项目的目录保留可读目录名（<slug>-<hash>），
			// 而不是只截前 8 位哈希（对 slug-hash 会截出半个 slug 再加「未关联」）。
			item.Label = hash
		}
		out = append(out, item)
	}

	// 排序规则：先按更新时间倒序，再稳定排序把已匹配到已知项目的排最前
	// （按项目清单顺序），未识别的目录排在后面，避免当前工作区记忆被淹没。
	projOrder := make(map[string]int, len(app.Projects))
	for idx, p := range app.Projects {
		if p != nil && p.Path != "" {
			projOrder[filepath.Clean(p.Path)] = idx
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		pi, okI := projOrder[filepath.Clean(out[i].Path)]
		pj, okJ := projOrder[filepath.Clean(out[j].Path)]
		if okI != okJ {
			return okI
		}
		if okI && okJ && pi != pj {
			return pi < pj
		}
		if out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].Label < out[j].Label
		}
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out, nil
}

// memoryWorkspaceResolver 把记忆目录名解析成可读名称。
//
// 记忆目录用工作区路径的 sha256 前 16 位命名，但它只存哈希、不存路径，
// 所以必须自己找映射。四个来源按「证据强度」排优先级：
//
//  1. 项目清单：用户登记的路径，最权威，还能给出「在文件管理器中打开」的目标；
//  2. 会话工作区：真实跑过的工作区路径（含导入会话），覆盖独立任务目录；
//  3. ZCode 源记忆目录名：形如 <slug>-<hash>，名字就是用户当初给项目起的，
//     但路径无从还原，只给名称；
//  4. ZCode 导入记录：键是 <slug>-<hash>/<文件名>，同样只给名称。
//
// 只认前三层时，从 ZCode 导入的记忆会整片显示成「未关联项目 · 5ca8509a」——
// 用户看到的满屏哈希就是这么来的（2026-11-26 报障）。
type memoryWorkspaceResolver struct {
	// byKey 同时登记「纯 16 位哈希」和「<slug>-<hash> 完整目录名」两种键：
	// 磁盘上的记忆目录可能是 <slug>-<hash> 格式，直接拿 entry.Name()
	// 查表时必须也能命中（此前只存纯 hash，导致标准目录必 miss 显示未关联）。
	byKey map[string]memoryWorkspaceRef
}

// memoryWorkspaceRef 一个哈希对应的可读名称与（可能为空的）路径。
type memoryWorkspaceRef struct {
	Label string
	Path  string
}

// newMemoryWorkspaceResolver 汇总当前进程内能拿到的全部哈希 → 名称映射。
//
// 会话清单只在构造时读一次：扫描目录是显式动作（打开设置/点刷新），
// 不是每帧调用，所以这里直接查库，不额外做缓存。
func (app *ChatApp) newMemoryWorkspaceResolver() *memoryWorkspaceResolver {
	r := &memoryWorkspaceResolver{byKey: make(map[string]memoryWorkspaceRef)}

	// 第 3、4 层先铺底：它们只给名称，路径为空，会被更强的来源覆盖。
	// 目录名 → slug 的拆分规则由导入器维护，这里不重复实现。
	for hash, name := range zcode.ProjectNamesByHash("") {
		r.byKey[hash] = memoryWorkspaceRef{Label: name}
	}

	// 第 2 层：会话工作区路径。同名路径只保留一次。
	if app.SessionStore != nil {
		if metas, err := app.SessionStore.ListSessions(); err == nil {
			for _, meta := range metas {
				path := strings.TrimSpace(meta.WorkspacePath)
				if path == "" || path == "." {
					continue
				}
				hash := store.ComputeProjectHash(path)
				if _, ok := r.byKey[hash]; ok {
					continue
				}
				r.byKey[hash] = memoryWorkspaceRef{Label: memoryWorkspaceNameFromPath(path), Path: path}
			}
		}
	}

	// 第 1 层：用户登记的项目清单，名称与路径都可信，无条件覆盖。
	for _, p := range app.Projects {
		if p == nil || strings.TrimSpace(p.Path) == "" {
			continue
		}
		r.byKey[store.ComputeProjectHash(p.Path)] = memoryWorkspaceRef{Label: p.Name, Path: p.Path}
	}
	return r
}

// resolve 查一个记忆目录（纯 hash 或 <slug>-<hash> 目录名）的可读名称。
func (r *memoryWorkspaceResolver) resolve(dirName string) (label, path string, ok bool) {
	if ref, hit := r.byKey[dirName]; hit {
		return ref.Label, ref.Path, true
	}
	hash := memoryDirPureHash(dirName)
	ref, hit := r.byKey[hash]
	if !hit {
		return "", "", false
	}
	return ref.Label, ref.Path, true
}

// memoryDirPureHash 提取目录名末尾的 16 位十六进制哈希（兼容 <slug>-<hash> 与纯 hash）。
func memoryDirPureHash(dirName string) string {
	if idx := strings.LastIndex(dirName, "-"); idx > 0 {
		cand := dirName[idx+1:]
		if len(cand) == 16 && isLowerHex(cand) {
			return cand
		}
	}
	return dirName
}

func isLowerHex(s string) bool {
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return len(s) > 0
}

// memoryWorkspaceNameFromPath 从工作区路径取展示名。
//
// 独立任务的内部工作区（~/.cofellow/workspace/task-20261121-094558）整条路径
// 对用户都没意义，目录名本身也不可读，统一显示成「独立任务 · 时间」；
// 其它路径取最后一级目录名。
func memoryWorkspaceNameFromPath(path string) string {
	clean := filepath.Clean(path)
	base := filepath.Base(clean)
	if !isInternalTaskWorkspace(clean) {
		return base
	}
	// task-YYYYMMDD-HHMMSS → 「独立任务 · 2026-11-21 09:45」
	if stamp, ok := strings.CutPrefix(base, "task-"); ok && len(stamp) >= 15 {
		if at, err := time.Parse("20060102-150405", stamp[:15]); err == nil {
			return locales.SettingsMemoryStandaloneTaskWithTime(at.Format("2006-01-02 15:04"))
		}
	}
	return locales.SettingsMemoryStandaloneTask()
}

// isInternalTaskWorkspace 判断路径是否位于应用的内部工作区根下。
func isInternalTaskWorkspace(path string) bool {
	root := filepath.Clean(config.DefaultWorkspaceDir())
	return path == root || strings.HasPrefix(path, root+string(filepath.Separator))
}

// filterMemoryFiles 按文件名/标题/描述过滤，保持原有顺序。
func filterMemoryFiles(files []store.MemoryFileInfo, query string) []store.MemoryFileInfo {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return files
	}
	out := make([]store.MemoryFileInfo, 0, len(files))
	for _, f := range files {
		if strings.Contains(strings.ToLower(f.Filename), q) ||
			strings.Contains(strings.ToLower(f.Title), q) ||
			strings.Contains(strings.ToLower(f.Description), q) {
			out = append(out, f)
		}
	}
	return out
}

// memoryCatalogItem 按哈希查找项目快照。
func memoryCatalogItem(catalog []memoryWorkspace, hash string) (*memoryWorkspace, bool) {
	if hash == "" {
		return nil, false
	}
	for i := range catalog {
		if catalog[i].Hash == hash {
			return &catalog[i], true
		}
	}
	// 兼容目录名为 <slug>-<hash> 而调用方只传纯 hash 的情况。
	pure := memoryDirPureHash(hash)
	for i := range catalog {
		if memoryDirPureHash(catalog[i].Hash) == pure {
			return &catalog[i], true
		}
	}
	return nil, false
}

// memoryTypeLabel 记忆分类的中文展示名。
func memoryTypeLabel(t store.MemoryType) string {
	switch t {
	case store.TypeUser:
		return locales.SettingsMemoryTypeUser()
	case store.TypeFeedback:
		return locales.SettingsMemoryTypeFeedback()
	case store.TypeProject:
		return locales.SettingsMemoryTypeProject()
	case store.TypeReference:
		return locales.SettingsMemoryTypeReference()
	}
	return locales.SettingsMemoryTypeFallback()
}

// formatMemoryUpdatedAt 对齐原版的相对时间：刚刚 / N 分钟前 / 今天 / 昨天 / 周X / 日期。
func formatMemoryUpdatedAt(t, now time.Time) string {
	if t.IsZero() {
		return "—"
	}
	diff := now.Sub(t)
	if diff < time.Minute {
		return locales.CommonJustNow()
	}
	if diff < 30*time.Minute {
		return locales.SettingsMemoryMinutesAgo(int(diff / time.Minute))
	}

	date := t.Local()
	clock := date.Format("15:04")
	nowDate := now.Local()
	if sameDay(date, nowDate) {
		return locales.SettingsMemoryTodayAt(clock)
	}
	yesterday := nowDate.AddDate(0, 0, -1)
	if sameDay(date, yesterday) {
		return locales.SettingsMemoryYesterdayAt(clock)
	}
	if diff < 7*24*time.Hour {
		return locales.SettingsMemoryWeekdayAt(weekdayCN(date.Weekday()), clock)
	}
	if date.Year() == nowDate.Year() {
		return locales.SettingsMemoryMonthDay(int(date.Month()), date.Day(), clock)
	}
	return locales.SettingsMemoryYearMonthDay(date.Year(), int(date.Month()), date.Day(), clock)
}

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

func weekdayCN(day time.Weekday) string {
	switch day {
	case time.Sunday:
		return locales.SettingsMemoryWeekdaySunday()
	case time.Monday:
		return locales.SettingsMemoryWeekdayMonday()
	case time.Tuesday:
		return locales.SettingsMemoryWeekdayTuesday()
	case time.Wednesday:
		return locales.SettingsMemoryWeekdayWednesday()
	case time.Thursday:
		return locales.SettingsMemoryWeekdayThursday()
	case time.Friday:
		return locales.SettingsMemoryWeekdayFriday()
	}
	return locales.SettingsMemoryWeekdaySaturday()
}
