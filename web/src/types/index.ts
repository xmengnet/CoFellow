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

export interface ConversationTurn {
  id: string;
  role: 'user' | 'assistant';
  createdAt?: string;
  text: string;
  reasoning?: string;
  toolSteps: ToolStepItem[];
  isStreaming?: boolean;
  // messageIndex 是用户消息在原始 messages 数组中的下标（仅 user 回合有），
  // 用于「编辑重发」时调用 /truncate 精确定位截断点。
  messageIndex?: number;
}

export interface PendingInteraction {
  type: 'permission' | 'question' | 'plan-approval';
  requestId: string;
  sessionId?: string;
  toolName?: string;
  risk?: string;
  reason?: string;
  input?: any;
  questions?: Array<{
    question: string;
    header?: string;
    multiSelect?: boolean;
    options?: Array<{
      label: string;
      description?: string;
    }>;
  }>;
  plan?: string;
  allowedPrompts?: any[];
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
}

export type EventKind =
  | 'turn.started'
  | 'step.started'
  | 'reasoning.delta'
  | 'text.delta'
  | 'tool.start'
  | 'tool.end'
  | 'permission.asked'
  | 'question.asked'
  | 'plan.approval.asked'
  // 交互结算：与 asked 成对出现，按 requestId 撤掉对应卡片。
  // 缺这三个类型，Web 只能「加」不能「减」，PC 答复后卡片永远挂着。
  | 'permission.settled'
  | 'question.settled'
  | 'plan.approval.settled'
  | 'turn.finished'
  // 上下文压缩提示：用户必须知道模型上下文被压缩过，
  // 否则会误以为「历史丢了 / 它忘了刚才说的话」。
  | 'context.compacted';

export interface TurnEvent {
  sessionId: string;
  turnId: string;
  seq: number;
  at: string;
  kind: EventKind;
  payload: any;
}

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
// 注意：internal/usage 的结构体没有 json tag，字段按 Go 导出名序列化。
export interface UsageSummary {
  TotalTokens: number;
  InputTokens: number;
  OutputTokens: number;
  CacheHitRate: number;
  TotalSessions: number;
  TotalTurns: number;
  ToolCallCount: number;
  ToolErrorRate: number;
  ActiveDays: number;
  CurrentStreakDays: number;
  LongestStreakDays: number;
  PeakDayTokens: number;
  LongestSessionMs: number;
  AvgTurnDurationMs: number;
  FavoriteModel?: { ModelID: string; Tokens: number; Input: number; Output: number; Requests: number } | null;
}

export interface UsageHeatmapCell {
  Date: string;
  Level: number;
  Tokens: number;
  Turns: number;
  ToolCalls: number;
  Empty: boolean;
}

export interface UsageHeatmapWeek {
  WeekIndex: number;
  Days: UsageHeatmapCell[];
}

export interface UsageModel {
  ModelID: string;
  Tokens: number;
  Input: number;
  Output: number;
  Requests: number;
}

export interface UsageTool {
  Name: string;
  Calls: number;
  Errors: number;
  TotalTimeMs: number;
}

