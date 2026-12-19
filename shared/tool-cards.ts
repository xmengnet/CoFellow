// 工具卡片的**数据模型**：把一条 ToolView 折成「画什么」，而不是「怎么画」。
//
// # 为什么需要这一层
//
// 手机端（work-items.tsx）与 Web 端（ToolCallRow.tsx）各自维护了一套
// 「这个工具叫什么、参数取哪个字段、状态怎么措辞」的规则：
//
//   - Web 的 TOOL_DISPLAY 手写了 19 项映射，参数键另一张表；
//   - 手机端虽用 shared/work-groups 的 toolCategory，标题与详情又各写一份；
//   - 同一工具在两端的措辞已经不同（Web「执行命令」vs 手机「已执行」）。
//
// 用户的要求是「多端一致，写一个功能能多端共享」。所以把这些规则收在一处：
// 两端都读同一份模型，只负责把它渲染成各自的组件。
//
// # 边界：模型只描述信息，不描述观感
//
// 这里不出现圆角、间距、折叠方式、图标。手机是三级折叠（轮 → 组 → 单条），
// Web 现在也是；但「组怎么排」由 shared/work-groups 决定，
// 「单条长什么样」由各端渲染。这样换个端不用重写规则，也不会把 DOM 结构
// 带进手机端。

import type { ToolView } from './history';
import { toolCategory, toolTitle } from './work-groups';
import { hostOf, parseSearchOutput } from './tool-search-card';
import {
  parseAgentInput,
  subagentReportFromOutput,
  subagentStatusLabel,
  subagentSummaryFromOutput,
  subagentTypeLabel,
  type SubagentDirectoryItem,
} from './subagents';

/** ToolCardKind 决定用哪种卡片渲染。 */
export type ToolCardKind = 'search' | 'fetch' | 'bash' | 'file' | 'agent' | 'generic';

/** ToolCardStatus 是展示用的状态（比内核的三种更贴近文案）。 */
export type ToolCardStatus = 'running' | 'error' | 'done';

export interface ToolCardBase {
  kind: ToolCardKind;
  /** 稳定 key：流式增量会不断改写最后一条，用 callId 才不会重挂组件。 */
  key: string;
  /** 工具原名（用于 title 属性与调试）。 */
  name: string;
  status: ToolCardStatus;
  /** 标题旁的耗时文案；缺失为空串（不显示）。 */
  durationText: string;
  /** 展开后要展示的输出正文（已按需截断）。 */
  output: string;
  /** 分组类别，供上层统计「已探索 N / 已执行 N」。 */
  category: 'explore' | 'run' | 'change' | 'session' | null;
}

/** 联网搜索卡。 */
export interface SearchCard extends ToolCardBase {
  kind: 'search';
  /** 查询词：优先取工具输入，解析不出时回落输出里的标题行。 */
  query: string;
  source: string;
  notice: string;
  results: Array<{ title: string; url: string; snippet: string; host: string }>;
  /** 结果条数，供「N 条」标签。 */
  count: number;
}

/** 网页抓取卡。 */
export interface FetchCard extends ToolCardBase {
  kind: 'fetch';
  url: string;
  host: string;
  /** 页面标题；取不到时回落 url。 */
  pageTitle: string;
}

/** 命令执行卡。 */
export interface BashCard extends ToolCardBase {
  kind: 'bash';
  command: string;
  /** 状态文案：执行中 / 失败 / 完成。 */
  statusText: string;
}

/** 文件读写卡。 */
export interface FileCard extends ToolCardBase {
  kind: 'file';
  /** 读 / 写 / 改。 */
  action: string;
  /** 完整路径（用于 title 与复制）。 */
  path: string;
  /** 文件名（标题右侧显示）。 */
  fileName: string;
  /** 目录（弱色显示）。 */
  dir: string;
}

/** 其余工具的统一卡。 */
export interface GenericCard extends ToolCardBase {
  kind: 'generic';
  /** 动作词，如「已执行」「已探索」。 */
  action: string;
  /** 主标题：参数摘要或工具名。 */
  title: string;
  /** 副标题：剩余参数（可为空）。 */
  param: string;
  /** 是否有可展开的详情。 */
  expandable: boolean;
}

/** 子智能体卡：Agent/Task 工具调用的专属展示。 */
export interface AgentCard extends ToolCardBase {
  kind: 'agent';
  /** 任务名：持久化 title → 入参 description → 类型中文。 */
  title: string;
  /** 类型中文：探索 / 代码搜索 / 通用。 */
  typeLabel: string;
  /** 状态文案：运行中 / 已完成 / 失败 / 已停止。 */
  statusText: string;
  /** 结束摘要：最终报告首行 / 失败原因（运行中为空）。 */
  summary: string;
  /** 后台启动形态：结果靠完成通知回投。 */
  background: boolean;
  running: boolean;
  /** 只读子会话 ID：有值时卡片可点开完整时间线。 */
  childSessionId?: string;
  /** 任务提示词（Agent 入参 prompt）：详情兜底视图展示「任务」。 */
  prompt?: string;
  /** 完整报告（工具输出）：子会话没有落盘消息时兜底展示。 */
  report?: string;
}

