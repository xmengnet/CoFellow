package extraction

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"liyp.cc/cofellow/internal/logging"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/memory/store"
)

// log 记录提炼与整理的执行过程。
//
// 记忆子系统此前完全没有日志：整理失败时用户只看到「记忆越来越多」，
// 拿不到任何线索。后台维护动作必须留下可追踪的痕迹。
var log = logging.New("memory.extraction")

// ExtractorClient 专用于提取事实的轻量模型接口
type ExtractorClient interface {
	Extract(ctx context.Context, transcript string, existingManifest []store.MemoryManifestItem) ([]*store.MemoryEntry, error)
}

// ActionExtractor 是支持「写时消解」的可选扩展。
//
// 只实现 Extract 的客户端仍然可用（走纯追加），但会持续膨胀；
// 实现它才能让模型判断该新增、并入旧条目、还是什么都不做。
type ActionExtractor interface {
	ExtractActions(ctx context.Context, transcript string, existingManifest []store.MemoryManifestItem) (*extractionResult, error)
}

// MemoryExtractor 负责在后台异步提取并沉淀对话中的关键记忆
type MemoryExtractor struct {
	mu           sync.Mutex
	store        *store.MemoryStore
	client       ExtractorClient
	lastMsgCount int
	// consolidator 在索引超限时触发一次记忆整理（合并条目）。
	// 为 nil 表示不启用自动整理（例如关掉记忆或测试环境）。
	consolidator IndexConsolidator
}

// IndexConsolidator 是「索引装不下时把记忆库收敛一次」的抽象。
//
// 放在这里而不是 core/loop：loop 不该知道记忆库的容量上限，也不该为了
// 触发整理而多引一个依赖。提取器本来就持有记忆库，是最自然的接入点。
type IndexConsolidator interface {
	ConsolidateIfNeeded(ctx context.Context) (bool, error)
}

// SetConsolidator 设置索引超限时使用的整理器。nil 表示关闭自动整理。
func (e *MemoryExtractor) SetConsolidator(c IndexConsolidator) {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.consolidator = c
}

// NewMemoryExtractor 创建异步提取器
func NewMemoryExtractor(store *store.MemoryStore, client ExtractorClient) *MemoryExtractor {
	return &MemoryExtractor{
		store:  store,
		client: client,
	}
}

// FreshCursor 返回共享同一记忆库与模型、但游标独立的提取器。
//
// 为什么要按会话克隆：记忆客户端按项目缓存复用，lastMsgCount 是
// 「处理到历史第几条」的游标。多个会话共用一个游标时，A 会话跑完会把
// 游标推到 100，B 会话只有 20 条历史就永远被判定成「没有新消息」，
// 直到它长过 A 的长度。克隆只复制 store/client 引用，成本可以忽略。
func (e *MemoryExtractor) FreshCursor() *MemoryExtractor {
	if e == nil {
		return nil
	}
	return &MemoryExtractor{store: e.store, client: e.client, consolidator: e.consolidator}
}

// TriggerAsync 在独立的后台 Goroutine 中触发异步提取，不阻塞主会话响应。
// 使用构造期绑定的客户端（全局模型）——loop 优先走 TriggerAsyncWithModel。
func (e *MemoryExtractor) TriggerAsync(history []types.ModelMessage) {
	e.triggerAsyncWith(history, e.client)
}

// TriggerAsyncWithModel 用本轮实际生效的模型客户端触发异步提取。
//
// model 为 nil 时回落到构造期客户端。会话级模型与全局模型不同时，旧路径
// 会向全局模型白发一次提炼请求（常因 30s 超时被取消），这里改用它自己
// 跑过的客户端。
func (e *MemoryExtractor) TriggerAsyncWithModel(history []types.ModelMessage, model loop.ModelClient) {
	client := e.client
	if model != nil {
		client = NewModelExtractor(model)
	}
	e.triggerAsyncWith(history, client)
}

func (e *MemoryExtractor) triggerAsyncWith(history []types.ModelMessage, client ExtractorClient) {
	// 浅拷贝当前切片，防止切片底层数组并发竞争
	copied := make([]types.ModelMessage, len(history))
	copy(copied, history)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = e.extractWith(ctx, copied, client)
		// 提炼可能刚把索引推过上限；此时收敛一次记忆库。
		// 放在提取之后而不是之前：先让新事实落盘，合并才有东西可合。
		e.consolidateIfIndexOverLimit(context.Background())
	}()
}

// Extract 同步执行提取逻辑（构造期客户端）。
func (e *MemoryExtractor) Extract(ctx context.Context, history []types.ModelMessage) error {
	return e.extractWith(ctx, history, e.client)
}

