// Package model 是聊天消息的**纯数据模型**：片段、工具卡、子代理进度、文件变更。
//
// 没有渲染代码，也不依赖 internal/ui——原生客户端（mygo 绘制）与桌面外壳
// 共用同一份，保证两边对「一条消息由哪些片段、按什么顺序组成」的理解一致。
//
// # 为什么要独立成包
//
// 这些类型原先住在 internal/ui（44k 行的桌面外壳）里，但那 100 个文件里
// 真正只做数据推导的很少：片段家族（本文件搬来的部分）一个 ChatApp 方法都没有。
// 把它们埋在 GUI 包里，等于宣布「只有桌面能正确解释一条消息」，
// 而手机端要自己再写一遍顺序推导——那必然会漂移。
//
// # 什么留在了 internal/ui
//
// 外壳状态（ChatMessageItem 的展开态、编辑态、错误卡文案）和附件快照
// （Attachment 带解码位图缓存）留在 internal/ui：它们描述的是「这一帧怎么画」，
// 不是「消息是什么」。原生客户端有自己的对应状态。
package model

import (
	"strings"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

// 本文件是「助手消息有序 parts」的唯一真相来源。
//
// 改造前（docs/ui/message-stream-rendering-spec.md §1.2）：一条 assistant 消息只有
// Text / Reasoning / Tools 三个**无序桶**，渲染顺序写死为
// 「推理卡 → 所有工具卡 → 全部正文」。而模型真实输出是
// 思考 → 工具 → 文本 → 工具 → 文本 交错进行的，落进三个桶后先后关系永久丢失。
//
// 改造后：Parts 按事件到达顺序记录，是顺序的唯一表达；
// Text / Reasoning / Tools 降级为派生缓存，只在 RebuildDerived 里写。

// PartKind 是消息片段的类型。
type PartKind string

const (
	// PartMemoryRecall 是本轮召回的记忆摘要行（仅命中记忆时存在，默认收起）。
	PartMemoryRecall PartKind = "memory_recall"
	// PartReasoning 是一段思考（模型 reasoning_content / thinking）。
	PartReasoning PartKind = "reasoning"
	// PartText 是一段正文（中途旁白或最终答复）。
	PartText PartKind = "text"
	// PartTool 是一次工具调用（含它的执行结果）。
	PartTool PartKind = "tool"
)

// MemoryRecallItem 记录本轮召回的记忆片段及展开态（默认收起）。
type MemoryRecallItem struct {
	Open  bool
	Items []types.RecalledMemoryItem
}

// ReasoningItem 记录一段思考的展示状态与流式生命周期。
//
// 把展开状态与流式完成状态下沉到片段自身，避免同轮多段思考共享
// 单条消息的 ReasoningOpen 导致全部联动展开/关闭。
type ReasoningItem struct {
	Open      bool          // 用户是否手动展开本段思考
	Streaming bool          // 本段思考是否仍在流式接收中
	StartedAt time.Time     // 开始时间
	Duration  time.Duration // 耗时（完成时结算）
}

// MessagePart 是助手消息里的一个有序片段。
// Text 只在 reasoning / text 时有意义；Tool 只在 tool 时非 nil；Reasoning 只在 reasoning 时非 nil。
type MessagePart struct {
	Kind PartKind
	Text string
	// Citations 是这段正文的引用角标（服务端联网工具返回的 annotations）。
	// 区间相对本段 Text；渲染期由 ApplyCitations 插成 Markdown 链接。
	Citations    []types.Citation
	Tool         *ToolDisplayItem
	Reasoning    *ReasoningItem
	MemoryRecall *MemoryRecallItem
}

// ToolDisplayItem 用于展示工具调用卡片。
type ToolDisplayItem struct {
	ToolCallID string
	ToolName   string
	Input      string // 原始 JSON 输入或调用参数
	State      types.ToolState
	Output     string
	// Artifacts 是工具产出的截图/文件，来自 tool.end 事件或历史消息。
	// 卡片据此渲染缩略图行；不参与模型请求。
	Artifacts []types.ToolArtifact
	Expanded  bool // 是否展开详细输出
	// CommandOpen 是终端卡片内「命令回显区」的独立展开态。
	//
	// 与 Expanded 分开：heredoc 式的长命令（cat > f <<'EOF' 后跟整段脚本）
	// 会把命令回显撑满整屏，而用户往往只想看命令头几行。对齐原版 ZCode
	// ExecuteCommand：折叠时 3 行、展开后最多 10 行并在区内滚动。
	// 与 Expanded 一样只是展示态，不持久化、不进模型请求。
	CommandOpen bool
	// Subagent 是 Agent 工具卡专用的运行时进度（状态/步数/最近工具/活动片段）。
	// 它是派生状态，由子代理事件写入，不进入会话历史；
	// 历史回填时为空，卡片按工具自身 State 展示。
	Subagent *SubagentProgress
}

// SubagentProgress 是子代理执行过程的可见进度。
type SubagentProgress struct {
	AgentID     string
	Type        string
	Description string
	Status      string
	Step        int
	MaxSteps    int
	RecentTool  string
	// Activity 是子代理流式正文的尾部片段，只在展开态显示。
	Activity []string
	// Summary 是子代理结束后的结果摘要（最终报告首行 / 失败原因），
	// 结束后卡片第二行显示，让「完成/失败」有可见的落地说明。
	// 实时由 EventFinished 写入，冷加载由子智能体目录（ListSubagents）回填。
	Summary string
}

// TurnFileChange 是一轮对话里单个文件的最终变更摘要。
//
// 从本轮 assistant ToolCalls + ToolResult 派生，不持久化；切回历史时按轮重建。
type TurnFileChange struct {
	Path      string
	FileName  string
	Operation string // created / edited / deleted
	Added     int
	Removed   int
	Diff      string
	// ToolCallIDs 是本轮对该文件成功写入的工具调用 ID（按发生顺序）。
	// 撤销按调用 ID 找到写前镜像，因此它必须来自 transcript 而不是展示层假设。
	ToolCallIDs []string
}

// Parts 是「消息的有序片段」这一契约的操作集合。
//
// 定义成接口而不是对具体类型的函数，是为了让外壳状态（internal/ui 的
// ChatMessageItem）与原生客户端的行模型都能直接实现它——它们各自持有
// 自己的展开态与错误文案，但片段顺序的推导规则必须只有这一份。
type Parts interface {
	// PartsList 返回当前片段序列。
	PartsList() []MessagePart
	// SetPartsList 写回片段序列。
	SetPartsList([]MessagePart)
	// SetDerived 接收从片段投影出的正文、思考与工具列表。
	SetDerived(text, reasoning string, tools []*ToolDisplayItem)
}

// RebuildDerived 把片段投影回正文 / 思考 / 工具三个派生缓存。
//
// 这是唯一允许写这三个字段的地方（不变式见 spec §4）：
// 其它任何地方只能改片段，再调用本函数。
func RebuildDerived(m Parts) {
	if m == nil {
		return
	}
	parts := m.PartsList()
	var textParts []string
	var reasoning strings.Builder
	tools := make([]*ToolDisplayItem, 0, len(parts))
	for _, p := range parts {
		switch p.Kind {
		case PartReasoning:
			reasoning.WriteString(p.Text)
		case PartText:
			if strings.TrimSpace(p.Text) != "" {
				textParts = append(textParts, p.Text)
			}
		case PartTool:
			if p.Tool != nil {
				tools = append(tools, p.Tool)
			}
		}
	}
	m.SetDerived(strings.Join(textParts, "\n\n"), reasoning.String(), tools)
}

// FinishStreamingReasoning 把所有仍标记为 Streaming 的思考片段置为完成，并记录耗时。
//
// 原因：模型一旦开始吐正文、执行工具或开启新一段思考，前序思考必定已经结束，
// 不能因为整轮交互未结束而让前序思考一直显示「正在思考」与扫光动画。
func FinishStreamingReasoning(m Parts) {
	if m == nil {
		return
	}
	now := time.Now()
	parts := m.PartsList()
	changed := false
	for i := range parts {
		r := parts[i].Reasoning
		if parts[i].Kind == PartReasoning && r != nil && r.Streaming {
			r.Streaming = false
			if !r.StartedAt.IsZero() && r.Duration == 0 {
				r.Duration = now.Sub(r.StartedAt)
			}
			changed = true
		}
	}
	if changed {
		m.SetPartsList(parts)
	}
}

// AppendMemoryRecall 记录本轮召回的记忆列表，不写入正文/思考/工具。
func AppendMemoryRecall(m Parts, items []types.RecalledMemoryItem) {
	if m == nil || len(items) == 0 {
		return
	}
	copied := append([]types.RecalledMemoryItem(nil), items...)
	parts := append(m.PartsList(), MessagePart{
		Kind:         PartMemoryRecall,
		MemoryRecall: &MemoryRecallItem{Open: false, Items: copied},
	})
	m.SetPartsList(parts)
}

// AppendReasoning 把增量并进末尾的 reasoning 片段；末尾不是同类则新建。
//
// 「末尾同类才追加」正是把 思考→文本→工具 的切换点固化成片段边界的规则。
func AppendReasoning(m Parts, chunk string) {
	if m == nil || chunk == "" {
		return
	}
	parts := m.PartsList()
	if n := len(parts); n > 0 && parts[n-1].Kind == PartReasoning {
		parts[n-1].Text += chunk
		if parts[n-1].Reasoning == nil {
			parts[n-1].Reasoning = &ReasoningItem{Streaming: true, StartedAt: time.Now()}
		} else {
			parts[n-1].Reasoning.Streaming = true
		}
		m.SetPartsList(parts)
		return
	}
	// 新开一段思考前，先将此前可能存在的思考片段标记为非流式状态。
	FinishStreamingReasoning(m)
	parts = m.PartsList()
	parts = append(parts, MessagePart{
		Kind:      PartReasoning,
		Text:      chunk,
		Reasoning: &ReasoningItem{Streaming: true, StartedAt: time.Now()},
	})
	m.SetPartsList(parts)
}

// AppendText 把增量并进末尾的 text 片段；末尾不是同类则新建。
//
// 工具执行之后的旁白因此独立成段，不会再被拼回开头那一段。
func AppendText(m Parts, chunk string) {
	if m == nil || chunk == "" {
		return
	}
	// 开始输出正文，前序所有思考片段必定已经结束流式阶段。
	FinishStreamingReasoning(m)
	parts := m.PartsList()
	if n := len(parts); n > 0 && parts[n-1].Kind == PartText {
		parts[n-1].Text += chunk
		m.SetPartsList(parts)
		return
	}
	m.SetPartsList(append(parts, MessagePart{Kind: PartText, Text: chunk}))
}

// DiscardTail 丢弃本步尚未提交的流式尾巴：从末尾按字符数倒着摘掉
// `textChars` 个正文字符与 `reasoningChars` 个思考字符。
//
// 为什么按字符数而不是「清空最后一段」：同一步里正文可能被工具调用切成多段，
// 断流时半截输出也可能横跨两段。字符数是内核在断流那一刻统计的权威值
// （见 types.StreamDiscardedPayload），按它倒摘才能与内核视角严格一致。
// 工具卡不在丢弃范围内：工具调用只有在整段响应解析完成后才结算，
// 断流时的半截工具调用根本没有提交，也就没有卡片可撕。
func DiscardTail(m Parts, textChars, reasoningChars int) {
	if m == nil || (textChars <= 0 && reasoningChars <= 0) {
		return
	}
	parts := m.PartsList()
	for i := len(parts) - 1; i >= 0 && (textChars > 0 || reasoningChars > 0); i-- {
		switch parts[i].Kind {
		case PartText:
			if textChars <= 0 {
				continue
			}
			// 先算「这段实际能被摘掉多少」，再减：截断后的长度不等于摘掉的量。
			// 内核的字符数是权威值，摘不满就继续往前一段摘。
			trimmed := trimTailChars(parts[i].Text, textChars)
			textChars -= len([]rune(parts[i].Text)) - len([]rune(trimmed))
			parts[i].Text = trimmed
		case PartReasoning:
			if reasoningChars <= 0 {
				continue
			}
			trimmed := trimTailChars(parts[i].Text, reasoningChars)
			reasoningChars -= len([]rune(parts[i].Text)) - len([]rune(trimmed))
			parts[i].Text = trimmed
			if parts[i].Reasoning != nil && parts[i].Text == "" {
				parts[i].Reasoning = nil
			}
		}
	}
	// 清掉被摘空的片段：留下空 text part 会让 RebuildDerived 之外的地方
	// 以为「这里还有一段」，后续 AppendText 也会误判为「末尾仍是正文」。
	kept := parts[:0]
	for _, p := range parts {
		if (p.Kind == PartText || p.Kind == PartReasoning) && p.Text == "" {
			continue
		}
		kept = append(kept, p)
	}
	m.SetPartsList(kept)
	RebuildDerived(m)
}

// trimTailChars 从字符串末尾摘掉最多 n 个字符（按 rune 计数，避免切坏多字节字符）。
func trimTailChars(s string, n int) string {
	if n <= 0 {
		return s
	}
	runes := []rune(s)
	if n >= len(runes) {
		return ""
	}
	return string(runes[:len(runes)-n])
}

// UpsertToolStart 建立或复用一张 Running 态工具卡。
func UpsertToolStart(m Parts, callID, name, input string) {
	if m == nil || callID == "" {
		return
	}
	// 开始执行工具，前序所有思考片段必定已经结束流式阶段。
	FinishStreamingReasoning(m)
	parts := m.PartsList()
	if i := FindTool(parts, callID); i >= 0 {
		parts[i].Tool.ToolName = name
		if input != "" {
			parts[i].Tool.Input = input
		}
		parts[i].Tool.State = types.ToolStateRunning
		m.SetPartsList(parts)
		return
	}
	parts = append(parts, MessagePart{Kind: PartTool, Tool: &ToolDisplayItem{
		ToolCallID: callID,
		ToolName:   name,
		Input:      input,
		State:      types.ToolStateRunning,
	}})
	m.SetPartsList(parts)
}

// UpsertToolEnd 原地结算工具卡状态与输出；start 没送到时补建一张（中断兜底）。
func UpsertToolEnd(m Parts, callID, name, output string, failed bool) {
	if m == nil || callID == "" {
		return
	}
	state := types.ToolStateCompleted
	if failed {
		state = types.ToolStateError
	}
	parts := m.PartsList()
	i := FindTool(parts, callID)
	if i < 0 {
		// 极少数情况下 start 事件没送到（例如轮次刚开始就被取消），
		// 这里补建一张卡，保证结果不丢。
		parts = append(parts, MessagePart{Kind: PartTool, Tool: &ToolDisplayItem{ToolCallID: callID}})
		i = len(parts) - 1
	}
	if name != "" {
		parts[i].Tool.ToolName = name
	}
	parts[i].Tool.Output = output
	parts[i].Tool.State = state
	m.SetPartsList(parts)
}

// SetToolArtifacts 给指定工具卡补充产物元数据（截图/文件）。
// 独立于 UpsertToolEnd：历史回填与运行态结算都会调用，缺失时静默忽略。
func SetToolArtifacts(m Parts, callID string, artifacts []types.ToolArtifact) {
	if m == nil || callID == "" || len(artifacts) == 0 {
		return
	}
	parts := m.PartsList()
	if i := FindTool(parts, callID); i >= 0 {
		parts[i].Tool.Artifacts = append([]types.ToolArtifact(nil), artifacts...)
		m.SetPartsList(parts)
	}
}

// FindTool 返回 callID 对应 tool 片段的下标；没有时返回 -1。
func FindTool(parts []MessagePart, callID string) int {
	for i := range parts {
		if parts[i].Kind != PartTool || parts[i].Tool == nil {
			continue
		}
		if parts[i].Tool.ToolCallID == callID {
			return i
		}
	}
	return -1
}

// LastTextPartIndex 返回最后一个 text 片段的下标；没有时返回 -1。
// 折叠边界由它决定（spec §3.3）：之前进折叠区，它本身常驻，之后跟随。
func LastTextPartIndex(parts []MessagePart) int {
	for i := len(parts) - 1; i >= 0; i-- {
		if parts[i].Kind == PartText {
			return i
		}
	}
	return -1
}
