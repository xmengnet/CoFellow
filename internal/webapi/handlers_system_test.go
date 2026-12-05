package webapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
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
		Version  string `json:"version"`
		Hostname string `json:"hostname"`
		OS       string `json:"os"`
		OSID     string `json:"osId"`
		OSName   string `json:"osName"`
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
}
