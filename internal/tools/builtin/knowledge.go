package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"liyp.cc/cofellow/internal/knowledge"
	"liyp.cc/cofellow/internal/tools"
)

const (
	maxKnowledgeReadBytes   = 20000
	maxKnowledgeHitTextSize = 2000
	maxKnowledgeListItems   = 500
)

// KnowledgeScope 按会话返回启用的知识库 ID 列表。
//
// 返回非空切片时，kb_search / kb_read / kb_list 都被限制在这些库里：
// 这是「输入框启用知识库」的模型侧含义，避免用户没选中的资料也进入上下文。
// 返回 nil 表示不做作用域限制（CLI、自动化、未绑定的会话）。
type KnowledgeScope func(sessionID string) []string

// KnowledgeSearchTool 在用户导入的资料中做全文检索。
// 默认 BM25（FTS5 trigram），配置嵌入模型后再升级为混合检索。
type KnowledgeSearchTool struct {
	Svc   *knowledge.Service
	Scope KnowledgeScope
}

func NewKnowledgeSearchTool(svc *knowledge.Service) *KnowledgeSearchTool {
	return &KnowledgeSearchTool{Svc: svc}
}

// scopedBaseIDs 合并调用方传入的 base_ids 与会话作用域，二者取交集。
//
// 模型传了 base_ids 且会话也启用了知识库时，只允许检索交集：
// 模型不能通过工具参数绕过用户在输入框里的选择。
func (t *KnowledgeSearchTool) scopedBaseIDs(ctx context.Context, requested []string) []string {
	var allowed []string
	if t.Scope != nil {
		allowed = t.Scope(tools.SessionFromContext(ctx))
	}
	if len(allowed) == 0 {
		return requested
	}
	if len(requested) == 0 {
		return allowed
	}
	set := make(map[string]struct{}, len(allowed))
	for _, id := range allowed {
		set[id] = struct{}{}
	}
	out := make([]string, 0, len(requested))
	for _, id := range requested {
		if _, ok := set[id]; ok {
			out = append(out, id)
		}
	}
	return out
}

func (t *KnowledgeSearchTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           "kb_search",
		Category:       "知识库",
		DisplayTitle:   "知识库检索",
		Icon:           "book-open",
		Description:    "在用户导入的知识库中检索资料，返回相关片段、来源与引用 ID。当用户的问题可能涉及资料库内容时优先检索；不确定有哪些库可先调 kb_list；命中后请在回答中用 [cite:片段ID] 标注出处。需要精确内容时再用 kb_read 读取原文。",
		ReadOnly:       true,
		ConcurrentSafe: true,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"query":    map[string]interface{}{"type": "string", "description": "检索问题或关键词"},
				"base_ids": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": "限定检索的知识库 ID 列表；省略则检索全部"},
				"top_k":    map[string]interface{}{"type": "integer", "description": "返回片段数，默认 6，最大 50"},
			},
			"required": []string{"query"},
		},
	}
}

type knowledgeSearchInput struct {
	Query   string   `json:"query"`
	BaseIDs []string `json:"base_ids,omitempty"`
	TopK    int      `json:"top_k,omitempty"`
}

func (t *KnowledgeSearchTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	if t.Svc == nil {
		return "", fmt.Errorf("knowledge service is not available")
	}
	var input knowledgeSearchInput
	if err := json.Unmarshal(rawInput, &input); err != nil {
		return "", fmt.Errorf("invalid kb_search input: %w", err)
	}
	if strings.TrimSpace(input.Query) == "" {
		return "", fmt.Errorf("query cannot be empty")
	}
	if input.TopK <= 0 {
		input.TopK = knowledge.DefaultTopK
	}
	if input.TopK > 50 {
		input.TopK = 50
	}

	baseIDs := t.scopedBaseIDs(ctx, input.BaseIDs)
	if t.Scope != nil && len(baseIDs) == 0 {
		// 区分两种空：会话没启用任何库，还是模型请求的库都不在启用范围内。
		// 后者提示「没启用」会让模型误以为用户没配置，从而反复重试。
		if len(input.BaseIDs) > 0 {
			return "请求的知识库不在当前会话启用的范围内；请省略 base_ids 检索已启用的库。", nil
		}
		return "当前会话没有启用任何知识库。", nil
	}
	hits, err := t.Svc.Search(ctx, input.Query, knowledge.SearchOptions{
		BaseIDs: baseIDs,
		TopK:    input.TopK,
	})
	if err != nil {
		return "", err
	}
	if len(hits) == 0 {
		return "未检索到相关知识库片段。", nil
	}

	var b strings.Builder
	for i, hit := range hits {
		text := hit.Text
		if utf8.RuneCountInString(text) > maxKnowledgeHitTextSize {
			text = truncateRunes(text, maxKnowledgeHitTextSize) + "\n…（片段已截断，可用 kb_read 读取全文）"
		}
		fmt.Fprintf(&b, "%d. [cite:%s] 《%s》 片段#%d 字节 %d-%d 相关度 %.3f",
			i+1, hit.ChunkID, hit.Title, hit.Index, hit.CharStart, hit.CharEnd, hit.Score)
		if hit.Source != "" {
			fmt.Fprintf(&b, "（%s）", hit.Source)
		}
		fmt.Fprintf(&b, "\n%s\n\n", text)
	}
	return strings.TrimSpace(b.String()), nil
}

