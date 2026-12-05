package ui

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/knowledge"
)

// KnowledgeSettingsUIState 是「设置 → 知识库」分区的瞬时 UI 状态。
// 它不持久化：真正落盘的是 config.Knowledge；这里只保存下拉选中、探查结果
// 与输入框草稿等「当前这一屏」的东西。
type KnowledgeSettingsUIState struct {
	// 供应商与嵌入模型选择。
	Providers       []config.ProviderConfig
	ProviderID      string
	EmbedCandidates []config.ModelSpec
	EmbedModel      string
	// lastProviderID 用于检测供应商切换后是否需要重算候选模型。
	lastProviderID string

	// 嵌入模型保存流程状态。
	EmbedBusy  bool
	EmbedError string

	// 默认分块/检索参数（字符串草稿，保存时统一解析校验，避免边输边格式化推走光标）。
	ChunkSize     string
	ChunkOverlap  string
	TopK          string
	Threshold     string
	ChunkStrategy string
	ChunkSeparator string

	// 重排模型（属于本页「保存」提交的表单字段）。
	RerankModel string
	RerankPath  string

	// 保存反馈。
	SaveMessage string
	SaveIsError bool
}

// newKnowledgeSettingsUIState 从配置装配一屏新的知识库设置状态。
// 数值字段用「实际生效值」预填（缺省回落到内置默认），用户不会面对空白框。
func newKnowledgeSettingsUIState(cfg *config.AppConfig) KnowledgeSettingsUIState {
	st := KnowledgeSettingsUIState{}
	if cfg != nil {
		st.Providers = cfg.Providers
		st.ProviderID = strings.TrimSpace(cfg.Knowledge.ProviderID)
		if st.ProviderID == "" {
			st.ProviderID = strings.TrimSpace(cfg.Selection.ProviderID)
		}
		st.EmbedModel = strings.TrimSpace(cfg.Knowledge.Model)
		st.EmbedCandidates = withCurrentEmbedding(embeddingCandidates(cfg, st.ProviderID), st.EmbedModel)
		st.RerankModel = strings.TrimSpace(cfg.Knowledge.RerankModel)
		st.RerankPath = strings.TrimSpace(cfg.Knowledge.RerankPath)
	}
	// 供应商兜底：选中项不可用时落到第一个可用供应商。
	if st.ProviderID == "" || !knowledgeProviderUsable(st.Providers, st.ProviderID) {
		st.ProviderID = knowledgeFirstUsableProvider(st.Providers)
	}
	st.lastProviderID = st.ProviderID
	if st.RerankPath == "" {
		st.RerankPath = "/rerank"
	}

	// 默认参数按实际生效值预填。
	st.ChunkSize = strconv.Itoa(knowledgeEffectiveChunkSize(cfg))
	st.ChunkOverlap = strconv.Itoa(knowledgeEffectiveChunkOverlap(cfg))
	st.TopK = strconv.Itoa(knowledgeEffectiveTopK(cfg))
	st.Threshold = strconv.FormatFloat(knowledgeEffectiveThreshold(cfg), 'g', -1, 64)
	st.ChunkStrategy = knowledgeEffectiveStrategy(cfg)
	st.ChunkSeparator = knowledgeEffectiveSeparator(cfg)
	return st
}

// knowledgeProviderUsable 报告某供应商是否可作为嵌入来源（存在、启用、有接口地址）。
func knowledgeProviderUsable(providers []config.ProviderConfig, id string) bool {
	for _, p := range providers {
		if p.ID == id {
			return !p.Disabled && strings.TrimSpace(p.BaseURL) != ""
		}
	}
	return false
}

// knowledgeFirstUsableProvider 返回第一个可用供应商 ID；没有则空串。
func knowledgeFirstUsableProvider(providers []config.ProviderConfig) string {
	for _, p := range providers {
		if !p.Disabled && strings.TrimSpace(p.BaseURL) != "" {
			return p.ID
		}
	}
	return ""
}

// ---- 生效默认值（缺省回落到包级常量）----

func knowledgeEffectiveChunkSize(cfg *config.AppConfig) int {
	if cfg != nil && cfg.Knowledge.DefaultChunkSize > 0 {
		return cfg.Knowledge.DefaultChunkSize
	}
	return knowledge.DefaultChunkSize
}

