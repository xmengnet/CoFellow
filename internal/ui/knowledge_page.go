package ui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/form"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/knowledge"
	"liyp.cc/cofellow/internal/model"
	"liyp.cc/cofellow/locales"
)

// knowledgePageState 是知识库页面的 UI 状态。
//
// 它不是数据源：知识库、条目与检索结果都以 knowledge.Service 为准，
// 这里只保存「用户当前在哪、表单里有什么、最近一次操作结果」。
// 每次知识库变更（创建/导入/删除）都会重载 Base 快照，避免渲染期查库。
type knowledgePageState struct {
	// SelectedBaseID 当前打开的知识库；空串表示列表页。
	SelectedBaseID string
	// Bases 列表页快照（仅元数据，不含条目与分块）。
	Bases []knowledge.Base
	// Items 当前知识库的条目快照。
	Items []knowledge.Item
	// ItemsPage 是资料表格的当前页（1 起）。条目多时只渲染一页，
	// 避免一次构建上千个行节点拖慢每帧。
	ItemsPage int
	// ItemsQuery 是资料表格的本地过滤词（按标题/路径匹配）。
	ItemsQuery string
	// Stats 是各知识库的条目统计（列表页显示条目数与状态）。
	Stats map[string]knowledge.BaseStats
	// Scroll 是页面滚动位置。切页签或进出详情页时重置到顶部，
	// 避免停在上一页的半截位置。
	Scroll ui.ScrollState
	// DetailTab 是详情页当前 Tab：0 资料 / 1 召回测试 / 2 参数。
	DetailTab int
	// KnowledgeSettingsForm 是参数表单的容器：form.Field 需要它保存字段状态
	// （touched/error），值本身仍以 SettingsDraft 为准。惰性初始化。
	KnowledgeSettingsForm *form.Form[struct{}]

	// Notice / NoticeIsError 页面内联提示，与插件市场同一视觉语言。
	Notice        string
	NoticeIsError bool
	// Busy 正在执行导入（读文件 + 分块 + 建索引），期间禁用导入入口。
	Busy bool
	// Importing 正在导入的文件数（仅用于提示文案）。
	Importing int
	// ReindexingItemID 正在重新索引的条目；空表示没有。
	// 与 Busy 分开：Busy 是「导入文件」，顶栏据此显示导入进度；
	// 重新索引的进度显示在条目行内，不该占用顶栏。
	ReindexingItemID string
	// ItemProgress 是条目向量索引进度快照（itemID → 0~100）。
	// 由 knowledge.Service 的进度回调经 Dispatcher 写入，行内状态列据此显示实时百分比。
	ItemProgress map[string]int

	// CreateOpen / NewName / NewDescription 新建知识库弹窗。
	CreateOpen     bool
	NewName        string
	NewDescription string

	// NoteOpen / NewNoteTitle / NewNoteContent 新建笔记弹窗（纯手写资料）。
	NoteOpen       bool
	NewNoteTitle   string
	NewNoteContent string

	// Query / Results / Searched 召回测试面板。
	Query    string
	Results  []knowledge.Hit
	Searched bool
	// Searching 检索进行中：查询嵌入与重排都是网络调用，不能阻塞 UI 线程。
	Searching bool
	// SearchSeq 是检索请求序号：连续点击时只接受最后一次的结果，
	// 避免先返回的旧结果覆盖新结果。
	SearchSeq int
	// SearchElapsed 最近一次检索耗时，帮助用户判断规模是否可接受。
	SearchElapsed time.Duration

	// DeleteItemID 待确认删除的条目（非空时弹确认框）。
	DeleteItemID string
	// DeleteBaseID 待确认删除的整个知识库（非空时弹确认框）。
	// 与条目级删除分开：删库会级联移除全部条目、分块与向量索引。
	DeleteBaseID string
	// RowMenuItemID / RowMenuOpen 是表格行「更多」菜单的目标条目与展开态。
	RowMenuItemID string
	RowMenuOpen   bool
	// PreviewItemID 正在「预览原文」的条目；空表示没有打开。
	PreviewItemID string
	// ImportJob 是当前导入任务的最近快照；ActiveJobID 为空表示没有进行中的任务。
	ImportJob   knowledge.ImportJob
	ActiveJobID string
	// EnabledBaseIDs 是当前会话启用的知识库（输入框「+ → 知识库」勾选项）。
	// 持久化在会话记录里；草稿态用 defaultEnabledBaseIDs 暂存。
	EnabledBaseIDs []string
	// KnowledgeMenuOpen 输入框「+」里的知识库子菜单是否展开。
	KnowledgeMenuOpen bool
	// EnabledNames 是启用项的名称快照，用于常驻胶囊文案（避免每帧查库）。
	EnabledNames []string

	// EmbeddingState 是当前知识库的向量索引状态（已索引/总数/模型）。
	EmbeddingState knowledge.EmbeddingState
	// EmbeddingAvailable 报告宿主是否配置了可用的嵌入模型。
	EmbeddingAvailable bool
	// EmbedModelOpen / EmbedProviderID / EmbedModel / EmbedBusy / EmbedError
	// 是「嵌入模型」弹窗的编辑态与最近一次操作结果。
	EmbedModelOpen  bool
	EmbedProviderID string
	EmbedModel      string
	EmbedBusy       bool
	EmbedError      string
	// EmbedProviders 是弹窗里可选的供应商（来自配置快照）。
	EmbedProviders []config.ProviderConfig
	// EmbedCandidates 是当前供应商里标记为嵌入模型的条目，供下拉选择。
	// 为空时弹窗提示用户去「模型设置」里给模型勾上「嵌入模型」。
	EmbedCandidates []config.ModelSpec
	// EmbedDiscovering 正在后台拉取供应商的远端模型目录。
	EmbedDiscovering bool
	// EmbedProviderMenuOpen 供应商下拉是否展开。
	EmbedProviderMenuOpen bool
	// EmbedModelMenuOpen 已标记嵌入模型的下拉是否展开。
	EmbedModelMenuOpen bool
	// SettingsDraft 是详情页「参数」页签的编辑态（名称、描述、TopK、阈值）。
	SettingsDraft knowledgeBaseSettingsDraft
}

// knowledgeBaseSettingsDraft 是参数编辑窗的编辑态。
type knowledgeBaseSettingsDraft struct {
	Name        string
	Description string
	// 数字项用字符串持有：输入框直接绑定，保存时再解析并统一校验，
	// 避免「边输入边格式化」把光标推走。
	TopK         string
	Threshold    string
	ChunkSize    string
	ChunkOverlap string
	Error        string
}

