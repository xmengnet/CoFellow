// 核心数据模型契约 (完全对齐 web-api-spec-and-progress.md)

export interface SessionMeta {
  id: string;
  title: string;
  workspacePath?: string;
  projectId?: string;
  groupId?: string;
  pinned?: boolean;
  unread?: boolean;
  archived?: boolean;
  messageCount: number;
  /** 会话创建时间：运行层用它做稳定排序，避免工具调用刷新 updatedAt 后换位。 */
  createdAt?: string;
  updatedAt: string;
  /** 服务端拼上的实时活动：此刻有轮次在跑。 */
  running?: boolean;
  /** 服务端拼上的实时活动：在等用户审批/回答。 */
  awaitingInteraction?: boolean;
  providerId?: string;
  modelId?: string;
  reasoningLevel?: string;
  permissionMode?: string;
}

export interface ProjectExecution {
  providerId?: string;
  modelId?: string;
  reasoningLevel?: string;
  permissionMode?: string;
  planEnabled?: boolean;
}

export interface ProjectItem {
  id: string;
  name: string;
  path: string;
  pinned?: boolean;
  createdAt?: string;
  updatedAt?: string;
  execution?: ProjectExecution;
}

// 伙伴（主助手）：与 /api/buddies 契约一致。主会话是普通 session，
// canonicalSessionId 只是权威关联（buddy_session_links）的镜像。
export interface BuddyProfile {
  id: string;
  displayName: string;
  description: string;
  avatar: string;
  status: 'active' | 'paused' | 'archived';
  canonicalSessionId?: string;
  createdAt?: string;
  updatedAt?: string;
}

export interface ModelMessage {
  id?: string;
  role: 'user' | 'assistant' | 'system' | 'tool';
  content: any; // 可以是纯字符串，或者 { text: string }，或者 ContentBlock[]
  toolCalls?: Array<{
    id?: string;
    callId?: string;
    name: string;
    input?: any;
    output?: string;
    err?: string;
    status?: 'running' | 'success' | 'error';
    durationMs?: number;
  }>;
  toolCallId?: string; // 当 role 为 tool 时使用
  // artifacts 是可见产物侧通道（不进模型请求）：
  //   - role=tool：工具产出的截图/文件；
  //   - role=assistant：模型在回复里直接生成的图片。
  // Web 端只消费后者（kind=image），通过 /api/artifacts/... 取文件。
  artifacts?: ToolArtifact[];
  createdAt?: string;
  reasoning?: string;
  durationMs?: number;
  // displayText 是用户消息的展示原文：/技能 与插件命令的 content 是展开后的长提示词，
  // 气泡应显示用户实际敲的 `/name args`。
  displayText?: string;
  // synthetic 标记宿主注入、不是用户真实输入的 user 消息（截图回灌、记忆索引
  // 增量公告等）。它们只给模型看，不能渲染成用户气泡。
  synthetic?: boolean;
  // origin 是这条 user 消息的结构化来源（伙伴派活 / 委派回报）；
  // 缺席表示本机用户亲手输入。带来源的消息不渲染成右对齐气泡
  // （见 docs/kernel/cross-session-message-origin-spec.md §5.3）。
  origin?: MessageOrigin;
  /** 正文引用角标（服务端联网工具返回的 annotations）；区间是码点下标。 */
  citations?: Citation[];
}

/** 跨会话消息来源，与 Go 侧 types.MessageOrigin 同形。 */
export interface MessageOrigin {
  kind: string;
  sessionId?: string;
  sessionTitle?: string;
  buddyId?: string;
  buddyName?: string;
}

/**
 * Citation 一条正文引用角标。
 *
 * start/end 是 **Unicode 码点**下标（Go 侧 rune 下标），不是 JS 的 UTF-16
 * 单元下标。中文正文里两者不同，必须用 Array.from 转码点后再切。
 */
export interface Citation {
  url: string;
  title?: string;
  start: number;
  end: number;
}

/** 与 Go 侧 types.ToolArtifact 同形（只保留前端用得到的字段）。 */
export interface ToolArtifact {
  id: string;
  kind: 'image' | 'file' | string;
  path?: string;
  name?: string;
  mime?: string;
  bytes?: number;
  width?: number;
  height?: number;
  label?: string;
}

export interface ToolStepItem {
  id: string;
  name: string;
  input: any;
  output?: string;
  err?: string;
  status: 'running' | 'success' | 'error';
  durationMs?: number;
}

