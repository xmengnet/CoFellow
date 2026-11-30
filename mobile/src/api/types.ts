// 桌面 HTTP API 的类型化契约。
//
// 来源是 Go 版 internal/mobile/api（已用真实网关验证过）；字段名、大小写
// 与省略规则都按线上实际 JSON 写，不按"好看"写。几个容易踩的点：
//
//   - /api/sessions 返回的是信封 {count, sessions}，不是裸数组；
//   - submit 的响应键是 Go 原名 SubmissionID / TurnID / Queued（服务端结构体没有 json tag）；
//   - message.content 可能是字符串，也可能是内容块数组；
//   - 工具调用的 input 是任意 JSON（通常是对象），展示时再序列化。

export interface SessionMeta {
  id: string;
  title: string;
  workspacePath?: string;
  projectId?: string;
  projectRoot?: string;
  worktreeRoot?: string;
  pinned?: boolean;
  unread?: boolean;
  archived?: boolean;
  messageCount: number;
  updatedAt: string;
  providerId?: string;
  modelId?: string;
  reasoningLevel?: string;
  permissionMode?: string;
}

export interface ProjectItem {
  id: string;
  name: string;
  path?: string;
  pinned?: boolean;
  sessionCount?: number;
}

export interface ProjectsResponse {
  projects: ProjectItem[] | null;
  count: number;
}

// 伙伴（主助手）：与 /api/buddies 契约一致。canonicalSessionId 只是权威
// 关联（buddy_session_links）的镜像；主会话本身是普通 session。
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

export interface BuddiesResponse {
  buddies: BuddyProfile[] | null;
  count: number;
}

/** 伙伴资料/状态的增量更新；未提供的字段不改。 */
export interface BuddyUpdate {
  name?: string;
  description?: string;
  avatar?: string;
  status?: 'active' | 'paused';
}

// BuddyFiles 是伙伴身份槽位，与 GET/PUT /api/buddies/{id}/files 契约一致。
// 写入后下一轮生效，历史消息不受影响。
export interface BuddyFiles {
  soul: string;
  userProfile: string;
  overlay: string;
}

export interface SystemInfo {
  appName?: string;
  version?: string;
  hostname?: string;
  workspacePath?: string;
}

export interface SessionsResponse {
  sessions: SessionMeta[] | null;
  count: number;
}

export type ContentBlock = {
  type: string;
  text?: string;
  name?: string;
  uri?: string;
  dataUrl?: string;
  mediaType?: string;
};

export type MessageContent = string | ContentBlock[] | null;

export interface ToolCall {
  id: string;
  name: string;
  input?: unknown;
}

export type Role = 'user' | 'assistant' | 'tool' | 'system';

export interface Message {
  id?: string;
  role: Role;
  content: MessageContent;
  toolCalls?: ToolCall[];
  toolCallId?: string;
  reasoning?: string;
  /** 助手消息的耗时（桌面端折算的「已工作 N 秒」）。 */
  durationMs?: number;
  createdAt?: string;
  displayText?: string;
  /** 宿主注入、不是用户真实输入的 user 消息（截图回灌、记忆索引公告等）。 */
  synthetic?: boolean;
}

/**
 * 会话累计 token 用量（session.usage）。
 * 只需要展示，不参与业务判断。
 */
export interface TokenUsage {
  promptTokens?: number;
  completionTokens?: number;
  totalTokens?: number;
  cachedTokens?: number;
}

/**
 * 逐轮用量（session.turnUsages）。
 * contextTokens 是最后一轮真正发送的输入 token，也就是当前上下文水位。
 */
export interface TurnUsageRecord {
  turnId?: string;
  inputTokens?: number;
  outputTokens?: number;
  cachedTokens?: number;
  totalTokens?: number;
  contextTokens?: number;
}

/** 最近一次请求的输入 token 分类（session.lastBreakdown）。 */
export interface ContextBreakdown {
  messages?: number;
  systemTools?: number;
  mcpTools?: number;
  skills?: number;
  systemPrompt?: number;
  other?: number;
  total?: number;
}

export interface Session {
  id: string;
  title: string;
  workspacePath?: string;
  projectId?: string;
  pinned?: boolean;
  archived?: boolean;
  unread?: boolean;
  createdAt?: string;
  updatedAt?: string;
  messages: Message[] | null;
  providerId?: string;
  modelId?: string;
  reasoningLevel?: string;
  permissionMode?: string;
  /** 独立的计划模式开关；与权限档位互不兼职（缺省按桌面默认 true）。 */
  planEnabled?: boolean;
  usage?: TokenUsage | null;
  turnUsages?: TurnUsageRecord[] | null;
  lastBreakdown?: ContextBreakdown | null;
}

export type PendingKind = 'permission' | 'question' | 'plan.approval';

export interface PendingInteraction {
  kind: PendingKind;
  requestId: string;
  sessionId?: string;
  payload?: unknown;
}

export interface Snapshot {
  session: Session | null;
  pendingInteractions: PendingInteraction[] | null;
  lastTurnId?: string;
  lastSeq?: number;
  running?: boolean;
}

export interface SubmitResult {
  SubmissionID: string;
  TurnID: string;
  Queued: boolean;
}

/**
 * AttachmentMeta 与 webapi 的 AttachmentMeta 一致。
 *
 * submit 时要把上传接口返回的整份对象原样带回：服务端靠 path 读取图片并
 * 转成 DataURL，靠 name/mimeType 构造内容块；只传 id 是不够的。
 */
