package extraction

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/memory/store"
)

// HeuristicExtractor 启发式规则提取器 (支持断网/无 APIKey 下自动沉淀关键偏好)
type HeuristicExtractor struct{}

// NewHeuristicExtractor 创建启发式提取器
func NewHeuristicExtractor() *HeuristicExtractor {
	return &HeuristicExtractor{}
}

var (
	rememberRegex = regexp.MustCompile(`(?i)(?:请记住|记住|以后都|必须使用|偏好|禁止)([^，。\n]+)`)
)

// Extract 扫描对话文本中的显式用户偏好与约束声明
func (h *HeuristicExtractor) Extract(ctx context.Context, transcript string, existingManifest []store.MemoryManifestItem) ([]*store.MemoryEntry, error) {
	lines := strings.Split(transcript, "\n")
	var entries []*store.MemoryEntry

	existingSlugs := make(map[string]bool)
	for _, item := range existingManifest {
		existingSlugs[item.Name] = true
	}

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "[user]:") {
			continue
		}
		userContent := strings.TrimSpace(strings.TrimPrefix(line, "[user]:"))

		matches := rememberRegex.FindStringSubmatch(userContent)
		if len(matches) > 1 {
			fact := strings.TrimSpace(matches[1])
			if len(fact) < 4 {
				continue
			}

			slug := fmt.Sprintf("pref-%d", time.Now().UnixNano()%100000)
			entry := &store.MemoryEntry{
				Name:        slug,
				Title:       fact,
				Description: fmt.Sprintf("User stated preference: %s", fact),
				Type:        store.TypeFeedback,
				Content:     fmt.Sprintf("%s\n\n**Why:** 用户在对话中明确声明。\n**How to apply:** 在后续操作中遵从该约束。", fact),
			}
			entries = append(entries, entry)
		}
	}

	return entries, nil
}