/**
 * 待交互请求的形状直接复用 shared/contract.ts。
 *
 * 以前 Web 这里是扁平形态（type/toolName/risk/reason/input/...），是**三端唯一
 * 的孤例**：Go 侧 service.PendingInteraction 与手机端早就是
 * `{kind, requestId, sessionId?, payload}`，payload 是事件原文
 * （json.RawMessage 原样透传）。扁平形态意味着每加一个交互字段都要在
 * Web 里补一段拷贝代码，且与快照/事件两处取值口径容易漂移。
 *
 * payload 里的字段用 shared/events.ts 的 payloadString 取值。
 */
import type { ContextBreakdown, PendingInteraction } from '@shared/contract';
export type { ContextBreakdown, PendingInteraction, PendingKind } from '@shared/contract';

/**
 * SubagentListItem 是 GET /api/sessions/{id}/subagents 的条目。
 *
 * 形状与手机端 SubagentListItem、服务端 SubagentSummary 一致：
 * childSessionId 可直接打开只读子会话，running/status/summary 用于胶囊与卡片。
 */
export interface SubagentListItem {
  agentId?: string;
  childSessionId?: string;
  subagentType?: string;
  title?: string;
  status: string;
  summary?: string;
  startedAt?: string;
  endedAt?: string;
  parentToolCallId?: string;
  running?: boolean;
}

export interface SnapshotResponse {
  session: {
    id: string;
    title: string;
    workspacePath: string;
    projectId?: string;
    groupId?: string;
    providerId?: string;
    modelId?: string;
    reasoningLevel?: string;
    permissionMode?: string;
    planEnabled?: boolean;
    createdAt?: string;
    updatedAt?: string;
    messages: ModelMessage[];
    usage?: {
      promptTokens: number;
      completionTokens: number;
      totalTokens: number;
    };
    /**
     * turnUsages 是逐轮用量明细。上下文水位取最近一轮的 contextTokens
     * （最后一步真正发送的输入 token），不是整轮累加的 inputTokens。
     */
    turnUsages?: Array<{ contextTokens?: number }> | null;
    /** lastBreakdown 是最近一次真实请求的输入 token 分类（随会话落盘）。 */
    lastBreakdown?: ContextBreakdown | null;
  };
  pendingInteractions: PendingInteraction[];
  lastTurnId?: string;
  lastSeq: number;
  /**
   * 服务端此刻是否正在跑这一轮。
   *
   * 恢复钩子靠它校正 isGenerating：切后台时 SSE 会被系统杀掉，
   * turn.finished 可能正好断在那个窗口里，只靠事件收尾会让界面
   * 永久停在「生成中」。旧服务端不返回该字段，按 false 处理。
   */
  running?: boolean;
  /**
   * 当前轮的起跑时刻（Go 侧 json tag 是 `turnStartedAt,omitzero`）。
   *
   * 「工作中 N 秒」要靠它算真实耗时：只用最后一条消息的 createdAt 会
   * 在工具跑很久时显示成 0 秒。空闲会话的零值被服务端省略。
   */
  turnStartedAt?: string;
  /** 会话对当前设备只读（另一台设备已接管/已归档），输入框应禁用。 */
  readOnly?: boolean;
}

/**
 * 事件类型与形状直接复用 shared/events.ts。
 *
 * 以前这里手写了一份 15 个 kind 的 union，比服务端少 6 个
 * （model.step / stream.discarded / model.retrying / citations / subagent /
 * memory.recalled / session.viewed…）。缺 kind 的后果不是「少画一个控件」，
 * 而是 shared/stream.ts 的归约处理到这些事件时类型不收敛——只能绕过类型或者
 * 干脆不接，于是上下文水位、断流重试、引用角标全都不工作。
 *
 * 事件表只留一份，新增 kind 自动对两端生效。
 */
export type {
  SessionEventKind as EventKind,
  TurnEvent,
} from '@shared/events';

export interface SubmitResponse {
  submissionId: string;
  turnId?: string;
  queued: boolean;
}

/** 思考能力形态，决定 UI 控件与下发方式。 */
export type ReasoningMode = 'none' | 'toggle' | 'levels' | 'budget' | 'always';