// KnowledgeReadTool 读取知识库条目全文，支持按字节偏移分页与子串定位。
type KnowledgeReadTool struct {
	Svc   *knowledge.Service
	Scope KnowledgeScope
}

func NewKnowledgeReadTool(svc *knowledge.Service) *KnowledgeReadTool {
	return &KnowledgeReadTool{Svc: svc}
}

func (t *KnowledgeReadTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           "kb_read",
		Category:       "知识库",
		DisplayTitle:   "读取知识库条目",
		Icon:           "file-text",
		Description:    "按 item_id 读取知识库条目全文；支持 offset/limit 分页，或用 pattern 定位包含指定文本的行。单次最多返回 20000 字节。",
		ReadOnly:       true,
		ConcurrentSafe: true,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"item_id": map[string]interface{}{"type": "string", "description": "kb_search 结果或 kb_list 返回的条目 ID"},
				"offset":  map[string]interface{}{"type": "integer", "description": "起始字节偏移，默认 0"},
				"limit":   map[string]interface{}{"type": "integer", "description": "最多读取的字节数，默认 20000"},
				"pattern": map[string]interface{}{"type": "string", "description": "可选；返回包含该文本的行及行号"},
			},
			"required": []string{"item_id"},
		},
	}
}

type knowledgeReadInput struct {
	ItemID  string `json:"item_id"`
	Offset  int    `json:"offset,omitempty"`
	Limit   int    `json:"limit,omitempty"`
	Pattern string `json:"pattern,omitempty"`
}

func (t *KnowledgeReadTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	if t.Svc == nil {
		return "", fmt.Errorf("knowledge service is not available")
	}
	var input knowledgeReadInput
	if err := json.Unmarshal(rawInput, &input); err != nil {
		return "", fmt.Errorf("invalid kb_read input: %w", err)
	}
	if strings.TrimSpace(input.ItemID) == "" {
		return "", fmt.Errorf("item_id cannot be empty")
	}

	item, err := t.Svc.ReadItem(ctx, input.ItemID)
	if err != nil {
		return "", err
	}
	// 会话启用了知识库时，只能读这些库里的条目。
	if t.Scope != nil {
		if allowed := t.Scope(tools.SessionFromContext(ctx)); len(allowed) > 0 {
			permitted := false
			for _, id := range allowed {
				if id == item.KBID {
					permitted = true
					break
				}
			}
			if !permitted {
				return "", fmt.Errorf("条目 %s 不在当前会话启用的知识库中", input.ItemID)
			}
		}
	}
	if input.Pattern != "" {
		return formatPatternMatches(item, input.Pattern), nil
	}

	offset := input.Offset
	if offset < 0 {
		offset = 0
	}
	if offset > len(item.Content) {
		offset = len(item.Content)
	}
	offset = alignRuneStart(item.Content, offset)

	limit := input.Limit
	if limit <= 0 || limit > maxKnowledgeReadBytes {
		limit = maxKnowledgeReadBytes
	}
	end := offset + limit
	if end > len(item.Content) {
		end = len(item.Content)
	}
	for end < len(item.Content) && !utf8.RuneStart(item.Content[end]) {
		end--
	}

	header := fmt.Sprintf("标题: %s\nitem_id: %s\nbase_id: %s\n总字节: %d\n当前范围: %d-%d\n\n",
		item.Title, item.ID, item.KBID, len(item.Content), offset, end)
	body := item.Content[offset:end]
	if end < len(item.Content) {
		body += fmt.Sprintf("\n\n…（还有剩余内容，继续读取请用 offset=%d）", end)
	}
	return header + body, nil
}

