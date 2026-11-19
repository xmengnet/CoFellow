package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// locateManifestRoot 要能定位 zip 解包后的清单层：
// CDN 包通常只有一个顶层目录（如 `mimosa/`），source.path 指向它。
func TestLocateManifestRoot(t *testing.T) {
	root := t.TempDir()

	// 形态 A：根目录直接有清单
	writeManifestAt(t, root)
	if got, err := locateManifestRoot(root, ""); err != nil || got != root {
		t.Fatalf("root manifest: got %q err %v", got, err)
	}

	// 形态 B：单顶层目录（最常见的 zip 形态）
	nested := t.TempDir()
	inner := filepath.Join(nested, "pkg")
	writeManifestAt(t, inner)
	if got, err := locateManifestRoot(nested, ""); err != nil || got != inner {
		t.Fatalf("single nested: got %q err %v", got, err)
	}

	// 形态 C：source.path 直接指出子目录
	if got, err := locateManifestRoot(nested, "pkg"); err != nil || got != inner {
		t.Fatalf("source path: got %q err %v", got, err)
	}

	// 形态 D：多顶层目录，取第一个含清单的
	many := t.TempDir()
	for _, name := range []string{"a", "b"} {
		dir := filepath.Join(many, name)
		if name == "b" {
			writeManifestAt(t, dir)
		} else {
			_ = os.MkdirAll(dir, 0755)
		}
	}
	if got, err := locateManifestRoot(many, ""); err != nil || !strings.HasSuffix(got, "b") {
		t.Fatalf("multi top-level: got %q err %v", got, err)
	}

	// 无清单：必须报错而不是返回一个无效目录
	empty := t.TempDir()
	if _, err := locateManifestRoot(empty, ""); err == nil {
		t.Error("expected error for a package without manifest")
	}
}

func writeManifestAt(t *testing.T, dir string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(ManifestPathZCode))
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	body := `{"name":"pkg","version":"1.0.0"}`
	if err := os.WriteFile(path, []byte(body), 0644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
}

// 预览要能解析出技能名与描述（技能集合目录 → 逐个读 SKILL.md）。
func TestCollectSkills(t *testing.T) {
	root := t.TempDir()
	skillsDir := filepath.Join(root, "skills")
	writeSkill(t, filepath.Join(skillsDir, "alpha"), "alpha", "does alpha things")
	writeSkill(t, filepath.Join(skillsDir, "beta"), "beta", "does beta things")

	got := collectSkills(root, []string{"skills"})
	if len(got) != 2 {
		t.Fatalf("collectSkills returned %d skills, want 2 (%+v)", len(got), got)
	}
	for _, sk := range got {
		if sk.Name == "" || sk.Description == "" {
			t.Errorf("skill without name/description: %+v", sk)
		}
	}

	// 找不到 SKILL.md 时退回原始声明路径，保证 UI 不空白
	got = collectSkills(root, []string{"missing"})
	if len(got) != 1 || got[0].Path != "missing" {
		t.Errorf("fallback = %+v, want Path=missing", got)
	}
}

func writeSkill(t *testing.T, dir, name, desc string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	body := "---\nname: " + name + "\ndescription: " + desc + "\n---\nbody\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0644); err != nil {
		t.Fatalf("write skill: %v", err)
	}
}

// 命令路径要展开成命令名，而不是把 `payload/commands` 原样显示给用户。
func TestCollectCommands(t *testing.T) {
	root := t.TempDir()
	cmdDir := filepath.Join(root, "commands")
	if err := os.MkdirAll(cmdDir, 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	for _, name := range []string{"scan.md", "status.md"} {
		if err := os.WriteFile(filepath.Join(cmdDir, name), []byte("# cmd"), 0644); err != nil {
			t.Fatalf("write cmd: %v", err)
		}
	}

	got := collectCommands(root, []string{"commands"})
	if len(got) != 2 {
		t.Fatalf("got %v, want 2 command names", got)
	}
	for _, name := range got {
		if strings.Contains(name, "/") || strings.HasSuffix(name, ".md") {
			t.Errorf("command name not normalized: %q", name)
		}
	}

	// 单个 .md 文件声明也要能展开
	if got := collectCommands(root, []string{"commands/scan.md"}); len(got) != 1 || got[0] != "scan" {
		t.Errorf("single file = %v, want [scan]", got)
	}
}

// 预览结果必须包含技能与命令的解析产物（临时目录稍后即被删除）。
func TestPreviewResultCarriesParsedSkills(t *testing.T) {
	root := t.TempDir()
	writeManifestAt(t, root)
	writeSkill(t, filepath.Join(root, "skills", "demo"), "demo", "demo skill")

	m, err := LoadManifestFromDir(root)
	if err != nil {
		t.Fatalf("manifest: %v", err)
	}
	m.Skills = []string{"skills"}

	res := PreviewResult{Manifest: m, Skills: collectSkills(root, m.Skills)}
	if len(res.Skills) == 0 || res.Skills[0].Name != "demo" {
		t.Fatalf("preview did not carry parsed skills: %+v", res.Skills)
	}
}
