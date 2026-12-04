// Package modelcatalog 提供内嵌的模型能力目录：在没有远端元数据时，
// 按 models.dev 快照与家族规则推断模型的思考能力。
//
// 为什么需要它：`/models` 目录接口不提供思考档位（OpenAI 只回 id/owned_by，
// Anthropic 只回 id/display_name，标准 OneAPI/NewAPI 更少）。所有同类 agent
// 都自带模型知识库，而不是指望供应商声明。详见
// docs/config/model-catalog-spec.md。
//
// 三条硬约束：
//   - 不伪造：目录与规则都不认识就不给结论，返回 ModeUnknown；
//   - 不覆盖：本包只给结论，不做合并——合并策略在调用方，因为那里同时要尊重手填值；
//   - 不发无效字段：toggle 形态的 "enabled" 绝不能落进 reasoning_effort。
//
// 本包刻意不 import internal/config：config 需要调用本包做补全，
// 反向依赖会形成循环。档位归一化因此在本包内部实现（catalog 的档位值本来就
// 是 models.dev 的规范取值，不需要 config 的别名表）。
package modelcatalog

import (
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
)

// snapshotGzip 是构建期由 scripts/gen-model-catalog.mjs 生成的 models.dev 精简快照。
// 产物提交进仓库，因此运行期完全离线；`make catalog` 只在需要更新时跑。
//
//go:embed catalog.json.gz
var snapshotGzip []byte

// 能力形态（与 config.ModelSpec.ReasoningMode 取值一致）。
const (
	// ModeUnknown 表示没有结论：既不知道能不能思考，也不知道怎么调。
	ModeUnknown = ""
	// ModeNone 表示模型不可思考。
	ModeNone = "none"
	// ModeToggle 表示只能开关，没有强度档位。
	ModeToggle = "toggle"
	// ModeLevels 表示可按强度档位调节。
	ModeLevels = "levels"
	// ModeBudget 表示只能给 token 预算（Anthropic 旧模型、Qwen）。
	ModeBudget = "budget"
	// ModeAlways 表示始终思考、既不可关闭也不可调档。
	ModeAlways = "always"
)

// 结论来源（与 config.ModelSpec.ReasoningSource 取值一致）。
const (
	SourceProvider = "provider" // /models 显式声明
	SourceCatalog  = "catalog"  // models.dev 快照
	SourceRule     = "rule"     // 家族正则规则
	SourceManual   = "manual"   // 用户手填
)

// LevelEnabled 是 toggle 形态的「开启」取值。它不是强度档位，
// 请求层必须把它翻译成 thinking/开关字段而不是 reasoning_effort。
const LevelEnabled = "enabled"

// Reasoning 是一次查找得到的思考能力结论。
type Reasoning struct {
	// Mode 是能力形态，取 Mode* 之一；ModeUnknown 表示无结论。
	Mode string
	// Levels 是可选档位（已按强度排序）。toggle 形态为 ["none","enabled"]。
	Levels []string
	// Source 是结论来源，取 Source* 之一。
	Source string
	// Hit 说明命中了什么（"provider/model" 或规则名），用于排障与徽标 tooltip。
	Hit string
}

// Known 判断是否拿到了结论（区别于「查不到」）。
func (r Reasoning) Known() bool { return r.Mode != ModeUnknown }

// Snapshot 是快照文件的顶层结构。
type Snapshot struct {
	GeneratedAt string              `json:"generatedAt"`
	Source      string              `json:"source"`
	Providers   map[string]Provider `json:"providers"`
}

// Provider 是快照里的一家供应商。
type Provider struct {
	Name   string           `json:"name"`
	Models map[string]Model `json:"models"`
}

// Model 是快照里的单个模型，字段与生成脚本输出一一对应。
//
// 所有字段都可缺失：快照是第三方数据，schema 标 experimental，
// 缺字段必须按「未知」处理而不是零值当真值。
type Model struct {
	Name    string `json:"name,omitempty"`
	Context int    `json:"context,omitempty"`
	Output  int    `json:"output,omitempty"`
	Image   bool   `json:"image,omitempty"`
	// ImageOutput 表示输出模态含 image（模型能在回复里直接出图）。
	// 与 Image（输入模态）独立：看图与出图是两条能力。
	ImageOutput bool   `json:"imageOutput,omitempty"`
	Tools       bool   `json:"tools,omitempty"`
	Reasoning   *Cap   `json:"reasoning,omitempty"`
	Canonical   string `json:"canonical,omitempty"`
	Status      string `json:"status,omitempty"`
}

