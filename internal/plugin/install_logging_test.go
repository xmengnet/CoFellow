package plugin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/logging"
)

func readPluginLogEvents(t *testing.T, dir string) []map[string]any {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, "cofellow-*.jsonl"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("log files = %v (err=%v), want exactly one", matches, err)
	}
	data, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("invalid log line: %v\n%s", err, line)
		}
		out = append(out, m)
	}
	return out
}

func findPluginEvent(events []map[string]any, name string) map[string]any {
	for _, e := range events {
		if e["event"] == name {
			return e
		}
	}
	return nil
}

// 安装失败原因只回给 UI 一次；日志要能还原是哪个插件、哪个市场、哪种来源。
func TestInstallFromCatalog_LogsFailure(t *testing.T) {
	dir := t.TempDir()
	closeLog := logging.Init(logging.Options{Dir: dir, Level: logging.LevelInfo})
	defer closeLog()

	if _, err := InstallFromCatalog(context.Background(), nil, "market-x", MarketplaceEntry{Name: "demo"}, nil); err == nil {
		t.Fatal("install with nil store should fail")
	}

	e := findPluginEvent(readPluginLogEvents(t, dir), "plugin.install.failed")
	if e == nil {
		t.Fatal("missing plugin.install.failed")
	}
	if e["level"] != "error" || e["status"] != "failed" || e["error"] == nil {
		t.Fatalf("event = %+v", e)
	}
	ctxMap := e["context"].(map[string]any)
	if ctxMap["plugin"] != "demo" || ctxMap["marketplace"] != "market-x" {
		t.Fatalf("context = %+v", ctxMap)
	}
}

// 市场 URL 的 query 常带私有 token；日志的 context 与 error.message 都不能带。
func TestFetchCatalog_LogsFailureWithoutQueryToken(t *testing.T) {
	dir := t.TempDir()
	closeLog := logging.Init(logging.Options{Dir: dir, Level: logging.LevelInfo})
	defer closeLog()

	const sentinel = "query-token-sentinel"
	_, err := fetchCatalog(context.Background(), "file:///nonexistent/catalog.json?token="+sentinel)
	if err == nil {
		t.Fatal("fetching a nonexistent catalog should fail")
	}

	events := readPluginLogEvents(t, dir)
	e := findPluginEvent(events, "plugin.catalog.failed")
	if e == nil {
		t.Fatal("missing plugin.catalog.failed")
	}
	if e["level"] != "warn" || e["status"] != "failed" {
		t.Fatalf("event = %+v", e)
	}
	if got := e["context"].(map[string]any)["source"]; got != "/nonexistent/catalog.json" {
		t.Fatalf("source = %v, want path without query", got)
	}
	raw, _ := json.Marshal(events)
	if strings.Contains(string(raw), sentinel) {
		t.Fatalf("log leaked the URL query token: %s", raw)
	}
}
