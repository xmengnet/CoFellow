package model

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"zcode-go/internal/config"
)

func TestListRemoteModelsOpenAI(t *testing.T) {
	var gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4o"},{"id":"gpt-4o-mini"},{"id":"gpt-4o"}]}`))
	}))
	defer srv.Close()

	ids, err := ListRemoteModels(context.Background(), config.ModelConfig{
		BaseURL: srv.URL, APIKey: "sk-test", Protocol: "openai",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotPath != "/models" {
		t.Fatalf("expected /models path, got %s", gotPath)
	}
	if gotAuth != "Bearer sk-test" {
		t.Fatalf("expected bearer auth, got %q", gotAuth)
	}
	if len(ids) != 2 {
		t.Fatalf("expected deduplicated 2 ids, got %v", ids)
	}
	if ids[0] != "gpt-4o" || ids[1] != "gpt-4o-mini" {
		t.Fatalf("unexpected ids order: %v", ids)
	}
}

func TestListRemoteModelsAnthropic(t *testing.T) {
	var gotPath, gotKey, gotVersion string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotKey = r.Header.Get("x-api-key")
		gotVersion = r.Header.Get("anthropic-version")
		_, _ = w.Write([]byte(`{"data":[{"id":"claude-sonnet-4-5"},{"id":"claude-3-7-sonnet-20250219"}]}`))
	}))
	defer srv.Close()

	ids, err := ListRemoteModels(context.Background(), config.ModelConfig{
		BaseURL: srv.URL, APIKey: "sk-ant", Protocol: "anthropic",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotPath != "/v1/models" {
		t.Fatalf("expected /v1/models path, got %s", gotPath)
	}
	if gotKey != "sk-ant" || gotVersion != "2023-06-01" {
		t.Fatalf("anthropic headers missing: key=%q version=%q", gotKey, gotVersion)
	}
	if len(ids) != 2 {
		t.Fatalf("expected 2 ids, got %v", ids)
	}
}

func TestListRemoteModelsErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
	}))
	defer srv.Close()

	_, err := ListRemoteModels(context.Background(), config.ModelConfig{
		BaseURL: srv.URL, APIKey: "bad", Protocol: "openai",
	})
	if err == nil {
		t.Fatalf("expected error for 401 response")
	}
	if !strings.Contains(err.Error(), "401") {
		t.Fatalf("expected status code in error, got %v", err)
	}

	if _, err := ListRemoteModels(context.Background(), config.ModelConfig{}); err == nil {
		t.Fatalf("expected error for empty base url")
	}

	emptySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer emptySrv.Close()
	if _, err := ListRemoteModels(context.Background(), config.ModelConfig{
		BaseURL: emptySrv.URL, Protocol: "openai",
	}); err == nil {
		t.Fatalf("expected error for empty model list")
	}
}
