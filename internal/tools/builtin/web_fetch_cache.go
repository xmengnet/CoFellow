package builtin

import (
	"sync"
	"time"
)

// CachedWebFetchResult 缓存的抓取结果
type CachedWebFetchResult struct {
	FinalURL    string
	Status      int
	ContentType string
	Content     string
	CachedAt    time.Time
}

type cacheEntry struct {
	result    CachedWebFetchResult
	expiresAt time.Time
}

// WebFetchCache 线程安全的内存缓存，带 TTL 与最大容量淘汰
type WebFetchCache struct {
	mu       sync.RWMutex
	items    map[string]cacheEntry
	maxItems int
	ttl      time.Duration
}

// NewWebFetchCache 创建内存缓存，默认 TTL 15 分钟，默认上限 100 条
func NewWebFetchCache(maxItems int, ttl time.Duration) *WebFetchCache {
	if maxItems <= 0 {
		maxItems = 100
	}
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	return &WebFetchCache{
		items:    make(map[string]cacheEntry),
		maxItems: maxItems,
		ttl:      ttl,
	}
}

// Get 从缓存获取结果，若不存在或已过期则返回 false
func (c *WebFetchCache) Get(url string) (CachedWebFetchResult, bool) {
	c.mu.RLock()
	entry, ok := c.items[url]
	c.mu.RUnlock()

	if !ok {
		return CachedWebFetchResult{}, false
	}

	if time.Now().After(entry.expiresAt) {
		// 过期后延迟清理
		c.mu.Lock()
		delete(c.items, url)
		c.mu.Unlock()
		return CachedWebFetchResult{}, false
	}

	return entry.result, true
}

// Put 写入缓存条目，并在超出上限时淘汰最接近过期或最早创建的条目
func (c *WebFetchCache) Put(url string, res CachedWebFetchResult) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := time.Now()
	// 如果超出容量，清理已过期或最老的条目
	if len(c.items) >= c.maxItems {
		var oldestKey string
		var oldestExp time.Time

		for k, e := range c.items {
			if now.After(e.expiresAt) {
				delete(c.items, k)
				break
			}
			if oldestKey == "" || e.expiresAt.Before(oldestExp) {
				oldestKey = k
				oldestExp = e.expiresAt
			}
		}

		if len(c.items) >= c.maxItems && oldestKey != "" {
			delete(c.items, oldestKey)
		}
	}

	c.items[url] = cacheEntry{
		result:    res,
		expiresAt: now.Add(c.ttl),
	}
}

// Clear 清空缓存
func (c *WebFetchCache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items = make(map[string]cacheEntry)
}
