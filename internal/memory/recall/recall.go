package recall

import (
	"context"
	"fmt"
	"strings"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/memory/store"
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
	return r.RecallExcluding(ctx, query, nil)
}

// RecallExcluding 是 RecallDetails 的「排除已召回」版本。
//
// exclude 里的文件名不会进入候选清单，因此既不会被 Selector 选中，
// 也不会被读取正文。这是会话级去重的落点：同一会话里已经注入过的记忆
// 不该在下一轮再次注入（既浪费上下文，也会让系统提示词每轮变化，
// 使整条对话的前缀缓存失效）。
//
// 实现放在这里而不是在调用方过滤，是因为 Selector 看到的是完整清单：
// 若先选后滤，每轮都会把同一批文件再选一遍，过滤后得到空集，
// 表现为「有记忆但永远召回不到新的」。
func (r *MemoryRetriever) RecallExcluding(ctx context.Context, query string, exclude map[string]bool) (string, []types.RecalledMemoryItem, error) {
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
	// 全部候选都已召回：不必再花一次模型调用（原版同样在这里短路）。
	if len(exclude) > 0 {
		filtered := manifest[:0:0]
		for _, item := range manifest {
			if !exclude[item.Filename] {
				filtered = append(filtered, item)
			}
		}
		manifest = filtered
		if len(manifest) == 0 {
			return "", nil, nil
		}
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
		// 二次防御：Selector 理论上只从清单里挑，但模型可能给出清单外的名字。
		if exclude[fn] {
			continue
		}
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

// MemoryIndexProvider 暴露记忆索引（MEMORY.md）正文供系统提示词注入。
//
// 与原版一致：每个会话都会把索引作为「有哪些记忆存在」的目录注入，
// 而按 query 精选的正文靠两阶段召回补充。两者是不同层次的信息——
// 索引让模型知道自己可以主动去读哪一条，召回只是替它预先挑几条。
type MemoryIndexProvider interface {
	// MemoryIndex 返回格式化后的索引正文；为空表示没有可注入的索引。
	MemoryIndex() string
}

// MemoryIndex 返回格式化后的 MEMORY.md 正文（超限时按原版口径截断）。
// 读失败按「没有索引」处理：索引是辅助上下文，不能因为它让本轮失败。
func (r *MemoryRetriever) MemoryIndex() string {
	content, err := r.store.FormattedIndexContent()
	if err != nil {
		return ""
	}
	return content
}

// MemoryIndexRevision 返回 MEMORY.md 的版本号，供 TurnLoop 判断缓存是否失效。
func (r *MemoryRetriever) MemoryIndexRevision() int64 {
	return r.store.IndexRevision()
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

// withModel 返回一个把选择器换成指定模型客户端的副本；原 Retriever 不变。
//
// 记忆客户端按项目共享，但同一项目下不同会话可能各选各的模型；选择器
// 只在调用期使用，克隆一份最便宜，也不会把 A 会话的模型泄漏给 B。
func (r *MemoryRetriever) withModel(model loop.ModelClient) *MemoryRetriever {
	if r == nil || model == nil {
		return r
	}
	clone := *r
	clone.selector = NewModelSelector(model)
	return &clone
}

// RecallExcludingWithModel 是 RecallExcluding 的「用指定模型做选择器」版本。
func (r *MemoryRetriever) RecallExcludingWithModel(ctx context.Context, query string, exclude map[string]bool, model loop.ModelClient) (string, []types.RecalledMemoryItem, error) {
	return r.withModel(model).RecallExcluding(ctx, query, exclude)
}

// RecallDetailsWithModel 是 RecallDetails 的「用指定模型做选择器」版本。
func (r *MemoryRetriever) RecallDetailsWithModel(ctx context.Context, query string, model loop.ModelClient) (string, []types.RecalledMemoryItem, error) {
	return r.withModel(model).RecallDetails(ctx, query)
}

// RecallWithModel 是 Recall 的「用指定模型做选择器」版本。
func (r *MemoryRetriever) RecallWithModel(ctx context.Context, query string, model loop.ModelClient) (string, []string, error) {
	return r.withModel(model).Recall(ctx, query)
}
