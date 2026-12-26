package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// Registry 技能注册与发现中心。
//
// 同名技能不再「后注册者无条件覆盖」：每个技能带来源，注册时按来源优先级裁决。
// 这样启动顺序、插件加载顺序都不会改变「用户级 > 项目级 > 插件 > 内置」的语义。
type Registry struct {
	mu     sync.RWMutex
	skills map[string]*Skill
	// priorities 记录每个技能当前胜出者的注册优先级。
	// 不能从 Skill.Source 反推：Register 显式注册使用 PriorityExplicit，
	// 但 Source 仍是 SourceUnknown（优先级 50）。
	priorities map[string]int
	// shadowed 记录被同名更高优先级覆盖的技能，供 UI/诊断解释「为什么没生效」。
	shadowed map[string][]ShadowedSkill
	// disabled 是持久化的技能关闭集合（键为 SKILL.md 绝对路径）。
	// 注册时据此写 Skill.Enabled；注册表本身仍保留技能，UI 才能显示开关。
	disabled map[string]bool
}

// NewRegistry 创建技能注册中心
func NewRegistry() *Registry {
	return &Registry{
		skills:     make(map[string]*Skill),
		priorities: make(map[string]int),
		shadowed:   make(map[string][]ShadowedSkill),
		disabled:   make(map[string]bool),
	}
}

// normalizeDisabledPath 把 SKILL.md 路径收敛成关闭集合的键。
func normalizeDisabledPath(path string) string {
	p := strings.TrimSpace(path)
	p = strings.TrimPrefix(p, "file://")
	if p == "" {
		return ""
	}
	return filepath.Clean(p)
}

// SetDisabledPaths 应用持久化的技能关闭集合。
//
// 必须在扫描前调用（注册时就写入 Enabled），也可以在扫描后调用（就地更新）。
func (r *Registry) SetDisabledPaths(paths []string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.disabled = make(map[string]bool, len(paths))
	for _, path := range paths {
		if key := normalizeDisabledPath(path); key != "" {
			r.disabled[key] = true
		}
	}
	for _, skill := range r.skills {
		skill.Enabled = !r.isDisabledLocked(skill.Path)
	}
}

// DisablePaths 在现有禁用集合上**追加**路径（不替换），并就地更新 Enabled。
//
// 与 SetDisabledPaths 的区别：伙伴技能面由「全局注册表副本 + 伙伴目录」叠加而成，
// 全局已禁用的技能不能因为伙伴自己另有一份禁用集合就被重新启用。
func (r *Registry) DisablePaths(paths []string) {
	if len(paths) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.disabled == nil {
		r.disabled = make(map[string]bool, len(paths))
	}
	for _, path := range paths {
		if key := normalizeDisabledPath(path); key != "" {
			r.disabled[key] = true
		}
	}
	for _, skill := range r.skills {
		skill.Enabled = !r.isDisabledLocked(skill.Path)
	}
}

// isDisabledLocked 报告路径是否在禁用集合里；调用方必须持有写锁（或读锁）。
func (r *Registry) isDisabledLocked(path string) bool {
	if len(r.disabled) == 0 {
		return false
	}
	key := normalizeDisabledPath(path)
	if key == "" {
		return false
	}
	return r.disabled[key]
}