// resetKnowledgeNotice 在一次新操作开始时清掉上一条提示。
func (p *knowledgePageState) resetNotice() {
	p.Notice = ""
	p.NoticeIsError = false
}

// OpenKnowledgePage 打开知识库主视图（列表页）。
func (app *ChatApp) OpenKnowledgePage() {
	app.ActiveTab = 3
	app.KnowledgePage.SelectedBaseID = ""
	app.KnowledgePage.Scroll.Y = 0
	app.KnowledgePage.resetNotice()
	app.ReloadKnowledgeBases()
}

// OpenKnowledgeBase 打开指定知识库的条目页。
func (app *ChatApp) OpenKnowledgeBase(baseID string) {
	app.ActiveTab = 3
	app.KnowledgePage.SelectedBaseID = baseID
	app.KnowledgePage.Scroll.Y = 0
	app.KnowledgePage.ItemsPage = 1
	app.KnowledgePage.ItemsQuery = ""
	app.KnowledgePage.resetNotice()
	app.ReloadKnowledgeBases()
	app.ReloadKnowledgeItems()
	app.ReloadKnowledgeEmbeddingState()
}

// ReloadKnowledgeBases 重新读取知识库列表快照。
// 读取失败只记内联提示：知识库不可用不应让整个页面白屏。
func (app *ChatApp) ReloadKnowledgeBases() {
	if app.Knowledge == nil {
		return
	}
	bases, err := app.Knowledge.ListBases(context.Background())
	if err != nil {
		app.KnowledgePage.Notice = locales.KnowledgePageLoadBasesFailed(err.Error())
		app.KnowledgePage.NoticeIsError = true
		return
	}
	app.KnowledgePage.Bases = bases
	if stats, err := app.Knowledge.Stats(context.Background()); err == nil {
		app.KnowledgePage.Stats = stats
	}
}

// ReloadKnowledgeItems 重新读取当前知识库的条目快照。
func (app *ChatApp) ReloadKnowledgeItems() {
	if app.Knowledge == nil {
		return
	}
	baseID := app.KnowledgePage.SelectedBaseID
	if baseID == "" {
		app.KnowledgePage.Items = nil
		return
	}
	items, err := app.Knowledge.ListItems(context.Background(), baseID)
	if err != nil {
		app.KnowledgePage.Notice = locales.KnowledgePageLoadItemsFailed(err.Error())
		app.KnowledgePage.NoticeIsError = true
		return
	}
	app.KnowledgePage.Items = items
}

// CreateKnowledgeBase 按弹窗表单创建知识库。
func (app *ChatApp) CreateKnowledgeBase() {
	if app.Knowledge == nil {
		return
	}
	name := strings.TrimSpace(app.KnowledgePage.NewName)
	if name == "" {
		app.KnowledgePage.Notice = locales.KnowledgePageNameRequired()
		app.KnowledgePage.NoticeIsError = true
		return
	}
	base, err := app.Knowledge.CreateBase(context.Background(), name, strings.TrimSpace(app.KnowledgePage.NewDescription))
	if err != nil {
		app.KnowledgePage.Notice = locales.KnowledgePageCreateFailed(err.Error())
		app.KnowledgePage.NoticeIsError = true
		return
	}
	app.KnowledgePage.CreateOpen = false
	app.KnowledgePage.NewName = ""
	app.KnowledgePage.NewDescription = ""
	app.KnowledgePage.SelectedBaseID = base.ID
	app.KnowledgePage.resetNotice()
	app.ReloadKnowledgeBases()
	app.ReloadKnowledgeItems()
}

