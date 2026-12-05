package webapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/config"
)

// TestWebServer_SkillEnableToggle 覆盖 Web 端技能启停：
// 关闭后列表/详情标记 enabled=false，且配置只落 enable=false。
func TestWebServer_SkillEnableToggle(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	// 在隔离的 AppHome 下放一个用户级技能，然后让 Runtime 重扫。
	skillDir := filepath.Join(config.AppHome(), "skills", "alpha")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatalf("mkdir skill: %v", err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"),
		[]byte("---\nname: alpha\ndescription: alpha desc\n---\nalpha body"), 0o644); err != nil {
		t.Fatalf("write skill: %v", err)
	}
	server.runtime.ReloadSkills()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	// 1. 列表包含 enabled=true。
	resp, err := client.Get(ts.URL + "/api/skills")
	if err != nil {
		t.Fatalf("GET /api/skills: %v", err)
	}
	var list struct {
		Skills []struct {
			Name    string `json:"name"`
			Enabled bool   `json:"enabled"`
		} `json:"skills"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&list)
	resp.Body.Close()
	found := false
	for _, sk := range list.Skills {
		if sk.Name == "alpha" {
			found = true
			if !sk.Enabled {
				t.Fatal("alpha should be enabled by default")
			}
		}
	}
	if !found {
		t.Fatal("alpha skill not listed")
	}

	// 2. PATCH 关闭。
	body, _ := json.Marshal(map[string]any{"enabled": false})
	resp, err = client.Do(mustRequest(t, http.MethodPatch, ts.URL+"/api/skills/alpha", body))
	if err != nil {
		t.Fatalf("PATCH skill: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH status = %d, want 200", resp.StatusCode)
	}

	// 3. 详情与配置都要反映关闭。
	resp, err = client.Get(ts.URL + "/api/skills/alpha")
	if err != nil {
		t.Fatalf("GET detail: %v", err)
	}
	var detail struct {
		Enabled bool `json:"enabled"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&detail)
	resp.Body.Close()
	if detail.Enabled {
		t.Fatal("detail enabled = true after PATCH false")
	}
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	paths := cfg.DisabledSkillPaths()
	if len(paths) != 1 || paths[0] != filepath.Clean(filepath.Join(skillDir, "SKILL.md")) {
		t.Fatalf("DisabledSkillPaths = %+v", paths)
	}

	// 4. 重新启用会删除 override。
	body, _ = json.Marshal(map[string]any{"enabled": true})
	resp, err = client.Do(mustRequest(t, http.MethodPatch, ts.URL+"/api/skills/alpha", body))
	if err != nil {
		t.Fatalf("PATCH enable: %v", err)
	}
	resp.Body.Close()
	cfg, _ = config.LoadConfig()
	if cfg.SkillOverrides != nil {
		t.Fatalf("enabling must clear overrides: %+v", cfg.SkillOverrides)
	}
}

// TestWebServer_SkillDelete 非插件技能可通过 DELETE 删除目录并从注册表消失。
func TestWebServer_SkillDelete(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	skillDir := filepath.Join(config.AppHome(), "skills", "doomed")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatalf("mkdir skill: %v", err)
	}
	skillPath := filepath.Join(skillDir, "SKILL.md")
	if err := os.WriteFile(skillPath,
		[]byte("---\nname: doomed\ndescription: doomed\n---\nbody"), 0o644); err != nil {
		t.Fatalf("write skill: %v", err)
	}
	server.runtime.ReloadSkills()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	resp, err := client.Do(mustRequest(t, http.MethodDelete, ts.URL+"/api/skills/doomed", nil))
	if err != nil {
		t.Fatalf("DELETE skill: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE status = %d, want 200", resp.StatusCode)
	}
	if _, err := os.Stat(skillDir); !os.IsNotExist(err) {
		t.Fatalf("skill directory still exists: %v", err)
	}
	if _, ok := server.runtime.SkillReg.Get("doomed"); ok {
		t.Fatal("deleted skill still registered")
	}
}
