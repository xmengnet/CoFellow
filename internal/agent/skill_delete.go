package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/skills"
)

// DeleteSkill 删除一个非插件技能的整个目录。
//
// 安全边界（与原版 ZCode 的 deleteSkill 语义一致）：
//   - 插件技能拒绝删除：它属于插件，应该停用/卸载插件；
//   - 只允许删除落在当前已扫描技能根内的目录（用户/项目 .cofellow/.agents）；
//   - 解析祖先软链后再做包含校验，避免经由软链删到受控根之外；
//   - 删除的是技能目录项本身：叶子是软链时只删链接，不动目标。
//
// 删除成功后清理该路径的 skillOverrides 并重扫技能注册表。
func (r *Runtime) DeleteSkill(name, path string) error {
	reg := r.SkillRegistry()
	if reg == nil {
		return fmt.Errorf("技能注册表未初始化")
	}
	sk, ok := reg.Get(strings.TrimSpace(name))
	if !ok || sk == nil {
		return fmt.Errorf("技能 %q 不存在", name)
	}
	if strings.TrimSpace(sk.PluginName) != "" || sk.Source == skills.SourcePlugin || sk.Source == skills.SourceBuiltin {
		return fmt.Errorf("插件技能不能单独删除，请停用或卸载对应插件")
	}
	if requested := strings.TrimSpace(path); requested != "" && filepath.Clean(requested) != filepath.Clean(sk.Path) {
		return fmt.Errorf("技能路径不匹配")
	}

	skillDir := filepath.Dir(sk.Path)
	leaf := filepath.Base(skillDir)
	if leaf == "" || leaf == "." || leaf == ".." {
		return fmt.Errorf("无法定位技能目录: %s", sk.Path)
	}

	// 只解析父目录（技能根），不解析叶子：叶子可能是软链，删除它时只删链接。
	parentDir := filepath.Dir(skillDir)
	canonicalParent, err := canonicalExistingPath(parentDir)
	if err != nil {
		return fmt.Errorf("无法解析技能目录: %w", err)
	}

	contained := false
	for _, src := range r.skillSourcesSnapshot() {
		root, err := canonicalExistingPath(src.Path)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(root, canonicalParent)
		if err != nil || filepath.IsAbs(rel) {
			continue
		}
		if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		contained = true
		break
	}
	if !contained {
		return fmt.Errorf("该技能不在受控技能目录内，拒绝删除: %s", sk.Path)
	}

	target := filepath.Join(canonicalParent, leaf)
	if err := os.RemoveAll(target); err != nil {
		return fmt.Errorf("删除技能目录失败: %w", err)
	}

	// 清理该路径的启停覆盖：技能已经不存在，残留 override 只会变成噪声。
	cfg, err := config.LoadConfig()
	if err == nil && cfg != nil {
		key := config.NormalizeSkillPath(sk.Path)
		if _, exists := cfg.SkillOverrides[key]; exists {
			delete(cfg.SkillOverrides, key)
			_ = config.SaveConfig(cfg)
		}
		r.ReloadSkillsWithConfig(cfg)
		return nil
	}
	r.ReloadSkills()
	return nil
}

// canonicalExistingPath 解析软链并返回真实绝对路径；路径不存在时返回错误。
func canonicalExistingPath(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(resolved)
	if err != nil {
		return filepath.Clean(resolved), nil
	}
	return filepath.Clean(abs), nil
}
