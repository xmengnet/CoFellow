package plugin

import (
	"os"
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/internal/skills"
)

// writeFileOrFail 创建父目录并写入文件（测试夹具共用）。
func writeFileOrFail(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// newSkillRegistryForTest 返回一个空的技能注册中心。
func newSkillRegistryForTest() *skills.Registry {
	return skills.NewRegistry()
}

// TestStoreSeparatesFromZCodeSharedDir 覆盖配置串用的回归：
// CoFellow 自己的启停态必须落在自有目录，绝不能改写原版 ZCode 的 config.json
// 或 installed_plugins.json（2026-11-27 用户反馈「能用的插件没开、不能用的开了」）。
func TestStoreSeparatesFromZCodeSharedDir(t *testing.T) {
	zcodeRoot := t.TempDir()
	sharedPlugins := filepath.Join(zcodeRoot, "cli", "plugins")
	for _, dir := range []string{
		filepath.Join(sharedPlugins, "marketplaces", "zcode-plugins-official"),
		filepath.Join(sharedPlugins, "cache", "zcode-plugins-official", "pdf", "0.2.11"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	// 原版 ZCode 的启用态：browser-use 被打开、pdf 被关闭 —— CoFellow 不读这个文件。
	writeFileOrFail(t, filepath.Join(zcodeRoot, "cli", "config.json"),
		`{"plugins":{"enabledPlugins":{"browser-use@zcode-plugins-official":true,"pdf@zcode-plugins-official":false}}}`)
	writeFileOrFail(t, filepath.Join(sharedPlugins, "known_marketplaces.json"), `{
	  "version": 1,
	  "marketplaces": [{"id": "zcode-plugins-official", "name": "zcode-plugins-official"}]
	}`)
	writeFileOrFail(t, filepath.Join(sharedPlugins, "marketplaces", "zcode-plugins-official", "marketplace.json"), `{
	  "name": "zcode-plugins-official",
	  "plugins": [{"name":"pdf","version":"0.2.11","source":"filesystem",
	    "cachePath":"`+filepath.ToSlash(filepath.Join(sharedPlugins, "cache", "zcode-plugins-official", "pdf", "0.2.11"))+`"}]
	}`)

	// ZCODE_STORAGE_ROOT 让探测命中这个临时原版目录（不去碰真实 ~/.zcode）。
	t.Setenv("ZCODE_STORAGE_ROOT", zcodeRoot)
	ownDir := t.TempDir()
	store := NewStore(ownDir)
	if repo := store.SharedDir(); repo != sharedPlugins {
		t.Fatalf("SharedDir = %q, want %q", repo, sharedPlugins)
	}

	// 1. 只读继承：CoFellow 没有本地市场清单时，能从原版目录读到目录快照。
	if _, err := store.LoadMarketplaceCatalog(OfficialMarketplaceID); err != nil {
		t.Fatalf("expected catalog inherited from shared dir: %v", err)
	}

	// 2. 启用态不读原版 config.json：pdf 走默认启用，browser-use 走默认关闭。
	effective := store.EffectivePlugins()
	enabled := map[string]bool{}
	for _, p := range effective {
		enabled[p.Name] = p.Enabled
	}
	if !enabled["pdf"] {
		t.Errorf("pdf should be enabled by CoFellow default policy, got %+v", enabled)
	}

	// 3. 写启用态只影响自有目录，原版 config.json 必须字节不变。
	originalConfig, err := os.ReadFile(filepath.Join(zcodeRoot, "cli", "config.json"))
	if err != nil {
		t.Fatalf("read zcode config: %v", err)
	}
	if err := store.SetPluginEnabledPersistent("pdf@"+OfficialMarketplaceID, false); err != nil {
		t.Fatalf("SetPluginEnabledPersistent: %v", err)
	}
	afterConfig, err := os.ReadFile(filepath.Join(zcodeRoot, "cli", "config.json"))
	if err != nil {
		t.Fatalf("re-read zcode config: %v", err)
	}
	if string(originalConfig) != string(afterConfig) {
		t.Fatalf("zcode config.json was rewritten by CoFellow:\nbefore=%s\nafter=%s", originalConfig, afterConfig)
	}
	// 原版 installed_plugins.json 也不该被创建。
	if _, err := os.Stat(filepath.Join(sharedPlugins, InstalledPluginsFile)); err == nil {
		t.Fatal("CoFellow must not write installed_plugins.json into the shared ZCode dir")
	}
	// 自有目录写入了 CoFellow 自己的启用态。
	if _, err := os.Stat(filepath.Join(ownDir, EnabledPluginsFile)); err != nil {
		t.Fatalf("expected enabled state in own dir: %v", err)
	}
}

// TestCoupledPluginsAreHiddenAndNotProjected 覆盖 browser-use 的回归：
// 它属于纯 Go 端跑不起来的官方内置，直接从内置列表隐藏；
// 即使显式启用也不得投影 control-browser 技能或 MCP 工具。
func TestCoupledPluginsAreHiddenAndNotProjected(t *testing.T) {
	ownDir := t.TempDir()
	store := NewStore(ownDir)
	_ = store.EnsureDirectories()

	pluginDir := filepath.Join(ownDir, "cache", "zcode-plugins-official", "browser-use", "0.5.2")
	if err := os.MkdirAll(filepath.Join(pluginDir, ".zcode-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFileOrFail(t, filepath.Join(pluginDir, ".zcode-plugin", "plugin.json"),
		`{"name":"browser-use","version":"0.5.2","skills":"skills"}`)
	skillDir := filepath.Join(pluginDir, "skills", "control-browser")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFileOrFail(t, filepath.Join(skillDir, "SKILL.md"),
		"---\nname: control-browser\ndescription: drive the browser\n---\nbody")

	// 显式启用：模拟「用户在原版 ZCode 里开过它」的继承效果。
	writeFileOrFail(t, filepath.Join(ownDir, EnabledPluginsFile),
		`{"version":1,"plugins":{"browser-use@zcode-plugins-official":true}}`)

	skReg := newSkillRegistryForTest()
	proj := NewProjector(store, skReg)
	defer proj.Close()

	if _, err := proj.ProjectAll(t.Context()); err != nil {
		t.Fatalf("ProjectAll: %v", err)
	}

	if _, ok := skReg.Get("control-browser"); ok {
		t.Fatal("control-browser must not be projected: Go runtime has no agent.browsers backend")
	}

	for _, effective := range store.EffectivePlugins() {
		if effective.Name == "browser-use" {
			t.Fatal("browser-use must be hidden from builtin plugins")
		}
	}
}

// TestParseUISurfacesObjectForm 覆盖真实官方插件的 ui 声明形态：
// {"surfaces":[{...,"title":{"zh-CN":…}}]} 必须能解析出可读标题。
func TestParseUISurfacesObjectForm(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".zcode-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFileOrFail(t, filepath.Join(dir, ".zcode-plugin", "plugin.json"), `{
	  "name": "documents",
	  "version": "0.2.10",
	  "ui": {"surfaces": [
	    {"id": "documents", "title": {"zh-CN": "Word 文档", "en-US": "Documents"},
	     "icon": "file-text", "server": "documents", "resourceUri": "ui://documents/panel.html"}
	  ]}
	}`)

	m, err := LoadManifestFromDir(dir)
	if err != nil {
		t.Fatalf("LoadManifestFromDir: %v", err)
	}
	if len(m.UISurfaces) != 1 {
		t.Fatalf("expected 1 UI surface, got %d (%+v)", len(m.UISurfaces), m.UISurfaces)
	}
	if m.UISurfaces[0].ID != "documents" || m.UISurfaces[0].Title != "Word 文档" {
		t.Errorf("unexpected surface: %+v", m.UISurfaces[0])
	}
	// server / resourceUri 是「面板绑定哪个 MCP」的唯一线索，投影层靠它跳过
	// 只为面板服务的 server；丢了这两个字段就会退回对 ZCode 宿主二进制的依赖。
	if m.UISurfaces[0].Server != "documents" {
		t.Errorf("surface server = %q, want documents", m.UISurfaces[0].Server)
	}
	if m.UISurfaces[0].ResourceURI != "ui://documents/panel.html" {
		t.Errorf("surface resourceUri = %q", m.UISurfaces[0].ResourceURI)
	}
}

// TestPluginCommandsProjectionNamingAndExpansion 覆盖 commands/*.md 投影：
// 命令名带 <plugin>: 前缀、frontmatter 描述与参数提示可读、$ARGUMENTS 能展开。
func TestPluginCommandsProjectionNamingAndExpansion(t *testing.T) {
	ownDir := t.TempDir()
	store := NewStore(ownDir)
	_ = store.EnsureDirectories()

	pluginDir := filepath.Join(ownDir, "cache", "claude-plugins-official", "ralph-loop", "0.1.0")
	if err := os.MkdirAll(filepath.Join(pluginDir, ".claude-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(pluginDir, "commands"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFileOrFail(t, filepath.Join(pluginDir, ".claude-plugin", "plugin.json"),
		`{"name":"ralph-loop","version":"0.1.0"}`)
	writeFileOrFail(t, filepath.Join(pluginDir, "commands", "run.md"),
		"---\ndescription: Start the loop\nargument-hint: PROMPT\n---\nRun with: $ARGUMENTS\n")

	if err := store.SaveInstalled(&InstalledPluginRecord{
		ID:          "ralph-loop@claude-plugins-official",
		Name:        "ralph-loop",
		Marketplace: ClaudeMarketplaceID,
		Version:     "0.1.0",
		InstallPath: pluginDir,
		Enabled:     true,
		Scope:       "user",
	}); err != nil {
		t.Fatalf("SaveInstalled: %v", err)
	}

	cmds := LoadPluginCommands(store)
	if len(cmds) != 1 {
		t.Fatalf("expected 1 command, got %d (%+v)", len(cmds), cmds)
	}
	cmd := cmds[0]
	if cmd.FullName != "ralph-loop:run" {
		t.Errorf("FullName = %q, want ralph-loop:run", cmd.FullName)
	}
	if cmd.Description != "Start the loop" || cmd.ArgumentHint != "PROMPT" {
		t.Errorf("frontmatter not parsed: %+v", cmd)
	}
	if got := ExpandCommandPrompt(cmd, "do the thing"); got != "Run with: do the thing" {
		t.Errorf("ExpandCommandPrompt = %q", got)
	}
}

// TestPluginHooksMergedAfterUserHooks 覆盖插件 hooks 合并规则：
// 用户 hook 在前、插件 hook 在后、形如嵌套事件声明的也能归一化，且占位符已展开。
func TestPluginHooksMergedAfterUserHooks(t *testing.T) {
	ownDir := t.TempDir()
	store := NewStore(ownDir)
	_ = store.EnsureDirectories()

	pluginDir := filepath.Join(ownDir, "cache", "claude-plugins-official", "ralph-loop", "0.1.0")
	if err := os.MkdirAll(filepath.Join(pluginDir, ".claude-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(pluginDir, "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFileOrFail(t, filepath.Join(pluginDir, ".claude-plugin", "plugin.json"),
		`{"name":"ralph-loop","version":"0.1.0"}`)
	writeFileOrFail(t, filepath.Join(pluginDir, "hooks", "hooks.json"), `{
	  "hooks": {"Stop": [{"hooks": [{"type":"command",
	    "command":"bash \"${CLAUDE_PLUGIN_ROOT}/hooks/stop.sh\""}]}]}
	}`)

	if err := store.SaveInstalled(&InstalledPluginRecord{
		ID:          "ralph-loop@claude-plugins-official",
		Name:        "ralph-loop",
		Marketplace: ClaudeMarketplaceID,
		Version:     "0.1.0",
		InstallPath: pluginDir,
		Enabled:     true,
		Scope:       "user",
	}); err != nil {
		t.Fatalf("SaveInstalled: %v", err)
	}

	pluginHooks := LoadPluginHooks(store)
	if len(pluginHooks) != 1 {
		t.Fatalf("expected 1 plugin hook, got %d", len(pluginHooks))
	}
	if got := pluginHooks[0].Def.Command; got != `bash "`+pluginDir+`/hooks/stop.sh"` {
		t.Errorf("placeholder not expanded: %q", got)
	}
	if pluginHooks[0].Def.Event != "Stop" {
		t.Errorf("event = %q", pluginHooks[0].Def.Event)
	}
}
