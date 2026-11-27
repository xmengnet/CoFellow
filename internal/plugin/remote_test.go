package plugin

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// buildTarGz 造一个带顶层目录的 tar.gz（模拟 GitHub codeload 的归档布局）。
func buildTarGz(t *testing.T, topLevel string, files map[string]string) []byte {
	t.Helper()

	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)

	if err := tw.WriteHeader(&tar.Header{
		Name:     topLevel + "/",
		Typeflag: tar.TypeDir,
		Mode:     0o755,
	}); err != nil {
		t.Fatalf("write dir header: %v", err)
	}

	for name, content := range files {
		if err := tw.WriteHeader(&tar.Header{
			Name:     topLevel + "/" + name,
			Typeflag: tar.TypeReg,
			Mode:     0o644,
			Size:     int64(len(content)),
		}); err != nil {
			t.Fatalf("write file header: %v", err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatalf("write file: %v", err)
		}
	}

	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gzw.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	return buf.Bytes()
}

func TestExtractSubdir(t *testing.T) {
	archive := buildTarGz(t, "repo-main", map[string]string{
		"README.md": "root readme",
		"plugins/sample/.claude-plugin/plugin.json": `{"name":"sample","version":"1.0.0"}`,
		"plugins/sample/skills/demo/SKILL.md":       "---\nname: demo\n---\nbody",
		"plugins/other/.claude-plugin/plugin.json":  `{"name":"other"}`,
	})

	dest := t.TempDir()
	if err := extractSubdir(archive, "plugins/sample", dest); err != nil {
		t.Fatalf("extractSubdir: %v", err)
	}

	// 只应解出目标子目录的内容
	if _, err := os.Stat(filepath.Join(dest, "README.md")); err == nil {
		t.Errorf("root file should not be extracted")
	}
	if _, err := os.Stat(filepath.Join(dest, ".claude-plugin", "plugin.json")); err != nil {
		t.Errorf("expected plugin.json extracted: %v", err)
	}
	if _, _, err := FindManifestFile(dest); err != nil {
		t.Errorf("expected valid manifest: %v", err)
	}

	manifest, err := LoadManifestFromDir(dest)
	if err != nil {
		t.Fatalf("load manifest: %v", err)
	}
	if manifest.Name != "sample" {
		t.Errorf("expected name sample, got %s", manifest.Name)
	}
}

func TestExtractSubdirRejectsTraversal(t *testing.T) {
	archive := buildTarGz(t, "repo-main", map[string]string{
		"plugins/sample/../../evil.txt": "escape",
	})

	dest := t.TempDir()
	// 路径穿越条目必须被拒绝（或至少不写到目标目录之外）
	err := extractSubdir(archive, "plugins/sample", dest)
	if err == nil {
		if _, statErr := os.Stat(filepath.Join(filepath.Dir(dest), "evil.txt")); statErr == nil {
			t.Fatalf("archive traversal escaped destination")
		}
	}
}

func TestResolveRepoSource(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.EnsureDirectories(); err != nil {
		t.Fatalf("ensure: %v", err)
	}

	cases := []struct {
		name        string
		marketplace string
		source      *MarketplaceSource
		wantRepo    string
		wantSub     string
	}{
		{
			name:        "git-subdir",
			marketplace: ClaudeMarketplaceID,
			source:      &MarketplaceSource{Type: SourceTypeGitSubdir, URL: "https://github.com/adobe/skills.git", Path: "plugins/creative", Ref: "main"},
			wantRepo:    "adobe/skills",
			wantSub:     "plugins/creative",
		},
		{
			name:        "relative resolves to marketplace repo",
			marketplace: ClaudeMarketplaceID,
			source:      &MarketplaceSource{Type: SourceTypeRelative, Path: "./plugins/agent-sdk-dev"},
			wantRepo:    ClaudeMarketplaceGitHub,
			wantSub:     "plugins/agent-sdk-dev",
		},
		{
			name:        "git url",
			marketplace: ClaudeMarketplaceID,
			source:      &MarketplaceSource{Type: SourceTypeGit, URL: "https://github.com/endorlabs/ai-plugins.git"},
			wantRepo:    "endorlabs/ai-plugins",
			wantSub:     "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo, _, sub, err := resolveRepoSource(store, tc.marketplace, MarketplaceEntry{Name: "x", Source: tc.source})
			if err != nil {
				t.Fatalf("resolveRepoSource: %v", err)
			}
			if repo != tc.wantRepo {
				t.Errorf("repo = %q, want %q", repo, tc.wantRepo)
			}
			if sub != tc.wantSub {
				t.Errorf("sub = %q, want %q", sub, tc.wantSub)
			}
		})
	}
}

