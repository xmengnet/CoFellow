// 子智能体展示的唯一来源：状态/类型文案、Agent 入参解析、目录合并。
//
// # 为什么需要这一层
//
// Web、手机、桌面此前各写了一套子智能体的“叫什么、状态怎么措辞、保留多久”：
//   - Web 的胶囊只从本轮工具行推导，标题用原始工具名（Agent/Task），
//     非 running 一律写“已完成”（failed/killed 也这么说）；
//   - 手机从 /api/sessions/{id}/subagents 拉持久目录，文案又是另一套；
//   - 桌面把「运行中 + 本轮已结束的后台子代理」保留在胶囊里。
//
// 结果就是同一条子代理在三个端显示不同的标题、状态词，Web 还看不出失败。
// 这里把规则收成一份纯函数：两端只负责把它渲染成各自的组件。
//
// # 保留规则（与桌面 internal/ui/subagent_directory.go 一致）
//
//   - 运行中（含 pending）：始终在目录里；
//   - 已结束：只保留“本轮”（最后一条 user 之后）派生出来的子代理；
//   - 更早的子代理仍可从对话里的 Agent 工具卡点开（卡片数据来自持久化目录）。
//
// 这样胶囊不会一结束就消失，也不会把整段历史的子代理永久堆在输入框上方。

import type { HistoryRow, ToolView } from './history';
import { toolTitle } from './work-groups';

/** 子智能体展示阶段：比内核状态更贴近文案，且把未知值折叠成 completed。 */
export type SubagentPhase = 'running' | 'pending' | 'completed' | 'failed' | 'killed';

/** 子智能体目录条目：Web/手机的胶囊、面板、工具卡共用这一形状。 */
export interface SubagentDirectoryItem {
  /** 稳定 key：优先 childSessionId，其次 agentId / 父工具调用 ID。 */
  key: string;
  agentId?: string;
  /** 派生它的父级工具调用 ID（用于把目录条目回填到 Agent 工具卡）。 */
  toolCallId?: string;
  /** 只读子会话 ID：有值时 UI 可以打开完整时间线。 */
  childSessionId?: string;
  /** 展示标题：持久化 title → Agent 入参 description → 类型中文。 */
  title: string;
  typeLabel: string;
  phase: SubagentPhase;
  /** 服务端原始状态（running/completed/failed/killed/pending）。 */
  status: string;
  statusText: string;
  running: boolean;
  /** 结束摘要：最终报告首行 / 失败原因；运行中通常为空。 */
  summary: string;
}

/**
 * SubagentApiItem 是 GET /api/sessions/{id}/subagents 的条目形状。
 * 与 webapi 的 SubagentSummary、手机 SubagentListItem 同名同义。
 */
export interface SubagentApiItem {
  agentId?: string;
  childSessionId?: string;
  subagentType?: string;
  title?: string;
  status?: string;
  summary?: string;
  parentToolCallId?: string;
  running?: boolean;
  startedAt?: string;
  endedAt?: string;
}

/** 把内核/服务端状态折叠成展示阶段。 */
export function normalizeSubagentStatus(status?: string): SubagentPhase {
  switch ((status ?? '').trim().toLowerCase()) {
    case 'running':
      return 'running';
    case 'pending':
      return 'pending';
    case 'failed':
      return 'failed';
    case 'killed':
      return 'killed';
    case 'done':
    case 'success':
    case 'completed':
      return 'completed';
    default:
      return 'completed';
  }
}

/** 运行中 / 准备中都算“未结束”。 */
export function isRunningSubagentStatus(status?: string): boolean {
  const phase = normalizeSubagentStatus(status);
  return phase === 'running' || phase === 'pending';
}

/** 统一状态文案；两端禁止再各写一份。 */
export function subagentStatusLabel(status?: string): string {
  switch (normalizeSubagentStatus(status)) {
    case 'running':
      return '运行中';
    case 'pending':
      return '准备中';
    case 'failed':
      return '失败';
    case 'killed':
      return '已停止';
    default:
      return '已完成';
  }
}

/** 统一类型文案（探索 / 代码搜索 / 通用）。 */
export function subagentTypeLabel(type?: string): string {
  switch ((type ?? '').trim().toLowerCase()) {
    case 'explore':
      return '探索';
    case 'code-search':
    case 'codesearch':
    case 'code_search':
      return '代码搜索';
    case 'general-purpose':
    case 'general':
    case 'general_purpose':
      return '通用';
    default:
      return type?.trim() || '子智能体';
  }
}

/** parseAgentInput 解析 Agent 工具的展示字段；入参是 JSON 字符串。 */
export function parseAgentInput(input: string): {
  type: string;
  description: string;
  prompt: string;
} {
  if (!input?.trim()) return { type: '', description: '', prompt: '' };
  try {
    const obj = JSON.parse(input) as Record<string, unknown>;
    const type =
      typeof obj.subagent_type === 'string'
        ? obj.subagent_type
        : typeof obj.subagentType === 'string'
          ? obj.subagentType
          : typeof obj.type === 'string'
            ? obj.type
            : '';
    const description = typeof obj.description === 'string' ? obj.description : '';
    const prompt = typeof obj.prompt === 'string' ? obj.prompt : '';
    return { type: type.trim(), description: description.trim(), prompt: prompt.trim() };
  } catch {
    return { type: '', description: '', prompt: '' };
  }
}

