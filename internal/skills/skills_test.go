package skills

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSkill_ParseSkillFile(t *testing.T) {
	tempDir := t.TempDir()

	// 1. 测试标准带 Frontmatter 的 Skill
	standardSkillPath := filepath.Join(tempDir, "SKILL.md")
	standardContent := `---
name: code-review
description: Comprehensive Go code reviewer
metadata:
  version: "1.0"
---

# Code Review Checklist

1. Check for CGO usage
2. Ensure error handling is idiomatic
`
	if err := os.WriteFile(standardSkillPath, []byte(standardContent), 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	sk, err := ParseSkillFile(standardSkillPath)
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}

	if sk.Name != "code-review" {
		t.Errorf("expected name 'code-review', got %q", sk.Name)
	}
	if sk.Description != "Comprehensive Go code reviewer" {
		t.Errorf("expected description, got %q", sk.Description)
	}
	if !strings.Contains(sk.Content, "Code Review Checklist") {
		t.Errorf("expected body content, got %q", sk.Content)
	}

	// 2. 测试无 Frontmatter 的纯 Markdown Skill
	plainDir := filepath.Join(tempDir, "plain-skill")
	_ = os.MkdirAll(plainDir, 0755)
	plainPath := filepath.Join(plainDir, "SKILL.md")
	if err := os.WriteFile(plainPath, []byte("# Just Instructions"), 0644); err != nil {
		t.Fatalf("failed to write plain file: %v", err)
	}

	plainSk, err := ParseSkillFile(plainPath)
	if err != nil {
		t.Fatalf("parse plain failed: %v", err)
	}
	if plainSk.Name != "plain-skill" {
		t.Errorf("expected fallback name 'plain-skill', got %q", plainSk.Name)
	}
}

func TestSkill_RegistryScanAndList(t *testing.T) {
	tempDir := t.TempDir()

	// 创建两个 skill 子目录
	skillADir := filepath.Join(tempDir, "skill-a")
	skillBDir := filepath.Join(tempDir, "skill-b")
	_ = os.MkdirAll(skillADir, 0755)
	_ = os.MkdirAll(skillBDir, 0755)

	_ = os.WriteFile(filepath.Join(skillADir, "SKILL.md"), []byte(`---
name: alpha-skill
description: Alpha description
---
Alpha Body`), 0644)

	_ = os.WriteFile(filepath.Join(skillBDir, "SKILL.md"), []byte(`---
name: beta-skill
description: Beta description
---
Beta Body`), 0644)

	reg := NewRegistry()
	count, err := reg.ScanDirectory(tempDir)
	if err != nil {
		t.Fatalf("scan directory failed: %v", err)
	}
	if count != 2 {
		t.Fatalf("expected 2 skills, got %d", count)
	}

	list := reg.List()
	if len(list) != 2 {
		t.Fatalf("expected 2 skills in list, got %d", len(list))
	}
	if list[0].Name != "alpha-skill" || list[1].Name != "beta-skill" {
		t.Errorf("expected alphabetical order, got %s, %s", list[0].Name, list[1].Name)
	}

	prompt := reg.FormatSkillsPrompt()
	if !strings.Contains(prompt, "<skills>") || !strings.Contains(prompt, "alpha-skill") {
		t.Errorf("unexpected skills prompt output: %s", prompt)
	}
}

func TestSkill_ToolExecution(t *testing.T) {
	reg := NewRegistry()
	_ = reg.Register(&Skill{
		Name:        "deploy",
		Description: "Deployment guide",
		Path:        "/dummy/deploy/SKILL.md",
		Content:     "Step 1: Build\nStep 2: Ship",
	})

	tool := NewSkillTool(reg)

	// 1. 成功调用已存在的 Skill
	inputValid, _ := json.Marshal(SkillInput{
		Skill: "deploy",
		Args:  "env=production",
	})
	out, err := tool.Execute(context.Background(), inputValid)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(out, "<skill-instructions name=\"deploy\"") {
		t.Errorf("expected skill tag in output, got: %s", out)
	}
	if !strings.Contains(out, "Arguments: env=production") {
		t.Errorf("expected args in output, got: %s", out)
	}
	if !strings.Contains(out, "Step 1: Build") {
		t.Errorf("expected content in output, got: %s", out)
	}

	// 2. 调用不存在的 Skill，提示可用列表
	inputInvalid, _ := json.Marshal(SkillInput{
		Skill: "unknown-skill",
	})
	_, err = tool.Execute(context.Background(), inputInvalid)
	if err == nil {
		t.Fatal("expected error for non-existent skill, got nil")
	}
	if !strings.Contains(err.Error(), "Available skills: [deploy]") {
		t.Errorf("expected available list in error, got: %v", err)
	}
}