export interface UsageSnapshot {
  Range: '7d' | '30d' | 'all';
  TimeZone: string;
  GeneratedAt: string;
  Summary: UsageSummary;
  Heatmap: {
    StartDate: string;
    EndDate: string;
    MaxTokens: number;
    Weeks: UsageHeatmapWeek[];
  };
  DailyModelUsage: Array<{
    Date: string;
    Models: Array<{ ModelID: string; Tokens: number }>;
    Total: number;
  }>;
  Models: UsageModel[];
  Tools: UsageTool[];
  HasEstimated: boolean;
  HasData: boolean;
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
  // disabled / out_of_scope；缺失表示运行时还没处理这条配置。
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

// 辅助函数：安全提取消息中的纯文本字符串
export function extractMessageText(content: any): string {
  if (!content) return '';
  if (typeof content === 'string') return content;
  if (typeof content === 'object') {
    if (typeof content.text === 'string') return content.text;
    if (Array.isArray(content)) {
      return content
        .map((b) => (typeof b === 'string' ? b : b?.text || ''))
        .filter(Boolean)
        .join('\n');
    }
    if (Array.isArray(content.blocks)) {
      return content.blocks
        .map((b: any) => (typeof b === 'string' ? b : b?.text || ''))
        .filter(Boolean)
        .join('\n');
    }
  }
  return String(content);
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

// 核心回合聚合算法：将历史流水消息聚合成 LobeHub 级 Turn（问答回合组）
export function aggregateMessagesIntoTurns(
  messages: ModelMessage[],
  streamingMessage: ModelMessage | null
): ConversationTurn[] {
  const turns: ConversationTurn[] = [];
  let currentAssistantTurn: ConversationTurn | null = null;

  const pushCurrentAssistant = () => {
    if (currentAssistantTurn) {
      // 只有包含文本、思考或工具步骤时才推入
      if (
        currentAssistantTurn.text.trim() ||
        currentAssistantTurn.reasoning ||
        currentAssistantTurn.toolSteps.length > 0 ||
        currentAssistantTurn.isStreaming
      ) {
        turns.push(currentAssistantTurn);
      }
      currentAssistantTurn = null;
    }
  };

  for (let i = 0; i < messages.length; i++) {
    const msg = messages[i];

    // 忽略 system 提示词
    if (msg.role === 'system') continue;

    if (msg.role === 'user') {
      // synthetic 是宿主注入的模型专用提示（截图回灌、记忆索引增量公告），
      // 不属于用户输入，不画气泡也不切断助手回合。
      if (msg.synthetic) continue;
      const text = extractMessageText(msg.content);
      // 中断标记是持久化给底层大模型的上下文提示，不应作为独立用户气泡渲染给用户
      if (text.trim() === '[Request interrupted by user]') {
        continue;
      }
      // 遇到用户消息，先收尾前面的 Assistant 回合
      pushCurrentAssistant();

      turns.push({
        id: msg.id || `user_${i}`,
        role: 'user',
        createdAt: msg.createdAt,
        text: text,
        toolSteps: [],
        messageIndex: i,
      });
      continue;
    }

    if (msg.role === 'assistant') {
      if (!currentAssistantTurn) {
        currentAssistantTurn = {
          id: msg.id || `assistant_${i}`,
          role: 'assistant',
          createdAt: msg.createdAt,
          text: '',
          reasoning: msg.reasoning || '',
          toolSteps: [],
        };
      }

      const txt = extractMessageText(msg.content);
      if (txt) {
        currentAssistantTurn.text = currentAssistantTurn.text
          ? `${currentAssistantTurn.text}\n\n${txt}`
          : txt;
      }
      if (msg.reasoning) {
        currentAssistantTurn.reasoning =
          (currentAssistantTurn.reasoning || '') + msg.reasoning;
      }

      // 如果带有 toolCalls，加入 steps
      if (msg.toolCalls && msg.toolCalls.length > 0) {
        for (const tc of msg.toolCalls) {
          const callId = tc.callId || tc.id || `call_${currentAssistantTurn.toolSteps.length}`;
          currentAssistantTurn.toolSteps.push({
            id: callId,
            name: tc.name,
            input: tc.input,
            output: tc.output,
            status: tc.output ? 'success' : 'running',
          });
        }
      }
      continue;
    }

    if (msg.role === 'tool') {
      // 工具执行结果消息，回填到当前 AssistantTurn 对应 toolStep
      if (!currentAssistantTurn) {
        currentAssistantTurn = {
          id: `assistant_tool_${i}`,
          role: 'assistant',
          createdAt: msg.createdAt,
          text: '',
          toolSteps: [],
        };
      }

      const outText = extractMessageText(msg.content);
      const targetStep = currentAssistantTurn.toolSteps.find(
        (s) => s.id === msg.toolCallId
      );

      if (targetStep) {
        targetStep.output = outText;
        targetStep.status = 'success';
      } else {
        currentAssistantTurn.toolSteps.push({
          id: msg.toolCallId || `tool_${i}`,
          name: 'tool',
          input: null,
          output: outText,
          status: 'success',
        });
      }
      continue;
    }
  }

  // 推入收尾的 Assistant 回合
  pushCurrentAssistant();

  // 若当前正在流式生成，将流式消息合并到最新或新建的 Assistant 回合
  if (streamingMessage) {
    const streamTxt = extractMessageText(streamingMessage.content);
    const streamToolSteps: ToolStepItem[] = (streamingMessage as any).toolCalls || [];

    turns.push({
      id: 'streaming_turn',
      role: 'assistant',
      createdAt: streamingMessage.createdAt,
      text: streamTxt,
      reasoning: streamingMessage.reasoning,
      toolSteps: streamToolSteps,
      isStreaming: true,
    });
  }

  return turns;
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