func knowledgeEffectiveChunkOverlap(cfg *config.AppConfig) int {
	if cfg != nil && cfg.Knowledge.DefaultChunkOverlap > 0 {
		return cfg.Knowledge.DefaultChunkOverlap
	}
	return knowledge.DefaultChunkOverlap
}

func knowledgeEffectiveTopK(cfg *config.AppConfig) int {
	if cfg != nil && cfg.Knowledge.DefaultTopK > 0 {
		return cfg.Knowledge.DefaultTopK
	}
	return knowledge.DefaultTopK
}

func knowledgeEffectiveThreshold(cfg *config.AppConfig) float64 {
	if cfg != nil {
		return cfg.Knowledge.DefaultThreshold
	}
	return 0
}

func knowledgeEffectiveStrategy(cfg *config.AppConfig) string {
	if cfg != nil && strings.TrimSpace(cfg.Knowledge.ChunkStrategy) != "" {
		return strings.TrimSpace(cfg.Knowledge.ChunkStrategy)
	}
	return knowledge.DefaultChunkStrategy
}

func knowledgeEffectiveSeparator(cfg *config.AppConfig) string {
	if cfg != nil && cfg.Knowledge.ChunkSeparator != "" {
		return cfg.Knowledge.ChunkSeparator
	}
	return "\n\n"
}

// renderSettingsKnowledge 「设置 → 知识库」整页。
func (app *ChatApp) renderSettingsKnowledge(c *ui.Context, tk *theme.Tokens) {
	app.settingsScrollBody(c, func() {
		settingsPageIntro(c, "知识库",
			"管理知识库的嵌入与重排模型，以及新建知识库时的默认分块/检索参数。"+
				"这些是全局设置；单个库的细节可在知识库页的「本库参数」里覆盖。")

		app.renderKnowledgeEmbedGroup(c, tk)
		app.renderKnowledgeRerankGroup(c, tk)
		app.renderKnowledgeDefaultsGroup(c, tk)
		app.renderKnowledgeStorageGroup(c, tk)
		app.renderKnowledgeSaveBar(c, tk)
	})
}

// renderKnowledgeEmbedGroup 嵌入模型分组：供应商 + 嵌入模型 + 测试并保存/关闭。
func (app *ChatApp) renderKnowledgeEmbedGroup(c *ui.Context, tk *theme.Tokens) {
	st := &app.SettingsDraft.KnowledgeUI

	settingsCardGroup(c, tk, "嵌入模型",
		"配置后知识库从纯全文检索升级为「BM25 + 向量」混合检索；不配置也能正常使用。", func() {
			settingsCardRow(c, "供应商",
				"嵌入模型使用的连接信息，来自「模型设置」里已配置的供应商。", func() {
					opts := make([]field.SelectOption, 0, len(st.Providers))
					for _, p := range st.Providers {
						if p.Disabled {
							continue
						}
						opts = append(opts, field.SelectOption{Value: p.ID, Label: p.Name})
					}
					field.Select(c, &st.ProviderID, field.SelectProps{
						Options: opts, Placeholder: "选择供应商",
						Variant: field.InputOutlined, Size: formFieldSize,
					}).Width(240)
					// 供应商切换后重算候选嵌入模型（不自动网络探查，交给模型设置的「获取列表」）。
					if st.ProviderID != st.lastProviderID {
						st.lastProviderID = st.ProviderID
						cfg, err := config.LoadConfig()
						if err == nil && cfg != nil {
							st.EmbedCandidates = embeddingCandidates(cfg, st.ProviderID)
						} else {
							st.EmbedCandidates = nil
						}
						st.EmbedModel = ""
					}
				})

			settingsCardDivider(c, tk)

			settingsCardRow(c, "嵌入模型",
				"选一个已标记为嵌入的模型；没有可选时先到「模型设置」给模型勾上「嵌入模型」。", func() {
					candidates := withCurrentEmbedding(st.EmbedCandidates, st.EmbedModel)
					if len(candidates) == 0 {
						var empty string
						field.Select(c, &empty, field.SelectProps{
							Placeholder: "暂无可选项", Disabled: true,
							Variant: field.InputOutlined, Size: formFieldSize,
						}).Width(240)
						return
					}
					opts := make([]field.SelectOption, 0, len(candidates))
					for _, m := range candidates {
						label := m.ID
						if name := strings.TrimSpace(m.Name); name != "" && name != m.ID {
							label = m.ID + "  (" + name + ")"
						}
						opts = append(opts, field.SelectOption{Value: m.ID, Label: label})
					}
					field.Select(c, &st.EmbedModel, field.SelectProps{
						Options: opts, Placeholder: "选择嵌入模型",
						Variant: field.InputOutlined, Size: formFieldSize,
					}).Width(240)
				})

			settingsCardDivider(c, tk)

			settingsCardRow(c, "操作",
				"「测试并保存」会先验证模型可用性，失败不会写盘；「关闭嵌入」让知识库回到纯全文检索。", func() {
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						save := action.Button(c, "测试并保存", action.ButtonProps{Variant: action.Primary, Size: theme.Middle})
						if st.EmbedBusy || strings.TrimSpace(st.EmbedModel) == "" {
							save.Disabled(true)
						}
						if save.Clicked() {
							app.SaveKnowledgeEmbeddingSettings()
						}
						if action.Button(c, "关闭嵌入", action.ButtonProps{Variant: action.Text, Size: theme.Middle}).Clicked() {
							app.ClearKnowledgeEmbeddingSettings()
						}
					})
				})

			if st.EmbedBusy {
				settingsCardDivider(c, tk)
				settingsCardRow(c, "状态", "正在验证模型可用性…", func() {})
			}
			if st.EmbedError != "" {
				settingsCardDivider(c, tk)
				settingsCardRow(c, "错误", st.EmbedError, func() {})
			}
		})
}