func (e *MemoryExtractor) extractWith(ctx context.Context, history []types.ModelMessage, client ExtractorClient) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	// 检查是否有新消息。历史可能因压缩而变短：此时旧游标失效，从 0 重新开始，
	// 否则提取会一直停在「没有新消息」直到历史重新长过旧长度。
	if len(history) < e.lastMsgCount {
		e.lastMsgCount = 0
	}
	if len(history) <= e.lastMsgCount || len(history) < 2 {
		return nil
	}
	pending := history[e.lastMsgCount:]

	// 门槛 1：只处理有新用户散文的区间。
	// 工具续跑、自动任务、系统提醒不产生值得沉淀的「用户事实」；
	// 没有门槛时每轮工具结果都会被反复提炼，记忆库会被代码快照灌满。
	if !hasEligibleUserProse(pending) {
		e.lastMsgCount = len(history)
		return nil
	}

	// 门槛 2：用户/模型本轮已经直接写过记忆文件时跳过。
	// 否则 Extraction 会把手写的记忆再蒸馏一遍，产生重复或改写。
	if e.directlyWroteMemory(pending) {
		e.lastMsgCount = len(history)
		return nil
	}

	// 过滤并格式化近期的对话文本
	var sb strings.Builder
	for _, msg := range pending {
		if msg.Role == types.RoleSystem {
			continue
		}
		sb.WriteString(fmt.Sprintf("[%s]: %s\n", msg.Role, msg.Content.PlainText()))
	}
	recentText := sb.String()
	if strings.TrimSpace(recentText) == "" {
		e.lastMsgCount = len(history)
		return nil
	}

	manifest, err := e.store.ListManifest()
	if err != nil {
		return fmt.Errorf("failed to list manifest for extraction: %w", err)
	}

	// 调用提取模型。优先走带动作的路径：它能判断「并入旧条目」，
	// 从源头抑制膨胀；不理解动作的客户端退回纯追加。
	var result *extractionResult
	if actor, ok := client.(ActionExtractor); ok {
		res, err := actor.ExtractActions(ctx, recentText, manifest)
		if err != nil {
			return fmt.Errorf("extraction model call failed: %w", err)
		}
		result = res
	} else {
		entries, err := client.Extract(ctx, recentText, manifest)
		if err != nil {
			return fmt.Errorf("extraction model call failed: %w", err)
		}
		result = &extractionResult{Add: entries}
	}

	if _, err := newApplier(e.store).Apply(ctx, result); err != nil {
		return fmt.Errorf("failed to apply extracted memories: %w", err)
	}

	e.lastMsgCount = len(history)
	return nil
}

// consolidateIfIndexOverLimit 在索引装不下时收敛一次记忆库。
//
// 为什么要在这里做：索引超限后注入侧只能压缩描述，压到极限仍超限就只能
// 丢指针，而被丢掉的记忆模型完全看不见 —— 唯一的解法是合并条目。
// 提炼刚刚跑完，正是记忆库最可能变大的时点，也是做这件事最自然的时机。
//
// 失败不影响提炼结果：整理是尽力而为的维护动作，而且它会自行落到
// 防抖窗口里，不会每轮都重试。
func (e *MemoryExtractor) consolidateIfIndexOverLimit(ctx context.Context) {
	e.mu.Lock()
	c := e.consolidator
	e.mu.Unlock()
	if c == nil {
		return
	}
	// 整理会做一次模型调用，给独立的预算，避免拖住调用方。
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
	defer cancel()
	ran, err := c.ConsolidateIfNeeded(ctx)
	if err != nil {
		// 不能静默吞掉：实测有过一次整理失败，用户只看到「记忆涨到 190 条」
		// 而拿不到任何线索。ConsolidateIfNeeded 内部已记了详细日志，
		// 这里再补一条带入口信息的，便于确认是从提炼链路触发的。
		log.Warn("memory.extract.consolidate_failed", "提炼后的记忆整理失败", logging.Fields{
			Context: map[string]any{"ran": ran, "dir": e.store.BaseDir()},
		})
	}
}

// hasEligibleUserProse 报告区间里是否有值得提炼的用户输入。
//
// 原版用「至少 3 个词」；中文句子没有空格，按词数会被整段跳过，
// 所以这里补一条 CJK 字符数门槛（至少 8 个汉字/假名/谚文）。
func hasEligibleUserProse(messages []types.ModelMessage) bool {
	for _, msg := range messages {
		// Synthetic 是宿主注入的提示（截图回灌、记忆索引增量公告等），
		// 不是用户说的话，不能让提炼器把它当成待沉淀的用户事实。
		if msg.Role != types.RoleUser || msg.Synthetic {
			continue
		}
		text := strings.TrimSpace(msg.Content.PlainText())
		if text == "" || strings.HasPrefix(text, "<system-reminder>") {
			continue
		}
		if len(strings.Fields(text)) >= 3 || cjkRuneCount(text) >= 8 {
			return true
		}
	}
	return false
}

// cjkRuneCount 统计 CJK 字符数，用于中文/日文/韩文输入的散文判定。
func cjkRuneCount(text string) int {
	count := 0
	for _, r := range text {
		if unicode.Is(unicode.Han, r) ||
			unicode.Is(unicode.Hiragana, r) ||
			unicode.Is(unicode.Katakana, r) ||
			unicode.Is(unicode.Hangul, r) {
			count++
		}
	}
	return count
}

// directlyWroteMemory 报告区间里模型是否用 write/edit 直接改过记忆目录。
func (e *MemoryExtractor) directlyWroteMemory(messages []types.ModelMessage) bool {
	base := filepath.Clean(e.store.BaseDir())
	if base == "" {
		return false
	}
	for _, msg := range messages {
		if msg.Role != types.RoleAssistant {
			continue
		}
		for _, call := range msg.ToolCalls {
			switch strings.ToLower(call.Name) {
			case "write", "edit":
			default:
				continue
			}
			var input struct {
				FilePath string `json:"file_path"`
			}
			if err := json.Unmarshal(call.Input, &input); err != nil {
				continue
			}
			path := strings.TrimSpace(input.FilePath)
			if path == "" || !filepath.IsAbs(path) {
				continue
			}
			path = filepath.Clean(path)
			if path == base || strings.HasPrefix(path, base+string(filepath.Separator)) {
				return true
			}
		}
	}
	return false
}
