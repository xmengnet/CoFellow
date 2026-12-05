package webapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/logging"
)

func readHTTPLogEvents(t *testing.T, dir string) []map[string]any {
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

// 默认 info 下只记失败请求：2xx 的静态资源/SSE 太频繁，
// 4xx 记 warn、5xx 记 error，并带上方法、路径、状态与耗时。
func TestLogMiddleware_LogsOnlyFailuresAtInfoLevel(t *testing.T) {
	dir := t.TempDir()
	closeLog := logging.Init(logging.Options{Dir: dir, Level: logging.LevelInfo})
	defer closeLog()

	s := &Server{}
	mux := http.NewServeMux()
	mux.HandleFunc("/ok", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("/boom", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	})
	handler := s.logMiddleware(mux)

	for _, path := range []string{"/ok", "/boom", "/missing"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	}

	events := readHTTPLogEvents(t, dir)
	if len(events) != 2 {
		t.Fatalf("events = %d, want 2 (500 + 404; 200 stays debug)", len(events))
	}

	byPath := map[string]map[string]any{}
	for _, e := range events {
		ctxMap := e["context"].(map[string]any)
		byPath[ctxMap["path"].(string)] = e
	}
	boom := byPath["/boom"]
	if boom == nil || boom["level"] != "error" || boom["status"] != "failed" {
		t.Fatalf("/boom = %+v", boom)
	}
	if boom["context"].(map[string]any)["status"].(float64) != 500 {
		t.Fatalf("/boom context = %+v", boom["context"])
	}
	missing := byPath["/missing"]
	if missing == nil || missing["level"] != "warn" {
		t.Fatalf("/missing = %+v", missing)
	}
	if missing["context"].(map[string]any)["method"] != "GET" {
		t.Fatalf("/missing context = %+v", missing["context"])
	}
	if _, ok := boom["durationMs"]; ok {
		if _, isNumber := boom["durationMs"].(float64); !isNumber {
			t.Fatalf("durationMs is not a number: %+v", boom)
		}
	}
}

// statusRecorder 必须把 Flush 透传下去，否则 SSE 会退化成一次性输出。
func TestStatusRecorder_DelegatesFlush(t *testing.T) {
	fw := &flushWriter{ResponseWriter: httptest.NewRecorder()}
	rec := &statusRecorder{ResponseWriter: fw}
	rec.WriteHeader(http.StatusOK)
	var flusher http.Flusher = rec
	flusher.Flush()
	if !fw.flushed {
		t.Fatal("Flush was not delegated to the underlying writer")
	}
}

type flushWriter struct {
	http.ResponseWriter
	flushed bool
}

func (f *flushWriter) Flush() { f.flushed = true }