// renderKnowledgeRerankGroup 重排模型分组：模型名 + 端点路径（随本页「保存」提交）。
func (app *ChatApp) renderKnowledgeRerankGroup(c *ui.Context, tk *theme.Tokens) {
	st := &app.SettingsDraft.KnowledgeUI

	settingsCardGroup(c, tk, "重排模型",
		"可选。配置后对召回结果做二次排序（OpenAI 兼容 /rerank）；留空则不做重排。", func() {
			settingsCardRow(c, "重排模型", "重排服务的模型名，例如 bge-reranker-v2-m3；留空表示关闭。", func() {
				field.Input(c, &st.RerankModel, field.InputProps{
					Variant: field.InputOutlined, Size: formFieldSize,
					Placeholder: "留空则不重排",
				}).Width(240)
			})
			settingsCardDivider(c, tk)
			settingsCardRow(c, "端点路径", "重排接口路径，默认 /rerank。", func() {
				field.Input(c, &st.RerankPath, field.InputProps{
					Variant: field.InputOutlined, Size: formFieldSize,
					Placeholder: "/rerank",
				}).Width(240)
			})
		})
}

// renderKnowledgeDefaultsGroup 默认分块与检索参数分组（只影响之后新建的库）。
func (app *ChatApp) renderKnowledgeDefaultsGroup(c *ui.Context, tk *theme.Tokens) {
	st := &app.SettingsDraft.KnowledgeUI

	settingsCardGroup(c, tk, "默认分块参数",
		"只影响之后新建的知识库；已有库的切分不受影响，仍需在库详情里单独调整。", func() {
			settingsCardRow(c, "分块大小", "tokens，至少 64。", func() {
				field.Input(c, &st.ChunkSize, field.InputProps{
					Variant: field.InputOutlined, Size: formFieldSize,
				}).Width(140)
			})
			settingsCardDivider(c, tk)
			settingsCardRow(c, "重叠", "tokens，必须小于分块大小。", func() {
				field.Input(c, &st.ChunkOverlap, field.InputProps{
					Variant: field.InputOutlined, Size: formFieldSize,
				}).Width(140)
			})
			settingsCardDivider(c, tk)
			settingsCardRow(c, "切分策略", "structured 按标题/代码围栏/段落切；delimiter 强制按分隔符切。", func() {
				field.Select(c, &st.ChunkStrategy, field.SelectProps{
					Options: []field.SelectOption{
						{Value: "structured", Label: "结构化（推荐）"},
						{Value: "delimiter", Label: "按分隔符"},
					},
					Variant: field.InputOutlined, Size: formFieldSize,
				}).Width(200)
			})
			settingsCardDivider(c, tk)
			settingsCardRow(c, "分隔符", "自定义断点，默认两个换行；留空沿用默认。", func() {
				field.Input(c, &st.ChunkSeparator, field.InputProps{
					Variant: field.InputOutlined, Size: formFieldSize,
					Placeholder: "\\n\\n",
				}).Width(200)
			})
		})

	settingsCardGroup(c, tk, "默认检索参数", "新库的默认 Top K 与相关性阈值；每库仍可单独覆盖。", func() {
			settingsCardRow(c, "Top K", "1~50，默认 6。", func() {
				field.Input(c, &st.TopK, field.InputProps{
					Variant: field.InputOutlined, Size: formFieldSize,
				}).Width(140)
			})
			settingsCardDivider(c, tk)
			settingsCardRow(c, "相关性阈值", "0~1，0 表示不过滤；仅在配置重排后生效。", func() {
				field.Input(c, &st.Threshold, field.InputProps{
					Variant: field.InputOutlined, Size: formFieldSize,
				}).Width(140)
			})
		})
}