// Cap 是模型的思考能力声明。
type Cap struct {
	// Toggle 表示可开关。
	Toggle bool `json:"toggle,omitempty"`
	// Effort 是可调档位；存在即表示支持按强度调节。
	Effort []string `json:"effort,omitempty"`
	// Budget 存在表示支持 token 预算。
	Budget *Budget `json:"budget,omitempty"`
	// Uncontrolled 表示「会思考但不可控」，与「压根不会思考」是两件事。
	Uncontrolled bool `json:"uncontrolled,omitempty"`
}

// Budget 是预算的上下界（token）。
type Budget struct {
	Min int `json:"min,omitempty"`
	Max int `json:"max,omitempty"`
}

var (
	loadOnce sync.Once
	loaded   *index
	loadErr  error
)

// 快照在包里只加载一次：解析 1.4MB JSON 约几十毫秒，但每次拉模型列表都做一遍
// 没有意义，且用户可能在多个入口同时触发补全。
func load() (*index, error) {
	loadOnce.Do(func() {
		loaded, loadErr = parseIndex(snapshotGzip)
	})
	return loaded, loadErr
}

// SnapshotInfo 返回快照的生成日期与来源，供设置页展示「目录有多新」。
// 加载失败时返回空串。
func SnapshotInfo() (generatedAt, source string) {
	idx, err := load()
	if err != nil || idx == nil {
		return "", ""
	}
	return idx.generatedAt, idx.source
}

// Counts 返回快照里的供应商与模型数量，用于设置页与排障。
func Counts() (providers, models int) {
	idx, err := load()
	if err != nil || idx == nil {
		return 0, 0
	}
	return idx.providerCount, idx.modelCount
}

// AliasFor 返回 CoFellow 供应商 ID 在快照里的对应 ID（无别名时返回自身，
// custom-* 返回空）。设置页「目录里有这些模型」的对照需要它。
func AliasFor(providerID string) string {
	return resolveProvider(providerID)
}

// Lookup 查找某供应商下的某模型的思考能力。
//
// providerID 用 CoFellow 的供应商 ID（可能带 custom- 前缀或根本不在快照里）；
// modelID 是调用接口时的 model 字段原值。查不到返回零值 Reasoning（Mode 为空）。
//
// 顺序是「供应商精确 → 家族规则 → 全局归一化」，不是「供应商精确 → 全局归一化 → 规则」：
// 归一化索引是跨供应商的模糊匹配，快照里同一型号在第三方中转上的声明常常与
// 第一方不一致（例如 mimo-v2-flash 在四个中转那里都是 uncontrolled，而原版
// ZCode 的第一方规则是可开关）。规则表是按第一方文档整理的，更值得先信。
func Lookup(providerID, modelID string) Reasoning {
	if r, ok := lookupProviderModel(providerID, modelID); ok {
		return r
	}
	if r := RuleLookup(modelID); r.Known() {
		return r
	}
	if r, ok := lookupNormalized(modelID); ok {
		return r
	}
	return Reasoning{}
}

// ImageSupported 判断某供应商下的模型是否支持图片输入（视觉）。
//
// 查找顺序：供应商精确 → 全局归一化（要求候选结论一致）。查不到按不支持处理：
// 把图片塞给纯文本模型会直接 400，宁可少发图也不能让整轮请求失败。
func ImageSupported(providerID, modelID string) bool {
	idx, err := load()
	if err != nil || idx == nil {
		return false
	}
	if m, ok := idx.providerModelEntry(providerID, modelID); ok {
		return m.Image
	}
	if image, ok := idx.normalizedImage(modelID); ok {
		return image
	}
	return false
}

