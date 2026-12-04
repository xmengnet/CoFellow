package modelcatalog

import (
	"regexp"
	"strings"
)

// 本文件实现查找链的后半段：供应商别名、归一化 id、家族规则。

// providerAliasTable 把 CoFellow 的供应商 ID 映射到 models.dev 的 ID。
//
// 只登记「确认是同一家」的别名。不确认的一律不写：错误的别名会让
// openai/gpt-6-luna 的档位套到某个完全无关的中转上，比查不到更糟。
var providerAliasTable = map[string]string{
	"zhipu":        "zhipuai",
	"kimi":         "moonshotai",
	"xiaomimimo":   "xiaomi",
	"tencentcloud": "tencent-tokenhub",
}

// providerAliases 返回某快照供应商 ID 的全部别名（含自身），用于建立反向索引。
//
// 反向是必须的：用户配置里是 zhipu，快照里叫 zhipuai，两个方向都可能查。
func providerAliases(snapshotID string) []string {
	out := []string{snapshotID}
	for from, to := range providerAliasTable {
		if to == snapshotID {
			out = append(out, from)
		}
	}
	return out
}

// resolveProvider 把 CoFellow 侧供应商 ID 收敛成快照里的 ID。
//
// 返回空表示「不该按供应商查」：自定义供应商与快照里的任何一家都不是
// 同一个服务，只能走归一化 id 兜底，否则会把某个无关供应商的档位套上去。
func resolveProvider(id string) string {
	key := strings.ToLower(strings.TrimSpace(id))
	if key == "" || strings.HasPrefix(key, "custom-") {
		return ""
	}
	if alias, ok := providerAliasTable[key]; ok {
		return alias
	}
	return key
}

// lookupProviderModel 按「供应商 + 模型 ID」精确查找。
func lookupProviderModel(providerID, modelID string) (Reasoning, bool) {
	idx, err := load()
	if err != nil || idx == nil {
		return Reasoning{}, false
	}
	return idx.providerModel(providerID, modelID)
}

func (i *index) providerModel(providerID, modelID string) (Reasoning, bool) {
	resolved := resolveProvider(providerID)
	if resolved == "" {
		return Reasoning{}, false
	}
	models, ok := i.providerModels[resolved]
	if !ok {
		return Reasoning{}, false
	}
	// 先按原值查，再按小写查：快照里的 ID 大小写并不统一（GLM-5V-Turbo vs glm-5v-turbo）。
	if m, ok := models[strings.TrimSpace(modelID)]; ok {
		return reasoningOf(m, resolved+"/"+strings.TrimSpace(modelID))
	}
	lower := strings.ToLower(strings.TrimSpace(modelID))
	for id, m := range models {
		if strings.ToLower(id) == lower {
			return reasoningOf(m, resolved+"/"+id)
		}
	}
	return Reasoning{}, false
}

// providerModelIDs 返回某供应商在快照里的模型 ID 列表。
func (i *index) providerModelIDs(providerID string) []string {
	models, ok := i.providerModels[resolveProvider(providerID)]
	if !ok {
		return nil
	}
	out := make([]string, 0, len(models))
	for id := range models {
		out = append(out, id)
	}
	return out
}

// lookupNormalized 在全局归一化索引里查找，要求结论唯一。
func lookupNormalized(modelID string) (Reasoning, bool) {
	idx, err := load()
	if err != nil || idx == nil {
		return Reasoning{}, false
	}
	return idx.normalizedLookup(modelID)
}

func (i *index) normalizedLookup(modelID string) (Reasoning, bool) {
	key := normalizeModelID(modelID)
	if key == "" {
		return Reasoning{}, false
	}
	entries := i.normalized[key]
	if len(entries) == 0 {
		return Reasoning{}, false
	}

	// 同键多候选时必须全部结论一致才采纳。否则说明这个 id 在多家供应商下
	// 是不同模型（例如各家的 "flash" / "pro" 短名），强行挑一条等于瞎猜。
	var first Reasoning
	for idx, e := range entries {
		r, ok := reasoningOf(e.model, e.provider+"/"+e.modelID)
		if !ok {
			// 候选里有一条没结论，就说明这个键不是可靠证据。
			return Reasoning{}, false
		}
		if idx == 0 {
			first = r
			continue
		}
		if !sameReasoning(first, r) {
			return Reasoning{}, false
		}
	}
	return first, first.Known()
}

// lookupProviderModelEntry 按「供应商 + 模型 ID」精确查找快照条目。
func (i *index) providerModelEntry(providerID, modelID string) (Model, bool) {
	resolved := resolveProvider(providerID)
	if resolved == "" {
		return Model{}, false
	}
	models, ok := i.providerModels[resolved]
	if !ok {
		return Model{}, false
	}
	if m, ok := models[strings.TrimSpace(modelID)]; ok {
		return m, true
	}
	lower := strings.ToLower(strings.TrimSpace(modelID))
	for id, m := range models {
		if strings.ToLower(id) == lower {
			return m, true
		}
	}
	return Model{}, false
}

// normalizedImage 在归一化索引里判断视觉能力；同键候选结论必须一致。
func (i *index) normalizedImage(modelID string) (bool, bool) {
	key := normalizeModelID(modelID)
	if key == "" {
		return false, false
	}
	entries := i.normalized[key]
	if len(entries) == 0 {
		return false, false
	}
	first := entries[0].model.Image
	for _, e := range entries[1:] {
		if e.model.Image != first {
			return false, false
		}
	}
	return first, true
}