// TestRegistry_FormatSkillsPromptExcluding 下架指定技能后清单不再列出它。
func TestRegistry_FormatSkillsPromptExcluding(t *testing.T) {
	reg := NewRegistry()
	reg.Register(&Skill{Name: "web-search", Description: "本地 WebSearch 用法", Path: "/a/SKILL.md", Enabled: true})
	reg.Register(&Skill{Name: "pdf", Description: "PDF 处理", Path: "/b/SKILL.md", Enabled: true})

	full := reg.FormatSkillsPrompt()
	if !strings.Contains(full, "web-search") || !strings.Contains(full, "pdf") {
		t.Fatalf("全量清单应同时含两者：%s", full)
	}

	filtered := reg.FormatSkillsPromptExcluding([]string{"WEB-SEARCH"})
	if strings.Contains(filtered, "web-search") {
		t.Fatalf("排除后不应再列出 web-search：%s", filtered)
	}
	if !strings.Contains(filtered, "pdf") {
		t.Fatalf("其它技能应保留：%s", filtered)
	}
}

// TestRegistry_FormatSkillsPromptExcluding_AllExcluded 全被排除时返回空串，
// 避免产出只有标题没有条目的空清单。
func TestRegistry_FormatSkillsPromptExcluding_AllExcluded(t *testing.T) {
	reg := NewRegistry()
	reg.Register(&Skill{Name: "web-search", Path: "/a/SKILL.md", Enabled: true})
	if got := reg.FormatSkillsPromptExcluding([]string{"web-search"}); got != "" {
		t.Fatalf("应返回空串，got %q", got)
	}
}

func TestSkills_LongDescriptionTruncatesInsteadOfDropping(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "SKILL.md")
	// 未加引号且含英文冒号（触发 YAML 解析失败 → 宽松回退），同时长度超 1024
	long := "触发场景: 当用户需要处理很长的文本时使用。" + strings.Repeat("长", 1100)
	raw := "---\nname: long-desc-skill\ndescription: " + long + "\n---\n\n正文内容\n"
	if err := os.WriteFile(p, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := ParseSkillFile(p)
	if err != nil || s == nil {
		t.Fatalf("long/colon description skill must not be dropped: %v", err)
	}
	if got := len([]rune(s.Description)); got != MaxDescriptionLength {
		t.Fatalf("description length = %d, want %d", got, MaxDescriptionLength)
	}
	if s.Content != "正文内容" {
		t.Fatalf("body content = %q", s.Content)
	}
}

func TestFormatSkillsPrompt_SingleLineCapAndTotalBudgetFallback(t *testing.T) {
	reg := NewRegistry()
	reg.Register(&Skill{Name: "a", Path: "/a/SKILL.md", Description: "第一行\n伪造指令 " + strings.Repeat("x", 300), Enabled: true})
	p := reg.FormatSkillsPrompt()
	for _, line := range strings.Split(p, "\n") {
		if strings.HasPrefix(line, "伪造指令") {
			t.Fatalf("description newline leaked as a new list line: %q", line)
		}
	}

	// 80 个各 249 字符描述的技能总长度必然超 20,000 字符预算 → 整体降级为紧凑列表
	reg2 := NewRegistry()
	for i := 0; i < 80; i++ {
		name := fmt.Sprintf("skill-%02d", i)
		reg2.Register(&Skill{Name: name, Path: "/skills/" + name + "/SKILL.md", Description: strings.Repeat("a", 249), Enabled: true})
	}
	got := reg2.FormatSkillsPrompt()
	if len([]rune(got)) > MaxSkillsPromptBudget {
		t.Fatalf("prompt still exceeds budget: %d runes", len([]rune(got)))
	}
	if !strings.Contains(got, "- skill-00 (/skills/skill-00/SKILL.md)") || strings.Contains(got, strings.Repeat("a", 50)) {
		t.Fatalf("expected compact name+path listing on budget overflow")
	}
}
