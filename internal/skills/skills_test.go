package skills

import (
	"context"
	"encoding/json"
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
