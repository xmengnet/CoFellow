package plugin

import (
	"os"
	"path/filepath"
	"testing"
)

func TestManifestMultiFormatDetection(t *testing.T) {
	tmpDir := t.TempDir()

	// 1. 测试 Claude 规范插件目录
	claudeDir := filepath.Join(tmpDir, "claude-tool")
	claudeMetaDir := filepath.Join(claudeDir, ".claude-plugin")
	if err := os.MkdirAll(claudeMetaDir, 0755); err != nil {
		t.Fatalf("mkdir failed: %v", err)
	}

	claudeJSON := `{
		"name": "claude-sample",
		"version": "1.2.0",
		"description": "Claude compatible plugin",
		"author": {"name": "Anthropic Community"},
		"skills": ["skills/review", "skills/deploy"],
		"userConfig": {
			"apiKey": {
				"type": "string",
				"sensitive": true,
				"required": true
			}
		}
	}`
	if err := os.WriteFile(filepath.Join(claudeMetaDir, "plugin.json"), []byte(claudeJSON), 0644); err != nil {
		t.Fatalf("write file failed: %v", err)
	}

	// 独立 .mcp.json
	mcpJSON := `{
		"mcpServers": {
			"sample-srv": {
				"command": "node",
				"args": ["dist/index.js"],
				"env": {"DEBUG": "true"}
			}
		}
	}`
	if err := os.WriteFile(filepath.Join(claudeDir, ".mcp.json"), []byte(mcpJSON), 0644); err != nil {
		t.Fatalf("write mcp file failed: %v", err)
	}

	// 执行解析
	m, err := LoadManifestFromDir(claudeDir)
	if err != nil {
		t.Fatalf("LoadManifestFromDir failed: %v", err)
	}

	if m.Name != "claude-sample" {
		t.Errorf("expected name 'claude-sample', got '%s'", m.Name)
	}
	if m.Version != "1.2.0" {
		t.Errorf("expected version '1.2.0', got '%s'", m.Version)
	}
	if m.Author != "Anthropic Community" {
		t.Errorf("expected author 'Anthropic Community', got '%s'", m.Author)
	}
	if len(m.Skills) != 2 || m.Skills[0] != "skills/review" {
		t.Errorf("unexpected skills: %+v", m.Skills)
	}
	if srv, ok := m.MCPServers["sample-srv"]; !ok || srv.Command != "node" {
		t.Errorf("expected mcp server 'sample-srv' from .mcp.json, got %+v", m.MCPServers)
	}
	if cfg, ok := m.UserConfig["apiKey"]; !ok || !cfg.Sensitive {
		t.Errorf("expected userConfig 'apiKey' with sensitive=true, got %+v", m.UserConfig)
	}

	// 2. 测试 Codex / ChatGPT 规范插件目录
	codexDir := filepath.Join(tmpDir, "codex-tool")
	codexMetaDir := filepath.Join(codexDir, ".codex-plugin")
	if err := os.MkdirAll(codexMetaDir, 0755); err != nil {
		t.Fatalf("mkdir failed: %v", err)
	}
	codexJSON := `{
		"name": "codex-sample",
		"version": "2.0.0",
		"skills": "single-skill-path"
	}`
	if err := os.WriteFile(filepath.Join(codexMetaDir, "plugin.json"), []byte(codexJSON), 0644); err != nil {
		t.Fatalf("write file failed: %v", err)
	}

	mCodex, err := LoadManifestFromDir(codexDir)
	if err != nil {
		t.Fatalf("LoadManifestFromDir for codex failed: %v", err)
	}
	if mCodex.Name != "codex-sample" {
		t.Errorf("expected name 'codex-sample', got '%s'", mCodex.Name)
	}
	if len(mCodex.Skills) != 1 || mCodex.Skills[0] != "single-skill-path" {
		t.Errorf("expected single skill string to slice, got %+v", mCodex.Skills)
	}
}

func TestFindManifestFile_PrefersCoFellowDir(t *testing.T) {
	dir := t.TempDir()
	// 同时放三份清单：自有格式必须胜出，否则同一插件在不同生态里会解析出
	// 不同 name/version，安装记录的 ID 也会随目录顺序漂移。
	for _, rel := range []string{
		".cofellow-plugin/plugin.json",
		".zcode-plugin/plugin.json",
		".claude-plugin/plugin.json",
	} {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(full, []byte(`{"name":"sample","version":"1.0.0"}`), 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
	}

	path, format, err := FindManifestFile(dir)
	if err != nil {
		t.Fatalf("FindManifestFile: %v", err)
	}
	if format != "cofellow" {
		t.Fatalf("format = %q, want cofellow", format)
	}
	if filepath.ToSlash(path) != filepath.ToSlash(filepath.Join(dir, ".cofellow-plugin", "plugin.json")) {
		t.Fatalf("path = %q", path)
	}
}

func TestParseMarketplaceManifest(t *testing.T) {
	catalogJSON := `{
		"name": "zcode-plugins-official",
		"description": "Official Marketplace",
		"featured": ["browser-use", "documents"],
		"plugins": [
			{
				"name": "browser-use",
				"category": "automation",
				"description": "Browser automation skill",
				"version": "0.5.1",
				"listing": {
					"displayName": "Browser Use",
					"icon": "globe"
				}
			}
		]
	}`

	catalog, err := ParseMarketplaceManifest([]byte(catalogJSON))
	if err != nil {
		t.Fatalf("ParseMarketplaceManifest failed: %v", err)
	}
	if catalog.Name != "zcode-plugins-official" {
		t.Errorf("expected catalog name 'zcode-plugins-official', got '%s'", catalog.Name)
	}
	if len(catalog.Featured) != 2 || catalog.Featured[0] != "browser-use" {
		t.Errorf("unexpected featured: %+v", catalog.Featured)
	}
	if len(catalog.Plugins) != 1 || catalog.Plugins[0].Listing.DisplayName != "Browser Use" {
		t.Errorf("unexpected plugins: %+v", catalog.Plugins)
	}
}

// tags 与 keywords 两路关键词必须去重合并（云端市场两种都写）。
func TestMergeTags_DedupesAcrossKeys(t *testing.T) {
	data := []byte(`{"plugins":[{"name":"x","tags":["git","commit"],"keywords":["commit","branch"," git "]}]}`)
	catalog, err := ParseMarketplaceCatalog(data)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got := catalog.Plugins[0].Tags
	want := []string{"git", "commit", "branch"}
	if len(got) != len(want) {
		t.Fatalf("tags = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("tags = %v, want %v", got, want)
		}
	}
}

// 条目顶层的 homepage/repository/license/examplePrompts 要下沉到 listing。
func TestParseCatalogEntry_TopLevelMetadataFlowsIntoListing(t *testing.T) {
	data := []byte(`{"plugins":[{"name":"x","homepage":"https://a.example",
		"repository":"https://github.com/o/r","license":"MIT","examplePrompts":["do a thing"]}]}`)
	catalog, err := ParseMarketplaceCatalog(data)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	listing := catalog.Plugins[0].Listing
	if listing == nil {
		t.Fatal("listing should not be nil")
	}
	if listing.Homepage != "https://a.example" || listing.Repository != "https://github.com/o/r" ||
		listing.License != "MIT" {
		t.Fatalf("listing metadata not populated: %+v", listing)
	}
	if len(listing.ExamplePrompts) != 1 || listing.ExamplePrompts[0] != "do a thing" {
		t.Fatalf("example prompts not populated: %+v", listing.ExamplePrompts)
	}
}
