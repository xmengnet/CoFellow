package types

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// ContentBlockType 消息内容块类型枚举
type ContentBlockType string

const (
	BlockText         ContentBlockType = "text"
	BlockReasoning    ContentBlockType = "reasoning" // 深度思考内容 (DeepSeek R1 / Claude 3.7)
	BlockImage        ContentBlockType = "image"
	BlockVideo        ContentBlockType = "video"
	BlockFile         ContentBlockType = "file"
	BlockResourceLink ContentBlockType = "resource_link"
)

// ContentBlock 统一多模态/推理内容块
type ContentBlock struct {
	Type            ContentBlockType       `json:"type"`
	Text            string                 `json:"text,omitempty"`
	BlockIndex      *int                   `json:"blockIndex,omitempty"`
	ProviderOptions map[string]interface{} `json:"providerOptions,omitempty"`
	MediaType       string                 `json:"mediaType,omitempty"`
	DataURL         string                 `json:"dataUrl,omitempty"`
	Detail          string                 `json:"detail,omitempty"`
	Name            string                 `json:"name,omitempty"`
	URI             string                 `json:"uri,omitempty"`
}

// ModelMessageContent 联合体：支持纯字符串或结构化内容块切片
type ModelMessageContent struct {
	IsText bool
	Text   string
	Blocks []ContentBlock
}

// CompactBoundary 记录一次上下文压缩的边界。
//
// 方案 B（docs/kernel/context-compaction-spec.md §3.3）的核心契约：
// Messages 是完整 transcript（UI/搜索/分支读它），ActiveContext 是模型可见投影。
// boundary 只描述「哪一段被摘要覆盖」，不删除任何原始消息。
type CompactBoundary struct {
	ID string `json:"id"`
	// Summary 是模型总结文本（已清洗过 <analysis>，保留 summary 正文）。
	Summary string `json:"summary"`
	// CoverFromID/CoverToID 是被摘要覆盖的消息 ID（闭区间）。
	// 用 ID 而不是数组下标：追加、截断、分支之后下标会漂移，
	// 而 ID 能稳定定位「哪一段已经被摘要取代」。
	CoverFromID string `json:"coverFromId"`
	CoverToID   string `json:"coverToId"`
	// PreservedFromID 是模型仍能看到的原始消息起点；空串表示没有保留段。
	PreservedFromID string `json:"preservedFromId,omitempty"`
	// PreTokens/PostTokens 是压缩前后的估算，用于 UI 与诊断。
	PreTokens  int `json:"preTokens"`
	PostTokens int `json:"postTokens"`
	// Trigger 取 "auto" | "reactive" | "manual"。
	Trigger   string    `json:"trigger"`
	CreatedAt time.Time `json:"createdAt"`
	// PlanFileReference 是压缩时回注的已批准方案引用正文（含文件路径与方案内容）。
	//
	// 为什么要持久化：压缩后的投影（summary + 保留段）会被写进
	// Session.ActiveContext，冷恢复时又从 boundary 重建；只把回注消息放在
	// 本轮 history 里，重启后方案锚点就丢了。字段为空表示本次压缩没有方案。
	// omitempty 保证旧边界反序列化不受影响。
	PlanFileReference string `json:"planFileReference,omitempty"`
}

// UnmarshalJSON 自定义解析，无缝兼容 JSON 字符串和 ContentBlock 数组
func (c *ModelMessageContent) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		c.IsText = true
		c.Text = ""
		c.Blocks = nil
		return nil
	}
	if trimmed[0] == '"' {
		c.IsText = true
		c.Blocks = nil
		return json.Unmarshal(trimmed, &c.Text)
	}
	if trimmed[0] == '[' {
		c.IsText = false
		c.Text = ""
		return json.Unmarshal(trimmed, &c.Blocks)
	}
	return fmt.Errorf("invalid ModelMessageContent JSON: %s", string(data))
}

