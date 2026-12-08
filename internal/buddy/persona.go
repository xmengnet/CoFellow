package buddy

// persona.go：把 user/feedback 类记忆蒸馏成常驻画像（USER.md）。
//
// 为什么需要这件事：伙伴的记忆里，「用中文」「基于 MyGo 开发」这类事实属于
// 用户画像，但它们和项目记忆混在同一批 .md 文件里，只能靠每轮 selector
// 碰运气选中 —— 选不中就等于伙伴不知道。实测某个伙伴有 4 条 user 记忆，
// 而每轮必注入的 USER.md 是 0 字节。
//
// 这不是新造的机制：lobehub 的 persona、Letta 的 core memory block 都是同一
// 思路 —— 有些事实必须常驻，不能赌召回。
//
// 设计上刻意保守：蒸馏只负责维护「自动生成段」，用户手写的内容原样保留；
// 模型失败时不动原文件。画像是伙伴理解用户的基线，写坏比写旧严重得多。

import (
	"context"
	"errors"
	"fmt"
	"strings"

	memstore "liyp.cc/cofellow/internal/memory/store"
)

// personaSectionBegin / End 标记自动生成段的边界。
//
// 用显式标记而不是「猜哪段是自动生成的」：用户随时可能手写任意标题，
// 靠标题匹配迟早误伤。有了标记，合并就是「替换两个标记之间的内容」，
// 其余部分逐字不动 —— 这也让重复蒸馏天然幂等。
const (
	personaSectionBegin = "<!-- cofellow:persona:begin -->"
	personaSectionEnd   = "<!-- cofellow:persona:end -->"
)

// PersonaInput 是蒸馏的模型可见输入。
type PersonaInput struct {
	// Existing 是当前 USER.md 全文（含用户手写部分），供模型避免重复。
	Existing string
	// Facts 是 user/feedback 类记忆的摘要，一行一条。
	Facts []string
}

// PersonaWriter 是蒸馏用的模型抽象。
//
// 与 dream.DreamClient 分开而不是复用：输入输出形态不同 —— 整合是
// 「条目进、条目出」，画像是「事实进、一段 markdown 出」。硬套同一个接口
// 会让两边都变形。但两者的**调度策略**（节流、失败不动原文件）是一致的。
type PersonaWriter interface {
	WritePersona(ctx context.Context, input PersonaInput) (string, error)
}

// PersonaDistiller 负责把记忆蒸馏成画像。
type PersonaDistiller struct {
	home   *Home
	store  *memstore.MemoryStore
	writer PersonaWriter
	// onModelCall 仅供测试断言「该不该调用模型」。
	onModelCall func()
}

// NewPersonaDistiller 创建画像蒸馏器。
func NewPersonaDistiller(home *Home, store *memstore.MemoryStore, writer PersonaWriter) *PersonaDistiller {
	return &PersonaDistiller{home: home, store: store, writer: writer}
}

// Distill 执行一次蒸馏；返回是否真的写了文件。
//
// 三种情况直接跳过（不调用模型、不动文件）：
//   - 没有 home / store / writer；
//   - 没有 user/feedback 类记忆（画像无从谈起）；
//   - 这批事实与上次蒸馏时完全一样。
//
// 最后一条很重要：蒸馏输入不变时重跑只会白花一次模型调用，还可能因为
// 模型的非确定性把画像改出细微差别，让提示词前缀缓存失效。
func (d *PersonaDistiller) Distill(ctx context.Context) (bool, error) {
	if d == nil || d.home == nil || d.store == nil || d.writer == nil {
		return false, nil
	}

	candidates, err := d.candidates()
	if err != nil {
		return false, err
	}
	if len(candidates) == 0 {
		return false, nil
	}

	existing, err := d.home.UserProfile()
	if err != nil {
		return false, fmt.Errorf("persona: read profile: %w", err)
	}

	if d.onModelCall != nil {
		d.onModelCall()
	}
	generated, err := d.writer.WritePersona(ctx, PersonaInput{
		Existing: existing,
		Facts:    candidates,
	})
	if err != nil {
		return false, fmt.Errorf("persona: model call failed: %w", err)
	}
	generated = strings.TrimSpace(generated)
	if generated == "" {
		// 空结果不写：那等于把画像清空。
		return false, nil
	}

	merged := mergePersona(existing, generated)
	merged = fitPersonaToBudget(merged)
	if merged == strings.TrimSpace(existing) {
		return false, nil
	}
	if err := d.home.WriteUserProfile(merged); err != nil {
		return false, fmt.Errorf("persona: write profile: %w", err)
	}
	return true, nil
}

