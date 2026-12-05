package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/skills"
)

// 技能来源的统一装配点。
//
// 启动与切工作区必须使用同一份顺序，否则会出现「启动时用户级覆盖项目级、
// 切工作区后项目级又反过来」的分裂。顺序（数字越小越优先，与原版 ZCode 对齐）：
//
//	{AppHome}/skills                  用户私有
//	~/.agents/skills                  跨工具通用
//	执行目录 .cofellow/skills
//	执行目录 .agents/skills
//	项目主目录 .cofellow/skills      （worktree 与源仓库不同时）
//	项目主目录 .agents/skills
//
// 同一优先级先扫到的胜出，所以 worktree 里的同名技能优先于源仓库版本。
// 插件技能由 plugin.LoadPluginSkills 在之后以更低优先级注册。

// defaultSkillSources 用真实的 AppHome 与用户家目录装配来源列表。
func defaultSkillSources(executionDir, projectRoot string) []skills.SourceDir {
	appHome := config.AppHome()
	userHome, _ := os.UserHomeDir()
	return skillSourcesFor(executionDir, projectRoot, appHome, userHome)
}

// skillSourcesFor 是可测试的装配函数：显式传入 AppHome 与用户家目录，
// 避免用例依赖真实 ~/.cofellow 与 ~。
func skillSourcesFor(executionDir, projectRoot, appHome, userHome string) []skills.SourceDir {
	executionDir = strings.TrimSpace(executionDir)
	projectRoot = strings.TrimSpace(projectRoot)
	if projectRoot == "" {
		projectRoot = executionDir
	}

	seen := make(map[string]bool, 6)
	out := make([]skills.SourceDir, 0, 6)
	add := func(dir string, source skills.Source) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		abs, err := filepath.Abs(dir)
		if err != nil {
			abs = dir
		}
		key := filepath.Clean(abs)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, skills.SourceDir{Path: key, Source: source})
	}

	if appHome != "" {
		add(filepath.Join(appHome, "skills"), skills.SourceUserCofellow)
	}
	if userHome != "" {
		add(filepath.Join(userHome, ".agents", "skills"), skills.SourceUserAgents)
	}
	if executionDir != "" {
		add(filepath.Join(executionDir, ".cofellow", "skills"), skills.SourceProjectCofellow)
		add(filepath.Join(executionDir, ".agents", "skills"), skills.SourceProjectAgents)
	}
	if projectRoot != "" && filepath.Clean(projectRoot) != filepath.Clean(executionDir) {
		add(filepath.Join(projectRoot, ".cofellow", "skills"), skills.SourceProjectCofellow)
		add(filepath.Join(projectRoot, ".agents", "skills"), skills.SourceProjectAgents)
	}
	return out
}

// scanSkillSources 按给定顺序扫描全部来源目录。
func scanSkillSources(reg *skills.Registry, sources []skills.SourceDir) {
	if reg == nil {
		return
	}
	for _, src := range sources {
		_, _ = reg.ScanDirectoryWithSource(src.Path, src.Source)
	}
}

// buildSkillRegistry 创建注册表、应用持久化的启停覆盖并扫描全部来源。
//
// 覆盖必须在扫描前写入：RegisterWithSource 会在注册时计算 Skill.Enabled，
// 晚于扫描再补只是修补，容易漏掉插件投影后新注册的技能。
func buildSkillRegistry(overrides map[string]config.SkillOverride, sources []skills.SourceDir) *skills.Registry {
	reg := skills.NewRegistry()
	reg.SetDisabledPaths(config.DisabledSkillPathsFrom(overrides))
	scanSkillSources(reg, sources)
	return reg
}

// skillOverridesFingerprint 返回技能启停覆盖的稳定摘要。
// 空 map 与缺失字段等价，避免 nil/{} 差异触发无意义的整表重扫。
func skillOverridesFingerprint(overrides map[string]config.SkillOverride) string {
	normalized := config.NormalizeSkillOverrides(overrides)
	if len(normalized) == 0 {
		return ""
	}
	data, err := json.Marshal(normalized)
	if err != nil {
		return ""
	}
	return string(data)
}

// setSkillOverrides 更新 Runtime 持有的技能开关快照，返回是否真的变化。
func (r *Runtime) setSkillOverrides(overrides map[string]config.SkillOverride) bool {
	if r == nil {
		return false
	}
	normalized := config.NormalizeSkillOverrides(overrides)
	r.skillOverridesMu.Lock()
	defer r.skillOverridesMu.Unlock()
	if skillOverridesFingerprint(r.skillOverrides) == skillOverridesFingerprint(normalized) {
		return false
	}
	r.skillOverrides = normalized
	return true
}

func (r *Runtime) currentSkillOverrides() map[string]config.SkillOverride {
	if r == nil {
		return nil
	}
	r.skillOverridesMu.RLock()
	defer r.skillOverridesMu.RUnlock()
	if len(r.skillOverrides) == 0 {
		return nil
	}
	out := make(map[string]config.SkillOverride, len(r.skillOverrides))
	for path, override := range r.skillOverrides {
		out[path] = override
	}
	return out
}
