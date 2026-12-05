package plugin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/internal/skills"
)

func newWorkspaceScopeTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("COFELLOW_PLUGIN_DIR", dir)
	store := NewStore(dir)
	if err := store.EnsureDirectories(); err != nil {
		t.Fatalf("EnsureDirectories: %v", err)
	}
	return store, dir
}

func saveScopeTestPlugin(t *testing.T, store *Store, id string, enabled bool) {
	t.Helper()
	record := &InstalledPluginRecord{
		ID:          id,
		Name:        "demo",
		Marketplace: "test-market",
		Version:     "1.0.0",
		InstallPath: filepath.Join(store.BaseDir(), "cache", "demo", "1.0.0"),
		Enabled:     enabled,
		Scope:       "user",
	}
	if err := store.SaveInstalled(record); err != nil {
		t.Fatalf("SaveInstalled: %v", err)
	}
	if err := store.SetPluginEnabledPersistent(id, enabled); err != nil {
		t.Fatalf("SetPluginEnabledPersistent: %v", err)
	}
}

func TestEffectivePluginsForWorkspaceOverridesUserState(t *testing.T) {
	store, _ := newWorkspaceScopeTestStore(t)
	id := "demo@test-market"
	saveScopeTestPlugin(t, store, id, true)
	workspace := filepath.Join(t.TempDir(), "project")

	// 用户视图：启用，来源 user。
	user := store.EffectivePluginsForWorkspace("")
	var found *EffectivePlugin
	for i := range user {
		if user[i].ID == id {
			found = &user[i]
		}
	}
	if found == nil || !found.Enabled || found.EnabledSource != "user" {
		t.Fatalf("user effective plugin = %+v", found)
	}

	// 项目覆盖 false：只影响该项目视图，用户视图不变。
	if err := store.SetPluginEnabledForWorkspace(workspace, id, false); err != nil {
		t.Fatalf("SetPluginEnabledForWorkspace: %v", err)
	}
	project := store.EffectivePluginsForWorkspace(workspace)
	found = nil
	for i := range project {
		if project[i].ID == id {
			found = &project[i]
		}
	}
	if found == nil || found.Enabled || found.EnabledSource != "workspace" {
		t.Fatalf("project effective plugin = %+v", found)
	}
	user = store.EffectivePluginsForWorkspace("")
	for i := range user {
		if user[i].ID == id && (!user[i].Enabled || user[i].EnabledSource != "user") {
			t.Fatalf("user view changed by workspace override: %+v", user[i])
		}
	}

	// 另一个项目不受影响。
	other := filepath.Join(t.TempDir(), "other")
	for _, item := range store.EffectivePluginsForWorkspace(other) {
		if item.ID == id && !item.Enabled {
			t.Fatalf("other workspace should inherit user state: %+v", item)
		}
	}

	// 清除覆盖后恢复继承。
	if err := store.ClearPluginWorkspaceOverrides(workspace, id); err != nil {
		t.Fatalf("ClearPluginWorkspaceOverrides: %v", err)
	}
	for _, item := range store.EffectivePluginsForWorkspace(workspace) {
		if item.ID == id && (!item.Enabled || item.EnabledSource != "user") {
			t.Fatalf("cleared override should inherit user state: %+v", item)
		}
	}
}

func TestWorkspaceOverridesFileFormatAndIsolation(t *testing.T) {
	store, dir := newWorkspaceScopeTestStore(t)
	id := "demo@test-market"
	saveScopeTestPlugin(t, store, id, true)
	workspace := filepath.Join(t.TempDir(), "project")

	if err := store.SetPluginEnabledForWorkspace(workspace, id, false); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, WorkspaceOverridesFile))
	if err != nil {
		t.Fatalf("read overrides: %v", err)
	}
	var f workspaceOverridesFile
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatalf("unmarshal overrides: %v", err)
	}
	key := NormalizeWorkspaceKey(workspace)
	if f.Version != 1 || f.Workspaces[key][id] != false {
		t.Fatalf("override file = %+v", f)
	}

	// 用户级 enabled_plugins.json 不能被项目覆盖写坏。
	enabled, err := os.ReadFile(filepath.Join(dir, EnabledPluginsFile))
	if err != nil {
		t.Fatal(err)
	}
	var e enabledPluginsFileFormat
	if err := json.Unmarshal(enabled, &e); err != nil {
		t.Fatal(err)
	}
	if !e.Plugins[id] {
		t.Fatalf("user enabled state changed: %+v", e.Plugins)
	}
}

