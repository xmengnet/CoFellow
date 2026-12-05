package plugin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/skills"
)

func TestProjectorEnvironmentDetection(t *testing.T) {
	env := DetectSystemEnvironment()
	// 环境探测只要正常执行不 panic 即可
	t.Logf("Detected env: node=%v (%s), python=%v (%s)", env.HasNode, env.NodePath, env.HasPython, env.PythonPath)
}

func TestProjectorSkillsAndDiagnostics(t *testing.T) {
	tmpDir := t.TempDir()
	store := NewStore(filepath.Join(tmpDir, "store"))
	_ = store.EnsureDirectories()

	// 1. 构造一个包含 Skills 和 UI 声明的已安装插件
	pluginDir := filepath.Join(tmpDir, "installed", "my-plugin")
	_ = os.MkdirAll(filepath.Join(pluginDir, ".zcode-plugin"), 0755)
	_ = os.WriteFile(filepath.Join(pluginDir, ".zcode-plugin", "plugin.json"),
		[]byte(`{
			"name": "my-plugin",
			"version": "1.0.0",
			"skills": ["skills/coder"],
			"ui": [{"id": "view", "title": "Dashboard", "path": "ui/index.html"}]
		}`), 0644)

	_ = os.MkdirAll(filepath.Join(pluginDir, "skills", "coder"), 0755)
	_ = os.WriteFile(filepath.Join(pluginDir, "skills", "coder", "SKILL.md"),
		[]byte("---\nname: my-coder\ndescription: expert coder\n---\nCoder instructions"), 0644)

	record := &InstalledPluginRecord{
		ID:          "my-plugin@zcode-plugins-official",
		Name:        "my-plugin",
		Marketplace: OfficialMarketplaceID,
		Version:     "1.0.0",
		InstallPath: pluginDir,
		Enabled:     true,
	}
	_ = store.SaveInstalled(record)

	skillReg := skills.NewRegistry()
	proj := NewProjector(store, skillReg)
	defer proj.Close()

	ctx := context.Background()
	_, err := proj.ProjectAll(ctx)
	if err != nil {
		t.Fatalf("ProjectAll failed: %v", err)
	}

	// 校验技能是否成功投影
	sk, ok := skillReg.Get("my-coder")
	if !ok || sk == nil {
		t.Fatalf("expected skill 'my-coder' to be registered, but not found")
	}
	if sk.Description != "expert coder" {
		t.Errorf("unexpected skill description: %s", sk.Description)
	}
	// 技能必须带上来源插件名：设置页按它分组（原版 skill.scope=plugin 的等价信息）。
	// 单技能分支（skills/coder 目录下直接有 SKILL.md）与集合分支都要标注。
	if sk.PluginName != "my-plugin" {
		t.Errorf("skill PluginName = %q, want my-plugin", sk.PluginName)
	}

	// 校验诊断是否包含 UI 优雅降级说明
	diags := proj.Diagnostics()
	foundUIDiag := false
	for _, d := range diags {
		if d.Severity == "info" && d.PluginID == record.ID {
			foundUIDiag = true
			break
		}
	}
	if !foundUIDiag {
		t.Errorf("expected UI degradation diagnostic, got: %+v", diags)
	}

	// 2. 禁用该插件后重新投影，技能应不再重新载入
	_ = store.SetPluginEnabled(record.ID, false)
	emptyReg := skills.NewRegistry()
	proj2 := NewProjector(store, emptyReg)
	defer proj2.Close()

	_, _ = proj2.ProjectAll(ctx)
	if _, ok := emptyReg.Get("my-coder"); ok {
		t.Errorf("disabled plugin skill should not be projected")
	}
}

