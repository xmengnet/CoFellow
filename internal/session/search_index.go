package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

// 本文件为侧栏任务搜索提供「可搜索正文」的只读索引。
//
// 边界：
//   - 只读会话 JSON，不写、不改标题，不成为会话事实的第二来源；
//   - 只收录用户/助手可见正文（text 块），跳过 system/tool 消息与 reasoning 块，
//     与原版 taskIndexRepo 的 searchable_text 口径一致；
//   - 按文件 mtime+size 增量刷新：只有会话被改写时才重新解析该文件。
//
// 性能约束（与 docs/ui/sidebar-search-filter-spec.md §3 对应）：
//   - 单个会话最多收录 maxSearchBodyRunes 个 rune，避免数百会话叠加后常驻内存过大；
//   - 超过 maxIndexedSessionBytes 的会话（例如内联了大图 data URL）只索引标题：
//     解析整份 JSON 的代价远超搜索收益，而正文搜索对这类会话本来就不常用。

const (
	// maxSearchBodyRunes 单会话正文收录上限。
	maxSearchBodyRunes = 12000
	// maxIndexedSessionBytes 超过该大小的会话文件不解析正文。
	maxIndexedSessionBytes = 4 << 20
)

// SearchIndex 是会话正文搜索的只读缓存。零值不可用，用 NewSearchIndex 构造。
// 方法可在任意协程调用（内部持锁）；当前唯一调用方是 UI 线程。
type SearchIndex struct {
	mu      sync.Mutex
	baseDir string
	entries map[string]searchIndexEntry
}

// searchIndexEntry 缓存一个会话文件的正文与解析依据。
type searchIndexEntry struct {
	modTime time.Time
	size    int64
	body    string
}

// NewSearchIndex 以会话存储目录构造索引；目录内容每次 Bodies 时重新列目录。
func NewSearchIndex(baseDir string) *SearchIndex {
	return &SearchIndex{baseDir: baseDir, entries: make(map[string]searchIndexEntry)}
}

// Bodies 返回「会话 ID → 可搜索正文」。
// 文件未变化时复用缓存；已删除会话的缓存条目同时清理，避免长期运行后泄漏。
func (idx *SearchIndex) Bodies() map[string]string {
	idx.mu.Lock()
	defer idx.mu.Unlock()

	entries, err := os.ReadDir(idx.baseDir)
	if err != nil {
		return nil
	}

	bodies := make(map[string]string, len(entries))
	seen := make(map[string]bool, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".json") || strings.HasPrefix(name, ".") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		seen[name] = true

		if cached, ok := idx.entries[name]; ok && cached.modTime.Equal(info.ModTime()) && cached.size == info.Size() {
			bodies[strings.TrimSuffix(name, ".json")] = cached.body
			continue
		}

		body := readSearchableBody(filepath.Join(idx.baseDir, name), info.Size())
		idx.entries[name] = searchIndexEntry{modTime: info.ModTime(), size: info.Size(), body: body}
		bodies[strings.TrimSuffix(name, ".json")] = body
	}

	for name := range idx.entries {
		if !seen[name] {
			delete(idx.entries, name)
		}
	}
	return bodies
}

// readSearchableBody 解析单个会话文件并抽取正文；失败按空正文处理（坏文件不能拖垮搜索）。
func readSearchableBody(path string, size int64) string {
	if size > maxIndexedSessionBytes {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var sess Session
	if err := json.Unmarshal(data, &sess); err != nil {
		return ""
	}
	return searchableTextOf(sess.Messages)
}

// searchableTextOf 拼接用户/助手正文，跳过推理与工具内容。
func searchableTextOf(messages []types.ModelMessage) string {
	var b strings.Builder
	total := 0
	for _, msg := range messages {
		if msg.Role != types.RoleUser && msg.Role != types.RoleAssistant {
			continue
		}
		texts := visibleTexts(msg.Content)
		for _, text := range texts {
			text = strings.TrimSpace(text)
			if text == "" {
				continue
			}
			if total > 0 {
				b.WriteByte('\n')
				total++
			}
			runes := []rune(text)
			if total+len(runes) > maxSearchBodyRunes {
				runes = runes[:maxSearchBodyRunes-total]
			}
			b.WriteString(string(runes))
			total += len(runes)
			if total >= maxSearchBodyRunes {
				return b.String()
			}
		}
	}
	return b.String()
}

// visibleTexts 返回一条消息里参与搜索的正文片段。
// 纯文本消息取整段；结构化消息只取 text 块（reasoning/image/file 都不属于可见对话正文）。
func visibleTexts(content types.ModelMessageContent) []string {
	if content.IsText {
		return []string{content.Text}
	}
	texts := make([]string, 0, len(content.Blocks))
	for _, block := range content.Blocks {
		if block.Type != types.BlockText {
			continue
		}
		texts = append(texts, block.Text)
	}
	return texts
}
