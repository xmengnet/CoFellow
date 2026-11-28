package buddy

// skills.go：伙伴自有技能的写入与删除。
//
// 边界（对齐 Cindy 的「memories / skills 只通过类型化入口维护」）：
//   - 文件工具只能写 workspace/，碰不到 Home 根部的 skills/；
//   - 伙伴要从对话里积累技能，必须走 SaveBuddySkill / DeleteBuddySkill；
//   - slug 经过收敛，拒绝分隔符与 ..；正文有大小上限。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	buddySkillMaxName        = 80
	buddySkillMaxDescription = 500
	buddySkillMaxBody        = 64 << 10
	buddySkillMaxFile        = 96 << 10
)

type skillFrontmatter struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description,omitempty"`
}

// SaveSkill 写入（或覆盖）一个伙伴自有技能，返回最终 slug。
func (h *Home) SaveSkill(slug, name, description, body string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("技能名字不能为空")
	}
	if len([]rune(name)) > buddySkillMaxName {
		return "", fmt.Errorf("技能名字过长（最多 %d 字）", buddySkillMaxName)
	}
	if len([]rune(description)) > buddySkillMaxDescription {
		return "", fmt.Errorf("技能描述过长（最多 %d 字）", buddySkillMaxDescription)
	}
	if strings.TrimSpace(body) == "" {
		return "", fmt.Errorf("技能正文不能为空")
	}
	if len(body) > buddySkillMaxBody {
		return "", fmt.Errorf("技能正文过长（最多 %d 字节）", buddySkillMaxBody)
	}
	finalSlug, err := normalizeSkillSlug(slug, name)
	if err != nil {
		return "", err
	}

	fm, err := yaml.Marshal(skillFrontmatter{Name: name, Description: strings.TrimSpace(description)})
	if err != nil {
		return "", fmt.Errorf("技能头信息序列化失败: %w", err)
	}
	content := "---\n" + string(fm) + "---\n\n" + strings.TrimSpace(body) + "\n"
	rel := filepath.ToSlash(filepath.Join(skillsDirName, finalSlug, "SKILL.md"))
	if err := h.WriteText(rel, content, buddySkillMaxFile); err != nil {
		return "", err
	}
	return finalSlug, nil
}

// DeleteSkill 删除一个伙伴自有技能。
func (h *Home) DeleteSkill(slug string) error {
	clean, err := normalizeSkillSlug(slug, "")
	if err != nil {
		return err
	}
	// 删除时同步清掉启停状态，避免同名技能重建后被旧状态误停用。
	if err := h.RemoveSkill(clean); err != nil {
		return err
	}
	st := h.readSkillState()
	if len(st.Disabled) == 0 {
		return nil
	}
	next := skillState{}
	for _, s := range st.Disabled {
		if s != clean {
			next.Disabled = append(next.Disabled, s)
		}
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	return h.WriteText(skillStateFileName, string(raw)+"\n", 64<<10)
}

// SkillInfo 是管理界面看到的一条伙伴自有技能。
type SkillInfo struct {
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Enabled     bool   `json:"enabled"`
	Path        string `json:"path,omitempty"`
}

// Skills 列出伙伴自有技能（不含全局/项目技能）；停用的也返回，供界面显示开关。
func (s *Service) Skills(ctx context.Context, buddyID string) ([]SkillInfo, error) {
	if _, err := s.store.GetProfile(ctx, buddyID); err != nil {
		return nil, err
	}
	home := OpenHome(buddyID)
	reg, _ := home.SkillRegistry(nil)
	root := filepath.Join(home.Root, skillsDirName) + string(filepath.Separator)
	var out []SkillInfo
	for _, sk := range reg.List() {
		if sk == nil || !strings.HasPrefix(filepath.Clean(sk.Path), root) {
			continue
		}
		out = append(out, SkillInfo{
			Slug:        filepath.Base(sk.Dir),
			Name:        sk.Name,
			Description: sk.Description,
			Enabled:     sk.Enabled,
			Path:        sk.Path,
		})
	}
	return out, nil
}

// SetSkillEnabled 启停一个伙伴自有技能（下一轮生效）。
func (s *Service) SetSkillEnabled(ctx context.Context, buddyID, slug string, enabled bool) error {
	if _, err := s.store.GetProfile(ctx, buddyID); err != nil {
		return err
	}
	return OpenHome(buddyID).SetSkillEnabled(slug, enabled)
}

// DeleteSkill 删除一个伙伴自有技能。
func (s *Service) DeleteSkill(ctx context.Context, buddyID, slug string) error {
	if _, err := s.store.GetProfile(ctx, buddyID); err != nil {
		return err
	}
	return OpenHome(buddyID).DeleteSkill(slug)
}

// normalizeSkillSlug 把名字收敛成安全目录名：只留 [a-z0-9-_]，
// 没有 ASCII 可用的名字（中文等）用稳定短哈希，避免路径里出现不可控字符。
func normalizeSkillSlug(slug, name string) (string, error) {
	raw := strings.TrimSpace(slug)
	if raw == "" {
		raw = strings.TrimSpace(name)
	}
	if raw == "" {
		return "", fmt.Errorf("技能名字不能为空")
	}
	if strings.ContainsAny(raw, `/\`) || strings.Contains(raw, "..") {
		return "", fmt.Errorf("技能标识不合法：不能包含路径分隔符或 ..")
	}
	var b strings.Builder
	for _, r := range strings.ToLower(raw) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		case r == ' ' || r == '.':
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-_")
	if out == "" {
		sum := sha256.Sum256([]byte(raw))
		out = "skill-" + hex.EncodeToString(sum[:4])
	}
	if len(out) > 64 {
		out = out[:64]
	}
	return out, nil
}