// candidates 读取记忆库并挑出画像相关的事实。
func (d *PersonaDistiller) candidates() ([]string, error) {
	manifest, err := d.store.ListManifest()
	if err != nil {
		return nil, fmt.Errorf("persona: list manifest: %w", err)
	}
	entries := make([]*memstore.MemoryEntry, 0, len(manifest))
	for _, item := range manifest {
		entry, loadErr := d.store.LoadMemory(item.Filename)
		if loadErr != nil {
			continue // 单条损坏不该拖垮整次蒸馏
		}
		entries = append(entries, entry)
	}

	selected := selectPersonaCandidates(entries)
	facts := make([]string, 0, len(selected))
	for _, e := range selected {
		line := strings.TrimSpace(e.Description)
		if line == "" {
			line = strings.TrimSpace(e.Content)
		}
		if line == "" {
			continue
		}
		facts = append(facts, "- "+oneLine(line))
	}
	return facts, nil
}

// selectPersonaCandidates 只保留画像相关的事实。
//
// 为什么排除 project / reference：项目背景是「这次在做什么」，属于任务上下文，
// 写进画像会让它很快过期且越堆越长；reference 是外部指针，对「怎么和用户
// 相处」没有帮助。画像是长期稳定的基线，只该装 user 与 feedback。
func selectPersonaCandidates(entries []*memstore.MemoryEntry) []*memstore.MemoryEntry {
	out := make([]*memstore.MemoryEntry, 0, len(entries))
	for _, e := range entries {
		if e == nil {
			continue
		}
		switch e.Type {
		case memstore.TypeUser, memstore.TypeFeedback:
			out = append(out, e)
		}
	}
	return out
}

// mergePersona 把生成内容放进标记段，保留标记段之外的一切。
//
// 三种输入形态：
//   - 文件里没有标记段：追加一段（保留用户已有内容）；
//   - 有标记段：只替换两标记之间的内容；
//   - 标记不成对（用户手工改坏了）：当作没有标记段，追加新的，
//     而不是猜测哪一半是边界。
func mergePersona(existing, generated string) string {
	block := personaSectionBegin + "\n" + strings.TrimSpace(generated) + "\n" + personaSectionEnd

	before := strings.TrimSpace(existing)
	start := strings.Index(existing, personaSectionBegin)
	end := strings.Index(existing, personaSectionEnd)

	if start >= 0 && end > start {
		head := strings.TrimSpace(existing[:start])
		tail := strings.TrimSpace(existing[end+len(personaSectionEnd):])
		return joinSections(head, block, tail)
	}

	return joinSections(before, block, "")
}

// joinSections 用空行拼接非空片段。
func joinSections(parts ...string) string {
	nonEmpty := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			nonEmpty = append(nonEmpty, p)
		}
	}
	return strings.Join(nonEmpty, "\n\n")
}

// fitPersonaToBudget 把画像收敛到注入预算内。
//
// 与 prompt.go 的 budgetUserProfile 同口径，但这里**写盘前**就收敛：
// 让磁盘上的文件本身就是可控的，而不是每次注入时临时砍一刀 —— 后者会让
// 用户看到的文件与模型看到的内容不一致。
func fitPersonaToBudget(persona string) string {
	runes := []rune(persona)
	if len(runes) <= userProfilePromptBudgetRunes {
		return persona
	}
	// 提示本身也占预算：先扣掉它的长度再截正文，否则提示会被切在预算之外，
	// 模型看到的是一段无解释的截断内容。
	notice := "\n\n> 画像已超过注入预算（" + fmt.Sprint(len(runes)) + " 字符），内容已截断，此处仅注入前半部分。" +
		"需要更多背景请 read `memories/USER.md`；若画像已膨胀，优先压缩成耐久事实而非继续追加。"
	keep := userProfilePromptBudgetRunes - len([]rune(notice))
	if keep < 0 {
		keep = 0
	}
	return string(runes[:keep]) + notice
}

// oneLine 把多行正文压成一行，避免单条事实在画像里展开成一大段。
func oneLine(s string) string {
	fields := strings.Fields(s)
	return strings.Join(fields, " ")
}

// ErrNoPersonaWriter 用于调用方判断「没有配置蒸馏模型」。
var ErrNoPersonaWriter = errors.New("persona: writer is not configured")
