package ui

import (
	"strings"

	"liyp.cc/cofellow/internal/config"
)

// 本文件集中「模型标签怎么显示」的判定。
//
// 演进（2026-11-19 两次反馈）：
//   1. 第一版：设置页显示 model.ID，胶囊显示 DisplayName()，同名模型在胶囊上分不出来；
//   2. 第一次修复：撞名时追加供应商名（`glm-4.6 · Z.ai`）；
//   3. 用户反馈：**同一个供应商内部也可能有同名模型**，加供应商名仍然不够，
//      要求一律直接显示 ID。
//
// 现在的规则很简单：胶囊与模型列表的主标签一律用 model.ID。
// ID 是供应商侧的唯一标识，天然不会撞名；DisplayName 只在设置页作为辅助说明。

// modelLabel 返回模型主标签：一律用模型 ID。
//
// 为什么不再回落到 DisplayName：远端 /models 返回的 display_name 可能被供应商
// 重复使用（同一家内部都存在），任何「名字 + 来源」的组合都可能再次撞名；
// 而 ID 是请求里真正发给供应商的那个字段，用户看到它就能确认实际在用哪个模型。
func modelLabel(modelID string) string {
	return strings.TrimSpace(modelID)
}

// modelLabelWithID 用于需要「名字 + ID」并列的场合（设置页辅助说明）。
// 展示名与 ID 相同时只返回 ID，避免重复。
func modelLabelWithID(m config.ModelSpec) (label, sub string) {
	id := modelLabel(m.ID)
	display := strings.TrimSpace(m.Name)
	if display == "" || display == id {
		return id, ""
	}
	return id, display
}

// uniqueModelLabel 保留旧签名供既有调用点使用，但语义已收敛为「一律 ID」。
//
// Deprecated: 仅为兼容胶囊（applySelectionToState）现有调用；新代码直接用 modelLabel。
func uniqueModelLabel(cfg *config.AppConfig, providerID, modelID, base string) string {
	_ = cfg
	_ = providerID
	_ = base
	return modelLabel(modelID)
}

// uniqueModelLabelFrom 同上，保留给模型列表行使用。
//
// Deprecated: 新代码直接用 modelLabel。
func uniqueModelLabelFrom(providers []config.ProviderConfig, providerID, modelID, base string) string {
	_ = providers
	_ = providerID
	_ = base
	return modelLabel(modelID)
}

// findProvider 按 ID 查供应商，找不到返回 nil。
func findProvider(providers []config.ProviderConfig, id string) *config.ProviderConfig {
	for i := range providers {
		if providers[i].ID == id {
			return &providers[i]
		}
	}
	return nil
}
