package config

import (
	"path/filepath"
	"strings"
)

// SkillOverride 是单个技能的启停覆盖。
//
// 语义与原版 ZCode 保持一致：**只持久化显式关闭**（enable=false）；
// 开启态是默认值，删除 override 才能跟随默认配置变化。
// 键是 SKILL.md 的绝对路径——技能身份是安装路径，不是名字。
type SkillOverride struct {
	Enable *bool `json:"enable,omitempty"`
}

// NormalizeSkillPath 把 SKILL.md 路径收敛成配置键。
//
// 不接受相对路径：相对路径会随进程 CWD 漂移，同一个技能在不同入口
// 会得到不同键，开关表现不一致（原版也要求绝对路径）。
func NormalizeSkillPath(path string) string {
	p := strings.TrimSpace(path)
	p = strings.TrimPrefix(p, "file://")
	if p == "" {
		return ""
	}
	return filepath.Clean(p)
}

// NormalizeSkillOverrides 只保留「绝对路径 + 显式 enable=false」的条目。
//
// 返回 nil 表示没有任何关闭项：这样空 map 与缺失字段在保存/比较时等价，
// 不会因为 JSON 的 {} 与 null 差异触发无意义的热更新。
func NormalizeSkillOverrides(in map[string]SkillOverride) map[string]SkillOverride {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]SkillOverride, len(in))
	for rawPath, override := range in {
		if override.Enable == nil || *override.Enable {
			continue
		}
		key := NormalizeSkillPath(rawPath)
		if key == "" || !filepath.IsAbs(key) {
			continue
		}
		disabled := false
		out[key] = SkillOverride{Enable: &disabled}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// DisabledSkillPaths 返回所有被显式关闭的技能路径。
func (c *AppConfig) DisabledSkillPaths() []string {
	if c == nil {
		return nil
	}
	return DisabledSkillPathsFrom(c.SkillOverrides)
}

// DisabledSkillPathsFrom 是 DisabledSkillPaths 的 map 版本，供运行时快照使用。
func DisabledSkillPathsFrom(overrides map[string]SkillOverride) []string {
	if len(overrides) == 0 {
		return nil
	}
	out := make([]string, 0, len(overrides))
	for path, override := range overrides {
		if override.Enable == nil || *override.Enable {
			continue
		}
		if key := NormalizeSkillPath(path); key != "" && filepath.IsAbs(key) {
			out = append(out, key)
		}
	}
	return out
}

// SetSkillEnabled 在配置里写入/删除一个技能的启停覆盖。
//
// 返回是否有实际变化，调用方据此决定要不要重扫技能。
func (c *AppConfig) SetSkillEnabled(path string, enabled bool) bool {
	if c == nil {
		return false
	}
	key := NormalizeSkillPath(path)
	if key == "" || !filepath.IsAbs(key) {
		return false
	}
	if enabled {
		if _, ok := c.SkillOverrides[key]; !ok {
			return false
		}
		delete(c.SkillOverrides, key)
		if len(c.SkillOverrides) == 0 {
			c.SkillOverrides = nil
		}
		return true
	}
	if c.SkillOverrides == nil {
		c.SkillOverrides = make(map[string]SkillOverride)
	}
	if existing, ok := c.SkillOverrides[key]; ok && existing.Enable != nil && !*existing.Enable {
		return false
	}
	disabled := false
	c.SkillOverrides[key] = SkillOverride{Enable: &disabled}
	return true
}