export interface ModelInfo {
  id: string;
  name: string;
  contextWindow?: number;
  maxOutputTokens?: number;
  supportsVision?: boolean;
  supportsTools?: boolean;
  /** 可用档位；toggle 形态为 ['none','enabled']。 */
  reasoningLevels?: string[];
  /**
   * 能力形态。缺省时按 reasoningLevels 回推：
   * 空 → 不支持，两个值且含 none/enabled → toggle，其余 → levels。
   * 因此前端不能只看 levels 是否存在来判断「可调档」。
   */
  reasoningMode?: ReasoningMode;
  /** 结论来源：provider / catalog / rule / manual。 */
  reasoningSource?: string;
}

export interface ProviderInfo {
  id: string;
  name: string;
  logo?: string;
  protocol?: string;
  baseUrl?: string;
  disabled?: boolean;
  builtin?: boolean;
  models: ModelInfo[];
}

export interface ModelsResponse {
  providers: ProviderInfo[];
  selection: {
    providerId: string;
    modelId: string;
    reasoningLevel: string;
  };
  /**
   * 已知档位词汇表（全配置的并集），不是「当前模型可用档位」。
   * @deprecated 请读每个模型自己的 reasoningLevels / reasoningMode。
   */
  reasoningLevels: string[];
}

export interface SkillInfo {
  name: string;
  description: string;
  path?: string;
  scope?: string;
  source?: string;
  enabled?: boolean;
  pluginName?: string;
}

/**
 * PluginCommandItem 是 /api/commands 返回的一条命令。
 *
 * source 区分三类：builtin（内核权威目录）、custom（用户/工作区 .md）、
 * plugin（已启用插件投影）。提词器按 source 打标签，不自己猜。
 */
export interface PluginCommandItem {
  name: string;
  fullName?: string;
  description?: string;
  argumentHint?: string;
  aliases?: string[];
  kind?: string;
  source?: string;
  scope?: string;
  pluginId?: string;
}

/** WorkspaceFileEntry 是工作区文件搜索的一条扁平结果。 */
export interface WorkspaceFileEntry {
  path: string;
  isDir: boolean;
}

export interface ToolInfo {
  name: string;
  description?: string;
  riskLevel?: string;
}

export interface FileNode {
  name: string;
  path: string;
  isDir: boolean;
  size?: number;
  children?: FileNode[];
}

/** GET /api/workspace/tree 的响应：树在 root 下，附带解析出的工作区路径。 */
export interface WorkspaceTreeResponse {
  root: FileNode;
  workspacePath: string;
}

/** GET /api/workspace/file 的响应；content 最多 2MB，超出时 truncated=true。 */
export interface WorkspaceFileResponse {
  path: string;
  name: string;
  size: number;
  content: string;
  truncated: boolean;
}

// ---------- v1.4 使用统计 ----------
// 字段名以 internal/usage 的 json tag 为准（camelCase）。旧版本这里按 Go
// 导出名（PascalCase）声明，与真实响应不一致，导致 Web 使用统计整页空白。
export interface UsageSummary {
  totalTokens: number;
  inputTokens: number;
  outputTokens: number;
  cacheHitRate: number;
  totalSessions: number;
  totalTurns: number;
  toolCallCount: number;
  toolErrorRate: number;
  activeDays: number;
  currentStreakDays: number;
  longestStreakDays: number;
  peakDayTokens: number;
  longestSessionMs: number;
  avgTurnDurationMs: number;
  favoriteModel?: {
    modelId: string;
    tokens: number;
    input: number;
    output: number;
    requests: number;
  } | null;
}

export interface UsageHeatmapCell {
  date: string;
  level: number;
  tokens: number;
  turns: number;
  toolCalls: number;
  empty: boolean;
}

export interface UsageHeatmapWeek {
  weekIndex: number;
  days: UsageHeatmapCell[];
}

export interface UsageModel {
  modelId: string;
  tokens: number;
  input: number;
  output: number;
  requests: number;
}

export interface UsageTool {
  name: string;
  calls: number;
  errors: number;
  totalTimeMs: number;
}

export interface UsageSnapshot {
  range: '7d' | '30d' | 'all';
  timeZone: string;
  generatedAt: string;
  summary: UsageSummary;
  heatmap: {
    startDate: string;
    endDate: string;
    maxTokens: number;
    weeks: UsageHeatmapWeek[];
  };
  dailyModelUsage: Array<{
    date: string;
    models: Array<{ modelId: string; tokens: number }>;
    total: number;
  }>;
  models: UsageModel[];
  tools: UsageTool[];
  hasEstimated: boolean;
  hasData: boolean;
}