// ImportKnowledgeFiles 导入一组文件到当前知识库。
//
// 导入是同步的（P0：读文件 + 分块 + 建 FTS 索引），但仍放在后台协程里跑，
// 结果经 Dispatcher 回到 UI 线程；文件多时界面不会卡在最后一帧。
func (app *ChatApp) ImportKnowledgeFiles(paths []string) {
	if app.Knowledge == nil || len(paths) == 0 {
		return
	}
	baseID := app.KnowledgePage.SelectedBaseID
	if baseID == "" {
		app.KnowledgePage.Notice = locales.KnowledgePageOpenBaseFirst()
		app.KnowledgePage.NoticeIsError = true
		return
	}

	app.KnowledgePage.Busy = true
	app.KnowledgePage.Importing = len(paths)
	app.KnowledgePage.resetNotice()

	// 交给内核的导入队列：任务状态与条目进度都落 SQLite，应用重启后能识别
	// 「索引做了一半」的条目，而不是静默丢失。队列回调经 Dispatcher 切回 UI 线程。
	// 无真实派发器（无头测试/CLI）：任务仍在后台跑，只是不订阅回调。
	job, err := app.Knowledge.StartImport(context.Background(), baseID, paths)
	if err != nil {
		app.KnowledgePage.Busy = false
		app.KnowledgePage.Importing = 0
		app.KnowledgePage.Notice = locales.KnowledgePageImportFailed(err.Error())
		app.KnowledgePage.NoticeIsError = true
		return
	}
	app.KnowledgePage.ActiveJobID = job.ID
	if !app.asyncDispatcher {
		// 无真实派发器（无头测试/CLI）：任务仍在后台跑，但没有回调订阅。
		// 这里不能直接 return，否则 Busy 永远为 true、界面卡在「正在导入」。
		// 同步等任务结束再收敛一次状态。
		for {
			cur, ok := app.Knowledge.Job(job.ID)
			if !ok || !cur.Running {
				app.applyImportJob(cur, true)
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	app.watchImportJob(job.ID)
}

// watchImportJob 订阅导入任务直到结束，把进度写回页面状态。
//
// 轮询间隔 500ms 而不是 200ms：每次收敛都会全量重读条目列表，
// 大库导入时 200ms 一次会让 UI 持续卡顿；进度条本身也不需要更高频率。
func (app *ChatApp) watchImportJob(jobID string) {
	go func() {
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		lastDone, lastFailed := -1, -1
		for range ticker.C {
			job, ok := app.Knowledge.Job(jobID)
			if !ok {
				return
			}
			// 只在完成数/失败数变化时刷新列表：进度百分比由条目自身推进，
			// 不必每次轮询都重读整张表。
			changed := job.Done != lastDone || job.Failed != lastFailed
			lastDone, lastFailed = job.Done, job.Failed
			app.Dispatcher(func() { app.applyImportJob(job, changed) })
			if !job.Running {
				return
			}
		}
	}()
}

// applyImportJob 在 UI 线程收敛一次任务快照。
// reloadItems 为 false 时只更新任务状态，不重读条目列表。
func (app *ChatApp) applyImportJob(job knowledge.ImportJob, reloadItems bool) {
	app.KnowledgePage.ImportJob = job
	if job.Running {
		app.KnowledgePage.Busy = true
		if reloadItems {
			app.ReloadKnowledgeItems()
		}
		return
	}
	app.KnowledgePage.Busy = false
	app.KnowledgePage.Importing = 0
	app.KnowledgePage.ActiveJobID = ""
	app.ReloadKnowledgeItems()
	app.ReloadKnowledgeBases()
	app.ReloadKnowledgeEmbeddingState()
	switch {
	case job.Failed == 0:
		app.toastSuccess(locales.KnowledgePageImportedFiles(job.Done))
	case job.Done == 0:
		app.KnowledgePage.Notice = locales.KnowledgePageImportFailed(job.Message)
		app.KnowledgePage.NoticeIsError = true
	default:
		app.KnowledgePage.Notice = locales.KnowledgePageImportedPartial(job.Done, job.Failed, job.Message)
		app.KnowledgePage.NoticeIsError = true
	}
}

// ImportKnowledgeNote 把弹窗里的手写内容作为一条笔记导入。
func (app *ChatApp) ImportKnowledgeNote() {
	if app.Knowledge == nil {
		return
	}
	baseID := app.KnowledgePage.SelectedBaseID
	if baseID == "" {
		return
	}
	title := strings.TrimSpace(app.KnowledgePage.NewNoteTitle)
	content := app.KnowledgePage.NewNoteContent
	if title == "" {
		app.KnowledgePage.Notice = locales.KnowledgePageNoteTitleRequired()
		app.KnowledgePage.NoticeIsError = true
		return
	}
	if strings.TrimSpace(content) == "" {
		app.KnowledgePage.Notice = locales.KnowledgePageNoteContentRequired()
		app.KnowledgePage.NoticeIsError = true
		return
	}
	if _, err := app.Knowledge.ImportText(context.Background(), baseID, title, content); err != nil {
		app.KnowledgePage.Notice = locales.KnowledgePageImportNoteFailed(err.Error())
		app.KnowledgePage.NoticeIsError = true
		return
	}
	app.KnowledgePage.NoteOpen = false
	app.KnowledgePage.NewNoteTitle = ""
	app.KnowledgePage.NewNoteContent = ""
	app.KnowledgePage.resetNotice()
	app.ReloadKnowledgeItems()
	app.ReloadKnowledgeBases()
	app.ReloadKnowledgeEmbeddingState()
	app.toastSuccess(locales.KnowledgePageNoteImported())
}

// DeleteKnowledgeItem 删除指定条目（含分块与 FTS 索引）。
func (app *ChatApp) DeleteKnowledgeItem(itemID string) {
	if app.Knowledge == nil || itemID == "" {
		return
	}
	if err := app.Knowledge.DeleteItem(context.Background(), itemID); err != nil {
		app.KnowledgePage.Notice = locales.KnowledgePageDeleteFailed(err.Error())
		app.KnowledgePage.NoticeIsError = true
		return
	}
	app.KnowledgePage.DeleteItemID = ""
	app.ReloadKnowledgeItems()
	app.ReloadKnowledgeBases()
	app.ReloadKnowledgeEmbeddingState()
}

// DeleteKnowledgeBase 删除整个知识库（含全部条目、分块与向量索引），完成后回到列表页。
//
// 知识库页此前只有条目级删除，库级删除只能靠 kb_manage 工具或删库文件，
// 界面缺一个入口——用户建错库后无从清理。
func (app *ChatApp) DeleteKnowledgeBase(baseID string) {
	if app.Knowledge == nil || baseID == "" {
		return
	}
	if err := app.Knowledge.DeleteBase(context.Background(), baseID); err != nil {
		app.KnowledgePage.Notice = locales.KnowledgePageDeleteBaseFailed(err.Error())
		app.KnowledgePage.NoticeIsError = true
		return
	}
	app.KnowledgePage.DeleteBaseID = ""
	// 库已删除：退回列表，清掉详情相关状态，避免指向已不存在的库。
	app.KnowledgePage.SelectedBaseID = ""
	app.KnowledgePage.Results = nil
	app.KnowledgePage.Searched = false
	app.KnowledgePage.Items = nil
	app.KnowledgePage.Scroll.Y = 0
	app.ReloadKnowledgeBases()
	app.toastSuccess(locales.KnowledgePageBaseDeleted())
}

// SearchKnowledge 在召回测试面板里检索当前知识库。
//
// 检索可能包含查询嵌入与重排两次网络调用，必须离开 UI 线程：
// 这里只做参数快照，结果经 Dispatcher 回到 UI 线程收敛。
func (app *ChatApp) SearchKnowledge() {
	if app.Knowledge == nil {
		return
	}
	query := strings.TrimSpace(app.KnowledgePage.Query)
	if query == "" {
		return
	}
	var baseIDs []string
	if id := app.KnowledgePage.SelectedBaseID; id != "" {
		baseIDs = []string{id}
	}

	seq := app.KnowledgePage.SearchSeq + 1
	app.KnowledgePage.SearchSeq = seq
	app.KnowledgePage.Searching = true
	app.KnowledgePage.resetNotice()

	run := func() ([]knowledge.Hit, time.Duration, error) {
		start := time.Now()
		hits, err := app.Knowledge.Search(context.Background(), query, knowledge.SearchOptions{
			BaseIDs: baseIDs,
			TopK:    10,
		})
		return hits, time.Since(start), err
	}
	finish := func(hits []knowledge.Hit, elapsed time.Duration, err error) {
		// 过期结果直接丢弃：用户已经发起了更新的检索。
		if app.KnowledgePage.SearchSeq != seq {
			return
		}
		app.KnowledgePage.Searching = false
		app.KnowledgePage.SearchElapsed = elapsed
		app.KnowledgePage.Searched = true
		if err != nil {
			app.KnowledgePage.Results = nil
			app.KnowledgePage.Notice = locales.KnowledgePageSearchFailed(err.Error())
			app.KnowledgePage.NoticeIsError = true
			return
		}
		app.KnowledgePage.Results = hits
	}

	if !app.asyncDispatcher {
		finish(run())
		return
	}
	go func() {
		hits, elapsed, err := run()
		app.Dispatcher(func() { finish(hits, elapsed, err) })
	}()
}

// knowledgeBaseByID 查列表快照里的知识库；找不到返回 nil。
func (app *ChatApp) knowledgeBaseByID(id string) *knowledge.Base {
	for i := range app.KnowledgePage.Bases {
		if app.KnowledgePage.Bases[i].ID == id {
			return &app.KnowledgePage.Bases[i]
		}
	}
	return nil
}

// toastSuccess 统一成功 Toast；错误一律留在页面内联提示里。
func (app *ChatApp) toastSuccess(title string) {
	app.toast(feedback.ToastSuccess, title, "")
}

// ReloadKnowledgeEmbeddingState 刷新当前知识库的向量索引状态。
// 打开条目页、导入完成、重建完成后都调用；失败只记内联提示。
func (app *ChatApp) ReloadKnowledgeEmbeddingState() {
	if app.Knowledge == nil || app.KnowledgePage.SelectedBaseID == "" {
		return
	}
	state, err := app.Knowledge.EmbeddingState(context.Background(), app.KnowledgePage.SelectedBaseID)
	if err != nil {
		app.KnowledgePage.Notice = locales.KnowledgePageLoadEmbeddingStateFailed(err.Error())
		app.KnowledgePage.NoticeIsError = true
		return
	}
	app.KnowledgePage.EmbeddingState = state
	app.KnowledgePage.EmbeddingAvailable = app.Knowledge.Embedder() != nil
}

// SubscribeKnowledgeProgress 订阅条目向量索引进度。
//
// 回调在嵌入协程上执行，必须经 Dispatcher 切回 UI 线程再改状态（铁律 5）。
// 宿主在注入 Knowledge 之后调用一次；重复调用会覆盖上一次的订阅。
func (app *ChatApp) SubscribeKnowledgeProgress() {
	if app.Knowledge == nil {
		return
	}
	app.Knowledge.SetProgressCallback(func(itemID string, percent int) {
		app.dispatchUI(func() {
			if app.KnowledgePage.ItemProgress == nil {
				app.KnowledgePage.ItemProgress = make(map[string]int)
			}
			app.KnowledgePage.ItemProgress[itemID] = percent
		})
	})
}

// OpenKnowledgeEmbeddingModal 打开「嵌入模型」弹窗。
//
// 交互对齐 Cherry Studio：用户只需要选「供应商 + 模型」两项；
// 候选来自供应商目录（含自动发现的嵌入模型），模型由该供应商的
// 嵌入模型列表提供；不在弹窗里重复「获取列表」——那是设置页的职责。
func (app *ChatApp) OpenKnowledgeEmbeddingModal() {
	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		cfg = config.DefaultConfig()
	}
	app.KnowledgePage.EmbedProviders = cfg.Providers
	providerID := strings.TrimSpace(cfg.Knowledge.ProviderID)
	// 未配置过时默认落到当前对话供应商（仍是可用的那个）。
	if providerID == "" {
		providerID = strings.TrimSpace(cfg.Selection.ProviderID)
		if p, ok := cfg.FindProvider(providerID); !ok || p.Disabled {
			providerID = ""
			for _, p := range cfg.Providers {
				if !p.Disabled && strings.TrimSpace(p.BaseURL) != "" {
					providerID = p.ID
					break
				}
			}
		}
	}
	app.KnowledgePage.EmbedProviderID = providerID
	app.KnowledgePage.EmbedModel = cfg.Knowledge.Model
	app.KnowledgePage.EmbedCandidates = embeddingCandidates(cfg, providerID)
	app.KnowledgePage.EmbedCandidates = withCurrentEmbedding(
		app.KnowledgePage.EmbedCandidates, cfg.Knowledge.Model)
	app.KnowledgePage.EmbedError = ""
	app.KnowledgePage.EmbedBusy = false
	app.KnowledgePage.EmbedModelOpen = true
	// 候选为空时后台发现一次（网关默认不列嵌入模型），结果回来再刷新下拉。
	// 这只是「让下拉有内容」，不是让用户手动点刷新——与设置页的「获取列表」不重复。
	if len(app.KnowledgePage.EmbedCandidates) <= 1 && strings.TrimSpace(cfg.Knowledge.Model) == "" {
		app.DiscoverEmbeddingModels(providerID)
	}
}

// embeddingCandidates 列出供应商里标记为嵌入模型的条目。
// 未标记任何嵌入模型时返回空，界面提示用户去模型设置里勾选。
func embeddingCandidates(cfg *config.AppConfig, providerID string) []config.ModelSpec {
	if cfg == nil {
		return nil
	}
	p, ok := cfg.FindProvider(providerID)
	if !ok {
		return nil
	}
	return p.EnabledEmbeddingModels()
}

// SelectEmbeddingProvider 切换嵌入模型弹窗里的供应商，并刷新候选模型。
func (app *ChatApp) SelectEmbeddingProvider(providerID string) {
	app.KnowledgePage.EmbedProviderID = providerID
	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		cfg = config.DefaultConfig()
	}
	app.KnowledgePage.EmbedCandidates = withCurrentEmbedding(
		embeddingCandidates(cfg, providerID), app.KnowledgePage.EmbedModel)
	if len(app.KnowledgePage.EmbedCandidates) == 0 {
		app.DiscoverEmbeddingModels(providerID)
	}
}

// SaveKnowledgeEmbedding 保存嵌入模型配置：写盘 → 热替换 Runtime 的嵌入器 → 重建索引提示。
//
// 先 Probe：模型名填错或 Key 无效时立刻报错，不留下「配置保存了但永远检索不到向量」的状态。
func (app *ChatApp) SaveKnowledgeEmbedding() {
	model := strings.TrimSpace(app.KnowledgePage.EmbedModel)
	if model == "" {
		app.clearKnowledgeEmbedding()
		return
	}
	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		cfg = config.DefaultConfig()
	}
	cfg.Knowledge.ProviderID = app.KnowledgePage.EmbedProviderID
	cfg.Knowledge.Model = model
	// 只保留这一次选择的连接信息：清掉上一次手填的 BaseURL/APIKey，
	// 否则切换供应商后会继续用旧地址，表现为「新模型 404」。
	cfg.Knowledge.BaseURL = ""
	cfg.Knowledge.APIKey = ""
	if p, ok := cfg.FindProvider(app.KnowledgePage.EmbedProviderID); ok {
		cfg.Knowledge.BaseURL = p.BaseURL
		cfg.Knowledge.APIKey = p.APIKey
	}
	baseURL, apiKey, _, _ := cfg.ResolveKnowledgeEmbedding()
	if strings.TrimSpace(baseURL) == "" {
		app.KnowledgePage.EmbedError = locales.KnowledgePageProviderNoBaseURL()
		return
	}

	app.KnowledgePage.EmbedBusy = true
	app.KnowledgePage.EmbedError = ""
	probe := knowledge.EmbeddingConfig{BaseURL: baseURL, APIKey: apiKey, Model: model}
	providerID := app.KnowledgePage.EmbedProviderID

	// Probe 是网络调用（最长 120s），必须在后台协程执行；
	// 配置写盘与界面状态只在 UI 线程收敛，否则整个窗口会卡在请求上。
	run := func() error {
		_, perr := knowledge.ProbeEmbedder(context.Background(), probe)
		return perr
	}
	finish := func(perr error) {
		app.KnowledgePage.EmbedBusy = false
		if perr != nil {
			app.KnowledgePage.EmbedError = locales.KnowledgePageEmbeddingUnavailable(perr.Error())
			return
		}
		// 把选中的模型登记进供应商目录（标记为嵌入模型）：
		// 设置页的模型列表只读磁盘上的供应商目录，不登记的话用户永远在
		// 「模型设置」里看不到它，也无法在那里编辑。
		ensureEmbeddingModelInConfig(cfg, providerID, model)

		if err := config.SaveConfig(cfg); err != nil {
			app.KnowledgePage.EmbedError = locales.KnowledgePageSaveConfigFailed(err.Error())
			return
		}
		app.KnowledgePage.EmbedModelOpen = false
		app.KnowledgePage.resetNotice()
		app.applyKnowledgeEmbedder(baseURL, apiKey, model)
		app.ReloadKnowledgeEmbeddingState()
		// 设置页草稿是打开时的快照：不重载的话，用户切到「模型设置」看到的仍是
		// 旧的模型列表，会以为刚才的保存没生效。重载只读盘，不写回。
		app.ReloadSettingsDraft()
		app.toastSuccess(locales.KnowledgePageEmbeddingSaved())
	}

	if !app.asyncDispatcher {
		finish(run())
		return
	}
	go func() {
		perr := run()
		app.Dispatcher(func() { finish(perr) })
	}()
}

