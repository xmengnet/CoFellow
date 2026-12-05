package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/logging"
	"liyp.cc/cofellow/internal/tools"
)

// MCP 连接失败必须在日志里带 server 名与传输类型：设置页只显示
// 「failed + 一段错误」，用户反馈时无法说明是哪个服务器、哪种传输。
func TestRuntime_LogsMCPMountFailure(t *testing.T) {
	dir := t.TempDir()
	closeLog := logging.Init(logging.Options{Dir: dir, Level: logging.LevelInfo})
	defer closeLog()

	rt := newMCPTestRuntime(tools.NewRegistry())
	rt.reloadMCPServersLocked(context.Background(), map[string]config.MCPServerConfig{
		"broken": {Type: "stdio", Command: "/definitely/not/a/real/mcp-binary"},
	}, "")

	matches, _ := filepath.Glob(filepath.Join(dir, "cofellow-*.jsonl"))
	if len(matches) != 1 {
		t.Fatalf("log files = %v", matches)
	}
	data, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	var found map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("invalid log line: %v", err)
		}
		if m["event"] == "mcp.server.failed" {
			found = m
		}
	}
	if found == nil {
		t.Fatal("missing mcp.server.failed")
	}
	ctxMap := found["context"].(map[string]any)
	if ctxMap["server"] != "broken" || ctxMap["transport"] != "stdio" {
		t.Fatalf("mcp failure context = %+v", ctxMap)
	}
	if found["error"] == nil || found["status"] != "failed" {
		t.Fatalf("mcp failure = %+v", found)
	}
}