// KnowledgeListTool 列出知识库，或在指定库下列出条目。
type KnowledgeListTool struct {
	Svc   *knowledge.Service
	Scope KnowledgeScope
}

func NewKnowledgeListTool(svc *knowledge.Service) *KnowledgeListTool {
	return &KnowledgeListTool{Svc: svc}
}

func (t *KnowledgeListTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           "kb_list",
		Category:       "知识库",
		DisplayTitle:   "知识库目录",
		Icon:           "library",
		Description:    "列出可用知识库（不确定有哪些库、或要挑库检索时先调用）；传入 base_id 时列出该库的条目与状态。",
		ReadOnly:       true,
		ConcurrentSafe: true,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"base_id": map[string]interface{}{"type": "string", "description": "知识库 ID；省略则列出全部知识库"},
			},
		},
	}
}

type knowledgeListInput struct {
	BaseID string `json:"base_id,omitempty"`
}

func (t *KnowledgeListTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	if t.Svc == nil {
		return "", fmt.Errorf("knowledge service is not available")
	}
	var input knowledgeListInput
	if len(rawInput) > 0 {
		if err := json.Unmarshal(rawInput, &input); err != nil {
			return "", fmt.Errorf("invalid kb_list input: %w", err)
		}
	}

	if input.BaseID == "" {
		bases, err := t.Svc.ListBases(ctx)
		if err != nil {
			return "", err
		}
		if t.Scope != nil {
			if allowed := t.Scope(tools.SessionFromContext(ctx)); len(allowed) > 0 {
				set := make(map[string]struct{}, len(allowed))
				for _, id := range allowed {
					set[id] = struct{}{}
				}
				filtered := bases[:0]
				for _, base := range bases {
					if _, ok := set[base.ID]; ok {
						filtered = append(filtered, base)
					}
				}
				bases = filtered
			}
		}
		if len(bases) == 0 {
			return "当前没有知识库。", nil
		}
		var b strings.Builder
		for _, base := range bases {
			fmt.Fprintf(&b, "- %s  %s", base.ID, base.Name)
			if base.Description != "" {
				fmt.Fprintf(&b, " — %s", base.Description)
			}
			b.WriteByte('\n')
		}
		return strings.TrimSpace(b.String()), nil
	}

	// 会话启用了知识库时，只能列出这些库的条目：与 kb_read 同一口径，
	// 否则模型可以绕过用户在输入框里的选择，列出未授权库的资料清单。
	if err := t.ensureInScope(ctx, input.BaseID); err != nil {
		return "", err
	}
	items, err := t.Svc.ListItems(ctx, input.BaseID)
	if err != nil {
		return "", err
	}
	if len(items) == 0 {
		return "该知识库暂无条目。", nil
	}
	var b strings.Builder
	for i, item := range items {
		if i >= maxKnowledgeListItems {
			fmt.Fprintf(&b, "…（仅显示前 %d 条）\n", maxKnowledgeListItems)
			break
		}
		fmt.Fprintf(&b, "- %s  %s  [%s]", item.ID, item.Title, item.Status)
		if item.Error != "" {
			fmt.Fprintf(&b, " error=%s", item.Error)
		}
		b.WriteByte('\n')
	}
	return strings.TrimSpace(b.String()), nil
}

// ensureInScope 复用检索工具的作用域：会话启用了知识库时，
// 只能列出这些库的条目，避免模型绕过用户的选择。
func (t *KnowledgeListTool) ensureInScope(ctx context.Context, baseID string) error {
	if t.Scope == nil {
		return nil
	}
	allowed := t.Scope(tools.SessionFromContext(ctx))
	if len(allowed) == 0 {
		return nil
	}
	for _, id := range allowed {
		if id == baseID {
			return nil
		}
	}
	return fmt.Errorf("知识库 %s 不在当前会话启用的范围内", baseID)
}

func truncateRunes(s string, limit int) string {
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return string(runes[:limit])
}

func alignRuneStart(s string, offset int) int {
	for offset > 0 && offset < len(s) && !utf8.RuneStart(s[offset]) {
		offset--
	}
	return offset
}