// renderKnowledgeStorageGroup 存储与索引概览：DB 路径 + 当前检索模式 + 重建全部索引。
func (app *ChatApp) renderKnowledgeStorageGroup(c *ui.Context, tk *theme.Tokens) {
	modeLabel := "全文检索（BM25）"
	model := strings.TrimSpace(app.SettingsDraft.Knowledge.Model)
	if model != "" {
		modeLabel = "混合检索 · " + model
	}

	settingsCardGroup(c, tk, "存储与索引", "知识库数据保存在本地 SQLite，纯 Go 实现、不联网也能用。", func() {
		settingsCardInfoRow(c, tk, "数据库路径", config.KnowledgeDBPath(), func() {
			c.WriteClipboard(config.KnowledgeDBPath())
		})
		settingsCardDivider(c, tk)
		settingsCardRow(c, "当前检索模式", "配置嵌入模型后自动升级为混合检索。", func() {
			display.Text(c, modeLabel, display.TextProps{FontSize: FontBody, Rows: 1})
		})
		settingsCardDivider(c, tk)
		settingsCardRow(c, "重建全部索引",
			"换嵌入模型后旧向量不再参与检索；对全部知识库重建可让新模型覆盖所有资料。各库进度见知识库页。", func() {
				btn := action.Button(c, "重建全部", action.ButtonProps{Variant: action.Default, Size: theme.Middle})
				if app.Knowledge == nil || app.Knowledge.Embedder() == nil {
					btn.Disabled(true)
				}
				if btn.Clicked() {
					app.RebuildAllKnowledgeEmbeddings()
				}
			})
	})
}

// renderKnowledgeSaveBar 页面底部「保存」操作条：提交重排 + 默认参数。
func (app *ChatApp) renderKnowledgeSaveBar(c *ui.Context, tk *theme.Tokens) {
	st := &app.SettingsDraft.KnowledgeUI
	ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.End).Gap(12).Children(func() {
		if st.SaveMessage != "" {
			textType := display.TextSecondary
			if st.SaveIsError {
				textType = display.TextDanger
			}
			display.Text(c, st.SaveMessage, display.TextProps{FontSize: FontSmall, Type: textType})
		}
		if action.Button(c, "保存设置", action.ButtonProps{Variant: action.Primary, Size: theme.Middle}).Clicked() {
			app.SaveKnowledgeGlobalSettings()
		}
	})
}

