package plugin

import (
	"archive/zip"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBuildOfficialMarketplace_Deterministic 覆盖云端市场导出的两个硬性要求：
// 目录可用（URL/哈希齐全），以及相同输入重复构建得到相同字节。
func TestBuildOfficialMarketplace_Deterministic(t *testing.T) {
	const base = "https://cofellow.your-domain.example"
	out1 := t.TempDir()
	out2 := t.TempDir()

	catalog1, err := BuildOfficialMarketplace(out1, base)
	if err != nil {
		t.Fatalf("BuildOfficialMarketplace: %v", err)
	}
	if _, err := BuildOfficialMarketplace(out2, base); err != nil {
		t.Fatalf("second build: %v", err)
	}

	if want := len(builtinPluginDefs) + len(curatedCloudPlugins); len(catalog1.Plugins) != want {
		t.Fatalf("catalog plugins = %d, want %d", len(catalog1.Plugins), want)
	}
	for _, name := range cloudFeaturedPlugins {
		found := false
		for _, entry := range catalog1.Plugins {
			if entry.Name == name {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("featured plugin %s missing from catalog", name)
		}
	}
	// 推荐的第三方条目沿用原发布者 CDN，不受本站 base URL 影响。
	curated := make(map[string]MarketplaceEntry, len(curatedCloudPlugins))
	for _, entry := range curatedCloudPlugins {
		curated[entry.Name] = entry
	}

	for _, entry := range catalog1.Plugins {
		if entry.Source == nil {
			t.Fatalf("%s has no source", entry.Name)
		}
		if entry.Source.Type != SourceTypeURL {
			t.Errorf("%s source type = %s, want url", entry.Name, entry.Source.Type)
		}
		wantURL := base + "/plugins/pkgs/" + entry.Name + "-" + entry.Version + ".zip"
		if want, ok := curated[entry.Name]; ok {
			wantURL = want.Source.URL
		}
		if entry.Source.URL != wantURL {
			t.Errorf("%s url = %q, want %q", entry.Name, entry.Source.URL, wantURL)
		}
		if len(entry.Source.SHA256) != 64 {
			t.Errorf("%s sha256 = %q, want 64 hex chars", entry.Name, entry.Source.SHA256)
		}
		if entry.PublisherType != "official" {
			t.Errorf("%s publisherType = %q", entry.Name, entry.PublisherType)
		}
	}

	// 目录本身可被客户端的解析器读回。
	raw, err := os.ReadFile(filepath.Join(out1, "plugins", "marketplace.json"))
	if err != nil {
		t.Fatalf("read catalog: %v", err)
	}
	var parsed MarketplaceManifest
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("parse catalog: %v", err)
	}
	if parsed.Name != "cofellow-official" {
		t.Errorf("catalog name = %q", parsed.Name)
	}

	// 重复构建必须逐字节一致，否则每次发布都会制造假更新。
	for _, entry := range catalog1.Plugins {
		if _, ok := curated[entry.Name]; ok {
			continue
		}
		name := entry.Name + "-" + entry.Version + ".zip"
		first, err := os.ReadFile(filepath.Join(out1, "plugins", "pkgs", name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		second, err := os.ReadFile(filepath.Join(out2, "plugins", "pkgs", name))
		if err != nil {
			t.Fatalf("read second %s: %v", name, err)
		}
		if string(first) != string(second) {
			t.Fatalf("%s is not deterministic across builds", name)
		}
	}

	// 包内必须带清单，否则客户端解压后会拒绝安装。
	reader, err := zip.OpenReader(filepath.Join(out1, "plugins", "pkgs",
		"cofellow-git-0.1.1.zip"))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	defer reader.Close()
	foundManifest := false
	for _, file := range reader.File {
		if strings.HasSuffix(file.Name, ".cofellow-plugin/plugin.json") {
			foundManifest = true
		}
	}
	if !foundManifest {
		t.Fatal("archive is missing .cofellow-plugin/plugin.json")
	}

	index, err := os.ReadFile(filepath.Join(out1, "index.html"))
	if err != nil {
		t.Fatalf("read index: %v", err)
	}
	if !strings.Contains(string(index), base+"/"+CloudMarketplaceCatalogPath) {
		t.Error("index.html does not show the catalog URL")
	}
}

// TestBuildOfficialMarketplace_Installable 用本地静态服务模拟 CDN：
// 客户端按 URL 拉目录、按 sha256 下载并安装，验证整条云端链路。
func TestBuildOfficialMarketplace_Installable(t *testing.T) {
	outDir := t.TempDir()
	server := httptest.NewServer(http.FileServer(http.Dir(outDir)))
	defer server.Close()

	if _, err := BuildOfficialMarketplace(outDir, server.URL); err != nil {
		t.Fatalf("build: %v", err)
	}

	store := NewStore(filepath.Join(t.TempDir(), "store"))
	if err := store.EnsureDirectories(); err != nil {
		t.Fatalf("EnsureDirectories: %v", err)
	}
	const marketplaceID = "cofellow-test-cloud"
	if err := store.AddMarketplace(KnownMarketplaceRecord{
		ID:   marketplaceID,
		Name: marketplaceID,
		Source: MarketplaceSource{
			Type: SourceTypeURL,
			URL:  server.URL + "/" + CloudMarketplaceCatalogPath,
		},
	}); err != nil {
		t.Fatalf("AddMarketplace: %v", err)
	}

	catalog, err := store.RefreshCatalog(context.Background(), marketplaceID)
	if err != nil {
		t.Fatalf("RefreshCatalog: %v", err)
	}

	var target MarketplaceEntry
	for _, entry := range catalog.Plugins {
		if entry.Name == "cofellow-git" {
			target = entry
			break
		}
	}
	if target.Name == "" {
		t.Fatal("cofellow-git not found in cloud catalog")
	}

	outcome, err := InstallFromCatalog(context.Background(), store, marketplaceID, target, nil)
	if err != nil {
		t.Fatalf("InstallFromCatalog: %v", err)
	}
	if outcome == nil || outcome.Record == nil {
		t.Fatal("install returned no record")
	}

	skill := filepath.Join(outcome.Record.InstallPath, "skills", "git-commit", "SKILL.md")
	if _, err := os.Stat(skill); err != nil {
		t.Fatalf("installed plugin missing skill file: %v", err)
	}
	if _, _, err := FindManifestFile(outcome.Record.InstallPath); err != nil {
		t.Fatalf("installed plugin has no manifest: %v", err)
	}
}