// normalizedImageOutput 在归一化索引里判断出图能力；同键候选结论必须一致。
func (i *index) normalizedImageOutput(modelID string) (bool, bool) {
	key := normalizeModelID(modelID)
	if key == "" {
		return false, false
	}
	entries := i.normalized[key]
	if len(entries) == 0 {
		return false, false
	}
	first := entries[0].model.ImageOutput
	for _, e := range entries[1:] {
		if e.model.ImageOutput != first {
			return false, false
		}
	}
	return first, true
}

// sameReasoning 判断两个结论是否等价（模式相同、档位相同）。
func sameReasoning(a, b Reasoning) bool {
	if a.Mode != b.Mode || len(a.Levels) != len(b.Levels) {
		return false
	}
	for i := range a.Levels {
		if a.Levels[i] != b.Levels[i] {
			return false
		}
	}
	return true
}

// reasoningOf 把快照里的能力声明换算成结论。
//
// 换算顺序有讲究：effort 数组最具体，优先；其次是 budget；再是纯 toggle；
// 最后是 uncontrolled（会思考但不可控）。只看「reasoning 存在」就下结论会把
// 「不可控」当成「可调档」，那是伪造。
//
// toggle 与 effort/budget 并存时，toggle 的含义是「可以关掉」，
// 因此把 none 合进档位列表（MendCode 的做法：toggle 提供 off），
// 而不是丢掉 toggle 只留强度档——否则用户无法关闭思考。
//
// 档位顺序沿用 models.dev 的声明顺序：它本身按强度升序排列
// （none → minimal → low → medium → high → xhigh → max），再排序只会引入不一致。
func reasoningOf(m Model, hit string) (Reasoning, bool) {
	cap := m.Reasoning
	if cap == nil {
		return Reasoning{}, false
	}
	if len(cap.Effort) > 0 {
		levels := dedupeLevels(cap.Effort)
		if cap.Toggle && !containsLevel(levels, "none") {
			levels = append([]string{"none"}, levels...)
		}
		if len(levels) > 0 {
			return Reasoning{Mode: ModeLevels, Levels: levels, Source: SourceCatalog, Hit: hit}, true
		}
	}
	if cap.Budget != nil {
		// 预算形态没有档位名，用低/中/高三个相对强度，由请求层按位次换算成 token。
		levels := []string{"low", "medium", "high"}
		if cap.Toggle {
			levels = append([]string{"none"}, levels...)
		}
		return Reasoning{Mode: ModeBudget, Levels: levels, Source: SourceCatalog, Hit: hit}, true
	}
	if cap.Toggle {
		// toggle 形态的档位固定两档；LevelEnabled 不是强度值，
		// 请求层必须区分对待（见 internal/model/reasoning.go）。
		return Reasoning{Mode: ModeToggle, Levels: []string{"none", LevelEnabled}, Source: SourceCatalog, Hit: hit}, true
	}
	if cap.Uncontrolled {
		// 会思考但既不能关也不能调：给一个只读档位，UI 据此显示「始终思考」。
		return Reasoning{Mode: ModeAlways, Levels: []string{LevelEnabled}, Source: SourceCatalog, Hit: hit}, true
	}
	return Reasoning{}, false
}

// containsLevel 判断档位列表里是否已有某个值（已归一化的小写）。
func containsLevel(levels []string, want string) bool {
	for _, level := range levels {
		if level == want {
			return true
		}
	}
	return false
}

// dedupeLevels 去重并去掉空值，保留声明顺序。
func dedupeLevels(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, raw := range values {
		level := strings.ToLower(strings.TrimSpace(raw))
		if level == "" || seen[level] {
			continue
		}
		seen[level] = true
		out = append(out, level)
	}
	return out
}

// normalizeModelID 把模型 ID 归一化成可用于跨供应商比对的键。
//
// 归一化必须克制：过度归一会让不同模型撞键，然后全局索引的「唯一」检查
// 反而把本来能命中的条目丢掉。这里只剥确定无信息的前缀/后缀。
func normalizeModelID(id string) string {
	key := strings.ToLower(strings.TrimSpace(id))
	if key == "" {
		return ""
	}

	// 1. 去掉路由/渠道前缀：中转的路由前缀千变万化（auto/、new-api/、
	//    codearts/、accounts/xxx/models/…），白名单永远漏。模型 ID 的真实型号
	//    总在最后一段，因此直接取最后一段。取段后不同供应商的同名型号会撞键，
	//    由下面的「同键多候选必须结论一致」兜住。
	if i := strings.LastIndex(key, "/"); i >= 0 {
		key = key[i+1:]
	}

	// 2. 去掉路由变体标记与营销后缀。
	if i := strings.Index(key, ":"); i >= 0 {
		key = key[:i]
	}
	for _, suffix := range []string{"-latest", "-highspeed", "-ultraspeed"} {
		key = strings.TrimSuffix(key, suffix)
	}

	// 3. 去掉日期后缀（-20250929 / -20260723），只保留型号主体。
	key = dateSuffixRe.ReplaceAllString(key, "")

	// 4. dots 与 dashes 归一：claude-opus-4-8 / claude-opus-4.8 / claude-opus-4_8 同键。
	key = strings.NewReplacer("_", "-", ".", "-").Replace(key)
	key = multiDashRe.ReplaceAllString(key, "-")
	return strings.Trim(key, "-")
}

var (
	dateSuffixRe = regexp.MustCompile(`-20\d{6}$`)
	multiDashRe  = regexp.MustCompile(`-{2,}`)
)