// clearKnowledgeEmbedding 关闭嵌入：知识库回到纯 BM25，已有向量保留但不再参与检索。
func (app *ChatApp) clearKnowledgeEmbedding() {
	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		cfg = config.DefaultConfig()
	}
	// 只清空嵌入相关字段：config.Knowledge 现在还承载重排模型与建库默认参数，
	// 整体置零会误删这些全局配置。
	cfg.Knowledge.ProviderID = ""
	cfg.Knowledge.BaseURL = ""
	cfg.Knowledge.APIKey = ""
	cfg.Knowledge.Model = ""
	if err := config.SaveConfig(cfg); err != nil {
		app.KnowledgePage.EmbedError = locales.KnowledgePageSaveConfigFailed(err.Error())
		return
	}
	app.KnowledgePage.EmbedModelOpen = false
	app.KnowledgePage.EmbedModel = ""
	app.KnowledgePage.EmbedProviderID = ""
	app.KnowledgePage.EmbedCandidates = nil
	if app.OnKnowledgeEmbeddingChanged != nil {
		app.OnKnowledgeEmbeddingChanged()
	} else if app.Knowledge != nil {
		app.Knowledge.SetEmbedder(nil)
	}
	app.ReloadKnowledgeEmbeddingState()
	app.toastSuccess(locales.KnowledgePageSwitchedToFullText())
}