// ---------- v1.4 计划与自动化 ----------
export type AutomationStatus = 'active' | 'paused' | 'completed' | 'failed';
export type AutomationDispatchStatus = 'idle' | 'claimed' | 'dispatched' | 'failed_to_dispatch';
export type AutomationScheduleUnit = 'minute' | 'hourly' | 'daily' | 'weekly' | 'monthly' | 'yearly';

/** 结构化重复规则；存在时是「下次触发时间」的权威来源（cron 仅作展示）。 */
export interface AutomationScheduleRule {
  unit: AutomationScheduleUnit;
  interval: number;
  hour: number;
  minute: number;
  anchor_at: number;
  weekdays?: number[];
  month_days?: number[];
  months?: number[];
  monthly_mode?: 'date' | 'weekday';
}

export interface AutomationModelSelection {
  provider_id?: string;
  model_id?: string;
  reasoning_level?: string;
}

export interface AutomationItem {
  id: string;
  title: string;
  prompt: string;
  recurring: boolean;
  delay_minutes?: number;
  interval_minutes?: number;
  cron?: string;
  /** 权威调度规则（自定义间隔 / 锚点分钟规则）。 */
  schedule_rule?: AutomationScheduleRule | null;
  max_runs?: number;
  end_at?: string | null;
  run_count: number;
  /** 仅定时触发的派发次数；手动运行不消耗有限次数额度。 */
  scheduled_run_count: number;
  enabled: boolean;
  next_run: string;
  last_run?: string | null;
  running: boolean;
  dispatch_status?: AutomationDispatchStatus;
  dispatch_attempts?: number;
  retry_at?: string | null;
  last_output?: string;
  last_error?: string;
  status: AutomationStatus;
  created_at: string;
  updated_at?: string;
  permission_mode?: string;
  model_selection?: AutomationModelSelection | null;
  workspace_path?: string;
  project_id?: string;
  session_id?: string;
  origin_session_id?: string;
  timeout_minutes?: number;
}

/** 一次触发的运行历史台账（runId 幂等）。 */
export interface AutomationRun {
  run_id: string;
  automation_id: string;
  workspace_path?: string;
  scheduled_at?: string | null;
  trigger: 'schedule' | 'manual';
  model_selection?: AutomationModelSelection | null;
  dispatch_status: 'claimed' | 'dispatched' | 'failed_to_dispatch' | 'skipped';
  outcome?: 'running' | 'succeeded' | 'failed' | 'stopped';
  session_id?: string;
  output?: string;
  error?: string;
  attempts: number;
  created_at: string;
  updated_at: string;
}

/**
 * 创建入参。
 *
 * 权限与结果归属是授权边界，由宿主从会话上下文注入：这里刻意不接受
 * permission_mode / origin_session_id。需要回投到某个会话时传 session_id，
 * 由服务端校验该会话存在且未归档。
 */
export interface AutomationCreateOptions {
  title: string;
  prompt: string;
  recurring: boolean;
  delay_minutes?: number;
  /** 自定义循环单位，必须与 interval 配对（1..200）。 */
  interval_unit?: AutomationScheduleUnit;
  interval?: number;
  cron?: string;
  max_runs?: number;
  workspace_path?: string;
  timeout_minutes?: number;
  session_id?: string;
}

export interface AutomationUpdateOptions {
  title?: string;
  prompt?: string;
  cron?: string;
  interval_unit?: AutomationScheduleUnit;
  interval?: number;
  recurring?: boolean;
  max_runs?: number;
}

// ---------- 闲时任务（独立领域，不占 20 条定时任务名额） ----------
export type OffPeakStatus = 'queued' | 'paused' | 'running' | 'completed' | 'failed' | 'cancelled';

export interface OffPeakTask {
  id: string;
  title: string;
  prompt: string;
  permission_mode?: string;
  model_selection?: AutomationModelSelection | null;
  workspace_path?: string;
  origin_session_id?: string;
  session_id?: string;
  status: OffPeakStatus;
  attempt_count?: number;
  retry_at?: string | null;
  output?: string;
  error?: string;
  created_at: string;
  started_at?: string | null;
  finished_at?: string | null;
  updated_at: string;
}

export interface OffPeakCreateOptions {
  title: string;
  prompt: string;
  session_id?: string;
  workspace_path?: string;
}

// ---------- Git 图谱 ----------
// 形状直接复用 shared/git-graph.ts 的定义（手机端读同一份）。
// 布局算法也在那里，这里只给接口响应用。