export interface AttachmentMeta {
  id: string;
  name: string;
  size: number;
  mimeType: string;
  /** 桌面本地绝对路径（模型读取用）。 */
  path: string;
  url: string;
  createdAt?: string;
}

export interface AttachmentsResponse {
  attachments: AttachmentMeta[] | null;
  count: number;
}

/** UploadFile 是 RN 侧上传时的本地文件描述（DocumentPicker 的 asset）。 */
export interface UploadFile {
  uri: string;
  name: string;
  mimeType: string;
}

// 模型目录（GET /api/models 的响应）。字段与 Go config.ProviderConfig /
// config.ModelSpec 对齐；reasoningMode 是能力形态，决定 UI 用开关还是档位。

export interface ModelSpec {
  id: string;
  name?: string;
  contextWindow?: number;
  maxOutputTokens?: number;
  supportsVision?: boolean;
  supportsTools?: boolean;
  reasoningLevels?: string[] | null;
  reasoningMode?: string;
  reasoningSource?: string;
  reasoningMap?: string;
  disabled?: boolean;
}

export interface ProviderConfig {
  id: string;
  name: string;
  disabled?: boolean;
  models?: ModelSpec[] | null;
}

export interface ModelSelection {
  providerId?: string;
  modelId?: string;
  reasoningLevel?: string;
}

export interface ModelsResponse {
  providers: ProviderConfig[] | null;
  selection?: ModelSelection;
}

// 技能（GET /api/skills、GET /api/skills/{name}）。
// source/scope 来自 Go 侧 skills.Source：user/project/plugin/builtin。
export interface SkillItem {
  name: string;
  description: string;
  path: string;
  source: string;
  scope: string;
  pluginName?: string;
  enabled: boolean;
}

export interface SkillsResponse {
  skills: SkillItem[] | null;
  count: number;
}

export interface SkillDetail extends SkillItem {
  dir?: string;
  content?: string;
  metadata?: unknown;
}

// 使用统计（GET /api/usage?range=7d|30d|all）。
// Go 侧已补 camelCase json tag；字段可缺省（空区间时数组为 null）。
export type UsageRange = '7d' | '30d' | 'all';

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
  cacheReadTokens: number;
  cacheWriteTokens: number;
  cacheMeasuredTurns: number;
  cacheExcludedTurns: number;
  cacheHitRateKnown: boolean;
  currentStreakDays: number;
  longestStreakDays: number;
  peakDayTokens: number;
  longestSessionMs: number;
  avgTurnDurationMs: number;
  favoriteModel?: UsageModel | null;
}

export interface UsageSnapshot {
  range: string;
  timeZone?: string;
  generatedAt?: string;
  summary: UsageSummary;
  models?: UsageModel[] | null;
  tools?: UsageTool[] | null;
  hasEstimated?: boolean;
  hasData?: boolean;
}

// 记忆偏好（GET/PATCH /api/settings/memory）。
export interface MemorySettings {
  enabled: boolean;
  semanticRecall: boolean;
}

// 记忆条目（GET /api/memory、GET /api/memory/{filename}）。
export interface MemoryItem {
  filename: string;
  name: string;
  title: string;
  description: string;
  type: string;
  updatedAt?: string;
  path?: string;
}

export interface MemoryEntry extends MemoryItem {
  content: string;
}

// 已安装插件（GET /api/plugins/installed?scope=user）。
export interface PluginItem {
  id: string;
  name: string;
  marketplace: string;
  version: string;
  installPath?: string;
  enabled: boolean;
  enabledSource?: string;
  builtin?: boolean;
}

/** contentToText 把两种形态的 content 折成纯文本（M2 之前先用它渲染）。 */
export function contentToText(content: MessageContent): string {
  if (content == null) return '';
  if (typeof content === 'string') return content;
  const parts: string[] = [];
  for (const block of content) {
    if (block.type === 'text' && block.text) parts.push(block.text);
  }
  return parts.join('\n\n');
}

/** messageText 优先用 displayText，其次折叠 content（与桌面口径一致）。 */
export function messageText(msg: Message): string {
  if (msg.displayText) return msg.displayText;
  return contentToText(msg.content);
}

/** toolInputText 把工具参数序列化成可显示的字符串。 */
export function toolInputText(input: unknown): string {
  if (input == null) return '';
  if (typeof input === 'string') return input;
  try {
    return JSON.stringify(input, null, 2);
  } catch {
    return String(input);
  }
}

/**
 * Git 图谱（GET /api/git/graph 的响应）。
 *
 * 服务端只回提交序列与 hasMore；泳道布局由客户端按自己的行高计算
 * （mobile/src/chat/graph.ts），与桌面端 pkg/gitgraph 是同一套算法。
 */
export interface GitGraphRef {
  name: string;
  kind: 'branch' | 'remote' | 'tag' | 'head';
}

export interface GitGraphCommit {
  hash: string;
  parents: string[];
  refs: GitGraphRef[];
  subject: string;
  authorName?: string;
  /** 作者时间（Unix 毫秒）；0 表示未知。 */
  authoredAtMs: number;
}

export interface GitGraphResponse {
  isRepo: boolean;
  commits: GitGraphCommit[] | null;
  hasMore: boolean;
}