// applyKnowledgeEmbedder 热替换嵌入器：优先走宿主回调（Runtime 持有配置），
// 无宿主时（测试/无头）直接设置到服务上。
func (app *ChatApp) applyKnowledgeEmbedder(baseURL, apiKey, model string) {
	if app.OnKnowledgeEmbeddingChanged != nil {
		app.OnKnowledgeEmbeddingChanged()
		return
	}
	if app.Knowledge == nil {
		return
	}
	app.Knowledge.SetEmbedder(knowledge.NewOpenAIEmbedder(knowledge.EmbeddingConfig{
		BaseURL: baseURL, APIKey: apiKey, Model: model,
	}))
}

// RebuildKnowledgeEmbeddings 重建当前知识库的向量索引。
//
// 在后台协程执行（逐条调用嵌入服务），完成后刷新状态；失败保留错误提示，
// 用户可再点一次重试（重建是幂等的：先清空再写入）。
func (app *ChatApp) RebuildKnowledgeEmbeddings() {
	if app.Knowledge == nil || app.KnowledgePage.SelectedBaseID == "" {
		return
	}
	if app.Knowledge.Embedder() == nil {
		app.KnowledgePage.Notice = locales.KnowledgePageNoEmbeddingModel()
		app.KnowledgePage.NoticeIsError = true
		return
	}
	baseID := app.KnowledgePage.SelectedBaseID
	app.KnowledgePage.EmbedBusy = true
	app.KnowledgePage.resetNotice()

	// 重建会逐条调用嵌入服务（网络 + 写库），必须在后台协程执行；
	// 这里只把结果派发回 UI 线程刷新状态。
	finish := func(err error) {
		app.KnowledgePage.EmbedBusy = false
		app.ReloadKnowledgeEmbeddingState()
		app.ReloadKnowledgeItems()
		if err != nil {
			app.KnowledgePage.Notice = locales.KnowledgePageRebuildFailed(err.Error())
			app.KnowledgePage.NoticeIsError = true
			return
		}
		app.toastSuccess(locales.KnowledgePageEmbeddingsRebuilt())
	}

	if !app.asyncDispatcher {
		finish(app.Knowledge.RebuildEmbeddings(context.Background(), baseID))
		return
	}
	go func() {
		err := app.Knowledge.RebuildEmbeddings(context.Background(), baseID)
		app.Dispatcher(func() { finish(err) })
	}()
}

