package recall

import (
	"context"
	"fmt"
	"strings"
	"zcode-go/internal/core/types"
	"zcode-go/internal/memory/store"
)

// SelectorClient 评估记忆相关度的轻量模型接口
type SelectorClient interface {
	Select(ctx context.Context, query string, manifest []store.MemoryManifestItem) ([]string, error)
}

// MemoryRetriever 负责在 Turn 开始前召回最相关的记忆条目
type MemoryRetriever struct {
	store    *store.MemoryStore
	selector SelectorClient
}

// NewMemoryRetriever 创建记忆检索器
func NewMemoryRetriever(store *store.MemoryStore, selector SelectorClient) *MemoryRetriever {
	return &MemoryRetriever{
		store:    store,
		selector: selector,
	}
}

// RecallDetails 执行两阶段记忆召回，并返回带标题/摘要/分类的完整记忆列表：
// 1. 扫描当前记忆 Manifest 清单；
// 2. 由轻量 Selector 模型精选至多 5 个最相关文件；
// 3. 读取正文并组装为 <system-reminder> 块。
func (r *MemoryRetriever) RecallDetails(ctx context.Context, query string) (string, []types.RecalledMemoryItem, error) {
	trimmed := strings.TrimSpace(query)
	// 短查询或系统保留指令不触发记忆召回
	if len(trimmed) < 4 || strings.HasPrefix(trimmed, "<system-reminder>") {
		return "", nil, nil
	}

	manifest, err := r.store.ListManifest()
	if err != nil {
		return "", nil, fmt.Errorf("failed to list memory manifest: %w", err)
	}
	if len(manifest) == 0 {
		return "", nil, nil
	}

	// 阶段 2: 辅助模型精选
	selectedFiles, err := r.selector.Select(ctx, trimmed, manifest)
	if err != nil {
		return "", nil, fmt.Errorf("selector evaluation failed: %w", err)
	}
	if len(selectedFiles) == 0 {
		return "", nil, nil
	}

	// 截断最多 5 个条目
	if len(selectedFiles) > 5 {
		selectedFiles = selectedFiles[:5]
	}

	var sb strings.Builder
	sb.WriteString("<system-reminder>\n")
	sb.WriteString("The following relevant user/project memories were recalled for this query:\n\n")

	items := make([]types.RecalledMemoryItem, 0, len(selectedFiles))
	for _, fn := range selectedFiles {
		entry, err := r.store.LoadMemory(fn)
		if err != nil {
			continue // 忽略已删除或损坏的单个文件
		}
		title := strings.TrimSpace(entry.Title)
		if title == "" {
			title = strings.TrimSpace(entry.Name)
		}
		if title == "" {
			title = strings.TrimSuffix(fn, ".md")
		}
		items = append(items, types.RecalledMemoryItem{
			Filename:    fn,
			Title:       title,
			Description: strings.TrimSpace(entry.Description),
			Type:        string(entry.Type),
		})
		sb.WriteString(fmt.Sprintf("## Memory: %s (%s)\n", entry.Name, entry.Type))
		sb.WriteString(fmt.Sprintf("%s\n\n", entry.Content))
	}
	sb.WriteString("</system-reminder>")

	if len(items) == 0 {
		return "", nil, nil
	}

	return sb.String(), items, nil
}

// Recall 执行两阶段记忆召回并返回召回片段与命中的文件名列表。
func (r *MemoryRetriever) Recall(ctx context.Context, query string) (string, []string, error) {
	block, items, err := r.RecallDetails(ctx, query)
	if err != nil || block == "" || len(items) == 0 {
		return block, nil, err
	}
	files := make([]string, 0, len(items))
	for _, item := range items {
		files = append(files, item.Filename)
	}
	return block, files, nil
}