import type { GraphCommit as GitGraphCommit } from '@shared/git-graph';
export type {
  GraphCommit as GitGraphCommit,
  GraphRef as GitGraphRef,
  GraphLayout,
} from '@shared/git-graph';

/** GitGraphResponse 是 /api/git/graph 的响应。 */
export interface GitGraphResponse {
  isRepo: boolean;
  commits: GitGraphCommit[];
  hasMore: boolean;
}

// ---------- 排队消息 ----------
// 队列权威在 SessionSeat（内核），HTTP 只是它的投影。
// 正文只回 displayText：Content 里可能有图片 base64 与大段附件。

/** QueuedItem 是一条排队等待发送的消息。 */
export interface QueuedItem {
  /** Ref 是这条消息的操作句柄（删除/立即发送都要用它）。 */
  ref: string;
  displayText: string;
  /** 通道：desktop / web / mobile…；键名沿用 origin 是为兼容既有契约。 */
  origin?: string;
  /** 结构化来源（伙伴派活 / 委派回报）；缺席表示用户亲手输入。 */
  messageOrigin?: MessageOrigin;
  submittedAt?: string;
  /** Held 表示该项正被某个输入框原位编辑冻结，此时不能删除或抢先发送。 */
  held: boolean;
  /** 附件只回展示名，不回内容。 */
  attachments?: string[];
}

/** QueueResponse 是队列快照。 */
export interface QueueResponse {
  items: QueuedItem[];
  /** Paused 表示队列被「停止」暂停了，需要手动恢复。 */
  paused: boolean;
}

// ---------- 知识库 ----------
// 形状与 internal/knowledge/types.go 的 json tag 逐字对齐：三端读同一份 Service，
// 字段名不一致会让「手机上看到的是 12 条、网页上是 0 条」这类问题查不出来。

/** KnowledgeBaseStats 是库内条目的索引状态统计。 */
export interface KnowledgeBaseStats {
  total: number;
  ready: number;
  indexing: number;
  failed: number;
}

/** KnowledgeBase 是知识库元数据。 */
export interface KnowledgeBase {
  id: string;
  name: string;
  description: string;
  chunk_size: number;
  chunk_overlap: number;
  chunk_strategy: string;
  chunk_separator: string;
  embedding_model: string;
  embedding_dims: number;
  rerank_model: string;
  top_k: number;
  threshold: number;
  created_at: string;
  updated_at: string;
}

/** KnowledgeBaseEntry 是列表项：库元数据 + 统计。 */
export interface KnowledgeBaseEntry extends KnowledgeBase {
  stats: KnowledgeBaseStats;
}

/** KnowledgeItem 是库内一条资料。 */
export interface KnowledgeItem {
  id: string;
  kb_id: string;
  title: string;
  item_type: string;
  source_path: string;
  relative_path: string;
  /** 列表接口不返回全文（可能很大），详情接口才有。 */
  content?: string;
  content_hash?: string;
  size_bytes: number;
  /** 向量索引进度 0~100；纯 BM25 库也记 100。 */
  progress: number;
  status: string;
  error?: string;
  embedding_error?: string;
  created_at: string;
  updated_at: string;
}

/** KnowledgeChunk 是知识库里的一个分块；引用跳转用它取命中片段原文。 */
export interface KnowledgeChunk {
  id: string;
  kb_id: string;
  item_id: string;
  index: number;
  text: string;
  char_start: number;
  char_end: number;
  created_at?: string;
}

/** KnowledgeHit 是一次召回的命中。 */
export interface KnowledgeHit {
  chunk_id: string;
  item_id: string;
  kb_id: string;
  title: string;
  index: number;
  char_start: number;
  char_end: number;
  text: string;
  score: number;
  /** 命中来自哪一路：bm25 / vector / hybrid，召回测试面板据此调参。 */
  source?: string;
  /** 分数是否已被重排模型覆盖。 */
  reranked?: boolean;
}

/**
 * KnowledgeImportResult 是导入接口的返回。
 *
 * 两种导入路径的响应不同（Go 侧历史原因，未统一）：
 *   - 按目录/路径导入：{added, failed[], count}
 *   - 上传文件：{added, failed[], count, items[]}
 * 以 added / failed 为准，items 只在需要立刻回填列表时用。
 */
export interface KnowledgeImportResult {
  added: number;
  failed?: string[];
  count?: number;
  items?: KnowledgeItem[];
}

