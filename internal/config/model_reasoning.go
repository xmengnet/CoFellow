package config

import (
	"strings"

	"liyp.cc/cofellow/pkg/modelcatalog"
)

// 本文件实现「思考能力自动补全」：把内嵌目录的结论补进 ModelSpec，
// 但**永远不覆盖**已有值。
//
// 三条规则（来自 docs/config/model-catalog-spec.md §2）：
//  1. 手填/显式配置是权威：只有字段为空时才补。
//  2. 补全只发生在「目录有结论」时；查不到就什么都不做。
//  3. 补全结果带来源标记（ReasoningSource），让 UI 能说清这组档位是
//     供应商声明的、models.dev 查到的，还是按型号规则推断的。

// EnrichReasoning 遍历全部供应商，给缺档位的模型补上思考能力结论。
// 返回补全的模型数，供排障与测试观察。
//
// 只补空字段：用户手填过的档位、供应商显式声明的档位都原样保留。
func (c *AppConfig) EnrichReasoning() int {
	if c == nil {
		return 0
	}
	n := 0
	for i := range c.Providers {
		p := &c.Providers[i]
		for j := range p.Models {
			if EnrichModelReasoning(p.ID, &p.Models[j]) {
				n++
			}
		}
	}
	return n
}

// EnrichModelReasoning 给一个模型补上思考能力/档位，返回是否发生了变化。
//
// 这是唯一入口：加载配置、刷新模型列表、导入预设都走它，
// 避免出现「设置页能补、重启后丢失」这类只在单一路径生效的补丁。
//
// 分两种情况：
//   - 已有档位 → 只补形态（历史配置与内置预设都没写 ReasoningMode，
//     缺形态会让前端不知道该画滑杆还是开关）；手填档位本身不动。
//   - 没有档位 → 走目录/规则补全档位与形态。
func EnrichModelReasoning(providerID string, model *ModelSpec) bool {
	if model == nil {
		return false
	}

	// 已有档位：只回推形态，不改档位。内置预设（reasoningLMH）与用户历史
	// 配置都属于这一类——档位是真实的，缺的只是「怎么渲染」。
	if len(model.ReasoningLevels) > 0 {
		if model.ReasoningMode == "" {
			model.ReasoningMode = EffectiveReasoningMode(*model)
			return true
		}
		return false
	}

	got := modelcatalog.Lookup(providerID, model.ID)
	if !got.Known() {
		return false
	}

	changed := false
	if got.Mode == modelcatalog.ModeNone {
		// 明确不可思考：不写档位，只记形态，避免 UI 反复回落到「未知」。
		// 目录不会给出 none（它用「没有 reasoning 字段」表达），这条留给规则层未来使用。
		model.ReasoningMode = ModelReasoningModeNone
	} else {
		model.ReasoningLevels = cloneLevels(got.Levels)
		model.ReasoningMode = got.Mode
		changed = true
	}
	if got.Source != "" && model.ReasoningSource != got.Source {
		model.ReasoningSource = got.Source
		changed = true
	}
	return changed
}

// cloneLevels 复制档位切片。共享底层数组会让一次编辑写穿到目录常量，
// 表现为「改了一个模型的档位，别的模型也跟着变」。
func cloneLevels(levels []string) []string {
	if len(levels) == 0 {
		return nil
	}
	return append([]string(nil), levels...)
}

// 思考能力形态取值，与 modelcatalog 的 Mode* 常量保持一致。
//
// 在这里再定义一份是为了让 config 包（磁盘 schema 与 UI 的事实源）
// 不 import modelcatalog：反向依赖会让 config 变成目录包的上级，
// 而实际关系是 config 调用 catalog。
const (
	ModelReasoningModeNone   = "none"
	ModelReasoningModeToggle = "toggle"
	ModelReasoningModeLevels = "levels"
	ModelReasoningModeBudget = "budget"
	ModelReasoningModeAlways = "always"
)

// 结论来源取值，与 modelcatalog 的 Source* 常量保持一致。
const (
	ReasoningSourceProvider = "provider"
	ReasoningSourceCatalog  = "catalog"
	ReasoningSourceRule     = "rule"
	ReasoningSourceManual   = "manual"
)

// EffectiveReasoningMode 推断某个模型的实际能力形态。
//
// ReasoningMode 为空时按档位列表回推，保证历史配置（改造前没有该字段）
// 与改造后行为一致：
//   - 无档位 → "none"（不支持）
//   - 档位是 none/enabled 两档 → "toggle"
//   - 其余有档位 → "levels"
//
// 这个回推只用于「怎么渲染 UI」与「怎么下发字段」，不会写回配置。
func EffectiveReasoningMode(m ModelSpec) string {
	if mode := strings.TrimSpace(m.ReasoningMode); mode != "" {
		return mode
	}
	levels := m.ReasoningLevels
	if len(levels) == 0 {
		return ModelReasoningModeNone
	}
	if len(levels) == 2 && hasLevel(levels, ReasoningNone) && hasLevel(levels, "enabled") {
		return ModelReasoningModeToggle
	}
	if len(levels) == 1 && hasLevel(levels, "enabled") {
		return ModelReasoningModeAlways
	}
	return ModelReasoningModeLevels
}

// hasLevel 判断档位列表中是否有某个值（大小写不敏感）。
func hasLevel(levels []string, want string) bool {
	for _, level := range levels {
		if normalizeReasoningLevelValue(level) == want {
			return true
		}
	}
	return false
}

// IsToggleLevel 判断某个档位值是否是 toggle 形态的开关值（而非强度）。
//
// "enabled" 不是强度档位。请求层必须据此走开关字段，
// 绝不能把它塞进 reasoning_effort —— 严格校验的上游会直接 400。
//
// on/true/1 等写法一并认：供应商与手填配置里都出现过，
// 归一化时它们已经收敛成 "enabled"，这里再做一次等价判断是为了
// 让调用方不必先归一化。
func IsToggleLevel(level string) bool {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "enabled", "on", "true", "1":
		return true
	}
	return false
}