export type ToolCard = SearchCard | FetchCard | BashCard | FileCard | AgentCard | GenericCard;

/** 输出正文的截断上限（展开时用）。 */
const OUTPUT_LIMIT = 8000;
/** 参数摘要的截断上限（行内用）。 */
const PARAM_LIMIT = 72;

/** 文件类工具的参数键。 */
const FILE_KEYS = ['file_path', 'path', 'filename'];

function truncate(value: string, max: number): string {
  if (value.length <= max) return value;
  return `${value.slice(0, max)}…`;
}

/**
 * formatToolDuration 与两端既有口径一致：<1s 用 ms，否则用 x.xs。
 *
 * 不采用「持续了 N 秒」那种自然语言：卡片行本来就窄，数字更省地方。
 */
export function formatToolDuration(ms?: number): string {
  if (ms == null || ms < 0) return '';
  if (ms < 1000) return `${Math.max(1, Math.round(ms))}ms`;
  return `${(ms / 1000).toFixed(1)}s`;
}

/** parseInput 把 ToolView.input（JSON 字符串）解析成对象；失败时返回 null。 */
function parseInput(input: string): Record<string, unknown> | null {
  if (!input) return null;
  try {
    const value = JSON.parse(input);
    return value && typeof value === 'object' && !Array.isArray(value)
      ? (value as Record<string, unknown>)
      : null;
  } catch {
    // 不是 JSON（bash 的历史参数就是裸命令串）：交给调用方当字符串用。
    return null;
  }
}

/** readString 从对象里读一个非空字符串字段。 */
function readString(obj: Record<string, unknown> | null, key: string): string {
  if (!obj) return '';
  const value = obj[key];
  return typeof value === 'string' ? value.trim() : '';
}

/** firstLine 取第一行：多行命令在行内显示会把布局撑开。 */
function firstLine(value: string): string {
  const index = value.indexOf('\n');
  return index >= 0 ? value.slice(0, index).trim() : value.trim();
}

/** baseName 从路径取文件名（两端都有等价实现，这里只为了不依赖平台）。 */
function baseName(path: string): string {
  const parts = path.split(/[\\/]/).filter(Boolean);
  return parts.length ? parts[parts.length - 1] : path;
}

/** statusOf 把内核状态 + isError 折成展示状态。 */
function statusOf(tool: ToolView): ToolCardStatus {
  if (tool.status === 'running') return 'running';
  if (tool.status === 'error' || tool.isError) return 'error';
  return 'done';
}

/** statusTextOf 是状态文案（两端此前各自措辞，这里统一）。 */
function statusTextOf(status: ToolCardStatus): string {
  if (status === 'running') return '执行中';
  if (status === 'error') return '执行失败';
  return '已完成';
}

/** actionLabelOf 是单条摘要左侧的动作词（与 shared/work-groups 同口径）。 */
function actionLabelOf(tool: ToolView, category: ToolCardBase['category']): string {
  if (tool.status === 'running') return '执行中';
  if (tool.status === 'error' || tool.isError) return '执行失败';
  if (category === 'explore') return '已探索';
  if (category === 'change') return '已修改';
  return '已执行';
}

/** cardBase 构造所有卡片共享的字段。 */
function cardBase(tool: ToolView): ToolCardBase {
  const output = truncate(tool.output || (tool.isError ? tool.output : ''), OUTPUT_LIMIT);
  return {
    kind: 'generic',
    key: tool.callId,
    name: tool.name,
    status: statusOf(tool),
    durationText: formatToolDuration(tool.durationMs),
    output,
    category: toolCategory(tool.name),
  };
}

/**
 * buildAgentCard 构造子智能体卡。
 *
 * match 是可选的持久化目录条目：有它时用真实终态与摘要覆盖工具行状态——
 * 后台子代理的父级工具早已 `done`（只回了一句 launched in background），
 * 只看工具状态会把仍在跑/失败的子代理显示成“已完成”。
 */
