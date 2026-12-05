package model

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"liyp.cc/cofellow/internal/logging"
)

func readModelLogEvents(t *testing.T, dir string) []map[string]any {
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

// 一次 502 后重试成功：上层只会看到 request.completed，中间的失败必须
// 在 HTTP 层留痕，否则「偶发 502」永远无法证实。
func TestPostStream_LogsRetryAfterHTTPError(t *testing.T) {
	dir := t.TempDir()
	closeLog := logging.Init(logging.Options{Dir: dir, Level: logging.LevelInfo})
	defer closeLog()

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			http.Error(w, `{"error":"upstream flaky"}`, http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	resp, err := postStream(context.Background(), srv.Client(), "test-provider", func() (*http.Request, error) {
		return http.NewRequest(http.MethodPost, srv.URL, strings.NewReader("{}"))
	})
	if err != nil {
		t.Fatalf("postStream: %v", err)
	}
	_ = resp.Body.Close()
	if calls.Load() != 2 {
		t.Fatalf("calls = %d, want 2 (one retry)", calls.Load())
	}

	events := readModelLogEvents(t, dir)
	var retry map[string]any
	for _, e := range events {
		if e["event"] == "model.http.retry" {
			retry = e
		}
	}
	if retry == nil {
		t.Fatal("missing model.http.retry")
	}
	ctxMap := retry["context"].(map[string]any)
	if ctxMap["provider"] != "test-provider" || ctxMap["statusCode"].(float64) != 502 {
		t.Fatalf("retry context = %+v", ctxMap)
	}
	if retry["error"] == nil {
		t.Fatalf("retry must carry the upstream error: %+v", retry)
	}
	// 错误体不是可解析的供应商分类时，error.code 至少带上 HTTP 状态，便于聚合。
	if got := retry["error"].(map[string]any)["code"]; got != "http_502" {
		t.Fatalf("error.code = %v, want http_502", got)
	}
}

func TestParseAPIErrorBody_Shapes(t *testing.T) {
	cases := []struct {
		name string
		body string
		typ  string
		code string
	}{
		{
			name: "openai nested",
			body: `{"error":{"message":"context too long","type":"invalid_request_error","code":"context_length_exceeded"}}`,
			typ:  "invalid_request_error",
			code: "context_length_exceeded",
		},
		{
			name: "anthropic style",
			body: `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`,
			typ:  "rate_limit_error",
		},
		{
			name: "flat numeric code",
			body: `{"code":400,"message":"bad request"}`,
			code: "400",
		},
		{
			name: "plain text",
			body: `upstream exploded`,
		},
		{
			name: "empty",
			body: ``,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			typ, code := parseAPIErrorBody([]byte(tc.body))
			if typ != tc.typ || code != tc.code {
				t.Fatalf("parseAPIErrorBody = (%q, %q), want (%q, %q)", typ, code, tc.typ, tc.code)
			}
		})
	}
}

func TestAPIError_CodePrefersProviderCodeThenHTTPStatus(t *testing.T) {
	if got := newAPIError("p", 400, `{"error":{"type":"invalid_request_error","code":"bad_param"}}`, 0).Code(); got != "bad_param" {
		t.Fatalf("Code() = %q, want bad_param", got)
	}
	if got := newAPIError("p", 400, `{"error":{"type":"invalid_request_error"}}`, 0).Code(); got != "invalid_request_error" {
		t.Fatalf("Code() = %q, want invalid_request_error", got)
	}
	if got := newAPIError("p", 503, `oops`, 0).Code(); got != "http_503" {
		t.Fatalf("Code() = %q, want http_503", got)
	}
	if got := (*APIError)(nil).Code(); got != "" {
		t.Fatalf("nil Code() = %q", got)
	}
}
