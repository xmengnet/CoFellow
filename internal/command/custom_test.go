package command

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeCmd 在目录下写一个命令文件，返回其路径。
func writeCmd(t *testing.T, dir, name, content string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("创建目录 %s: %v", dir, err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("写入 %s: %v", path, err)
	}
	return path
}

// TestLoadCustom_FrontmatterAndBody 覆盖完整的命令文件形态。
func TestLoadCustom_FrontmatterAndBody(t *testing.T) {
	root := t.TempDir()
	proj := filepath.Join(root, "proj")
	writeCmd(t, filepath.Join(proj, ".cofellow", "commands"), "review.md", `---
description: 审查暂存的改动
argument-hint: "[focus]"
---
请审查 `+"`git diff --cached`"+` 的内容。
`)
	got := LoadCustom(CustomDirs(proj, proj, ""))
	if len(got) != 1 {
		t.Fatalf("期望 1 条命令，实际 %d", len(got))
	}
	c := got[0]
	if c.Name != "review" {
		t.Errorf("Name=%q，期望 review（文件名即命令名）", c.Name)
	}
	if c.Description != "审查暂存的改动" {
		t.Errorf("Description=%q", c.Description)
	}
	if c.ArgumentHint != "[focus]" {
		t.Errorf("ArgumentHint=%q", c.ArgumentHint)
	}
	if !strings.Contains(c.Prompt, "git diff --cached") {
		t.Errorf("Prompt 缺少正文：%q", c.Prompt)
	}
	if c.Source != SourceProject {
		t.Errorf("Source=%q，期望 %q", c.Source, SourceProject)
	}
}

// TestLoadCustom_DescriptionFallsBackToFirstLine 覆盖没有 frontmatter 的情形。
//
// 与技能一致：没有 description 时取正文第一行，补全列表里不会出现空说明。
func TestLoadCustom_DescriptionFallsBackToFirstLine(t *testing.T) {
	root := t.TempDir()
	writeCmd(t, filepath.Join(root, "commands"), "plain.md", "\n\n第一行说明\n第二行\n")
	got := LoadCustom(CustomDirs("", "", root))
	if len(got) != 1 {
		t.Fatalf("期望 1 条命令，实际 %d", len(got))
	}
	if got[0].Description != "第一行说明" {
		t.Errorf("Description=%q，期望取正文第一行", got[0].Description)
	}
}

// TestLoadCustom_ProjectOverridesUser 钉住优先级：项目级同名命令胜出。
func TestLoadCustom_ProjectOverridesUser(t *testing.T) {
	root := t.TempDir()
	proj := filepath.Join(root, "proj")
	home := filepath.Join(root, "home")
	writeCmd(t, filepath.Join(proj, ".cofellow", "commands"), "deploy.md", "---\ndescription: 项目版\n---\n项目正文")
	writeCmd(t, filepath.Join(home, "commands"), "deploy.md", "---\ndescription: 用户版\n---\n用户正文")

	got := LoadCustom(CustomDirs(proj, proj, home))
	if len(got) != 1 {
		t.Fatalf("同名命令应只保留一条，实际 %d", len(got))
	}
	if !strings.Contains(got[0].Prompt, "项目正文") {
		t.Fatalf("项目级应覆盖用户级，实际 Prompt=%q（来源 %s）", got[0].Prompt, got[0].Source)
	}
}

// TestLoadCustom_RejectsBuiltinNames 钉住「内置命令是保留字」。
//
// 若允许自定义文件占用 /new，本地动作会被当成提示词发给模型，
// 产品语义被静默改写，属于最难排查的一类问题。
func TestLoadCustom_RejectsBuiltinNames(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "commands")
	writeCmd(t, dir, "new.md", "不应生效")
	writeCmd(t, dir, "help.md", "不应生效")
	writeCmd(t, dir, "ok.md", "应当生效")

	got := LoadCustom(CustomDirs("", "", root))
	if len(got) != 1 || got[0].Name != "ok" {
		names := make([]string, len(got))
		for i, c := range got {
			names[i] = c.Name
		}
		t.Fatalf("应只保留 ok，实际 %v", names)
	}
}

