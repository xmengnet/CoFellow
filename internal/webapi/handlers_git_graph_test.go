package webapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHandleGitGraph_NonRepoReturnsEmpty(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/api/git/graph")
	if err != nil {
		t.Fatalf("GET /api/git/graph failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	var body GitGraphResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	// 测试服务器跑在临时目录（非 git 仓库）。
	if body.IsRepo {
		t.Error("isRepo should be false for a temp dir")
	}
	if len(body.Commits) != 0 {
		t.Errorf("commits = %d, want 0", len(body.Commits))
	}
}

func TestHandleGitGraph_RejectsNonGET(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()

	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/git/graph", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST /api/git/graph failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want 405", resp.StatusCode)
	}
}

func TestParsePositiveInt(t *testing.T) {
	cases := []struct {
		raw      string
		fallback int
		want     int
	}{
		{"", 50, 50},
		{"10", 50, 10},
		{"0", 50, 0},
		{"-5", 50, 50},
		{"abc", 50, 50},
		{" 12 ", 50, 12},
	}
	for _, tc := range cases {
		if got := parsePositiveInt(tc.raw, tc.fallback); got != tc.want {
			t.Errorf("parsePositiveInt(%q, %d) = %d, want %d", tc.raw, tc.fallback, got, tc.want)
		}
	}
}