// withCurrentEmbedding 保证下拉里至少包含当前配置值。
// 手填的模型名不会出现在供应商的嵌入模型列表里；不补这一项，用户会看到
// 输入框有值、下拉为空，误以为配置没读出来。
func withCurrentEmbedding(candidates []config.ModelSpec, current string) []config.ModelSpec {
	current = strings.TrimSpace(current)
	if current == "" {
		return candidates
	}
	for _, m := range candidates {
		if m.ID == current {
			return candidates
		}
	}
	return append(append([]config.ModelSpec(nil), candidates...), config.ModelSpec{
		ID: current, Kind: config.ModelKindEmbedding,
	})
}

// withModel 返回把 model 合并进 provider 后的副本（按 ID 覆盖，否则追加）。
func withModel(p config.ProviderConfig, model config.ModelSpec) config.ProviderConfig {
	models := make([]config.ModelSpec, 0, len(p.Models)+1)
	replaced := false
	for _, m := range p.Models {
		if m.ID == model.ID {
			models = append(models, model)
			replaced = true
			continue
		}
		models = append(models, m)
	}
	if !replaced {
		models = append(models, model)
	}
	p.Models = models
	return p
}

// ensureEmbeddingModelInConfig 把嵌入模型登记进供应商目录并标记用途。
//
// 知识库弹窗保存的模型可能来自手填，供应商目录里没有它。不登记会出现
// 「知识库能用、模型设置里看不到」的分裂；登记后设置页能正常展示与编辑，
// 同时 EnabledModels 会把它排除在聊天菜单之外。
func ensureEmbeddingModelInConfig(cfg *config.AppConfig, providerID, model string) {
	model = strings.TrimSpace(model)
	if cfg == nil || providerID == "" || model == "" {
		return
	}
	p, ok := cfg.FindProvider(providerID)
	if !ok {
		return
	}
	if local, ok := p.ModelByID(model); ok {
		if local.Kind != config.ModelKindEmbedding {
			local.Kind = config.ModelKindEmbedding
			cfg.UpsertProvider(withModel(p, local))
		}
		return
	}
	cfg.UpsertProvider(withModel(p, config.ModelSpec{
		ID: model, Kind: config.ModelKindEmbedding,
	}))
}

// fetchRemoteModels 拉取供应商的完整远端模型目录（含 kind=embedding 过滤）。
func fetchRemoteModels(cfg config.ModelConfig) ([]config.ModelSpec, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return model.ListRemoteModels(ctx, cfg)
}

// OpenKnowledgePreview 在右侧面板打开条目原文（只读）。
// 复用 OpenFileTab：它已经处理了「脚本/HTML 安全加载」与标题推导。
func (app *ChatApp) OpenKnowledgePreview(itemID string) {
	app.OpenKnowledgeItemView(itemID)
}

// OpenKnowledgeChunks 在右侧面板列出条目的分块（编号 + 字节区间 + 文本）。
func (app *ChatApp) OpenKnowledgeChunks(itemID string) {
	if app.Knowledge == nil || strings.TrimSpace(itemID) == "" {
		return
	}
	item, err := app.Knowledge.ReadItem(context.Background(), itemID)
	if err != nil {
		app.KnowledgePage.Notice = locales.KnowledgePageLoadItemsFailed(err.Error())
		app.KnowledgePage.NoticeIsError = true
		return
	}
	chunks, err := app.Knowledge.ListItemChunks(context.Background(), itemID)
	if err != nil {
		app.KnowledgePage.Notice = locales.KnowledgePageLoadChunksFailed(err.Error())
		app.KnowledgePage.NoticeIsError = true
		return
	}
	// 独立列表视图而不是拼成 Markdown 全文：分块需要序号徽标、token 数
	// 与逐块卡片，拼成全文会丢掉这些结构，也没法单独复制某一块。
	app.ensureKnowledgeSidePaneOwner()
	app.OpenSidePaneTab(&SidePaneTab{
		ID:       "knowledge-chunks:" + item.ID,
		Kind:     SidePaneTabKnowledgeChunks,
		Title:    locales.KnowledgePageChunksTabTitle(item.Title),
		Subtitle: locales.KnowledgePageChunksCount(len(chunks)),
		Closable: true,
		Data:     &KnowledgeChunksTabData{ItemTitle: item.Title, Chunks: chunks},
	})
}

// OpenKnowledgeItemView 在右侧面板打开条目的只读全文。
// 分块列表走 OpenKnowledgeChunks（独立列表视图，不是拼成全文）。
func (app *ChatApp) OpenKnowledgeItemView(itemID string) {
	if app.Knowledge == nil || strings.TrimSpace(itemID) == "" {
		return
	}
	item, err := app.Knowledge.ReadItem(context.Background(), itemID)
	if err != nil {
		app.KnowledgePage.Notice = locales.KnowledgePageLoadItemsFailed(err.Error())
		app.KnowledgePage.NoticeIsError = true
		return
	}

	app.ensureKnowledgeSidePaneOwner()
	app.OpenFileTab("knowledge://"+item.ID+"/"+item.Title, item.Content)
}

// ReindexKnowledgeItem 重建单条资料的向量索引。
//
// 先删该条目的旧向量再重算：条目内容可能已被替换，旧向量继续留着会让
// 检索结果与原文对不上。
//
// 进度显示在条目行内（ReindexingItemID + ItemProgress），不占用顶栏：
// 顶栏的 Busy 只表示「正在导入文件」，两者混用会让用户看到
// 「正在导入 0 个文件」这种自相矛盾的提示。
func (app *ChatApp) ReindexKnowledgeItem(itemID string) {
	if app.Knowledge == nil || strings.TrimSpace(itemID) == "" {
		return
	}
	if app.Knowledge.Embedder() == nil {
		app.KnowledgePage.Notice = locales.KnowledgePageNoEmbeddingModel()
		app.KnowledgePage.NoticeIsError = true
		return
	}
	app.KnowledgePage.ReindexingItemID = itemID
	app.KnowledgePage.resetNotice()
	itemIDCopy := itemID

	run := func() error {
		if err := app.Knowledge.DeleteEmbeddingsForItem(context.Background(), itemIDCopy); err != nil {
			return err
		}
		return app.Knowledge.RebuildEmbeddingsForItem(context.Background(), itemIDCopy)
	}
	finish := func(err error) {
		app.KnowledgePage.ReindexingItemID = ""
		delete(app.KnowledgePage.ItemProgress, itemIDCopy)
		app.ReloadKnowledgeItems()
		app.ReloadKnowledgeEmbeddingState()
		if err != nil {
			app.KnowledgePage.Notice = locales.KnowledgePageReindexFailed(err.Error())
			app.KnowledgePage.NoticeIsError = true
			return
		}
		app.toastSuccess(locales.KnowledgePageReindexed())
	}

	if !app.asyncDispatcher {
		finish(run())
		return
	}
	go func() {
		err := run()
		app.Dispatcher(func() { finish(err) })
	}()
}