// ImageOutputSupported 判断某供应商下的模型是否能在对话响应里直接产出图片。
//
// 查找顺序：供应商精确 → 家族规则 → 全局归一化。查不到按不支持处理：
// 把 modalities 塞给不认识的模型会让部分 OpenAI 兼容端点直接 400。
func ImageOutputSupported(providerID, modelID string) bool {
	idx, err := load()
	if err != nil || idx == nil {
		if ruleImageOutput(modelID) {
			return true
		}
		return false
	}
	if m, ok := idx.providerModelEntry(providerID, modelID); ok {
		return m.ImageOutput
	}
	if ruleImageOutput(modelID) {
		return true
	}
	if image, ok := idx.normalizedImageOutput(modelID); ok {
		return image
	}
	return false
}

// ImageGenerationSupported 判断模型是否只能通过独立图片端点使用。
//
// 与 ImageOutputSupported 互斥：前者是「没有对话接口的纯图片模型」，
// 后者是「能在对话回复里出图」。命中纯图片规则即返回 true；目录快照不
// 区分这两类能力，因此这里只信任家族规则与用户的显式配置（调用方合并）。
func ImageGenerationSupported(providerID, modelID string) bool {
	return ruleImageGeneration(modelID)
}

// ProviderModels 返回某供应商在快照里的全部模型 ID，供设置页做
// 「目录里有但我没拉取到」的对照展示。
func ProviderModels(providerID string) []string {
	idx, err := load()
	if err != nil || idx == nil {
		return nil
	}
	return idx.providerModelIDs(providerID)
}

// parseIndex 解析 gzip 快照并建立索引。
//
// 索引两条：按供应商别名的精确索引、按归一化 id 的全局索引
// （同键多结论时丢弃，避免误判）。
func parseIndex(raw []byte) (*index, error) {
	r, err := gzip.NewReader(strings.NewReader(string(raw)))
	if err != nil {
		return nil, fmt.Errorf("解压模型目录快照: %w", err)
	}
	defer r.Close()

	dec := json.NewDecoder(io.LimitReader(r, 64<<20))
	var snap Snapshot
	if err := dec.Decode(&snap); err != nil {
		return nil, fmt.Errorf("解析模型目录快照: %w", err)
	}
	if len(snap.Providers) == 0 {
		return nil, fmt.Errorf("模型目录快照为空")
	}

	idx := &index{
		generatedAt:    snap.GeneratedAt,
		source:         snap.Source,
		providerCount:  len(snap.Providers),
		providerModels: make(map[string]map[string]Model, len(snap.Providers)*2),
		normalized:     make(map[string][]normalizedEntry, 8192),
	}
	for pid, p := range snap.Providers {
		// 每家供应商在索引里同时挂原始 id 与别名：用户配置里的 ID 可能是
		// CoFellow 预设名（zhipu），而快照里叫 zhipuai。
		idx.providerModels[pid] = p.Models
		for _, alias := range providerAliases(pid) {
			if _, exists := idx.providerModels[alias]; exists {
				continue
			}
			idx.providerModels[alias] = p.Models
		}
		for mid, m := range p.Models {
			idx.modelCount++
			key := normalizeModelID(mid)
			if key != "" {
				idx.normalized[key] = append(idx.normalized[key], normalizedEntry{
					provider: pid, modelID: mid, model: m,
				})
			}
			if m.Canonical != "" {
				if ckey := normalizeModelID(m.Canonical); ckey != "" && ckey != key {
					idx.normalized[ckey] = append(idx.normalized[ckey], normalizedEntry{
						provider: pid, modelID: mid, model: m,
					})
				}
			}
		}
	}
	return idx, nil
}

type index struct {
	generatedAt    string
	source         string
	providerCount  int
	modelCount     int
	providerModels map[string]map[string]Model
	normalized     map[string][]normalizedEntry
}

type normalizedEntry struct {
	provider string
	modelID  string
	model    Model
}

// decodeAll 供测试直接拿到整个快照（生产路径走 parseIndex + 索引）。
func decodeAll(raw []byte) (*Snapshot, error) {
	r, err := gzip.NewReader(strings.NewReader(string(raw)))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	var snap Snapshot
	if err := json.NewDecoder(io.LimitReader(r, 64<<20)).Decode(&snap); err != nil {
		return nil, err
	}
	return &snap, nil
}