export function buildAgentCard(tool: ToolView, match?: SubagentDirectoryItem | null): AgentCard {
  const base = cardBase(tool);
  const input = parseInput(tool.input);
  const parsed = parseAgentInput(tool.input);
  const typeRaw =
    readString(input, 'subagent_type') || readString(input, 'subagentType') || parsed.type;
  const typeLabel = subagentTypeLabel(typeRaw);
  const fallbackStatus =
    base.status === 'running' ? 'running' : base.status === 'error' ? 'failed' : undefined;
  const prompt = parsed.prompt;
  const report = subagentReportFromOutput(tool.output);
  return {
    ...base,
    kind: 'agent',
    title: (match?.title ?? '').trim() || parsed.description || toolTitle(tool) || typeLabel,
    typeLabel,
    statusText: match?.statusText ?? subagentStatusLabel(fallbackStatus),
    summary: (match?.summary ?? '').trim() || subagentSummaryFromOutput(tool.output),
    background: /launched in background/i.test(tool.output || ''),
    running: match?.running ?? base.status === 'running',
    ...(match?.childSessionId ? { childSessionId: match.childSessionId } : {}),
    ...(prompt ? { prompt } : {}),
    ...(report ? { report } : {}),
  };
}

/**
 * buildToolCard 把一条工具视图折成卡片模型。
 *
 * 分派顺序与两端既有行为一致：联网类 → 命令 → 文件 → 子智能体 → 其余。
 * 判断依据只用工具名与输入，不看输出内容（输出可能还没到）。
 * subagent 是本条工具在持久化目录里的匹配项（Agent/Task 用）。
 */
export function buildToolCard(
  tool: ToolView,
  subagent?: SubagentDirectoryItem | null,
): ToolCard {
  const base = cardBase(tool);
  const status = base.status;
  const output = base.output;
  const input = parseInput(tool.input);
  const nameKey = tool.name.toLowerCase().replace(/[^a-z0-9]/g, '');

  // 子智能体：标题/类型/终态/摘要统一由 shared/subagents 给出。
  if (nameKey === 'agent' || nameKey === 'task') {
    return buildAgentCard(tool, subagent);
  }

  // 联网类：解析输出决定是搜索卡还是抓取卡。
  if (nameKey === 'websearch' || nameKey === 'webfetch' || nameKey === 'fetch') {
    const parsed = parseSearchOutput(output);
    if (nameKey === 'websearch') {
      const query = readString(input, 'query') || parsed.query;
      return {
        ...base,
        kind: 'search',
        query,
        source: parsed.source,
        notice: parsed.notice,
        results: parsed.items.map((item) => ({
          ...item,
          host: hostOf(item.url),
        })),
        count: parsed.items.length,
      };
    }
    const url = readString(input, 'url') || parsed.pageURL;
    return {
      ...base,
      kind: 'fetch',
      url,
      host: hostOf(url),
      pageTitle: parsed.pageTitle || url,
    };
  }

  // 命令执行。
  if (nameKey === 'bash' || nameKey === 'terminal' || nameKey === 'shell' || nameKey === 'execute') {
    return {
      ...base,
      kind: 'bash',
      command: firstLine(readString(input, 'command')) || firstLine(tool.input),
      statusText: statusTextOf(status),
    };
  }

  // 文件读写改。
  const filePath = FILE_KEYS.map((key) => readString(input, key)).find(Boolean) ?? '';
  if (filePath && (base.category === 'change' || base.category === 'explore')) {
    const action = base.category === 'change' ? writeActionOf(nameKey) : '查阅';
    return {
      ...base,
      kind: 'file',
      action,
      path: filePath,
      fileName: baseName(filePath),
      dir: filePath.slice(0, Math.max(0, filePath.length - baseName(filePath).length)).replace(/[\\/]+$/, ''),
    };
  }

  // 其余：标题用 shared 的 toolTitle（它认 description/command/path/query
  // 以及服务端内置工具的 action 嵌套结构），参数取剩余部分。
  const title = toolTitle(tool);
  const param = truncate(remainingParam(input, title), PARAM_LIMIT);
  const expandable = Boolean(tool.input || output);

  return {
    ...base,
    kind: 'generic',
    action: actionLabelOf(tool, base.category),
    title,
    param,
    expandable,
  };
}

/** writeActionOf 给出文件类工具的动作词。 */
function writeActionOf(nameKey: string): string {
  if (nameKey === 'write' || nameKey === 'writefile') return '写入';
  if (nameKey === 'applypatch') return '应用补丁';
  return '编辑';
}

/**
 * remainingParam 找出「没被标题用掉」的那部分参数，避免行内重复同一段文字。
 *
 * 例如 read 的标题是文件名，副标题就没必要再把整个路径念一遍。
 */
function remainingParam(input: Record<string, unknown> | null, usedInTitle: string): string {
  if (!input) return '';
  const candidates = [
    'command',
    'file_path',
    'path',
    'query',
    'pattern',
    'url',
    'description',
    'prompt',
  ];
  for (const key of candidates) {
    const value = readString(input, key);
    if (!value) continue;
    const line = firstLine(value);
    if (line === usedInTitle) continue;
    return line;
  }
  // 没有可读的字符串字段时，把对象序列化出来（受 PARAM_LIMIT 限制）。
  try {
    const json = JSON.stringify(input, null, 2);
    return json === '{}' ? '' : json;
  } catch {
    return '';
  }
}