// Register 注册一个技能。显式注册优先级最高，同名时覆盖扫描结果。
func (r *Registry) Register(skill *Skill) error {
	if skill == nil || skill.Name == "" {
		return fmt.Errorf("skill name cannot be empty")
	}
	if skill.Source == "" {
		skill.Source = SourceUnknown
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.storeLocked(skill, PriorityExplicit)
	return nil
}

// RegisterWithSource 按来源优先级注册技能。
//
// 与 Register 的区别：同名冲突时优先级低的一方不生效，并记入 Shadowed()。
// 插件投影必须走这里，否则插件技能会盖掉同名的用户/项目技能。
func (r *Registry) RegisterWithSource(skill *Skill, source Source) error {
	if skill == nil || skill.Name == "" {
		return fmt.Errorf("skill name cannot be empty")
	}
	if source == "" {
		source = SourceUnknown
	}
	skill.Source = source
	r.mu.Lock()
	defer r.mu.Unlock()
	r.storeLocked(skill, source.Priority())
	return nil
}

// storeLocked 按优先级放置技能；调用方必须持有写锁。
func (r *Registry) storeLocked(skill *Skill, priority int) {
	if r.shadowed == nil {
		r.shadowed = make(map[string][]ShadowedSkill)
	}
	if r.priorities == nil {
		r.priorities = make(map[string]int)
	}
	skill.Enabled = !r.isDisabledLocked(skill.Path)

	existing, exists := r.skills[skill.Name]
	if !exists {
		r.skills[skill.Name] = skill
		r.priorities[skill.Name] = priority
		return
	}

	existingPriority := r.priorities[skill.Name]
	if priority < existingPriority {
		// 新声明更具体：替换，并记录旧声明被覆盖。
		r.shadowed[skill.Name] = append(r.shadowed[skill.Name], ShadowedSkill{
			Name:       existing.Name,
			Path:       existing.Path,
			Source:     existing.Source,
			PluginName: existing.PluginName,
			KeptPath:   skill.Path,
			KeptSource: skill.Source,
		})
		r.skills[skill.Name] = skill
		r.priorities[skill.Name] = priority
		return
	}

	// 同优先级先注册者胜出（扫描顺序即优先级顺序），新声明被记录为覆盖。
	r.shadowed[skill.Name] = append(r.shadowed[skill.Name], ShadowedSkill{
		Name:       skill.Name,
		Path:       skill.Path,
		Source:     skill.Source,
		PluginName: skill.PluginName,
		KeptPath:   existing.Path,
		KeptSource: existing.Source,
	})
}

// Shadowed 返回所有被同名更高优先级技能覆盖的声明（按技能名与路径排序）。
func (r *Registry) Shadowed() []ShadowedSkill {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]ShadowedSkill, 0)
	for _, list := range r.shadowed {
		out = append(out, list...)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Path < out[j].Path
	})
	return out
}

// Get 根据技能名称获取技能
func (r *Registry) Get(name string) (*Skill, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.skills[name]
	return s, ok
}

// List 列出所有已注册的技能（按名称字母升序排列）
func (r *Registry) List() []*Skill {
	r.mu.RLock()
	defer r.mu.RUnlock()

	list := make([]*Skill, 0, len(r.skills))
	for _, s := range r.skills {
		list = append(list, s)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].Name < list[j].Name
	})
	return list
}

// ListEnabled 只返回启用的技能，供提示词与 Skill 工具使用。
func (r *Registry) ListEnabled() []*Skill {
	list := r.List()
	out := make([]*Skill, 0, len(list))
	for _, skill := range list {
		if skill.Enabled {
			out = append(out, skill)
		}
	}
	return out
}

// CloneFiltered 返回注册表的独立副本；skip 返回 true 的技能不复制。
//
// 用途：伙伴技能面 = 全局的「用户/插件/内置」技能 + 伙伴自己的目录。
// 全局注册表里的项目级技能属于运行时当前工作区，不该混进伙伴；不能直接
// 共享注册表——SetDisabledPaths 会就地改 Skill.Enabled，两个会话会互相影响。
func (r *Registry) CloneFiltered(skip func(*Skill) bool) *Registry {
	clone := NewRegistry()
	if r == nil {
		return clone
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	for name, skill := range r.skills {
		if skip != nil && skip(skill) {
			continue
		}
		cp := *skill
		clone.skills[name] = &cp
		clone.priorities[name] = r.priorities[name]
	}
	for name, list := range r.shadowed {
		clone.shadowed[name] = append([]ShadowedSkill(nil), list...)
	}
	for path := range r.disabled {
		clone.disabled[path] = true
	}
	return clone
}

// ScanDirectory 扫描指定目录下的技能子文件夹 (寻找 */SKILL.md)。
//
// 保留旧入口给无来源语义的调用方；运行时统一用 ScanDirectoryWithSource。
func (r *Registry) ScanDirectory(baseDir string) (int, error) {
	return r.ScanDirectoryWithSource(baseDir, SourceUnknown)
}

// ScanDirectoryWithSource 扫描目录并给每个技能标注来源。
func (r *Registry) ScanDirectoryWithSource(baseDir string, source Source) (int, error) {
	if _, err := os.Stat(baseDir); os.IsNotExist(err) {
		return 0, nil
	}

	entries, err := os.ReadDir(baseDir)
	if err != nil {
		return 0, fmt.Errorf("read directory %s failed: %w", baseDir, err)
	}

	count := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		skillFile := filepath.Join(baseDir, entry.Name(), "SKILL.md")
		if _, err := os.Stat(skillFile); err == nil {
			sk, err := ParseSkillFile(skillFile)
			if err == nil && sk != nil {
				_ = r.RegisterWithSource(sk, source)
				count++
			}
		}
	}
	return count, nil
}

