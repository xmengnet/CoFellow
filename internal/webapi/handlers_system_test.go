package webapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"testing"

	"liyp.cc/cofellow/internal/buildinfo"
)

// TestSystemInfoReportsBuildVersion 钉住 /api/system 的版本来源。
//
// 手机设置页把这里的 version 当「桌面版本」展示；此前硬编码 "1.0.0"，
// 导致桌面升级后手机永远显示同一个版本，排查两端能力差异时无从下手。
func TestSystemInfoReportsBuildVersion(t *testing.T) {
	prev := buildinfo.Version
	t.Cleanup(func() { buildinfo.Version = prev })
	buildinfo.Version = "9.8.7"

	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/api/system")
	if err != nil {
		t.Fatalf("GET /api/system: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	var info struct {
		Version  string   `json:"version"`
		Hostname string   `json:"hostname"`
		OS       string   `json:"os"`
		OSID     string   `json:"osId"`
		OSName   string   `json:"osName"`
		Features []string `json:"features"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if info.Version != "9.8.7" {
		t.Fatalf("version = %q, want buildinfo.Version 9.8.7", info.Version)
	}
	if info.OS != runtime.GOOS {
		t.Fatalf("os = %q, want %q", info.OS, runtime.GOOS)
	}
	if info.OSID == "" || info.OSName == "" {
		t.Fatalf("osId/osName must be populated, got (%q, %q)", info.OSID, info.OSName)
	}
	if !slices.Contains(info.Features, "worktree") {
		t.Fatalf("features = %v, want worktree（手机端据此显示 worktree 开关）", info.Features)
	}
}

// TestSystemInfoReportsRemoteEndpoints 钉住手机端自动补全「另一条路」的契约。
//
// 只回 origin，不回配对码：配对码是凭据，手机自己持有；/api/system 的结果
// 会被手机离线缓存落盘，放进去就等于把凭据写进普通存储。
func TestSystemInfoReportsRemoteEndpoints(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()
	server.cfg.RemoteEndpoints = func() RemoteEndpoints {
		return RemoteEndpoints{
			Gateway:    "https://gw.example",
			LAN:        []string{"http://192.168.1.5:5735"},
			LANEnabled: true,
		}
	}

	ts := httptest.NewServer(server.mux)
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/api/system")
	if err != nil {
		t.Fatalf("GET /api/system: %v", err)
	}
	defer resp.Body.Close()

	var info struct {
		Remote *RemoteEndpoints `json:"remote"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if info.Remote == nil {
		t.Fatal("remote 块缺失；手机端无法自动补全网关/局域网地址")
	}
	if info.Remote.Gateway != "https://gw.example" {
		t.Fatalf("gateway = %q", info.Remote.Gateway)
	}
	if len(info.Remote.LAN) != 1 || info.Remote.LAN[0] != "http://192.168.1.5:5735" {
		t.Fatalf("lan = %v", info.Remote.LAN)
	}
	if !info.Remote.LANEnabled {
		t.Fatal("lanEnabled = false, want true")
	}
}

// TestSystemInfoOmitsRemoteWhenDisabled 确认未开启远控时不多出一个空块。
func TestSystemInfoOmitsRemoteWhenDisabled(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/api/system")
	if err != nil {
		t.Fatalf("GET /api/system: %v", err)
	}
	defer resp.Body.Close()

	var info map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if _, ok := info["remote"]; ok {
		t.Fatalf("未配置远控时不该有 remote 块: %v", info["remote"])
	}
}