func TestParseMarketplaceCatalogRelativeSource(t *testing.T) {
	data := []byte(`{
	  "name": "test-market",
	  "plugins": [
	    {"name": "rel", "source": "./plugins/rel"},
	    {"name": "sub", "source": {"source": "git-subdir", "url": "https://github.com/o/r.git", "path": "plugins/sub", "sha": "abc123"}},
	    {"name": "builtin", "source": "filesystem", "cachePath": "/tmp/x"}
	  ]
	}`)

	catalog, err := ParseMarketplaceCatalog(data)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	byName := map[string]MarketplaceEntry{}
	for _, p := range catalog.Plugins {
		byName[p.Name] = p
	}

	if got := byName["rel"].Source.Type; got != SourceTypeRelative {
		t.Errorf("relative source type = %q", got)
	}
	if got := byName["rel"].Source.Path; got != "./plugins/rel" {
		t.Errorf("relative path = %q", got)
	}
	if got := byName["sub"].Source.Ref; got != "abc123" {
		// sha 作为版本锚点回填 ref
		t.Errorf("git-subdir ref should fall back to sha, got %q", got)
	}
	if got := byName["builtin"].Source.Type; got != "filesystem" {
		t.Errorf("filesystem source type = %q", got)
	}
}

func TestRefreshCatalogFromRemote(t *testing.T) {
	catalogJSON := `{
	  "name": "test-market",
	  "plugins": [{"name": "alpha", "description": "Alpha plugin"}]
	}`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(catalogJSON))
	}))
	defer server.Close()

	store := NewStore(t.TempDir())
	if err := store.EnsureDirectories(); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if err := store.AddMarketplace(KnownMarketplaceRecord{
		ID:   "test-market",
		Name: "test-market",
		Source: MarketplaceSource{
			Type: SourceTypeURL,
			URL:  server.URL + "/marketplace.json",
		},
	}); err != nil {
		t.Fatalf("add marketplace: %v", err)
	}

	catalog, err := store.RefreshCatalog(context.Background(), "test-market")
	if err != nil {
		t.Fatalf("RefreshCatalog: %v", err)
	}
	if len(catalog.Plugins) != 1 || catalog.Plugins[0].Name != "alpha" {
		t.Fatalf("unexpected catalog: %+v", catalog)
	}

	// 快照必须落盘，离线时也能用
	cached, err := store.LoadMarketplaceCatalog("test-market")
	if err != nil {
		t.Fatalf("LoadMarketplaceCatalog: %v", err)
	}
	if len(cached.Plugins) != 1 {
		t.Errorf("cached catalog should keep 1 plugin, got %d", len(cached.Plugins))
	}

	// pluginCount 与 lastUpdated 应被更新
	for _, known := range store.ListMarketplaces() {
		if known.ID == "test-market" {
			if known.PluginCount != 1 {
				t.Errorf("pluginCount = %d, want 1", known.PluginCount)
			}
			if known.LastUpdated == "" {
				t.Errorf("lastUpdated should be set")
			}
		}
	}
}

