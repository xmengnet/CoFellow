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

// defaultWebFetchCacheBytes 是缓存正文的总字节预算。
//
// 缓存现在保存**全文**（为了 offset_chars 续读），单条可能远大于原来的 80k 字符窗口，
// 因此除条数上限外再加一层总字节预算，避免 100 条长文把常驻内存推高。
const defaultWebFetchCacheBytes = 24 << 20 // 24MB

type cacheEntry struct {
	result    CachedWebFetchResult
	expiresAt time.Time
	size      int
}

// WebFetchCache 线程安全的内存缓存，带 TTL、条数上限与总字节预算
type WebFetchCache struct {
	mu         sync.RWMutex
	items      map[string]cacheEntry
	maxItems   int
	maxBytes   int
	totalBytes int
	ttl        time.Duration
}

// NewWebFetchCache 创建内存缓存，默认 TTL 15 分钟，默认上限 100 条。
func NewWebFetchCache(maxItems int, ttl time.Duration) *WebFetchCache {
	return newWebFetchCache(maxItems, ttl, defaultWebFetchCacheBytes)
}

func newWebFetchCache(maxItems int, ttl time.Duration, maxBytes int) *WebFetchCache {
	if maxItems <= 0 {
		maxItems = 100
	}
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	if maxBytes <= 0 {
		maxBytes = defaultWebFetchCacheBytes
	}
	return &WebFetchCache{
		items:    make(map[string]cacheEntry),
		maxItems: maxItems,
		maxBytes: maxBytes,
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
		if cur, ok := c.items[url]; ok && cur.expiresAt.Equal(entry.expiresAt) {
			delete(c.items, url)
			c.totalBytes -= cur.size
		}
		c.mu.Unlock()
		return CachedWebFetchResult{}, false
	}

	return entry.result, true
}

// Put 写入缓存条目；超出条数上限或总字节预算时淘汰过期与最老的条目。
func (c *WebFetchCache) Put(url string, res CachedWebFetchResult) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := time.Now()
	size := len(res.Content) + len(res.FinalURL) + len(res.ContentType) + 64

	// 覆盖写：先把旧条目的占用扣掉，否则 totalBytes 会随重复抓取虚增。
	if old, ok := c.items[url]; ok {
		c.totalBytes -= old.size
		delete(c.items, url)
	}

	// 单条就超出整个预算（超大单页）时不缓存，避免把缓存挤空。
	if size > c.maxBytes {
		return
	}

	// 清理已过期条目，腾出条数与字节预算。
	c.evictExpiredLocked(now)

	// 仍超限时按最接近过期的顺序继续淘汰，直到放得下。
	for len(c.items) >= c.maxItems || c.totalBytes+size > c.maxBytes {
		if !c.evictOldestLocked() {
			break
		}
	}

	c.items[url] = cacheEntry{
		result:    res,
		expiresAt: now.Add(c.ttl),
		size:      size,
	}
	c.totalBytes += size
}

func (c *WebFetchCache) evictExpiredLocked(now time.Time) {
	for k, e := range c.items {
		if now.After(e.expiresAt) {
			delete(c.items, k)
			c.totalBytes -= e.size
		}
	}
}

// evictOldestLocked 淘汰最接近过期的一条，返回是否有条目被删除。
func (c *WebFetchCache) evictOldestLocked() bool {
	oldestKey := ""
	var oldestExp time.Time
	for k, e := range c.items {
		if oldestKey == "" || e.expiresAt.Before(oldestExp) {
			oldestKey = k
			oldestExp = e.expiresAt
		}
	}
	if oldestKey == "" {
		return false
	}
	c.totalBytes -= c.items[oldestKey].size
	delete(c.items, oldestKey)
	return true
}

// Size 返回当前缓存占用的总字节数，供测试与排查使用。
func (c *WebFetchCache) Size() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.totalBytes
}

// Clear 清空缓存
func (c *WebFetchCache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items = make(map[string]cacheEntry)
	c.totalBytes = 0
}
