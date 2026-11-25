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
  updatedAt: string;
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
  createdAt?: string;
  reasoning?: string;
  durationMs?: number;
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

export interface ModelInfo {
  id: string;
  name: string;
  contextWindow?: number;
  maxOutputTokens?: number;
  supportsVision?: boolean;
  supportsTools?: boolean;
  reasoningLevels?: string[];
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
  reasoningLevels: string[];
}

export interface SkillInfo {
  name: string;
  description: string;
  path?: string;
  scope?: string;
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

export interface AutomationItem {
  id: string;
  title: string;
  prompt: string;
  recurring: boolean;
  delay_minutes?: number;
  interval_minutes?: number;
  cron?: string;
  max_runs?: number;
  run_count: number;
  next_run: string;
  last_run?: string | null;
  last_output?: string;
  last_error?: string;
  status: AutomationStatus;
  created_at: string;
  permission_mode?: string;
  workspace_path?: string;
  session_id?: string;
  origin_session_id?: string;
  timeout_minutes?: number;
}

export interface AutomationCreateOptions {
  title: string;
  prompt: string;
  recurring: boolean;
  delay_minutes?: number;
  interval_minutes?: number;
  max_runs?: number;
  permission_mode?: string;
  workspace_path?: string;
  timeout_minutes?: number;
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
  command: string;
  args?: string[];
  envKeys?: string[];
  disabled: boolean;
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
  isRepo: boolean;
  diff: string;
  file?: string;
  workspacePath?: string;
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
