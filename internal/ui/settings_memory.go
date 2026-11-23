package ui

import (
	"fmt"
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
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"zcode-go/internal/config"
	"zcode-go/internal/memory/store"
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
			settingsPageIntro(c, "记忆", "让智能体记住你的偏好、反馈与项目背景；所有记忆只保存在本机。")
			settingsPanel(c, tk, func() {
				settingsCardRow(c, "工作区记忆", "开启后从下一轮开始召回并沉淀记忆，可能增加模型调用与 Token 成本。", func() {
					settingsToggle(c, tk, app.MemoryEnabled, "记忆开关", func() {
						app.SetMemoryEnabled(!app.MemoryEnabled)
					})
				})
			})
		})

		if st.Notice != "" {
			feedback.Alert(c, "记忆设置保存失败", feedback.AlertProps{
				Type:        feedback.Error,
				Variant:     feedback.Soft,
				Description: st.Notice,
				Selectable:  true,
			})
		}

		if !app.MemoryEnabled {
			display.Text(c,
				"记忆已关闭：已保存的条目仍会保留，重新开启后立即恢复召回与沉淀。",
				display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
		} else {
			app.renderMemoryViewer(c, tk, st)
		}

		settingsDivider(c, tk)

		settingsGroup(c, "存储位置", "记忆按项目哈希隔离保存在本机，不会上传到远端", func() {
			app.settingsInfoRow(c, tk, "记忆根目录", config.MemoriesDir())

			openBtn := action.Button(c, "在文件管理器中打开", action.ButtonProps{Size: theme.Middle})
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
			feedback.Alert(c, "无法读取记忆目录", feedback.AlertProps{
				Type:        feedback.Error,
				Variant:     feedback.Soft,
				Description: st.LoadError,
				Selectable:  true,
			}).Grow(1)
			if action.Button(c, "重试", action.ButtonProps{Variant: action.Text, Size: theme.Small}).Clicked() {
				app.reloadMemoryCatalog(st)
			}
		})
		return
	}

	settingsSectionHeading(c, "已保存的工作区记忆", "选择一个项目查看它保存的全部记忆；列表只读，可打开文件或定位目录。", func() {
		if len(st.Catalog) == 0 {
			ui.Column(c).FillWidth().Padding(32).AlignItems(ui.Center).Gap(8).
				Radius(tk.BorderRadiusLG).Border(1, tk.BorderSecondary).Children(func() {
				display.Icon(c, lucide.Brain(), display.IconProps{Size: 20}).TextColor(tk.TextTertiary)
				display.Text(c, "暂无已保存的工作区记忆", display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall,
				})
			})
			return
		}

		ws := st.selectedWorkspace()
		if ws == nil {
			return
		}

		options := make([]field.SelectOption, 0, len(st.Catalog))
		for _, item := range st.Catalog {
			options = append(options, field.SelectOption{Value: item.Hash, Label: item.Label})
		}

		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Column(c).Width(220).Children(func() {
				field.Select(c, &st.SelectedWorkspace, field.SelectProps{
					Variant: field.InputFilled, Size: formFieldSize, Options: options,
				}).Label("选择记忆项目")
			})
			display.Text(c, fmt.Sprintf("%d 条记忆", len(ws.Files)), display.TextProps{
				Type: display.TextSecondary, FontSize: FontSmall,
			})
			ui.Spacer(c)
			ui.Column(c).Width(260).Children(func() {
				field.Input(c, &st.Query, field.InputProps{
					Variant:     field.InputFilled,
					Size:        formFieldSize,
					Placeholder: "搜索记忆文件",
					Prefix:      lucide.Search(),
				}).Label("搜索记忆文件")
			})
			if action.Button(c, "刷新", action.ButtonProps{Size: theme.Small}).Clicked() {
				app.reloadMemoryCatalog(st)
			}
		})

		visible := filterMemoryFiles(ws.Files, st.Query)
		if len(visible) == 0 {
			ui.Column(c).FillWidth().Padding(28).AlignItems(ui.Center).Gap(6).
				Radius(10).Border(1, tk.BorderSecondary).Children(func() {
				display.Text(c, "没有匹配的记忆文件", display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall,
				})
			})
			return
		}

		now := time.Now()
		ui.Column(c).FillWidth().Radius(tk.BorderRadiusLG).Clip().Border(1, tk.BorderSecondary).
			Background(tk.BgElevated).Children(func() {
			ui.Row(c).FillWidth().Height(34).Padding(0, 12).AlignItems(ui.Center).Gap(10).Children(func() {
				display.Text(c, "文件", display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Strong: true,
				})
				ui.Spacer(c)
				projectColumnLabel(c, "类型", 52)
				projectColumnLabel(c, "更新时间", 110)
				ui.Box(c).Width(96)
			})

			for i := range visible {
				if i > 0 {
					ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary)
				}
				app.renderMemoryFileRow(c, tk, visible[i], now)
			}
		})
	})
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
			if action.Button(c, "打开", action.ButtonProps{Variant: action.Text, Size: theme.Small}).
				Label("打开 " + file.Filename).Clicked() {
				openFileInDefaultApp(file.Path)
			}
			if action.Button(c, "目录", action.ButtonProps{Variant: action.Text, Size: theme.Small}).
				Label("显示 " + file.Filename + " 所在目录").Clicked() {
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
		st.LoadError = fmt.Sprintf("读取记忆目录失败: %v", err)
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

	currentHash := store.ComputeProjectHash(app.resolveCurrentWorkspaceRoot())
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

	// 记忆目录用项目路径哈希命名，项目清单是哈希 -> 名称/路径的唯一映射来源。
	projectByHash := make(map[string]*ProjectItem, len(app.Projects))
	for _, p := range app.Projects {
		if p == nil || strings.TrimSpace(p.Path) == "" {
			continue
		}
		projectByHash[store.ComputeProjectHash(p.Path)] = p
	}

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
		if p := projectByHash[hash]; p != nil {
			item.Label = p.Name
			item.Path = p.Path
		}
		if item.Label == "" {
			item.Label = "未关联项目 · " + memoryHashPrefix(hash)
		}
		out = append(out, item)
	}

	// 最近更新的项目排在前面；同一时间按名称稳定排序。
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].Label < out[j].Label
		}
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out, nil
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
	return nil, false
}