// knowledgeItemRowMenuAction 处理行菜单选择。返回值表示是否已处理。
func (app *ChatApp) knowledgeItemRowMenuAction(itemID, action string) {
	if itemID == "" {
		return
	}
	app.KnowledgePage.RowMenuItemID = ""
	app.KnowledgePage.RowMenuOpen = false
	switch action {
	case "preview":
		app.OpenKnowledgeItemView(itemID)
	case "chunks":
		app.OpenKnowledgeChunks(itemID)
	case "reindex":
		app.ReindexKnowledgeItem(itemID)
	case "delete":
		app.KnowledgePage.DeleteItemID = itemID
	}
}

// ToggleKnowledgeBaseEnabled 勾选/取消某个知识库，并持久化到当前会话。
//
// 语义与 Cherry Studio 一致：启用项是「这一轮对话可检索哪些资料」，
// 不是全局开关。草稿态暂存在 UI 状态里，会话创建时随首条提交写入。
func (app *ChatApp) ToggleKnowledgeBaseEnabled(baseID string) {
	baseID = strings.TrimSpace(baseID)
	if baseID == "" {
		return
	}
	app.mu.Lock()
	enabled := append([]string(nil), app.KnowledgePage.EnabledBaseIDs...)
	next := make([]string, 0, len(enabled)+1)
	found := false
	for _, id := range enabled {
		if id == baseID {
			found = true
			continue
		}
		next = append(next, id)
	}
	if !found {
		next = append(next, baseID)
	}
	app.KnowledgePage.EnabledBaseIDs = next
	if sess := app.CurrentSession; sess != nil {
		sess.KnowledgeBaseIDs = append([]string(nil), next...)
	}
	appmu := app.CurrentSession
	app.mu.Unlock()

	app.RefreshKnowledgeEnabledNames()
	if appmu != nil && app.SessionStore != nil {
		_ = app.SessionStore.SaveSession(appmu)
	}
	if app.OnKnowledgeScopeChanged != nil {
		app.OnKnowledgeScopeChanged()
	}
}

// RefreshKnowledgeEnabledNames 按启用 ID 刷新常驻胶囊的文案。
func (app *ChatApp) RefreshKnowledgeEnabledNames() {
	app.mu.Lock()
	ids := append([]string(nil), app.KnowledgePage.EnabledBaseIDs...)
	app.mu.Unlock()

	names := make([]string, 0, len(ids))
	if app.Knowledge != nil && len(ids) > 0 {
		bases, err := app.Knowledge.ListBases(context.Background())
		if err == nil {
			byID := make(map[string]string, len(bases))
			for _, b := range bases {
				byID[b.ID] = b.Name
			}
			for _, id := range ids {
				if name, ok := byID[id]; ok {
					names = append(names, name)
				}
			}
		}
	}
	app.mu.Lock()
	app.KnowledgePage.EnabledNames = names
	app.mu.Unlock()
}

// knowledgeScopeForSession 是注入 Runtime 的作用域读取器。
// 返回 nil 表示不限制（自动化/CLI/未启用任何库的会话）。
//
// 锁内只读内存状态，LoadSession 的磁盘 I/O 放在锁外：
// 工具执行期会在后台协程调用它，持锁读盘会阻塞 UI 线程拿 app.mu。
func (app *ChatApp) knowledgeScopeForSession(sessionID string) []string {
	app.mu.Lock()
	// 当前显示的会话直接从 UI 状态取：它是唯一实时来源，避免每轮查库。
	if app.CurrentSession != nil && app.CurrentSession.ID == sessionID {
		ids := append([]string(nil), app.KnowledgePage.EnabledBaseIDs...)
		app.mu.Unlock()
		return ids
	}
	store := app.SessionStore
	app.mu.Unlock()

	if store == nil || sessionID == "" {
		return nil
	}
	sess, err := store.LoadSession(sessionID)
	if err != nil || sess == nil {
		return nil
	}
	return append([]string(nil), sess.KnowledgeBaseIDs...)
}

// DiscoverEmbeddingModels 拉取供应商的远端模型目录（含 kind=embedding），
// 将其中标记为嵌入模型的条目合并进配置与弹窗候选。
//
// 与设置页「获取列表」的区别：这里只增补嵌入模型，不删除本地对话模型，
// 也不把远端目录当权威重建——知识库弹窗的职责是「让下拉有可选项」。
func (app *ChatApp) DiscoverEmbeddingModels(providerID string) {
	providerID = strings.TrimSpace(providerID)
	if providerID == "" || app.KnowledgePage.EmbedDiscovering {
		return
	}
	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		return
	}
	provider, ok := cfg.FindProvider(providerID)
	if !ok || strings.TrimSpace(provider.BaseURL) == "" {
		return
	}

	app.KnowledgePage.EmbedDiscovering = true
	modelCfg := config.ModelConfig{
		BaseURL: provider.BaseURL, APIKey: provider.APIKey, Protocol: provider.Protocol,
	}

	apply := func(remote []config.ModelSpec, err error) {
		app.KnowledgePage.EmbedDiscovering = false
		if err != nil {
			return
		}
		cfg, cfgErr := config.LoadConfig()
		if cfgErr != nil || cfg == nil {
			return
		}
		p, ok := cfg.FindProvider(providerID)
		if !ok {
			return
		}
		merged := mergeDiscoveredModels(p, remote)
		cfg.UpsertProvider(merged)
		if saveErr := config.SaveConfig(cfg); saveErr != nil {
			return
		}
		if draft := app.SettingsDraft.ProviderByID(providerID); draft != nil {
			draft.Models = merged.Models
		}
		app.KnowledgePage.EmbedProviders = cfg.Providers
		app.KnowledgePage.EmbedCandidates = withCurrentEmbedding(
			embeddingCandidates(cfg, providerID), app.KnowledgePage.EmbedModel)
	}

	if !app.asyncDispatcher {
		remote, err := fetchRemoteModels(modelCfg)
		apply(remote, err)
		return
	}
	go func() {
		remote, err := fetchRemoteModels(modelCfg)
		app.Dispatcher(func() { apply(remote, err) })
	}()
}

