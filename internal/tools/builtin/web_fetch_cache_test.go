package builtin

import (
	"testing"
	"time"
)

func TestWebFetchCache(t *testing.T) {
	cache := NewWebFetchCache(100, 50*time.Millisecond)

	// 1. 未命中
	_, ok := cache.Get("https://example.com/1")
	if ok {
		t.Errorf("expected cache miss")
	}

	// 2. 写入与命中
	item := CachedWebFetchResult{
		FinalURL:    "https://example.com/1",
		Status:      200,
		ContentType: "text/html",
		Content:     "# Hello Cache",
		CachedAt:    time.Now(),
	}
	cache.Put("https://example.com/1", item)

	got, ok := cache.Get("https://example.com/1")
	if !ok {
		t.Fatalf("expected cache hit")
	}
	if got.Content != item.Content {
		t.Errorf("got %q, want %q", got.Content, item.Content)
	}

	// 3. 过期失效
	time.Sleep(60 * time.Millisecond)
	_, ok = cache.Get("https://example.com/1")
	if ok {
		t.Errorf("expected item to expire")
	}
}

func TestWebFetchCache_CapacityEviction(t *testing.T) {
	cache := NewWebFetchCache(2, 10*time.Minute)

	cache.Put("u1", CachedWebFetchResult{Content: "c1", CachedAt: time.Now()})
	time.Sleep(5 * time.Millisecond)
	cache.Put("u2", CachedWebFetchResult{Content: "c2", CachedAt: time.Now()})
	time.Sleep(5 * time.Millisecond)
	cache.Put("u3", CachedWebFetchResult{Content: "c3", CachedAt: time.Now()})

	// 容量为 2，u1 应被淘汰
	if _, ok := cache.Get("u1"); ok {
		t.Errorf("expected u1 to be evicted")
	}
	if _, ok := cache.Get("u2"); !ok {
		t.Errorf("expected u2 to be present")
	}
	if _, ok := cache.Get("u3"); !ok {
		t.Errorf("expected u3 to be present")
	}
}
