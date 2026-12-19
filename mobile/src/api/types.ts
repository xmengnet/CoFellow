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
  /** 会话创建时间：运行层用它做稳定排序，避免工具调用刷新 updatedAt 后换位。 */
  createdAt?: string;
  updatedAt: string;
  /**
   * running / awaitingInteraction 不是落盘字段，而是列表接口拼上的实时活动
   * （与桌面侧栏同源：seat 状态 + 交互请求表）。只在进程内有效；
   * 旧桌面不返回时按 false 处理。
   */
  running?: boolean;
  awaitingInteraction?: boolean;
  /**
   * viewedAt 是桌面最近一次「真实查看」该会话的时刻（进程内信号，不落盘）。
   * 手机端据此判断「PC 已经看过了」，抑制重复推送；旧桌面不返回时省略。
   */
  viewedAt?: string;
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

/** 电脑本机目录浏览的一行（GET /api/fs/dirs，只含子目录）。 */
export interface FsDirEntry {
  name: string;
  path: string;
}

/** GET /api/fs/dirs 的响应：手机端新建项目选文件夹用。 */
export interface FsDirsResponse {
  /** 本次实际列出的绝对路径（入参可为空 / ~ / 相对）。 */
  path: string;
  /** 上一级目录；已到根时为空串。 */
  parent: string;
  /** 桌面用户家目录，用于显示「~」缩写与回到起点。 */
  home: string;
  entries: FsDirEntry[] | null;
  /** 子目录过多被截断（桌面端上限 500）。 */
  truncated?: boolean;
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

/**
 * AvatarCrop 是自定义头像的归一化方形裁剪框。
 *
 * CenterX/CenterY 是圆心相对原图宽高的位置（0..1），Radius 是半径相对
 * 短边的比例（0..0.5）。手机只回传裁剪框，真正的缩放与编码在桌面完成，
 * 避免把原图整张塞进 JSON。
 */
export interface AvatarCrop {
  centerX: number;
  centerY: number;
  radius: number;
}

/**
 * BuddyCreateInput 是新建伙伴的完整入参（POST /api/buddies）。
 *
 * 只有 name 必填：头像留空由桌面落 DefaultAvatar，模型三件套留空表示
 * 这位伙伴的主会话跟随全局默认模型（与桌面创建弹窗同一口径）。
 *
 * 自定义头像走 avatarImagePath + avatarCrop：path 必须是手机先上传到
 * 桌面附件目录的文件，桌面会校验并用它裁出最终头像。
 */
export interface BuddyCreateInput {
  name: string;
  description?: string;
  avatar?: string;
  avatarImagePath?: string;
  avatarCrop?: AvatarCrop;
  providerId?: string;
  modelId?: string;
  reasoningLevel?: string;
}

/** 预设头像（GET /api/buddies/avatar-presets 的一项）。 */
export interface AvatarPreset {
  /** "agent:<shape>:<color>"，BuddyAvatar 按它画矢量头像。 */
  token: string;
  shape: number;
  color: number;
}

export interface AvatarPresetsResponse {
  presets: AvatarPreset[] | null;
  /** 桌面默认头像 token（创建页的初始选中项）。 */
  default: string;
  count: number;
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
  /** 平台：linux / darwin / windows。 */
  os?: string;
  /** 发行版标识：cachyos / arch / ubuntu / opensuse-tumbleweed / macos / windows… */
  osId?: string;
  /** 人读系统名：CachyOS / Ubuntu 24.04.3 LTS / macOS / Windows。 */
  osName?: string;
  /** 架构：x86_64 / arm64。 */
  arch?: string;
  /**
   * remote 是桌面回报的接入地址（只有 origin，不含配对码）。
   * 手机端据此自动补全「另一条路」；旧桌面没有这个字段。
   */
  remote?: RemoteEndpoints;
  /**
   * features 是桌面支持的能力开关（如 "worktree"）。
   * 旧桌面没有该字段：需要新能力的入口据此隐藏，避免参数被静默忽略。
   */
  features?: string[];
}

export interface RemoteEndpoints {
  /** 公网网关 origin，如 https://cofellow-gateway.your-domain.example。 */
  gateway?: string;
  /** 局域网 origin 列表，如 http://192.168.1.5:5735。 */
  lan?: string[];
  /** 桌面是否开启了局域网访问。 */
  lanEnabled?: boolean;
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

/** ToolArtifact 是工具产出的截图/文件；图片通过 /api/artifacts 读取。 */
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

export type Role = 'user' | 'assistant' | 'tool' | 'system';

export interface Message {
  id?: string;
  role: Role;
  content: MessageContent;
  toolCalls?: ToolCall[];
  toolCallId?: string;
  reasoning?: string;
  /** 工具产出的截图/文件；只出现在 role=tool 的消息上。 */
  artifacts?: ToolArtifact[] | null;
  /** 助手消息的耗时（桌面端折算的「已工作 N 秒」）。 */
  durationMs?: number;
  createdAt?: string;
  displayText?: string;
  /** 宿主注入、不是用户真实输入的 user 消息（截图回灌、记忆索引公告等）。 */
  synthetic?: boolean;
  /** 跨会话来源（伙伴派活 / 委派回报）；缺席表示用户亲手输入。 */
  origin?: MessageOrigin;
  /** 正文引用角标（服务端联网工具返回的 annotations）；区间是码点下标。 */
  citations?: Citation[];
}

/**
 * Citation 一条正文引用。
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

/**
 * MessageOrigin 是「这条 user 消息不是我敲的」的结构化来源。
 * 与 Go 侧 types.MessageOrigin 同形（docs/kernel/cross-session-message-origin-spec.md §2.1）。
 */
export interface MessageOrigin {
  kind: string;
  sessionId?: string;
  sessionTitle?: string;
  buddyId?: string;
  buddyName?: string;
}

/**
 * MessageAttachment 是用户消息里可直接展示的附件。
 *
 * 图片来自 ContentBlock.dataUrl（服务端 ≤4MB 会内嵌）；文件只有本地路径，
 * 手机不提供按路径读取，因此只展示名称与类型。
 */
export interface MessageAttachment {
  kind: 'image' | 'file';
  name: string;
  mimeType?: string;
  dataUrl?: string;
  uri?: string;
}

/** messageAttachments 从内容块里提取图片与文件附件。 */
export function messageAttachments(msg: Message): MessageAttachment[] {
  if (!Array.isArray(msg.content)) return [];
  const out: MessageAttachment[] = [];
  for (const block of msg.content) {
    if (block.type === 'image') {
      out.push({
        kind: 'image',
        name: block.name || '图片',
        mimeType: block.mediaType,
        dataUrl: block.dataUrl,
        uri: block.uri,
      });
    } else if (block.type === 'file') {
      out.push({
        kind: 'file',
        name: block.name || '附件',
        mimeType: block.mediaType,
        uri: block.uri,
      });
    }
  }
  return out;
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
  /** 每轮注入的合成注记（项目指令/技能清单/提醒等），对应原版 meta_user_context。 */
  metaUserContext?: number;
  /** 旧版残差类；新数据由桌面等比收敛到各来源。 */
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
  /**
   * knowledgeBaseIds 是本会话启用的知识库（空 = 不启用）。
   * kb_search/kb_read/kb_manage 按它限制作用域，见 Go 侧 Runtime.SetKnowledgeScope。
   */
  knowledgeBaseIds?: string[];
}

export type PendingKind = 'permission' | 'question' | 'plan.approval';

export interface PendingInteraction {
  kind: PendingKind;
  requestId: string;
  sessionId?: string;
  payload?: unknown;
}

/**
 * SubagentListItem 是某个会话派生的一个子智能体。
 *
 * 服务端形状对齐原版 listSessionSubagents：childSessionId 是只读子会话 ID，
 * 直接打开 /chat/{childSessionId}?readOnly=1 就能看到完整对话。
 */
export interface SubagentListItem {
  /** 内核实例 ID（agent_xxx）；历史数据可能缺失。 */
  agentId?: string;
  childSessionId: string;
  subagentType?: string;
  title?: string;
  /** completed / failed / running / pending */
  status: string;
  /** 列表第二行的短描述（最终报告首行）。 */
  summary?: string;
  startedAt?: string;
  endedAt?: string;
  parentToolCallId?: string;
  running?: boolean;
}

export interface Snapshot {
  session: Session | null;
  pendingInteractions: PendingInteraction[] | null;
  lastTurnId?: string;
  lastSeq?: number;
  running?: boolean;
  /**
   * turnStartedAt 是当前轮次的真实起跑时刻（桌面 seat 记录的绝对时间）。
   *
   * 「工作中 N 秒」必须以它为准，不能从「我这次进入页面的时刻」起算：
   * 桌面已经跑了两分钟，手机点进去还是从 0 数，看起来像刚开始。
   * 空闲时服务端不返回该字段。
   */
  turnStartedAt?: string;
  /**
   * readOnly 表示这是子智能体的执行记录：客户端必须隐藏输入区，
   * 并跳过 markRead / 提交 / 编辑 / 删除 / 重试等交互入口。
   *
   * 由服务端按 taskType 判定后下发，客户端不解析会话类型常量。
   */
  readOnly?: boolean;
}

/** CompactContextResult 是手动压缩的回执：快照 + 压缩前后 token。 */
export interface CompactContextResult {
  snapshot: Snapshot;
  preTokens: number;
  postTokens: number;
}

/**
 * CompactStatus 是 /compact 的轮询状态。
 *
 * 压缩可能跑几十秒，手机经网关有 15s 响应头超时，所以接口是
 * POST 启动 + GET 轮询：running=true 时继续等，结束时带结果或 error。
 */
export interface CompactStatus {
  running: boolean;
  error?: string;
  preTokens?: number;
  postTokens?: number;
  snapshot?: Snapshot;
}

/** QueuedItem 是一条运行中排队的消息（只回展示文案，不回图片 base64）。 */
export interface QueuedItem {
  ref: string;
  displayText: string;
  origin?: string;
  submittedAt?: string;
  held?: boolean;
  attachments?: string[];
}

export interface QueueResponse {
  items: QueuedItem[];
  paused: boolean;
}

/** GET /api/git/diff 的响应。 */
export interface GitDiffResponse {
  path?: string;
  staged?: boolean;
  diff: string;
}

/** GET /api/workspace/file 的响应。 */
export interface WorkspaceFileResponse {
  path: string;
  name: string;
  size: number;
  content: string;
  truncated: boolean;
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

/** @ 提及用的工作区扁平条目（GET /api/workspace/files）。 */
export interface WorkspaceFileEntry {
  path: string;
  isDir: boolean;
}

export interface WorkspaceFilesResponse {
  files: WorkspaceFileEntry[] | null;
  count: number;
  workspacePath?: string;
}

/** 插件斜杠命令（GET /api/commands）。app 命令由移动端本地维护。 */
export interface PluginCommandItem {
  name: string;
  fullName: string;
  description: string;
  argumentHint?: string;
  pluginId?: string;
}

export interface CommandsResponse {
  commands: PluginCommandItem[] | null;
  count: number;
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

export interface ContentImage {
  uri: string;
  mediaType?: string;
  name?: string;
}

/** contentImages 提取 content 里的图片块；dataUrl 优先于 uri。 */
export function contentImages(content: MessageContent): ContentImage[] {
  if (!Array.isArray(content)) return [];
  const out: ContentImage[] = [];
  for (const block of content) {
    if (block.type !== 'image') continue;
    const uri = block.dataUrl || block.uri || '';
    if (!uri) continue;
    out.push({ uri, mediaType: block.mediaType, name: block.name });
  }
  return out;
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

// 自动化任务（GET /api/automations）。字段按 Go 侧 JSON tag 原样保留
// snake_case：automation.Automation 没有 camelCase 映射，改小写会让
// 列表全部读不到值。
export interface AutomationScheduleRule {
  unit: string;
  interval: number;
  hour: number;
  minute: number;
  anchor_at: number;
  weekdays?: number[] | null;
  month_days?: number[] | null;
  months?: number[] | null;
  monthly_mode?: string;
}

export interface AutomationModelSelection {
  provider_id?: string;
  model_id?: string;
  reasoning_level?: string;
}

export interface Automation {
  id: string;
  title: string;
  prompt: string;
  execution_scope?: string;
  template?: string;
  recurring: boolean;
  delay_minutes?: number;
  interval_minutes?: number;
  cron?: string;
  schedule_rule?: AutomationScheduleRule | null;
  max_runs?: number;
  end_at?: string | null;
  run_count: number;
  scheduled_run_count: number;
  enabled: boolean;
  status: string;
  next_run: string;
  last_run?: string | null;
  running: boolean;
  dispatch_status?: string;
  dispatch_attempts?: number;
  retry_at?: string | null;
  last_output?: string;
  last_error?: string;
  permission_mode?: string;
  model_selection?: AutomationModelSelection | null;
  workspace_path?: string;
  project_id?: string;
  session_id?: string;
  origin_session_id?: string;
  timeout_minutes?: number;
  created_at: string;
  updated_at: string;
}

export interface AutomationsResponse {
  automations: Automation[] | null;
  count: number;
}

export interface AutomationRun {
  run_id: string;
  automation_id: string;
  workspace_path?: string;
  scheduled_at?: string | null;
  trigger: string;
  model_selection?: AutomationModelSelection | null;
  dispatch_status: string;
  outcome?: string;
  session_id?: string;
  output?: string;
  error?: string;
  attempts: number;
  created_at: string;
  updated_at: string;
}

export interface AutomationRunsResponse {
  runs: AutomationRun[] | null;
  count: number;
}

/**
 * BackgroundTask 是一条后台 bash 任务的快照
 * （GET /api/sessions/{id}/background-tasks）。
 *
 * 字段与 Go 版 webapi handlers_background_tasks.go 的线上契约一一对应：
 * 时间是 RFC3339Nano 字符串；running 为 false 时 finishedAt 才有值，
 * canceled 表示用户主动停止，exitCode 是最终退出码（运行中为 0）。
 */
export interface BackgroundTask {
  id: string;
  command: string;
  description?: string;
  sessionId: string;
  outputPath?: string;
  startedAt: string;
  finishedAt?: string;
  running: boolean;
  canceled?: boolean;
  exitCode: number;
}

export interface BackgroundTasksResponse {
  items: BackgroundTask[] | null;
}

export interface BackgroundTaskOutputResponse {
  output: string;
  /** true 表示只返回了最近 32 KiB，更早的输出被截断。 */
  truncated: boolean;
}

export interface StopBackgroundTaskResponse {
  /** false 表示任务在点击前已经结束（幂等，不是错误）。 */
  stopped: boolean;
  task?: BackgroundTask;
}

// ── 知识库（GET/POST /api/knowledge/bases…）──────────────────────────────

/** KnowledgeBase 是一个资料集合。字段名与 Go 侧 knowledge.Base 的 json tag 一致。 */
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

/** KnowledgeStats 是条目状态分布（列表页的「N 条 / M 索引中」）。 */
export interface KnowledgeStats {
  total: number;
  ready: number;
  indexing: number;
  failed: number;
}

/** KnowledgeBaseEntry 是列表项：库元数据 + 统计。 */
export interface KnowledgeBaseEntry extends KnowledgeBase {
  stats: KnowledgeStats;
}

/** KnowledgeEmbedding 是向量索引状态：indexed/total 不等就说明需要重建。 */
export interface KnowledgeEmbedding {
  model?: string;
  dims?: number;
  indexed?: number;
  total?: number;
}

/** KnowledgeItem 是库中的一条资料。列表返回不带全文，只有 size_bytes。 */
export interface KnowledgeItem {
  id: string;
  kb_id: string;
  title: string;
  item_type: string;
  source_path: string;
  relative_path: string;
  content?: string;
  size_bytes: number;
  progress: number;
  status: string;
  error?: string;
  embedding_error?: string;
  created_at?: string;
  updated_at?: string;
}

/** KnowledgeChunk 是知识库里的一个分块；引用来源点击后用它取命中片段原文。 */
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

/** KnowledgeHit 是检索命中的一个片段。 */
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
  source?: string;
  reranked?: boolean;
}

export interface KnowledgeBasesResponse {
  bases: KnowledgeBaseEntry[];
  count: number;
}

export interface KnowledgeItemsResponse {
  items: KnowledgeItem[];
  count: number;
}

export interface KnowledgeSearchResponse {
  hits: KnowledgeHit[];
  count: number;
}

/** KnowledgeBaseDetail 是单个库的详情：元数据 + 嵌入状态。 */
export interface KnowledgeBaseDetail {
  base: KnowledgeBase;
  embedding: KnowledgeEmbedding;
}

/** KnowledgeImportResult 是文件/目录导入的回执。 */
export interface KnowledgeImportResult {
  added: number;
  failed: string[];
  count: number;
  items?: KnowledgeItem[];
}

/** UserInstructions 是个性化指令（AGENTS.md）的读写结果。 */
export interface UserInstructions {
  content: string;
  filePath: string;
  truncated: boolean;
  maxBytes: number;
  fileName: string;
}

/** MCPServerView 是 /api/mcp/servers 的一条服务器视图。 */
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
  state?: string;
  toolCount?: number;
  tools?: string[];
  error?: string;
}

/** PluginMarketplaceItem 是市场里的一条插件。 */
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

// ── shared 契约防漂移 ───────────────────────────────────────────────
// shared/ 里的渲染纯函数（history/stream/status/work-groups）只吃
// shared/contract.ts 声明的字段子集。下面两条断言在编译期强制：
//   1. shared 用到的每个字段名，Message 上必须仍然存在（防重命名/删除）；
//   2. Message 必须仍能赋给 shared 的 Message（防类型收窄）。
// _Assert 的泛型约束会在声明处立即求值，不依赖这些别名被引用，所以
// 即便 future 清理没用到它们，校验也照常生效。
type _Assert<T extends true> = T;

import type { Message as SharedMessage } from '@shared/contract';

export type _SharedKeysCovered = _Assert<
  [Exclude<keyof SharedMessage, keyof Message>] extends [never] ? true : false
>;
export type _MessageAssignable = _Assert<
  Message extends SharedMessage ? true : false
>;
