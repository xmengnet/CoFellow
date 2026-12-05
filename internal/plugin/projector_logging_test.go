package plugin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/logging"
)

// 插件投影诊断必须落日志：设置页只展示当前一次投影的结果，
// 用户事后反馈「某插件没生效」时，只有日志能还原原因。
func TestProjector_LogsDiagnostics(t *testing.T) {
	dir := t.TempDir()
	closeLog := logging.Init(logging.Options{Dir: dir, Level: logging.LevelInfo})
	defer closeLog()

	p := &Projector{}
	p.recordDiagnostic(DiagnosticItem{PluginID: "plug-1", Severity: "error", Message: "manifest boom"})
	p.recordDiagnostic(DiagnosticItem{PluginID: "plug-1", Severity: "info", Message: "surface degraded"})

	matches, _ := filepath.Glob(filepath.Join(dir, "cofellow-*.jsonl"))
	if len(matches) != 1 {
		t.Fatalf("log files = %v", matches)
	}
	data, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	var events []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("invalid log line: %v", err)
		}
		events = append(events, m)
	}
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1 (error only; info stays debug)", len(events))
	}
	e := events[0]
	if e["event"] != "plugin.diagnostic" || e["level"] != "error" {
		t.Fatalf("event = %+v", e)
	}
	ctxMap := e["context"].(map[string]any)
	if ctxMap["pluginId"] != "plug-1" || ctxMap["severity"] != "error" {
		t.Fatalf("context = %+v", ctxMap)
	}
	if e["message"] != "manifest boom" {
		t.Fatalf("message = %v", e["message"])
	}
}