// formatPatternMatches 返回包含 pattern 的行，带行号与字节偏移，最多 200 条。
func formatPatternMatches(item *knowledge.Item, pattern string) string {
	const maxMatches = 200
	var b strings.Builder
	fmt.Fprintf(&b, "标题: %s\nitem_id: %s\n模式: %s\n\n", item.Title, item.ID, pattern)

	content := item.Content
	line := 1
	last := 0
	matches := 0
	for from := 0; from <= len(content); {
		idx := strings.Index(content[from:], pattern)
		if idx < 0 {
			break
		}
		pos := from + idx
		line += strings.Count(content[last:pos], "\n")
		lineStart := strings.LastIndexByte(content[:pos], '\n') + 1
		lineEnd := strings.IndexByte(content[pos:], '\n')
		if lineEnd < 0 {
			lineEnd = len(content)
		} else {
			lineEnd += pos
		}
		fmt.Fprintf(&b, "%d:%d: %s\n", line, pos, strings.TrimRight(content[lineStart:lineEnd], "\r"))
		matches++
		if matches >= maxMatches {
			fmt.Fprintf(&b, "…（匹配超过 %d 条，已截断）\n", maxMatches)
			break
		}
		last = pos
		from = pos + len(pattern)
	}
	if matches == 0 {
		return fmt.Sprintf("标题: %s\nitem_id: %s\n\n未找到包含 %q 的行。", item.Title, item.ID, pattern)
	}
	return strings.TrimSpace(b.String())
}

// KnowledgeManageTool 管理知识库：创建、改名、删除、添加资料、重建索引。
//
// 破坏性动作（删除库/条目、重建索引会清空旧向量）标 Destructive，
// 由权限层在 guarded 模式弹审批、其它模式按各自规则处理；
// 只读动作（列出/查看）不经过这个工具，走 kb_list / kb_read。
type KnowledgeManageTool struct {
	Svc   *knowledge.Service
	Scope KnowledgeScope
}

func NewKnowledgeManageTool(svc *knowledge.Service) *KnowledgeManageTool {
	return &KnowledgeManageTool{Svc: svc}
}

// kbManageActions 是允许的动作集合，用于参数校验与错误提示。
var kbManageActions = []string{"create", "update", "delete", "add", "reindex"}

func (t *KnowledgeManageTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           "kb_manage",
		Category:       "知识库",
		DisplayTitle:   "管理知识库",
		Icon:           "library",
		Description:    "创建/修改/删除知识库，向知识库添加文件或目录，或重建向量索引。删除与重建具有破坏性，需要用户确认。",
		ReadOnly:       false,
		Destructive:    true,
		ConcurrentSafe: false,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"action": map[string]interface{}{
					"type":        "string",
					"enum":        kbManageActions,
					"description": "create 新建库 | update 改名称或参数 | delete 删除库 | add 添加资料 | reindex 重建索引",
				},
				"base_id": map[string]interface{}{"type": "string", "description": "目标知识库 ID（create 之外必填）"},
				"name":    map[string]interface{}{"type": "string", "description": "create/update：知识库名称"},
				"description": map[string]interface{}{
					"type": "string", "description": "create/update：知识库描述",
				},
				"top_k": map[string]interface{}{
					"type": "integer", "description": "update：检索默认返回片段数（1~50）",
				},
				"chunk_size": map[string]interface{}{
					"type": "integer", "description": "update：分块大小（tokens，至少 64）",
				},
				"chunk_overlap": map[string]interface{}{
					"type": "integer", "description": "update：分块重叠（tokens，必须小于 chunk_size）",
				},
				"path": map[string]interface{}{
					"type": "string", "description": "add：要导入的文件或目录路径（目录会递归导入受支持的文本与 DOCX）",
				},
			},
			"required": []string{"action"},
		},
	}
}

type knowledgeManageInput struct {
	Action string `json:"action"`
	BaseID string `json:"base_id,omitempty"`
	// 可调参数用指针：nil 表示「不改」，非 nil 表示「改成这个值」。
	// 值类型无法区分「没传」与「传了 0/空串」，会让清空描述、
	// 取消重叠这类操作永远无法表达。
	Name         *string `json:"name,omitempty"`
	Description  *string `json:"description,omitempty"`
	TopK         *int    `json:"top_k,omitempty"`
	ChunkSize    *int    `json:"chunk_size,omitempty"`
	ChunkOverlap *int    `json:"chunk_overlap,omitempty"`
	Path         string  `json:"path,omitempty"`
}

