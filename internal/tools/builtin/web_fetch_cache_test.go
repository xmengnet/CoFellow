package builtin

import (
	"strings"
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

// TestWebFetchCache_ByteBudget 缓存保存全文后必须受总字节预算约束，
// 否则 100 条长文会把常驻内存推高。
func TestWebFetchCache_ByteBudget(t *testing.T) {
	cache := newWebFetchCache(100, 10*time.Minute, 10*1024)

	big := strings.Repeat("x", 4*1024)
	cache.Put("u1", CachedWebFetchResult{Content: big, ContentType: "text/plain", CachedAt: time.Now()})
	cache.Put("u2", CachedWebFetchResult{Content: big, ContentType: "text/plain", CachedAt: time.Now()})
	if cache.Size() > 10*1024 {
		t.Fatalf("cache exceeded byte budget: %d", cache.Size())
	}

	// 第三次写入必须挤掉最老的一条，且新条目仍在。
	cache.Put("u3", CachedWebFetchResult{Content: big, ContentType: "text/plain", CachedAt: time.Now()})
	if _, ok := cache.Get("u3"); !ok {
		t.Fatal("newest entry must survive")
	}
	if cache.Size() > 10*1024 {
		t.Fatalf("cache exceeded byte budget after eviction: %d", cache.Size())
	}
}

// TestWebFetchCache_OverwriteDoesNotDoubleCount 重复抓取同一 URL 时字节占用不能虚增。
func TestWebFetchCache_OverwriteDoesNotDoubleCount(t *testing.T) {
	cache := newWebFetchCache(100, 10*time.Minute, 1<<20)
	item := CachedWebFetchResult{Content: strings.Repeat("a", 1000), CachedAt: time.Now()}

	cache.Put("u", item)
	first := cache.Size()
	cache.Put("u", item)
	if cache.Size() != first {
		t.Fatalf("overwrite inflated size: %d -> %d", first, cache.Size())
	}
}

// TestWebFetchCache_OversizedEntryNotCached 单条超过总预算时不缓存，
// 也不能把已有条目挤掉。
func TestWebFetchCache_OversizedEntryNotCached(t *testing.T) {
	cache := newWebFetchCache(100, 10*time.Minute, 1024)
	cache.Put("small", CachedWebFetchResult{Content: strings.Repeat("s", 100), CachedAt: time.Now()})

	cache.Put("huge", CachedWebFetchResult{Content: strings.Repeat("h", 4096), CachedAt: time.Now()})
	if _, ok := cache.Get("huge"); ok {
		t.Fatal("oversized entry must not be cached")
	}
	if _, ok := cache.Get("small"); !ok {
		t.Fatal("oversized entry evicted an existing entry")
	}
}