// SaveKnowledgeGlobalSettings 校验并保存「重排模型 + 默认分块/检索参数」，然后热应用。
//
// 不包含嵌入模型：嵌入需要网络探查，走「测试并保存」独立流程。
// 任一字段非法时只更新内联错误，不写盘、不影响磁盘上的既有配置。
func (app *ChatApp) SaveKnowledgeGlobalSettings() {
	st := &app.SettingsDraft.KnowledgeUI

	chunkSize, err := strconv.Atoi(strings.TrimSpace(st.ChunkSize))
	if err != nil || chunkSize < 64 {
		st.SaveMessage = "分块大小必须是 ≥64 的整数"
		st.SaveIsError = true
		return
	}
	chunkOverlap, err := strconv.Atoi(strings.TrimSpace(st.ChunkOverlap))
	if err != nil || chunkOverlap < 0 || chunkOverlap >= chunkSize {
		st.SaveMessage = "重叠必须是非负整数且小于分块大小"
		st.SaveIsError = true
		return
	}
	topK, err := strconv.Atoi(strings.TrimSpace(st.TopK))
	if err != nil || topK <= 0 || topK > 50 {
		st.SaveMessage = "Top K 必须是 1~50 的整数"
		st.SaveIsError = true
		return
	}
	threshold, err := strconv.ParseFloat(strings.TrimSpace(st.Threshold), 64)
	if err != nil || threshold < 0 || threshold > 1 {
		st.SaveMessage = "相关性阈值必须是 0~1 之间的数字"
		st.SaveIsError = true
		return
	}

	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		cfg = config.DefaultConfig()
	}
	cfg.Knowledge.DefaultChunkSize = chunkSize
	cfg.Knowledge.DefaultChunkOverlap = chunkOverlap
	cfg.Knowledge.DefaultTopK = topK
	cfg.Knowledge.DefaultThreshold = threshold
	cfg.Knowledge.ChunkStrategy = strings.TrimSpace(st.ChunkStrategy)
	sep := st.ChunkSeparator
	if sep == "" {
		sep = "\n\n"
	}
	cfg.Knowledge.ChunkSeparator = sep
	cfg.Knowledge.RerankModel = strings.TrimSpace(st.RerankModel)
	cfg.Knowledge.RerankPath = strings.TrimSpace(st.RerankPath)

	if err := config.SaveConfig(cfg); err != nil {
		st.SaveMessage = fmt.Sprintf("保存失败：%v", err)
		st.SaveIsError = true
		return
	}

	app.mu.Lock()
	app.SettingsDraft.Knowledge = cfg.Knowledge
	app.mu.Unlock()

	app.applyKnowledgeConfigHot(cfg)
	st.SaveMessage = "已保存"
	st.SaveIsError = false
	app.toastSuccess("知识库设置已保存")
}

// SaveKnowledgeEmbeddingSettings 保存嵌入模型：写盘 → 热替换嵌入器 → 提示重建。
// 先 Probe 验证模型可用性，失败不写盘，避免「配置存了但永远检索不到向量」。
func (app *ChatApp) SaveKnowledgeEmbeddingSettings() {
	st := &app.SettingsDraft.KnowledgeUI
	model := strings.TrimSpace(st.EmbedModel)
	if model == "" {
		app.ClearKnowledgeEmbeddingSettings()
		return
	}
	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		cfg = config.DefaultConfig()
	}

	// 解析连接信息（优先供应商，其次手填）。
	probeCfg := cfg
	probeCfg.Knowledge.ProviderID = st.ProviderID
	probeCfg.Knowledge.Model = model
	probeCfg.Knowledge.BaseURL = ""
	probeCfg.Knowledge.APIKey = ""
	if p, ok := cfg.FindProvider(st.ProviderID); ok {
		probeCfg.Knowledge.BaseURL = p.BaseURL
		probeCfg.Knowledge.APIKey = p.APIKey
	}
	baseURL, apiKey, _, _ := probeCfg.ResolveKnowledgeEmbedding()
	if strings.TrimSpace(baseURL) == "" {
		st.EmbedError = "该供应商没有配置接口地址，请先在「模型设置」里填好 BaseURL"
		return
	}

	st.EmbedBusy = true
	st.EmbedError = ""
	probe := knowledge.EmbeddingConfig{BaseURL: baseURL, APIKey: apiKey, Model: model}
	providerID := st.ProviderID

	run := func() error {
		_, perr := knowledge.ProbeEmbedder(context.Background(), probe)
		return perr
	}
	finish := func(perr error) {
		st.EmbedBusy = false
		if perr != nil {
			st.EmbedError = fmt.Sprintf("嵌入模型不可用：%v", perr)
			return
		}
		ensureEmbeddingModelInConfig(cfg, providerID, model)
		cfg.Knowledge.ProviderID = providerID
		cfg.Knowledge.Model = model
		cfg.Knowledge.BaseURL = baseURL
		cfg.Knowledge.APIKey = apiKey
		if err := config.SaveConfig(cfg); err != nil {
			st.EmbedError = fmt.Sprintf("保存配置失败：%v", err)
			return
		}
		app.mu.Lock()
		app.SettingsDraft.Knowledge = cfg.Knowledge
		app.mu.Unlock()
		app.applyKnowledgeConfigHot(cfg)
		app.toastSuccess("嵌入模型已保存")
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

// ClearKnowledgeEmbeddingSettings 关闭嵌入：只清空嵌入相关字段，
// 保留重排模型与默认分块/检索参数（它们现在同住 config.Knowledge）。
func (app *ChatApp) ClearKnowledgeEmbeddingSettings() {
	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		cfg = config.DefaultConfig()
	}
	cfg.Knowledge.ProviderID = ""
	cfg.Knowledge.BaseURL = ""
	cfg.Knowledge.APIKey = ""
	cfg.Knowledge.Model = ""
	if err := config.SaveConfig(cfg); err != nil {
		app.SettingsDraft.KnowledgeUI.EmbedError = fmt.Sprintf("保存配置失败：%v", err)
		return
	}
	app.mu.Lock()
	app.SettingsDraft.Knowledge = cfg.Knowledge
	app.SettingsDraft.KnowledgeUI.EmbedModel = ""
	app.mu.Unlock()
	app.applyKnowledgeConfigHot(cfg)
	app.toastSuccess("已切换为纯全文检索")
}