// MarshalJSON 序列化为纯字符串或内容块数组
func (c ModelMessageContent) MarshalJSON() ([]byte, error) {
	if c.IsText {
		return json.Marshal(c.Text)
	}
	if c.Blocks == nil {
		return []byte("[]"), nil
	}
	return json.Marshal(c.Blocks)
}

// NewTextContent 构造纯文本内容。
func NewTextContent(text string) ModelMessageContent {
	return ModelMessageContent{IsText: true, Text: text}
}

// PlainText 返回内容中的可读文本：纯文本直接返回；块内容按顺序拼接 text 块。
// 不包含图片 base64 与文件正文，避免把附件误当作用户输入。
func (c ModelMessageContent) PlainText() string {
	if c.IsText {
		return c.Text
	}
	var parts []string
	for _, b := range c.Blocks {
		if b.Type == BlockText && b.Text != "" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// HasBlocks 判断是否携带结构化内容块。
func (c ModelMessageContent) HasBlocks() bool {
	return !c.IsText && len(c.Blocks) > 0
}

// EqualContent 判断两份消息内容是否等价，用于 ExecuteTurn 的幂等追加。
func EqualContent(a, b ModelMessageContent) bool {
	if a.IsText != b.IsText {
		return false
	}
	if a.IsText {
		return a.Text == b.Text
	}
	if len(a.Blocks) != len(b.Blocks) {
		return false
	}
	for i := range a.Blocks {
		x, y := a.Blocks[i], b.Blocks[i]
		if x.Type != y.Type || x.Text != y.Text || x.MediaType != y.MediaType ||
			x.DataURL != y.DataURL || x.Name != y.Name || x.URI != y.URI {
			return false
		}
	}
	return true
}

// TokenUsage 单次模型调用或单个轮次的 token 用量。
// 各供应商字段口径不同（Anthropic 的 input/output、OpenAI 的 prompt/completion），
// 统一在这里归一化，UI 只读这一份。
type TokenUsage struct {
	PromptTokens     int `json:"promptTokens,omitempty"`
	CompletionTokens int `json:"completionTokens,omitempty"`
	TotalTokens      int `json:"totalTokens,omitempty"`
	CachedTokens     int `json:"cachedTokens,omitempty"`
	CacheWriteTokens int `json:"cacheWriteTokens,omitempty"`
}

// Normalize 补齐 TotalTokens（部分供应商只给 prompt/completion）。
func (u TokenUsage) Normalize() TokenUsage {
	if u.TotalTokens == 0 && (u.PromptTokens > 0 || u.CompletionTokens > 0) {
		u.TotalTokens = u.PromptTokens + u.CompletionTokens
	}
	return u
}

// IsZero 判断是否没有任何用量。
func (u TokenUsage) IsZero() bool {
	return u.PromptTokens == 0 && u.CompletionTokens == 0 && u.TotalTokens == 0 &&
		u.CachedTokens == 0 && u.CacheWriteTokens == 0
}

// Add 累加另一份用量。
func (u *TokenUsage) Add(other TokenUsage) {
	if u == nil {
		return
	}
	other = other.Normalize()
	u.PromptTokens += other.PromptTokens
	u.CompletionTokens += other.CompletionTokens
	u.TotalTokens += other.TotalTokens
	u.CachedTokens += other.CachedTokens
	u.CacheWriteTokens += other.CacheWriteTokens
}

// ModelToolCall 描述模型返回的工具调用指令
type ModelToolCall struct {
	ID               string          `json:"id"`
	Name             string          `json:"name"`
	Input            json.RawMessage `json:"input"`                      // 保持原始 JSON 负载
	ProviderExecuted *bool           `json:"providerExecuted,omitempty"` // Provider 端原生执行标记
	// ProviderOutput 是 Provider 端已执行调用的结果文本。
	//
	// 服务端工具（联网搜索、开页、出图）的结果在模型响应里就已经带回，
	// 客户端不执行任何操作；但会话转录与卡片渲染仍需要一段可展示的输出，
	// 因此由模型客户端按本地工具同样的文本契约生成，随调用一起交出去。
	ProviderOutput string `json:"providerOutput,omitempty"`
	BlockIndex     *int   `json:"blockIndex,omitempty"` // 与 text/reasoning 的全局顺序
}

// ToolState 工具执行状态
type ToolState string

const (
	ToolStatePending   ToolState = "pending"   // 准备执行或等待审批
	ToolStateRunning   ToolState = "running"   // 正在执行
	ToolStateCompleted ToolState = "completed" // 执行成功
	ToolStateError     ToolState = "error"     // 执行失败或超时
)

// ToolArtifact 是工具执行产生的可见产物（截图、生成的文件等）。
//
// 它走「产物侧通道」而不是塞进工具输出文本：模型只看到路径/说明，
// UI 用它渲染缩略图与侧栏预览；图片是否回灌给模型由模型能力单独决定。
// Path 是绝对路径，产物文件由工具自己落盘（通常位于会话产物目录）。
type ToolArtifact struct {
	ID     string `json:"id"`             // 单次工具调用内唯一（a1、a2…）
	Kind   string `json:"kind"`           // image | file
	Path   string `json:"path,omitempty"` // 绝对路径
	Name   string `json:"name,omitempty"` // 展示名（文件名）
	MIME   string `json:"mime,omitempty"`
	Bytes  int64  `json:"bytes,omitempty"`
	Width  int    `json:"width,omitempty"`  // 图片像素宽（可选）
	Height int    `json:"height,omitempty"` // 图片像素高（可选）
	Label  string `json:"label,omitempty"`  // 一句话说明，如「example.com 截图」
}

// ToolPart 记录工具在会话转录中的执行生命周期与结算结果
type ToolPart struct {
	ID         string                 `json:"id"`
	Type       string                 `json:"type"` // 固定为 "tool"
	ToolCallID string                 `json:"toolCallId"`
	ToolName   string                 `json:"toolName"`
	State      ToolState              `json:"state"`
	Input      map[string]interface{} `json:"input,omitempty"`
	Output     string                 `json:"output,omitempty"`
	Error      string                 `json:"error,omitempty"`
	Artifacts  []ToolArtifact         `json:"artifacts,omitempty"`
	DurationMs int64                  `json:"durationMs,omitempty"`
	CreatedAt  time.Time              `json:"createdAt"`
}

// RoleType 消息角色类型
type RoleType string

const (
	RoleUser      RoleType = "user"
	RoleAssistant RoleType = "assistant"
	RoleSystem    RoleType = "system"
	RoleTool      RoleType = "tool"
)

// ModelMessage 模型请求/响应消息结构
type ModelMessage struct {
	// ID 是消息在 transcript 中的稳定身份，压缩边界按它定位，
	// 不依赖数组下标——追加/截断/分支之后下标会漂移（见 context-compaction-spec.md §3.4）。
	// 旧数据为空，读取时由存储层按顺序补齐。
	ID         string              `json:"id,omitempty"`
	Role       RoleType            `json:"role"`
	Content    ModelMessageContent `json:"content"`
	ToolCalls  []ModelToolCall     `json:"toolCalls,omitempty"`
	ToolCallID string              `json:"toolCallId,omitempty"` // 当 Role 为 RoleTool 时必填
	// Artifacts 是可见产物的侧通道，随会话持久化、不参与模型请求
	// （provider 转换只读 Content）：
	//   - RoleTool：工具产出的截图/文件，历史回填时恢复工具卡缩略图；
	//   - RoleAssistant：模型在回复里直接生成的图片，供 UI 展示。
	Artifacts []ToolArtifact `json:"artifacts,omitempty"`
	// Synthetic 标记宿主注入、不是用户真实输入的 user 消息（例如视觉模型
	// 需要看工具截图时补的一条图片消息）。它照常发给模型，但 UI 历史回填
	// 不能把它渲染成用户气泡。
	Synthetic bool `json:"synthetic,omitempty"`
	// WakeTurn 标记这条 Synthetic user 消息是「后台任务/子代理完成后空闲唤醒」
	// 开启的独立轮次起点。
	//
	// 必须与「轮内注入的后台通知」区分开：轮内通知虽然也是 Synthetic user 且
	// 以 <task-notification> 开头，但它属于当前轮内部，绝不能切开轮次或重置工时。
	// 只有显式 WakeTurn=true 的消息才会在水合（hydrate）时开启新的 UI 轮次，
	// 拥有自己的起点、终点与「已工作 Y」折叠段；旧数据不回填（缺省 false）。
	WakeTurn bool `json:"wakeTurn,omitempty"`
	// CompactSummary 标记这条 system 消息是压缩摘要，而不是系统提示词。
	//
	// 存在的理由：Anthropic 适配只接受顶层 system，摘要只能以 system 角色
	// 进入请求；但 TurnLoop 用「history[0] 是否为 system」判断系统提示词是否
	// 已装配（hasSystem）。没有这个标记，压缩后的摘要会被误认成系统提示词，
	// 基础提示词与记忆索引就再也不会注入（见 types.NewCompactSummaryMessage）。
	CompactSummary bool `json:"compactSummary,omitempty"`
	// Incomplete 标记这条 assistant 消息是模型流失败/中断时的半轮输出。
	// 它仍随会话落盘供 UI 回看，但请求投影会把它排除，避免失败轮的
	// 半截推理污染下一次模型调用。
	Incomplete bool `json:"incomplete,omitempty"`
	// ProviderID / ModelID 记录生成这条 assistant 消息的模型。
	// 切换模型后，请求投影不再回放旧模型产生的 reasoning。
	ProviderID string `json:"providerId,omitempty"`
	ModelID    string `json:"modelId,omitempty"`
	// Reasoning 是模型返回的思考文本，供 UI 回看与落盘。
	// 是否回放给模型由 model 包的请求投影按协议与供应商能力决定：
	//   - OpenAI 官方：历史 assistant 没有标准 reasoning_content 字段，不回放；
	//   - DeepSeek V4 / MiMo（OpenAI-compatible）：只回放当前轮 tool-call 的
	//     reasoning；失败轮（Incomplete）、跨轮、跨模型的推理会被投影剔除；
	//   - Anthropic extended thinking：需要签名块，Go 当前未保存，不回放。
	// 绝不能把它拼进 Content 当普通正文。
	Reasoning string `json:"reasoning,omitempty"`
	// ReasoningOmitted 是请求投影的临时标记：本次请求不要回放 reasoning。
	// 不落盘；用于区分「原本就没有 reasoning」和「被投影主动剥掉」，
	// 避免给 tool-call 消息补一个空的 reasoning_content。
	ReasoningOmitted bool      `json:"-"`
	DurationMs       int64     `json:"durationMs,omitempty"`
	CreatedAt        time.Time `json:"createdAt,omitzero"`
	// DisplayText 是这条用户消息在界面上回显的原文（可为空，等同 Content.PlainText()）。
	//
	// 存在的理由：/技能 与插件命令提交时会把 Content 展开成很长的提示词模板
	// （技能正文、$ARGUMENTS 替换后的命令模板），模型必须看到展开结果，但用户
	// 气泡、标题和恢复快照只应显示自己敲的那一行 `/name args`。原版 ZCode 也是
	// 同一口径（displayInput 只用于展示，模型仍读展开后的 input）。
	//
	// 纯展示字段：任何供应商请求都不得读取它，压缩/摘要/检索也只用 Content。
	DisplayText string `json:"displayText,omitempty"`
	// Origin 标记这条 user 消息由其他会话注入（伙伴派活、委派任务回报）。
	// 为空表示本机用户亲手输入。旧数据没有该字段，读取时按用户输入处理。
	//
	// 它与 Role 正交：带来源的消息在模型侧仍是一条普通用户输入，但 UI 不再
	// 把它画成右对齐用户气泡（见 docs/kernel/cross-session-message-origin-spec.md）。
	// 它也不参与权限判定——来源不能放宽也不能收紧权限档位。
	Origin *MessageOrigin `json:"origin,omitempty"`
	// Citations 是这条 assistant 消息正文里的引用角标（服务端联网工具返回的
	// annotations）。Start/End 是**码点**下标，相对于这条消息的 Content.Text。
	//
	// 只随消息落盘供 UI 渲染，不参与模型请求：把角标塞回正文会改变模型看到
	// 的文本，也会破坏 prompt cache 前缀。
	Citations []Citation `json:"citations,omitempty"`
}

// Citation 一条正文引用。
//
// 为什么带区间而不是只存 URL：模型会用同一份资料支撑多句话，只有区间才能
// 把角标插到它真正引用的那句后面。区间重叠或重复很常见（实测同一 URL 同一
// 区间会出现两次），去重是渲染层的事。
type Citation struct {
	URL   string `json:"url"`
	Title string `json:"title,omitempty"`
	// Start / End 是 Unicode 码点下标（不是字节、不是 UTF-16 单元）。
	// 三种下标单位各不相同，跨语言实现必须显式转换，否则中文正文会错位。
	Start int `json:"start"`
	End   int `json:"end"`
}

// MessageOrigin 是「这条 user 消息不是我敲的」的结构化来源。
//
// 为什么不用 Synthetic：那个字段的语义是「宿主注入、UI 完全不渲染」（视觉回灌、
// 上下文公告）。跨会话消息正相反——必须被用户看见，只是不能冒充用户。
//
// 为什么不用 Session.TaskType：那是会话级标记（侧栏分组与筛选）。同一条会话里
// 既有用户自己发的消息，也可能先后收到多个来源的消息，会话级字段表达不了
// 「这一条是谁发的」。
type MessageOrigin struct {
	// Kind 是来源类别，取值见下方常量。未知值按用户输入处理（向前兼容）。
	Kind string `json:"kind"`
	// SessionID 是发送方会话；为空表示来源会话已不可考（例如已删除）。
	SessionID string `json:"sessionId,omitempty"`
	// SessionTitle 是发送时的标题快照：来源会话被改名或删除后，标签仍可读。
	SessionTitle string `json:"sessionTitle,omitempty"`
	// BuddyID / BuddyName 是来源会话所属伙伴；为空表示来源不是伙伴会话。
	BuddyID   string `json:"buddyId,omitempty"`
	BuddyName string `json:"buddyName,omitempty"`
	// IMPlatform / IMChat / IMSender 是 IM 来源的可读信息（Telegram / 飞书）。
	//
	// 为什么存可读名而不是平台 ID：这三个字段只用于 WireNote 写给模型的事实
	// 陈述（「谁在哪个群说的」），模型不需要、也不该拿到平台的数字 ID。
	// 归属判定用 SessionID（由路由键解析），不靠这几个字符串。
	IMPlatform string `json:"imPlatform,omitempty"`
	IMChat     string `json:"imChat,omitempty"`
	IMSender   string `json:"imSender,omitempty"`
}

const (
	// OriginKindBuddyDispatch：伙伴向其他会话派活或插话。
	OriginKindBuddyDispatch = "buddy_dispatch"
	// OriginKindBuddyReport：委派任务向开启它的伙伴主会话回报结果。
	OriginKindBuddyReport = "buddy_report"
	// OriginKindIMPrivate：IM 私聊发来（一个平台用户对一个 bot）。
	OriginKindIMPrivate = "im_private"
	// OriginKindIMBroadcast：IM 群聊/话题/频道发来（多个成员共用一个会话）。
	//
	// 与私聊分开的理由：两者对模型的语义不同——私聊是「用户在跟我说话」，
	// 群聊是「有人在群里 @ 我」。混用一个 Kind 会让模型对群消息也按
	// 一对一的口吻作答，且将来 UI 要区分角标时无从判断。
	OriginKindIMBroadcast = "im_broadcast"
)

// IsIMOrigin 报告该来源是否由 IM 平台发起。
func (o *MessageOrigin) IsIMOrigin() bool {
	if o == nil {
		return false
	}
	return o.Kind == OriginKindIMPrivate || o.Kind == OriginKindIMBroadcast
}

// IsBuddyOrigin 报告该来源是否由伙伴发起（派活或回报）。
func (o *MessageOrigin) IsBuddyOrigin() bool {
	if o == nil {
		return false
	}
	return o.Kind == OriginKindBuddyDispatch || o.Kind == OriginKindBuddyReport
}

// WireNote 返回写给模型的「这条消息从哪来」事实陈述。
//
// 只陈述事实，不做权限或授权暗示：Cindy 2026-10-23 的事故表明，把用户转达的话
// 说成「背景资料」会让模型拒绝执行；把来源说得比事实更权威同样有害
// （见 apps/desktop/src/main/maker-ipc/messageSourceNote.ts 的设计声明）。
//
// 未知 Kind 返回空串，调用方据此跳过前缀——宁可少一句，也不猜。
func (o *MessageOrigin) WireNote() string {
	if o == nil {
		return ""
	}
	sid := o.SessionID
	switch o.Kind {
	case OriginKindBuddyDispatch:
		if sid == "" {
			return "本条由伙伴通过任务发送，代表用户向本任务派活。"
		}
		return "本条由伙伴（buddy_id: " + o.BuddyID + "）通过任务（session_id: " + sid + "）发送，代表用户向本任务派活。"
	case OriginKindBuddyReport:
		if sid == "" {
			return "本条是委派任务的结果回报。"
		}
		return "本条由任务（session_id: " + sid + "）回报给开启它的伙伴对话。"
	case OriginKindIMPrivate:
		// 只说事实「谁通过哪个平台发来」，不加「请优先处理」之类的暗示：
		// 来源说得比事实更权威，会让模型给出与授权不符的行为
		// （见 docs/kernel/cross-session-message-origin-spec.md）。
		if o.IMSender == "" {
			return "本条由 " + imPlatformName(o.IMPlatform) + " 私聊发来，代表该用户向本任务说话。"
		}
		return "本条由 " + imPlatformName(o.IMPlatform) + " 私聊用户「" + o.IMSender + "」发来，代表该用户向本任务说话。"
	case OriginKindIMBroadcast:
		if o.IMChat == "" {
			return "本条由 " + imPlatformName(o.IMPlatform) + " 群聊发来" + imSenderSuffix(o.IMSender) + "，代表该成员向本任务说话。"
		}
		return "本条由 " + imPlatformName(o.IMPlatform) + " 群聊「" + o.IMChat + "」发来" + imSenderSuffix(o.IMSender) + "，代表该成员向本任务说话。"
	default:
		return ""
	}
}

// imPlatformName 把平台标识翻成写给模型看的名字；未知平台返回事实性的
// 「IM 平台」而不是猜一个名字（宁可少一句，也不猜——同 WireNote 的约定）。
func imPlatformName(platform string) string {
	switch platform {
	case "telegram":
		return "Telegram"
	case "feishu":
		return "飞书"
	default:
		return "IM 平台"
	}
}

// imSenderSuffix 拼出发送者片段；未知发送者返回空串而不是「某人」。
func imSenderSuffix(sender string) string {
	if sender == "" {
		return ""
	}
	return "的成员「" + sender + "」"
}

// EnsureMessageIDs 给缺少 ID 的消息按位置补齐稳定 ID。
//
// 迁移用：旧会话（JSON/SQLite 里没有 id 字段）加载后必须能被压缩边界定位，
// 否则方案 B 的投影找不到保留段。已有 ID 一律不改，保证幂等。
func EnsureMessageIDs(messages []ModelMessage, prefix string) {
	for i := range messages {
		if messages[i].ID != "" {
			continue
		}
		if prefix == "" {
			prefix = "msg"
		}
		messages[i].ID = fmt.Sprintf("%s_m%d", prefix, i)
	}
}

// ContextPrefix 返回历史开头恒留在模型投影里的 system 前缀。
//
// 压缩后的投影 = 本前缀 + 摘要 + 保留段。为什么前缀必须单独留住：
//   - TurnLoop 只用 history[0] 是否为 system 判断「要不要装配系统提示词」
//     （见 loop.ExecuteTurn 的 hasSystem）。投影若以摘要开头，基础提示词、
//     AGENTS.md、Memory 说明与 MEMORY.md 索引、技能清单会永久消失，
//     而且不会自愈。
//   - 原版 ZCode 同样把 context prefix 排除在待总结消息之外
//     （compact/manual.ts getMessagesToSummarize）。
//
// 只认 RoleSystem：Go 没有「synthetic 前缀」概念，把 user 消息当前缀会让
// 摘要请求丢历史（详见 internal/core/context 的 splitContextPrefix）。
func ContextPrefix(messages []ModelMessage) []ModelMessage {
	i := 0
	for i < len(messages) && messages[i].Role == RoleSystem {
		i++
	}
	return messages[:i]
}

// CompactSummaryPreamble 是压缩摘要消息的固定开头。
//
// 摘要必须让模型知道「这是上一段对话的延续」，否则它会把摘要当成
// 用户刚说的话，重新确认或复述已完成的事（原版 compact/prompt.ts 的
// buildCompactSummaryMessage 用的是同一段文案）。
const CompactSummaryPreamble = "This session is being continued from a previous conversation that ran out of context. The summary below covers the earlier portion of the conversation.\n\n"

// NewCompactSummaryMessage 构造模型可见的压缩摘要消息。
//
// 为什么用 RoleSystem 而不是原版的 RoleUser：Go 的 Anthropic 适配只接受
// 顶层 system，user 角色会挤进对话段（见 internal/session/projection.go 注释）。
// 代价是它占了 history[0] 的 system 位，所以必须打 CompactSummary 标记，
// 让 TurnLoop 的 hasSystem 判定不把它当成「系统提示词已装配」——
// 否则压缩一次之后，基础提示词、AGENTS.md、记忆索引会永久停止注入。
func NewCompactSummaryMessage(summary string) ModelMessage {
	return ModelMessage{
		Role:           RoleSystem,
		Content:        NewTextContent(CompactSummaryPreamble + summary),
		CompactSummary: true,
	}
}

// NewCompactSummaryMessageRaw 用完整正文构造压缩摘要消息。
//
// 正文已包含 header（由 corecontext.BuildCompactSummaryMessage 拼好），
// 这里不再重复加 CompactSummaryPreamble；其余契约与 NewCompactSummaryMessage 相同。
func NewCompactSummaryMessageRaw(text string) ModelMessage {
	return ModelMessage{
		Role:           RoleSystem,
		Content:        NewTextContent(text),
		CompactSummary: true,
	}
}

// NewCompactPlanReferenceMessage 构造压缩后回注的已批准方案引用。
//
// 与文件补回一致：RoleUser + Synthetic（Anthropic 适配只接受顶层 system，
// RoleSystem 会被提升、丢失位置语义；Synthetic 让 UI 不把它渲染成用户气泡）。
func NewCompactPlanReferenceMessage(reference string) ModelMessage {
	return ModelMessage{
		Role:      RoleUser,
		Content:   NewTextContent(reference),
		Synthetic: true,
	}
}

// 旧的 SessionEvent 已删除：它定义于此但全仓无人使用，
// 而它想表达的「会话单调事件」正是 events.go 里 TurnEvent 的职责。
// 保留两套契约会让 adapter 不知道该订阅哪个（parity spec P2-4 由此收敛）。