/**
 * subagentReportFromOutput 从 Agent 工具输出里取完整报告。
 *
 * 与桌面 internal/ui/subagent_card.go 的 subagentReport 同口径：
 * hand-back 跳两行头、旧 Report 取 `=== ` 之后、后台启动回执不是结果。
 * 详情页的兜底视图（子会话没有落盘消息时）用它展示报告正文。
 */
export function subagentReportFromOutput(output: string): string {
  const text = output?.trim() ?? '';
  if (!text) return '';
  if (text.startsWith('[Subagent hand-back]')) {
    const lines = text.split('\n');
    // 头部固定两行：来源声明 + 「下面是报告」说明；其余是缩进正文。
    if (lines.length <= 2) return '';
    return lines
      .slice(2)
      .map((line) => line.replace(/^ {2}/, ''))
      .join('\n')
      .trim();
  }
  if (text.startsWith('=== Subagent')) {
    const index = text.indexOf('===\n');
    if (index >= 0) return text.slice(index + 4).trim();
  }
  if (text.includes('launched in background')) return '';
  // 其它格式（错误回执等）按原样展示：宁可多显示，也不要吞掉模型给的内容。
  return text;
}

/**
 * subagentSummaryFromOutput 从 Agent 工具输出里取结束摘要（首行）。
 *
 * 后台启动的回执（`... launched in background`）不是结果，返回空串；
 * 其余格式与桌面 subagentReport 同口径：hand-back 跳两行头、旧 Report 取
 * `=== ` 之后、其它格式取首个非空行。
 */
export function subagentSummaryFromOutput(output: string): string {
  return firstSummaryLine(subagentReportFromOutput(output));
}