// FormatSkillsPrompt 将已注册的技能格式化为系统提示词提示块 (<skills>...</skills>)
func (r *Registry) FormatSkillsPrompt() string {
	return r.FormatSkillsPromptExcluding(nil)
}

// FormatSkillsPromptExcluding 在清单里排除指定技能名（大小写不敏感）。
//
// 用途：模型启用服务端联网后，本地 WebSearch / web_fetch 会被摘掉，
// 而 `web-search` 技能的正文教的正是「用 WebSearch 工具、支持哪些参数、
// 如何配置搜索来源」——把这样的技能列给模型，等于给它一段与当前能力
// 直接矛盾的指令，实测会让它退回 curl/bash 抓网页或声称自己不能联网。
//
// 为什么不在这里写死「服务端联网 ⇒ 排除 web-search」：skills 包不认识
// 模型配置，能力判定应当留在调用方（agent.Runtime），这里只提供纯过滤。
func (r *Registry) FormatSkillsPromptExcluding(exclude []string) string {
	skills := r.ListEnabled()
	if len(skills) == 0 {
		return ""
	}
	skip := make(map[string]bool, len(exclude))
	for _, name := range exclude {
		name = strings.ToLower(strings.TrimSpace(name))
		if name != "" {
			skip[name] = true
		}
	}

	var sb strings.Builder
	sb.WriteString("<skills>\n")
	sb.WriteString("You can use specialized 'skills' to help you with complex tasks. Each skill has a name and a description listed below.\n\n")
	sb.WriteString("When a task matches an available skill, invoke it via the Skill tool or /<skill-name> command to load its instructions.\n\n")
	sb.WriteString("Available skills:\n")

	type entryLine struct {
		full    string
		compact string
	}
	entries := make([]entryLine, 0, len(skills))
	fullLen := 0
	for _, s := range skills {
		if skip[strings.ToLower(strings.TrimSpace(s.Name))] {
			continue
		}
		fullLine := fmt.Sprintf("- %s (%s): %s\n", s.Name, s.Path, formatSkillDescriptionForPrompt(s.Description))
		compactLine := fmt.Sprintf("- %s (%s)\n", s.Name, s.Path)
		fullLen += len([]rune(fullLine))
		entries = append(entries, entryLine{full: fullLine, compact: compactLine})
	}
	if len(entries) == 0 {
		return ""
	}
	// 整份列表超过 20,000 字符预算时整体降级为
	// 名称+路径紧凑列表（详情仍可经 Skill 工具加载），避免描述总长撑爆系统提示词。
	compactAll := fullLen > MaxSkillsPromptBudget
	for _, e := range entries {
		if compactAll {
			sb.WriteString(e.compact)
		} else {
			sb.WriteString(e.full)
		}
	}

	sb.WriteString("</skills>\n")
	return sb.String()
}

// MaxSkillsPromptBudget 是技能提示词列表正文的字符预算。
const MaxSkillsPromptBudget = 20_000

// formatSkillDescriptionForPrompt 折叠换行为空格、
// 单行描述超 250 码点时截断为前 249 码点加省略号，防止超长描述或伪造换行污染列表。
func formatSkillDescriptionForPrompt(desc string) string {
	desc = strings.Join(strings.Fields(desc), " ")
	r := []rune(desc)
	if len(r) > 250 {
		return string(r[:249]) + "..."
	}
	return string(r)
}