// applyKnowledgeConfigHot 把配置里的嵌入/重排/默认参数热应用到运行时。
//
// 优先走宿主回调（Runtime 持有配置，会同时重建嵌入器、重排器与建库默认值）；
// 无宿主时（测试/无头）直接设置到服务上，保证行为一致。
func (app *ChatApp) applyKnowledgeConfigHot(cfg *config.AppConfig) {
	if app.OnKnowledgeEmbeddingChanged != nil {
		app.OnKnowledgeEmbeddingChanged()
		return
	}
	if app.Knowledge == nil || cfg == nil {
		return
	}
	if baseURL, apiKey, model, ok := cfg.ResolveKnowledgeEmbedding(); ok {
		app.Knowledge.SetEmbedder(knowledge.NewOpenAIEmbedder(knowledge.EmbeddingConfig{
			BaseURL: baseURL, APIKey: apiKey, Model: model,
		}))
	} else {
		app.Knowledge.SetEmbedder(nil)
	}
	if baseURL, apiKey, model, path, ok := cfg.ResolveKnowledgeRerank(); ok {
		app.Knowledge.SetReranker(knowledge.NewOpenAIReranker(knowledge.RerankConfig{
			BaseURL: baseURL, APIKey: apiKey, Model: model, Path: path,
		}))
	} else {
		app.Knowledge.SetReranker(nil)
	}
	app.Knowledge.SetCreateDefaults(knowledge.CreateDefaults{
		ChunkSize:    cfg.Knowledge.DefaultChunkSize,
		ChunkOverlap: cfg.Knowledge.DefaultChunkOverlap,
		TopK:         cfg.Knowledge.DefaultTopK,
		Threshold:    cfg.Knowledge.DefaultThreshold,
		Strategy:     cfg.Knowledge.ChunkStrategy,
		Separator:    cfg.Knowledge.ChunkSeparator,
	})
}

// RebuildAllKnowledgeEmbeddings 对全部知识库重建向量索引（后台串行执行）。
func (app *ChatApp) RebuildAllKnowledgeEmbeddings() {
	if app.Knowledge == nil || app.Knowledge.Embedder() == nil {
		return
	}
	bases, err := app.Knowledge.ListBases(context.Background())
	if err != nil || len(bases) == 0 {
		if err != nil {
			app.toast(feedback.ToastError, "重建失败", err.Error())
		}
		return
	}
	ids := make([]string, 0, len(bases))
	for _, b := range bases {
		ids = append(ids, b.ID)
	}
	app.toastSuccess("已开始重建全部知识库索引…")

	run := func() error {
		for _, id := range ids {
			if err := app.Knowledge.RebuildEmbeddings(context.Background(), id); err != nil {
				return err
			}
		}
		return nil
	}
	finish := func(err error) {
		if err != nil {
			app.toast(feedback.ToastError, "重建索引失败", err.Error())
			return
		}
		app.toastSuccess("全部知识库索引已重建")
	}
	if !app.asyncDispatcher {
		finish(run())
		return
	}
	go func() {
		rerr := run()
		app.Dispatcher(func() { finish(rerr) })
	}()
}