/** firstSummaryLine 取首个非空行、去列表符号、超长截断。 */
export function firstSummaryLine(text: string): string {
  const trimmed = text?.trim() ?? '';
  if (!trimmed) return '';
  let line = trimmed;
  for (const candidate of trimmed.split('\n')) {
    const value = candidate.trim();
    if (!value) continue;
    line = value.replace(/^[#\-*•\s]+/, '');
    break;
  }
  const LIMIT = 120;
  return line.length > LIMIT ? `${line.slice(0, LIMIT)}…` : line.trim();
}

/** 从工具状态推断阶段：历史行没有结构化状态，只能按输出/错误推断。 */
function phaseOfTool(tool: ToolView): SubagentPhase {
  if (tool.status === 'running') return 'running';
  if (tool.status === 'error' || tool.isError) return 'failed';
  if (tool.status === 'done') return 'completed';
  // 历史行：有输出即视为父级调用已完成；后台子代理的真实终态由目录覆盖。
  return tool.output ? 'completed' : 'completed';
}

function lastUserRowIndex(rows: HistoryRow[]): number {
  for (let i = rows.length - 1; i >= 0; i--) {
    if (rows[i].kind === 'user') return i;
  }
  return -1;
}

function isSubagentTool(name: string): boolean {
  const key = name.trim().toLowerCase();
  return key === 'agent' || key === 'task';
}

function directoryKey(parts: {
  childSessionId?: string;
  agentId?: string;
  toolCallId?: string;
  title: string;
}): string {
  // 没有稳定 ID 时退回标题；调用方用 seenKeys 去重。绝不随机生成 key——
  // 随机 key 会让渲染层的 key 每帧变化，组件被反复重挂。
  return parts.childSessionId || parts.agentId || parts.toolCallId || parts.title;
}

interface MergeOptions {
  /**
   * includeAllEnded：把目录里所有已结束项也列出来（用于“全部历史”目录）。
   * 默认 false —— 只保留运行中 + 本轮已结束，避免胶囊永久堆叠。
   */
  includeAllEnded?: boolean;
}

/**
 * mergeSubagentDirectory 把「本轮工具行」与「持久化目录」合并成统一条目。
 *
 * 运行中始终保留；已结束默认只保留本轮（最后一条 user 之后）派生的；
 * 持久化目录负责补齐 title / summary / childSessionId / 真实终态。
 * 输出按「运行中在前」排序，其余保持原有先后。
 */
export function mergeSubagentDirectory(
  rows: HistoryRow[],
  apiItems: readonly SubagentApiItem[] = [],
  options: MergeOptions = {},
): SubagentDirectoryItem[] {
  const start = lastUserRowIndex(rows) + 1;
  const currentTools: ToolView[] = [];
  for (let i = start; i < rows.length; i++) {
    for (const tool of rows[i].tools ?? []) {
      if (isSubagentTool(tool.name)) currentTools.push(tool);
    }
  }

  const byCall = new Map<string, SubagentApiItem>();
  for (const item of apiItems) {
    if (item.parentToolCallId) byCall.set(item.parentToolCallId, item);
  }

  const items: SubagentDirectoryItem[] = [];
  const seenCalls = new Set<string>();
  const seenKeys = new Set<string>();
  const push = (item: SubagentDirectoryItem) => {
    if (seenKeys.has(item.key)) return;
    seenKeys.add(item.key);
    items.push(item);
  };

  for (const tool of currentTools) {
    seenCalls.add(tool.callId);
    const api = byCall.get(tool.callId);
    const { type, description } = parseAgentInput(tool.input);
    const status = api?.status ?? phaseOfTool(tool);
    const phase = normalizeSubagentStatus(status);
    const running = api?.running ?? (phase === 'running' || phase === 'pending');
    // 已结束的前台子代理在父轮内同步返回、结果内联在 Agent 卡上，不需要在胶囊
    // 里再留一份（与桌面 isBackgroundSubagentCard 同口径）。目录用途（工具卡匹配）
    // 走 subagentDirectoryFromApi，不受这里影响。
    const background = /launched in background/i.test(tool.output);
    if (!running && !background && !options.includeAllEnded) continue;
    const typeLabel = subagentTypeLabel(api?.subagentType ?? type);
    const toolCallId = tool.callId;
    const title =
      (api?.title ?? '').trim() ||
      toolTitle(tool) ||
      description ||
      (typeLabel === '子智能体' ? '子代理' : typeLabel);
    push({
      key: directoryKey({
        childSessionId: api?.childSessionId,
        agentId: api?.agentId,
        toolCallId,
        title,
      }),
      agentId: api?.agentId,
      toolCallId,
      childSessionId: api?.childSessionId,
      title,
      typeLabel,
      phase,
      status,
      statusText: subagentStatusLabel(status),
      running,
      summary: (api?.summary ?? '').trim() || subagentSummaryFromOutput(tool.output),
    });
  }

  // 持久化目录里“运行中但本轮工具行还没有”的子代理（跨轮存活 / 冷加载补齐）。
  for (const api of apiItems) {
    const call = api.parentToolCallId;
    if (call && seenCalls.has(call)) continue;
    const running = api.running ?? isRunningSubagentStatus(api.status);
    if (!running && !options.includeAllEnded) continue;
    const typeLabel = subagentTypeLabel(api.subagentType);
    const title = (api.title ?? '').trim() || typeLabel;
    push({
      key: directoryKey({
        childSessionId: api.childSessionId,
        agentId: api.agentId,
        toolCallId: call,
        title,
      }),
      agentId: api.agentId,
      toolCallId: call,
      childSessionId: api.childSessionId,
      title,
      typeLabel,
      phase: normalizeSubagentStatus(api.status),
      status: api.status ?? (running ? 'running' : 'completed'),
      statusText: subagentStatusLabel(api.status),
      running,
      summary: (api.summary ?? '').trim(),
    });
  }

  return items.sort((left, right) => Number(right.running) - Number(left.running));
}

/**
 * subagentDirectoryFromApi 把持久化目录条目直接折成展示条目（不做轮次过滤）。
 *
 * 用途：工具卡按父工具调用 ID 查匹配项（终态/摘要/childSessionId）。
 * 胶囊需要轮次过滤时走 mergeSubagentDirectory。
 */
export function subagentDirectoryFromApi(
  apiItems: readonly SubagentApiItem[] = [],
): SubagentDirectoryItem[] {
  const items: SubagentDirectoryItem[] = [];
  for (const api of apiItems) {
    const running = api.running ?? isRunningSubagentStatus(api.status);
    const typeLabel = subagentTypeLabel(api.subagentType);
    const title = (api.title ?? '').trim() || typeLabel;
    items.push({
      key: directoryKey({
        childSessionId: api.childSessionId,
        agentId: api.agentId,
        toolCallId: api.parentToolCallId,
        title,
      }),
      agentId: api.agentId,
      toolCallId: api.parentToolCallId,
      childSessionId: api.childSessionId,
      title,
      typeLabel,
      phase: normalizeSubagentStatus(api.status),
      status: api.status ?? (running ? 'running' : 'completed'),
      statusText: subagentStatusLabel(api.status),
      running,
      summary: (api.summary ?? '').trim(),
    });
  }
  return items.sort((left, right) => Number(right.running) - Number(left.running));
}

/** 胶囊摘要：总数 / 运行中数。空目录返回 null（胶囊不渲染）。 */
export function subagentCapsule(items: readonly SubagentDirectoryItem[]): {
  total: number;
  running: number;
  items: SubagentDirectoryItem[];
} | null {
  if (items.length === 0) return null;
  return {
    total: items.length,
    running: items.filter((item) => item.running).length,
    items: [...items],
  };
}

/** 胶囊文案：有运行中任务时带“M 运行中”，否则只报总数。 */
export function subagentChipText(summary: { total: number; running: number }): string {
  return summary.running > 0 ? `子智能体 ${summary.total} · ${summary.running} 运行中` : `子智能体 ${summary.total}`;
}
