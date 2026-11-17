package plugin

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLocalAgentPluginScanAndImport(t *testing.T) {
	tmpDir := t.TempDir()
	store := NewStore(filepath.Join(tmpDir, "store"))
	if err := store.EnsureDirectories(); err != nil {
		t.Fatalf("EnsureDirectories failed: %v", err)
	}

	// 1. 模拟 ~/.claude/plugins/sample-claude
	claudeDir := filepath.Join(tmpDir, "mock_claude", "sample-claude")
	_ = os.MkdirAll(filepath.Join(claudeDir, ".claude-plugin"), 0755)
	_ = os.WriteFile(filepath.Join(claudeDir, ".claude-plugin", "plugin.json"),
		[]byte(`{"name":"sample-claude","version":"1.0.0","skills":["skills"]}`), 0644)
	_ = os.MkdirAll(filepath.Join(claudeDir, "skills", "review"), 0755)
	_ = os.WriteFile(filepath.Join(claudeDir, "skills", "review", "SKILL.md"),
		[]byte("---\nname: review\n---\nCode review skill"), 0644)

	// 2. 模拟 ~/.codex/plugins/sample-codex
	codexDir := filepath.Join(tmpDir, "mock_codex", "sample-codex")
	_ = os.MkdirAll(filepath.Join(codexDir, ".codex-plugin"), 0755)
	_ = os.WriteFile(filepath.Join(codexDir, ".codex-plugin", "plugin.json"),
		[]byte(`{"name":"sample-codex","version":"2.1.0"}`), 0644)

	// 3. 执行扫描
	claudeFound, err := ScanPluginDirectory(filepath.Join(tmpDir, "mock_claude"), "Claude Code")
	if err != nil || len(claudeFound) != 1 {
		t.Fatalf("scan claude failed: err=%v, count=%d", err, len(claudeFound))
	}
	if claudeFound[0].Manifest.Name != "sample-claude" {
		t.Errorf("unexpected manifest name: %s", claudeFound[0].Manifest.Name)
	}

	codexFound, err := ScanPluginDirectory(filepath.Join(tmpDir, "mock_codex"), "Codex CLI")
	if err != nil || len(codexFound) != 1 {
		t.Fatalf("scan codex failed: err=%v, count=%d", err, len(codexFound))
	}
	if codexFound[0].Manifest.Name != "sample-codex" {
		t.Errorf("unexpected manifest name: %s", codexFound[0].Manifest.Name)
	}

	// 4. 测试以软链模式导入 Claude 插件
	importedClaude, err := ImportLocalPlugin(store, claudeFound[0], ImportModeSymlink)
	if err != nil {
		t.Fatalf("ImportLocalPlugin symlink failed: %v", err)
	}
	if importedClaude.ID != "sample-claude@imported" {
		t.Errorf("unexpected id: %s", importedClaude.ID)
	}

	// 检查软链指向
	manifestLoaded, err := LoadManifestFromDir(importedClaude.InstallPath)
	if err != nil || manifestLoaded.Name != "sample-claude" {
		t.Fatalf("failed to load imported manifest: %v, m=%+v", err, manifestLoaded)
	}

	// 5. 测试以复制模式导入 Codex 插件
	importedCodex, err := ImportLocalPlugin(store, codexFound[0], ImportModeCopy)
	if err != nil {
		t.Fatalf("ImportLocalPlugin copy failed: %v", err)
	}
	if importedCodex.ID != "sample-codex@imported" {
		t.Errorf("unexpected id: %s", importedCodex.ID)
	}

	// 确认 store 中已记录两者
	list := store.ListInstalled()
	if len(list) != 2 {
		t.Errorf("expected 2 installed plugins, got %d", len(list))
	}
}