// ---------- v1.4 长期记忆 ----------
export type MemoryType = 'feedback' | 'project' | 'reference';

export interface MemoryFileInfo {
  filename: string;
  name: string;
  title: string;
  description: string;
  type: MemoryType;
  updatedAt?: string;
  path?: string;
}

export interface MemoryDetail {
  Filename: string;
  Name: string;
  Title: string;
  Description: string;
  Type: MemoryType;
  Content: string;
}

// ---------- v1.5 检索 / 截断 / 设置项 ----------
export interface SessionSearchHit {
  id: string;
  title: string;
  projectId?: string;
  updatedAt: string;
  snippet: string;
  matchedIn: 'title' | 'body';
  messageCount: number;
}

export interface SkillDetail {
  name: string;
  description: string;
  path?: string;
  dir?: string;
  source?: string;
  enabled?: boolean;
  content: string;
  metadata?: Record<string, unknown>;
}

export interface UserInstructions {
  content: string;
  filePath: string;
  truncated: boolean;
  maxBytes: number;
  fileName: string;
}

export interface MCPServerView {
  name: string;
  type?: string;
  url?: string;
  command: string;
  args?: string[];
  envKeys?: string[];
  headerKeys?: string[];
  timeoutMs?: number;
  protocolVersion?: string;
  scope?: string;
  projectId?: string;
  projectName?: string;
  projectPath?: string;
  disabled: boolean;
  // state 来自运行时真实连接结果：connecting / connected / failed /
  // disabled / out_of_scope / needs_auth；缺失表示运行时还没处理这条配置。
  // needs_auth 专指远程 401/403：该补请求头（Token），不是改命令或地址。
  state?: string;
  toolCount?: number;
  tools?: string[];
  error?: string;
}

export interface AttachmentMeta {
  id: string;
  name: string;
  size: number;
  mimeType: string;
  path: string;
  url: string;
  createdAt: string;
}

// ---------- v1.6 插件生态与市场体系 ----------
export interface PluginMarketplaceItem {
  id: string;
  name: string;
  displayName: string;
  description: string;
  category?: string;
  marketplace: string;
  version?: string;
  icon?: string;
  componentTypes?: string[];
  tags?: string[];
  publisherType?: string;
  installed: boolean;
  enabled: boolean;
  builtin: boolean;
  installPath?: string;
}

export interface MarketplaceSource {
  id: string;
  name: string;
  type: string;
  url?: string;
}

export interface PluginMarketplacesResponse {
  count: number;
  marketplaces: MarketplaceSource[];
  plugins: PluginMarketplaceItem[];
}

export interface EffectivePlugin {
  id: string;
  name: string;
  version: string;
  enabled: boolean;
  builtin: boolean;
  installPath: string;
  marketplace?: string;
  skills?: string[];
  mcpServers?: string[];
}

export interface PluginDiagnosticItem {
  name: string;
  status: 'ok' | 'warning' | 'error';
  message: string;
  detail?: string;
}

// ---------- v1.2 Git 状态与差异 ----------
export interface GitFileStatus {
  path: string;
  status: 'modified' | 'added' | 'deleted' | 'untracked' | 'renamed';
  staged: boolean;
}

export interface GitStatusResponse {
  isRepo: boolean;
  branch: string;
  clean: boolean;
  files: GitFileStatus[];
  summary: Record<string, number>;
  workspacePath?: string;
}

export interface GitDiffResponse {
  /** 请求的路径；全量 diff 时为空字符串。 */
  path?: string;
  staged?: boolean;
  diff: string;
}

// ── shared 契约防漂移 ───────────────────────────────────────────────
// shared/ 里的渲染纯函数（history/stream/status/work-groups）只吃
// shared/contract.ts 声明的字段子集。下面这条断言在编译期强制：凡是 shared
// 读到的字段，ModelMessage 上必须仍然存在。改名或删字段会直接编译失败——
// 之前 citations 缺失导致角标静默消失，正是这条守卫生效的场景。
// （注：ModelMessage.toolCalls 是流式事件形状，带 callId/step 且 id 可选，
//  与 shared 的 ToolCall 不同形，故不做整体可赋值断言。）
type _Assert<T extends true> = T;

import type { Message as SharedMessage } from '@shared/contract';

export type _SharedKeysCovered = _Assert<
  [Exclude<keyof SharedMessage, keyof ModelMessage>] extends [never] ? true : false
>;