func TestWorkspaceOverridesMissingOrCorruptFallsBackToUser(t *testing.T) {
	store, dir := newWorkspaceScopeTestStore(t)
	id := "demo@test-market"
	saveScopeTestPlugin(t, store, id, true)
	workspace := t.TempDir()

	if got := store.WorkspacePluginOverrides(workspace); got != nil {
		t.Fatalf("missing file should have no overrides, got %+v", got)
	}
	if err := os.WriteFile(filepath.Join(dir, WorkspaceOverridesFile), []byte("{bad json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := store.WorkspacePluginOverrides(workspace); got != nil {
		t.Fatalf("corrupt file should have no overrides, got %+v", got)
	}
	for _, item := range store.EffectivePluginsForWorkspace(workspace) {
		if item.ID == id && (!item.Enabled || item.EnabledSource != "user") {
			t.Fatalf("corrupt overrides should inherit user state: %+v", item)
		}
	}
}

func TestSetPluginEnabledForWorkspaceRequiresKeyAndID(t *testing.T) {
	store, _ := newWorkspaceScopeTestStore(t)
	if err := store.SetPluginEnabledForWorkspace("", "demo@test-market", true); err == nil {
		t.Fatal("empty workspace key must be rejected")
	}
	if err := store.SetPluginEnabledForWorkspace(t.TempDir(), "", true); err == nil {
		t.Fatal("empty plugin id must be rejected")
	}
	if err := store.ClearPluginWorkspaceOverrides("", "demo@test-market"); err == nil {
		t.Fatal("empty workspace key must be rejected on clear")
	}
}

func createWorkspaceScopePlugin(t *testing.T, dir string) string {
	t.Helper()
	root := filepath.Join(dir, "scope-demo")
	mustWrite := func(rel, body string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(".cofellow-plugin/plugin.json", `{
		"name": "scope-demo",
		"version": "1.0.0",
		"skills": ["skills/demo"],
		"commands": ["commands/hello.md"],
		"agents": ["agents"]
	}`)
	mustWrite("skills/demo/SKILL.md", "---\nname: scope-demo-skill\ndescription: demo skill\n---\nbody")
	mustWrite("commands/hello.md", "---\ndescription: hello command\n---\nSay hello")
	mustWrite("agents/demo.md", "---\nname: demo-agent\ndescription: demo agent\n---\nbody")
	mustWrite("hooks/hooks.json", `{"PreToolUse":[{"command":"echo hook"}]}`)
	return root
}

func TestWorkspaceScopeFiltersProjectionLoaders(t *testing.T) {
	store, dir := newWorkspaceScopeTestStore(t)
	pluginDir := createWorkspaceScopePlugin(t, dir)
	id := "scope-demo@test-market"
	record := &InstalledPluginRecord{
		ID:          id,
		Name:        "scope-demo",
		Marketplace: "test-market",
		Version:     "1.0.0",
		InstallPath: pluginDir,
		Enabled:     true,
		Scope:       "user",
	}
	if err := store.SaveInstalled(record); err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Join(t.TempDir(), "project")

	// 用户视图：四类能力都在。
	if got := LoadPluginCommandsForWorkspace(store, ""); len(got) != 1 || got[0].FullName != "scope-demo:hello" {
		t.Fatalf("user commands = %+v", got)
	}
	userReg := skills.NewRegistry()
	LoadPluginSkillsForWorkspace(store, userReg, "")
	if _, ok := userReg.Get("scope-demo-skill"); !ok {
		t.Fatal("user skill should be registered")
	}
	if got := LoadPluginAgentDirsForWorkspace(store, ""); len(got) != 1 {
		t.Fatalf("user agents = %+v", got)
	}
	if got := LoadPluginHooksForWorkspace(store, ""); len(got) == 0 {
		t.Fatal("user hooks should be present")
	}

	// 项目覆盖关闭：该项目视图四类能力都消失。
	if err := store.SetPluginEnabledForWorkspace(workspace, id, false); err != nil {
		t.Fatal(err)
	}
	if got := LoadPluginCommandsForWorkspace(store, workspace); len(got) != 0 {
		t.Fatalf("project commands should be empty: %+v", got)
	}
	projectReg := skills.NewRegistry()
	LoadPluginSkillsForWorkspace(store, projectReg, workspace)
	if _, ok := projectReg.Get("scope-demo-skill"); ok {
		t.Fatal("project skill should not be registered after override")
	}
	if got := LoadPluginAgentDirsForWorkspace(store, workspace); len(got) != 0 {
		t.Fatalf("project agents should be empty: %+v", got)
	}
	if got := LoadPluginHooksForWorkspace(store, workspace); len(got) != 0 {
		t.Fatalf("project hooks should be empty: %+v", got)
	}
}
