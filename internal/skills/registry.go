package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// Registry 技能注册与发现中心
type Registry struct {
	mu     sync.RWMutex
	skills map[string]*Skill
}

// NewRegistry 创建技能注册中心
func NewRegistry() *Registry {
	return &Registry{
		skills: make(map[string]*Skill),
	}
}

// Register 注册一个技能
func (r *Registry) Register(skill *Skill) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if skill == nil || skill.Name == "" {
		return fmt.Errorf("skill name cannot be empty")
	}
	r.skills[skill.Name] = skill
	return nil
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

// ScanDirectory 扫描指定目录下的技能子文件夹 (寻找 */SKILL.md)
func (r *Registry) ScanDirectory(baseDir string) (int, error) {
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
				_ = r.Register(sk)
				count++
			}
		}
	}
	return count, nil
}

// FormatSkillsPrompt 将已注册的技能格式化为系统提示词提示块 (<skills>...</skills>)
func (r *Registry) FormatSkillsPrompt() string {
	skills := r.List()
	if len(skills) == 0 {
		return ""
	}

	var sb strings.Builder
	sb.WriteString("<skills>\n")
	sb.WriteString("You can use specialized 'skills' to help you with complex tasks. Each skill has a name and a description listed below.\n\n")
	sb.WriteString("When a task matches an available skill, invoke it via the Skill tool or /<skill-name> command to load its instructions.\n\n")
	sb.WriteString("Available skills:\n")

	for _, s := range skills {
		sb.WriteString(fmt.Sprintf("- %s (%s): %s\n", s.Name, s.Path, s.Description))
	}

	sb.WriteString("</skills>\n")
	return sb.String()
}