func (t *KnowledgeManageTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	if t.Svc == nil {
		return "", fmt.Errorf("knowledge service is not available")
	}
	var input knowledgeManageInput
	if err := json.Unmarshal(rawInput, &input); err != nil {
		return "", fmt.Errorf("invalid kb_manage input: %w", err)
	}
	input.Action = strings.ToLower(strings.TrimSpace(input.Action))

	if input.Action != "create" {
		if strings.TrimSpace(input.BaseID) == "" {
			return "", fmt.Errorf("base_id is required for action %q", input.Action)
		}
		if err := t.ensureInScope(ctx, input.BaseID); err != nil {
			return "", err
		}
	}

	switch input.Action {
	case "create":
		name := ""
		if input.Name != nil {
			name = strings.TrimSpace(*input.Name)
		}
		if name == "" {
			return "", fmt.Errorf("name is required to create a knowledge base")
		}
		description := ""
		if input.Description != nil {
			description = *input.Description
		}
		base, err := t.Svc.CreateBase(ctx, name, description)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("已创建知识库：%s\nbase_id: %s", base.Name, base.ID), nil

	case "update":
		// 用指针区分「未传」与「传了零值」：description 传空串表示清空，
		// chunk_overlap 传 0 表示取消重叠。用值类型判断 > 0 会让这两个操作
		// 永远无法表达。
		patch := knowledge.BasePatch{}
		if input.Name != nil {
			patch.Name = input.Name
		}
		if input.Description != nil {
			patch.Description = input.Description
		}
		if input.TopK != nil {
			patch.TopK = input.TopK
		}
		if input.ChunkSize != nil {
			patch.ChunkSize = input.ChunkSize
		}
		if input.ChunkOverlap != nil {
			patch.ChunkOverlap = input.ChunkOverlap
		}
		base, err := t.Svc.UpdateBase(ctx, input.BaseID, patch)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("已更新知识库：%s（分块 %d / 重叠 %d · Top K %d）",
			base.Name, base.ChunkSize, base.ChunkOverlap, base.TopK), nil

	case "delete":
		if err := t.Svc.DeleteBase(ctx, input.BaseID); err != nil {
			return "", err
		}
		return fmt.Sprintf("已删除知识库 %s 及其全部条目与索引。", input.BaseID), nil

	case "add":
		path := strings.TrimSpace(input.Path)
		if path == "" {
			return "", fmt.Errorf("path is required for action add")
		}
		added, failed, err := t.Svc.AddItemFromPath(ctx, input.BaseID, path)
		if err != nil {
			return "", err
		}
		msg := fmt.Sprintf("已导入 %d 个文件。", added)
		if len(failed) > 0 {
			// 失败清单截断：模型只需要知道「有几个失败、第一个为什么」，
			// 整目录几百个失败会把工具结果撑爆。
			msg += fmt.Sprintf("失败 %d 个，首个原因：%s", len(failed), failed[0])
			if len(failed) > 1 {
				msg += "（其余略）"
			}
		}
		return msg, nil

	case "reindex":
		if t.Svc.Embedder() == nil {
			return "尚未配置嵌入模型，当前为纯全文检索；无需重建向量索引。", nil
		}
		if err := t.Svc.RebuildEmbeddings(ctx, input.BaseID); err != nil {
			return "", err
		}
		return fmt.Sprintf("已重建知识库 %s 的向量索引。", input.BaseID), nil

	default:
		return "", fmt.Errorf("unknown action %q; expected one of %v", input.Action, kbManageActions)
	}
}

// ensureInScope 复用检索工具的作用域：会话启用了知识库时，
// 管理动作也只能落在启用的库上，避免模型改到用户没授权的资料。
func (t *KnowledgeManageTool) ensureInScope(ctx context.Context, baseID string) error {
	if t.Scope == nil {
		return nil
	}
	allowed := t.Scope(tools.SessionFromContext(ctx))
	if len(allowed) == 0 {
		return nil
	}
	for _, id := range allowed {
		if id == baseID {
			return nil
		}
	}
	return fmt.Errorf("知识库 %s 不在当前会话启用的范围内", baseID)
}