// mergeDiscoveredModels 把远端目录并入供应商，保留本地已有的嵌入模型。
func mergeDiscoveredModels(p config.ProviderConfig, remote []config.ModelSpec) config.ProviderConfig {
	seen := make(map[string]bool, len(remote))
	out := make([]config.ModelSpec, 0, len(remote)+len(p.Models))
	for _, r := range remote {
		seen[r.ID] = true
		// 远端条目通常不带 Kind：本地已有的用途标记必须沿用它，
		// 否则一次拉取就把嵌入/语音模型洗回对话模型（从聊天菜单冒出来，
		// 或让知识库、语音入口突然失效）。
		if local, ok := p.ModelByID(r.ID); ok {
			if local.IsEmbedding() {
				r.Kind = config.ModelKindEmbedding
			} else if local.IsTranscription() {
				r.Kind = config.ModelKindTranscription
			}
		}
		out = append(out, r)
	}
	for _, local := range p.Models {
		if seen[local.ID] || local.IsChatModel() {
			continue
		}
		// 远端目录不列专用模型（网关常见）：本地标记过的嵌入与语音模型
		// 必须原样保留，不能因为「远端没有」就删掉。
		out = append(out, local)
	}
	p.Models = out
	return p
}

// KnowledgeScopeForSession 导出给宿主注入 Runtime（等价于 knowledgeScopeForSession）。
func (app *ChatApp) KnowledgeScopeForSession(sessionID string) []string {
	return app.knowledgeScopeForSession(sessionID)
}

// OpenKnowledgeSettings 打开当前知识库的参数编辑弹窗，并用库的实际值填充。
func (app *ChatApp) OpenKnowledgeSettings() {
	base := app.knowledgeBaseByID(app.KnowledgePage.SelectedBaseID)
	if base == nil {
		return
	}
	// 表单容器惰性创建：form.Field 用它保存每帧的 touched/error 状态。
	if app.KnowledgePage.KnowledgeSettingsForm == nil {
		app.KnowledgePage.KnowledgeSettingsForm = form.New(struct{}{})
	}
	app.KnowledgePage.SettingsDraft = knowledgeBaseSettingsDraft{
		Name:         base.Name,
		Description:  base.Description,
		TopK:         strconv.Itoa(base.TopK),
		Threshold:    strconv.FormatFloat(base.Threshold, 'g', -1, 64),
		ChunkSize:    strconv.Itoa(base.ChunkSize),
		ChunkOverlap: strconv.Itoa(base.ChunkOverlap),
	}
}

// SaveKnowledgeSettings 校验并保存参数；分块参数变化会让新导入按新口径切分，
// 已有条目不变（重新索引只重算向量，不重新分块）。
func (app *ChatApp) SaveKnowledgeSettings() {
	base := app.knowledgeBaseByID(app.KnowledgePage.SelectedBaseID)
	if base == nil || app.Knowledge == nil {
		return
	}
	d := &app.KnowledgePage.SettingsDraft
	if strings.TrimSpace(d.Name) == "" {
		d.Error = locales.KnowledgePageSettingsNameRequired()
		return
	}
	topK, err := strconv.Atoi(strings.TrimSpace(d.TopK))
	if err != nil || topK <= 0 || topK > 50 {
		d.Error = locales.KnowledgePageSettingsTopKInvalid()
		return
	}
	threshold, err := strconv.ParseFloat(strings.TrimSpace(d.Threshold), 64)
	if err != nil || threshold < 0 || threshold > 1 {
		d.Error = locales.KnowledgePageSettingsThresholdInvalid()
		return
	}
	chunkSize, err := strconv.Atoi(strings.TrimSpace(d.ChunkSize))
	if err != nil || chunkSize < 64 {
		d.Error = locales.KnowledgePageSettingsChunkSizeInvalid()
		return
	}
	chunkOverlap, err := strconv.Atoi(strings.TrimSpace(d.ChunkOverlap))
	if err != nil || chunkOverlap < 0 || chunkOverlap >= chunkSize {
		d.Error = locales.KnowledgePageSettingsOverlapInvalid()
		return
	}

	patch := knowledge.BasePatch{
		Name:         &d.Name,
		Description:  &d.Description,
		TopK:         &topK,
		Threshold:    &threshold,
		ChunkSize:    &chunkSize,
		ChunkOverlap: &chunkOverlap,
	}
	if _, err := app.Knowledge.UpdateBase(context.Background(), base.ID, patch); err != nil {
		d.Error = locales.KnowledgePageSaveFailed(err.Error())
		return
	}
	app.ReloadKnowledgeBases()
	app.toastSuccess(locales.KnowledgePageSettingsSaved())
}

// OpenKnowledgeCitation 打开一条引用：展示条目全文并标注被引用的片段。
//
// 引用 ID 是分块而不是条目，所以先按分块反查条目。只展示片段本身会丢掉
// 上下文（用户看不出这句话在原文哪一节），因此打开全文并在开头给出
// 片段位置与内容摘要；条目已被删除时给一行提示而不是静默失败。
func (app *ChatApp) OpenKnowledgeCitation(chunkID string) {
	if app.Knowledge == nil || strings.TrimSpace(chunkID) == "" {
		return
	}
	chunk, err := app.Knowledge.ChunkByID(context.Background(), chunkID)
	if err != nil {
		app.KnowledgePage.Notice = locales.KnowledgePageCitationGone()
		app.KnowledgePage.NoticeIsError = true
		return
	}
	item, err := app.Knowledge.ReadItem(context.Background(), chunk.ItemID)
	if err != nil {
		app.KnowledgePage.Notice = locales.KnowledgePageLoadCitationItemFailed(err.Error())
		app.KnowledgePage.NoticeIsError = true
		return
	}
	// 头部给出片段定位与原文，正文保留全文供用户看上下文。
	header := locales.KnowledgePageCitationHeader(chunk.Index, chunk.CharStart, chunk.CharEnd)
	content := fmt.Sprintf("%s\n\n> %s\n\n---\n\n%s", header, chunk.Text, item.Content)
	app.OpenFileTab("knowledge://"+item.ID+"/"+item.Title+"#chunk"+strconv.Itoa(chunk.Index), content)
}