// TestLoadCustom_SkipsNonMarkdownAndDirs 覆盖目录扫描的过滤规则。
func TestLoadCustom_SkipsNonMarkdownAndDirs(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "commands")
	writeCmd(t, dir, "good.md", "正文")
	writeCmd(t, dir, "notes.txt", "不是命令")
	if err := os.MkdirAll(filepath.Join(dir, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	got := LoadCustom(CustomDirs("", "", root))
	if len(got) != 1 || got[0].Name != "good" {
		t.Fatalf("应只保留 good，实际 %+v", got)
	}
}

// TestLoadCustom_BrokenFrontmatterKeepsBody 覆盖 YAML 写坏的情形。
//
// 一个语法错误不该让命令凭空消失：用户在 / 菜单里看得到、点得动，
// 才有机会发现「这个文件要修」。
func TestLoadCustom_BrokenFrontmatterKeepsBody(t *testing.T) {
	root := t.TempDir()
	writeCmd(t, filepath.Join(root, "commands"), "broken.md", "---\ndescription: [未闭合\n---\n正文仍在\n")
	got := LoadCustom(CustomDirs("", "", root))
	if len(got) != 1 {
		t.Fatalf("解析失败时应保留命令，实际 %d 条", len(got))
	}
	if !strings.Contains(got[0].Prompt, "正文仍在") {
		t.Fatalf("应回退为整份内容作正文，实际 %q", got[0].Prompt)
	}
}

// TestExpandCustom 覆盖 $ARGUMENTS 两种展开形态。
func TestExpandCustom(t *testing.T) {
	withPlaceholder := Custom{Name: "x", Prompt: "审查 $ARGUMENTS 的改动"}
	if got := ExpandCustom(withPlaceholder, "src/a.go"); got != "审查 src/a.go 的改动" {
		t.Errorf("占位符替换结果=%q", got)
	}

	withoutPlaceholder := Custom{Name: "y", Prompt: "审查暂存改动"}
	if got := ExpandCustom(withoutPlaceholder, "只看 a.go"); !strings.Contains(got, "Arguments: 只看 a.go") {
		t.Errorf("无占位符时应追加上下文，实际 %q", got)
	}

	noArgs := ExpandCustom(withoutPlaceholder, "")
	if noArgs != "审查暂存改动" {
		t.Errorf("无参数时不应追加尾巴，实际 %q", noArgs)
	}

	empty := ExpandCustom(Custom{Name: "z"}, "参数")
	if !strings.Contains(empty, "/z") || !strings.Contains(empty, "参数") {
		t.Errorf("空正文应给出可用提示，实际 %q", empty)
	}
}

// TestCustomDirs_OrderAndDedupe 保证项目级在前、同路径只出现一次。
func TestCustomDirs_OrderAndDedupe(t *testing.T) {
	root := t.TempDir()
	proj := filepath.Join(root, "proj")
	home := filepath.Join(root, "home")

	dirs := CustomDirs(proj, proj, home)
	if len(dirs) != 2 {
		t.Fatalf("工作区=项目目录时应有 2 个来源（项目 + 用户），实际 %d: %+v", len(dirs), dirs)
	}
	if dirs[0].Source != SourceProject || dirs[1].Source != SourceUser {
		t.Fatalf("顺序应为 项目 → 用户，实际 %+v", dirs)
	}

	// worktree 与项目主目录不同：两者都要扫，且项目级仍排在用户级之前。
	other := filepath.Join(root, "other")
	dirs = CustomDirs(proj, other, home)
	if len(dirs) != 3 {
		t.Fatalf("不同目录时应有 3 个来源，实际 %d: %+v", len(dirs), dirs)
	}
	if dirs[2].Source != SourceUser {
		t.Fatalf("用户级应排最后，实际 %+v", dirs)
	}
}