func TestRefreshCatalogFailureKeepsSnapshot(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.EnsureDirectories(); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if err := store.AddMarketplace(KnownMarketplaceRecord{
		ID:     "offline-market",
		Name:   "offline-market",
		Source: MarketplaceSource{Type: SourceTypeURL, URL: "http://127.0.0.1:1/marketplace.json"},
	}); err != nil {
		t.Fatalf("add marketplace: %v", err)
	}

	// 先写入一份快照
	if err := store.SaveMarketplaceCatalog("offline-market", &MarketplaceManifest{
		Name: "offline-market",
		Plugins: []MarketplaceEntry{
			{Name: "cached", Description: "cached entry"},
		},
	}); err != nil {
		t.Fatalf("save snapshot: %v", err)
	}

	if _, err := store.RefreshCatalog(context.Background(), "offline-market"); err == nil {
		t.Fatal("expected refresh failure for unreachable source")
	}

	// 失败不应清空已有快照
	cached, err := store.LoadMarketplaceCatalog("offline-market")
	if err != nil {
		t.Fatalf("cached snapshot lost: %v", err)
	}
	if len(cached.Plugins) != 1 || cached.Plugins[0].Name != "cached" {
		t.Errorf("cached snapshot changed: %+v", cached.Plugins)
	}
}

func TestCatalogURLsFromGitHubSource(t *testing.T) {
	urls := catalogURLs(&KnownMarketplaceRecord{
		ID:     ClaudeMarketplaceID,
		Source: MarketplaceSource{Type: SourceTypeGitHub, Repo: "anthropics/claude-plugins-official"},
	})
	if len(urls) != 3 {
		t.Fatalf("expected 3 candidate urls, got %d", len(urls))
	}
	if urls[0] != "https://raw.githubusercontent.com/anthropics/claude-plugins-official/HEAD/.cofellow-plugin/marketplace.json" {
		t.Errorf("unexpected primary url: %s", urls[0])
	}
	if urls[1] != "https://raw.githubusercontent.com/anthropics/claude-plugins-official/HEAD/.claude-plugin/marketplace.json" {
		t.Errorf("unexpected fallback url: %s", urls[1])
	}
}

func TestGitHubRepoFromURL(t *testing.T) {
	cases := map[string]string{
		"https://github.com/adobe/skills.git":           "adobe/skills",
		"https://github.com/anthropics/x":               "anthropics/x",
		"git@github.com:42Crunch-AI/claude-plugins.git": "42Crunch-AI/claude-plugins",
		"https://gitlab.com/foo/bar.git":                "",
		"https://example.com/not-github":                "",
	}
	for input, want := range cases {
		if got := githubRepoFromURL(input); got != want {
			t.Errorf("githubRepoFromURL(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestEnsureDefaultMarketplacesRegistersPublicSources(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.EnsureDirectories(); err != nil {
		t.Fatalf("ensure: %v", err)
	}

	var official, claude *KnownMarketplaceRecord
	for _, known := range store.ListMarketplaces() {
		switch known.ID {
		case OfficialMarketplaceID:
			copied := known
			official = &copied
		case ClaudeMarketplaceID:
			copied := known
			claude = &copied
		}
	}

	if official == nil || official.Source.URL != OfficialMarketplaceCDNURL {
		t.Errorf("official marketplace should point at the CDN catalog: %+v", official)
	}
	if claude == nil || claude.Source.Repo != ClaudeMarketplaceGitHub {
		t.Errorf("claude marketplace should point at the GitHub repo: %+v", claude)
	}

	// 两个源都必须是可拉取的目录地址
	for _, record := range []*KnownMarketplaceRecord{official, claude} {
		if len(catalogURLs(record)) == 0 {
			t.Errorf("marketplace %s has no fetchable catalog url", record.ID)
		}
	}

	// 快照 JSON 里的 marketplace 名字要能被 ParseMarketplaceCatalog 稳定读出
	if _, err := json.Marshal(official.Source); err != nil {
		t.Fatalf("marshal source: %v", err)
	}
}