// TestProjectorSkipsSurfaceBackedMCP 面板绑定的 MCP 不投影、对应 *-viewer 技能不注册。
//
// 这是「不装 ZCode 也能用」的关键：官方 Office 插件的 MCP command 指向 ZCode
// 桌面端二进制，只服务侧栏面板；CoFellow 没有面板宿主，保留它就把 ZCode 变成
// 隐性依赖。制作类技能必须继续注册。
func TestProjectorSkipsSurfaceBackedMCP(t *testing.T) {
	tmpDir := t.TempDir()
	store := NewStore(filepath.Join(tmpDir, "store"))
	if err := store.EnsureDirectories(); err != nil {
		t.Fatalf("EnsureDirectories: %v", err)
	}

	pluginDir := filepath.Join(tmpDir, "installed", "office")
	_ = os.MkdirAll(filepath.Join(pluginDir, ".cofellow-plugin"), 0o755)
	_ = os.WriteFile(filepath.Join(pluginDir, ".cofellow-plugin", "plugin.json"),
		[]byte(`{
			"name": "office",
			"version": "1.0.0",
			"skills": ["skills"],
			"mcpServers": {
				"viewer": {"type": "stdio", "command": "/nonexistent/zcode-binary", "args": ["server.mjs"]}
			},
			"ui": {"surfaces": [
				{"id": "office", "title": "Office", "server": "viewer", "resourceUri": "ui://office/panel.html"}
			]}
		}`), 0o644)
	for _, name := range []string{"pdf", "pdf-viewer"} {
		dir := filepath.Join(pluginDir, "skills", name)
		_ = os.MkdirAll(dir, 0o755)
		_ = os.WriteFile(filepath.Join(dir, "SKILL.md"),
			[]byte("---\nname: "+name+"\ndescription: test\n---\nbody"), 0o644)
	}

	_ = store.SaveInstalled(&InstalledPluginRecord{
		ID:          "office@" + OfficialMarketplaceID,
		Name:        "office",
		Marketplace: OfficialMarketplaceID,
		Version:     "1.0.0",
		InstallPath: pluginDir,
		Enabled:     true,
	})

	reg := skills.NewRegistry()
	proj := NewProjector(store, reg)
	defer proj.Close()

	toolsOut, err := proj.ProjectAll(context.Background())
	if err != nil {
		t.Fatalf("ProjectAll: %v", err)
	}
	if len(toolsOut) != 0 {
		t.Fatalf("surface-backed MCP must not be projected, got %d tools", len(toolsOut))
	}
	if _, ok := reg.Get("pdf"); !ok {
		t.Fatal("production skill must stay registered")
	}
	if _, ok := reg.Get("pdf-viewer"); ok {
		t.Fatal("surface viewer skill must not be registered")
	}

	var sawSkip bool
	for _, d := range proj.Diagnostics() {
		if d.Severity == "warning" || d.Severity == "error" {
			t.Fatalf("skipped MCP must not produce failure diagnostics: %+v", d)
		}
		if d.Severity == "info" && strings.Contains(d.Message, "面板 MCP") {
			sawSkip = true
		}
	}
	if !sawSkip {
		t.Fatalf("expected an info diagnostic about skipped surface MCP, got %+v", proj.Diagnostics())
	}
}

// TestProjectorReportsMissingRequiredUserConfig 必填配置缺失时必须给出可见诊断。
func TestProjectorReportsMissingRequiredUserConfig(t *testing.T) {
	tmpDir := t.TempDir()
	store := NewStore(filepath.Join(tmpDir, "store"))
	if err := store.EnsureDirectories(); err != nil {
		t.Fatalf("EnsureDirectories failed: %v", err)
	}

	pluginDir := filepath.Join(tmpDir, "installed", "needs-key")
	_ = os.MkdirAll(filepath.Join(pluginDir, ".zcode-plugin"), 0o755)
	_ = os.WriteFile(filepath.Join(pluginDir, ".zcode-plugin", "plugin.json"),
		[]byte(`{
			"name": "needs-key",
			"version": "1.0.0",
			"userConfig": {"token": {"type": "string", "title": "API Token", "required": true}}
		}`), 0o644)

	record := &InstalledPluginRecord{
		ID:          "needs-key@" + OfficialMarketplaceID,
		Name:        "needs-key",
		Marketplace: OfficialMarketplaceID,
		Version:     "1.0.0",
		InstallPath: pluginDir,
		Enabled:     true,
	}
	if err := store.SaveInstalled(record); err != nil {
		t.Fatalf("SaveInstalled failed: %v", err)
	}

	proj := NewProjector(store, skills.NewRegistry())
	defer proj.Close()

	if _, err := proj.ProjectAll(context.Background()); err != nil {
		t.Fatalf("ProjectAll failed: %v", err)
	}

	found := false
	for _, diag := range proj.Diagnostics() {
		if diag.PluginID == record.ID && diag.Severity == "warning" && strings.Contains(diag.Message, "token") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected missing required config diagnostic, got %+v", proj.Diagnostics())
	}
}