// memoryTypeLabel 记忆分类的中文展示名。
func memoryTypeLabel(t store.MemoryType) string {
	switch t {
	case store.TypeUser:
		return "用户"
	case store.TypeFeedback:
		return "纠偏"
	case store.TypeProject:
		return "项目"
	case store.TypeReference:
		return "引用"
	}
	return "记忆"
}

// memoryHashPrefix 未匹配项目时展示的短哈希，保持列表可读。
func memoryHashPrefix(hash string) string {
	if len(hash) > 8 {
		return hash[:8]
	}
	return hash
}

// formatMemoryUpdatedAt 对齐原版的相对时间：刚刚 / N 分钟前 / 今天 / 昨天 / 周X / 日期。
func formatMemoryUpdatedAt(t, now time.Time) string {
	if t.IsZero() {
		return "—"
	}
	diff := now.Sub(t)
	if diff < time.Minute {
		return "刚刚"
	}
	if diff < 30*time.Minute {
		return fmt.Sprintf("%d 分钟前", int(diff/time.Minute))
	}

	date := t.Local()
	clock := date.Format("15:04")
	nowDate := now.Local()
	if sameDay(date, nowDate) {
		return "今天 " + clock
	}
	yesterday := nowDate.AddDate(0, 0, -1)
	if sameDay(date, yesterday) {
		return "昨天 " + clock
	}
	if diff < 7*24*time.Hour {
		return weekdayCN(date.Weekday()) + " " + clock
	}
	if date.Year() == nowDate.Year() {
		return fmt.Sprintf("%d 月 %d 日 %s", date.Month(), date.Day(), clock)
	}
	return fmt.Sprintf("%d 年 %d 月 %d 日 %s", date.Year(), date.Month(), date.Day(), clock)
}

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

func weekdayCN(day time.Weekday) string {
	switch day {
	case time.Sunday:
		return "周日"
	case time.Monday:
		return "周一"
	case time.Tuesday:
		return "周二"
	case time.Wednesday:
		return "周三"
	case time.Thursday:
		return "周四"
	case time.Friday:
		return "周五"
	}
	return "周六"
}
