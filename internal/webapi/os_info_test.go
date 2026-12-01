package webapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"
)

func TestLinuxIdentityFromOSRelease(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		id   string
		os   string
	}{
		{
			name: "CachyOS",
			raw: `NAME="CachyOS Linux"
PRETTY_NAME="CachyOS"
ID=cachyos
ID_LIKE=arch
`,
			id: "cachyos",
			os: "CachyOS",
		},
		{
			name: "Ubuntu",
			raw: `NAME="Ubuntu"
PRETTY_NAME="Ubuntu 24.04.3 LTS"
ID=ubuntu
ID_LIKE=debian
`,
			id: "ubuntu",
			os: "Ubuntu 24.04.3 LTS",
		},
		{
			name: "Arch",
			raw: `NAME="Arch Linux"
PRETTY_NAME="Arch Linux"
ID=arch
`,
			id: "arch",
			os: "Arch Linux",
		},
		{
			name: "openSUSE tumbleweed",
			raw: `NAME="openSUSE Tumbleweed"
ID="opensuse-tumbleweed"
ID_LIKE="suse opensuse"
`,
			id: "opensuse-tumbleweed",
			os: "openSUSE Tumbleweed",
		},
		{
			name: "ID 缺失时用 ID_LIKE 第一项",
			raw: `NAME="CachyOS Linux"
ID_LIKE="arch"
`,
			id: "arch",
			os: "CachyOS Linux",
		},
		{
			name: "空内容回落 linux",
			raw:  "",
			id:   "linux",
			os:   "Linux",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id, osName := linuxIdentityFromOSRelease(tc.raw)
			if id != tc.id || osName != tc.os {
				t.Fatalf("got (%q, %q), want (%q, %q)", id, osName, tc.id, tc.os)
			}
		})
	}
}

func TestParseOSReleaseIgnoresComments(t *testing.T) {
	values := parseOSRelease("# comment\nID=arch\n\nNAME=\"Arch Linux\"\n")
	if values["ID"] != "arch" || values["NAME"] != "Arch Linux" {
		t.Fatalf("unexpected parse result: %#v", values)
	}
}

// TestSystemInfoReportsOSIdentity 钉住 /api/system 的 osId/osName。
//
// 手机端靠这两个字段选品牌图标（Windows / macOS / CachyOS…），
// 只返回 runtime.GOOS 时手机只能画通用 Linux 图标。
func TestSystemInfoReportsOSIdentity(t *testing.T) {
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
		OS     string `json:"os"`
		OSID   string `json:"osId"`
		OSName string `json:"osName"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if info.OS != runtime.GOOS {
		t.Fatalf("os = %q, want %q", info.OS, runtime.GOOS)
	}
	if info.OSID == "" || info.OSName == "" {
		t.Fatalf("osId/osName must be populated, got (%q, %q)", info.OSID, info.OSName)
	}
}