// TestProjectorProjectsHTTPMCPServer 覆盖 http 型 MCP：URL 从 userConfig 展开，
// 鉴权头支持 userConfig 与宿主环境变量展开，握手成功后工具应带插件命名空间注册。
func TestProjectorProjectsHTTPMCPServer(t *testing.T) {
	const remoteToken = "remote" + "-token"
	t.Setenv("ZCODE_GO_PLUGIN_HEADER_TEST", "from-host-env")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+remoteToken {
			t.Errorf("unexpected Authorization header: %q", got)
		}
		if got := r.Header.Get("X-Plugin-Mode"); got != "from-host-env" {
			t.Errorf("unexpected X-Plugin-Mode header: %q", got)
		}
		var req struct {
			ID     int64  `json:"id"`
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)

		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "test-session")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{"protocolVersion": "2024-11-05"},
			})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{
					"tools": []map[string]any{
						{"name": "ping", "description": "Ping remote server", "inputSchema": map[string]any{"type": "object"}},
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	tmpDir := t.TempDir()
	store := NewStore(filepath.Join(tmpDir, "store"))
	if err := store.EnsureDirectories(); err != nil {
		t.Fatalf("EnsureDirectories failed: %v", err)
	}

	pluginDir := filepath.Join(tmpDir, "installed", "remote-plugin")
	_ = os.MkdirAll(filepath.Join(pluginDir, ".zcode-plugin"), 0o755)
	manifest := `{
		"name": "remote-plugin",
		"version": "1.0.0",
		"userConfig": {
			"endpoint": {"type": "string", "required": true},
			"token": {"type": "string", "required": true}
		},
		"mcpServers": {
			"remote": {
				"type": "http",
				"url": "${user_config.endpoint}",
				"headers": {
					"Authorization": "Bearer ${user_config.token}",
					"X-Plugin-Mode": "${ZCODE_GO_PLUGIN_HEADER_TEST}"
				},
				"timeoutMs": 15000,
				"protocolVersion": "2024-11-05"
			}
		}
	}`
	_ = os.WriteFile(filepath.Join(pluginDir, ".zcode-plugin", "plugin.json"), []byte(manifest), 0o644)

	record := &InstalledPluginRecord{
		ID:          "remote-plugin@" + OfficialMarketplaceID,
		Name:        "remote-plugin",
		Marketplace: OfficialMarketplaceID,
		Version:     "1.0.0",
		InstallPath: pluginDir,
		Enabled:     true,
		UserConfig:  map[string]string{"endpoint": server.URL, "token": remoteToken},
	}
	if err := store.SaveInstalled(record); err != nil {
		t.Fatalf("SaveInstalled failed: %v", err)
	}

	proj := NewProjector(store, skills.NewRegistry())
	defer proj.Close()

	projected, err := proj.ProjectAll(context.Background())
	if err != nil {
		t.Fatalf("ProjectAll failed: %v", err)
	}
	if len(projected) != 1 {
		t.Fatalf("expected 1 projected tool, got %d (diagnostics: %+v)", len(projected), proj.Diagnostics())
	}
	if name := projected[0].Metadata().Name; name != "remote-plugin__ping" {
		t.Errorf("unexpected tool name: %s", name)
	}
}

// TestProjectorTagsCollectionSkills 集合形态的技能目录（skills/ 下多个子目录）
// 也必须带上插件名——这条路径过去走 Registry.ScanDirectory，标注插件名后
// 改用本包的扫描，避免设置页把所有插件技能都归进「已安装」。
func TestProjectorTagsCollectionSkills(t *testing.T) {
	tmpDir := t.TempDir()
	store := NewStore(filepath.Join(tmpDir, "store"))
	_ = store.EnsureDirectories()

	pluginDir := filepath.Join(tmpDir, "installed", "kit")
	_ = os.MkdirAll(filepath.Join(pluginDir, ".zcode-plugin"), 0755)
	_ = os.WriteFile(filepath.Join(pluginDir, ".zcode-plugin", "plugin.json"),
		[]byte(`{"name":"kit","version":"1.0.0","skills":["skills"]}`), 0644)
	for _, name := range []string{"alpha", "beta"} {
		dir := filepath.Join(pluginDir, "skills", name)
		_ = os.MkdirAll(dir, 0755)
		_ = os.WriteFile(filepath.Join(dir, "SKILL.md"),
			[]byte("---\nname: "+name+"\ndescription: "+name+" skill\n---\nbody"), 0644)
	}
	_ = store.SaveInstalled(&InstalledPluginRecord{
		ID:          "kit@zcode-plugins-official",
		Name:        "kit",
		Marketplace: OfficialMarketplaceID,
		Version:     "1.0.0",
		InstallPath: pluginDir,
		Enabled:     true,
	})

	reg := skills.NewRegistry()
	proj := NewProjector(store, reg)
	defer proj.Close()
	if _, err := proj.ProjectAll(context.Background()); err != nil {
		t.Fatalf("ProjectAll: %v", err)
	}

	for _, name := range []string{"alpha", "beta"} {
		sk, ok := reg.Get(name)
		if !ok {
			t.Fatalf("expected skill %q to be projected", name)
		}
		if sk.PluginName != "kit" {
			t.Errorf("skill %q PluginName = %q, want kit", name, sk.PluginName)
		}
	}
}
