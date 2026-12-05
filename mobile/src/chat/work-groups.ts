// 过程分组：把一轮里的有序片段折成「单条 / 分组」渲染项。
//
// 对齐原版 ZCode 4.0 的三级结构（docs/ui/conversation-work-hierarchy-spec.md）：
//   轮级「已工作 N」→ 分组级「已执行 N 命令」→ 单条「已执行 <标题>」。
//
// 分组规则（与原版 groupConsecutiveAssistantSummaries 同构）：
//   - 思考与可归类工具（explore / run / change / session）参与合并；
//   - 正文、子智能体、未归类工具是硬边界，遇到立即断开；
//   - 连续可合并项少于 2 条时退化为单条，不画组头。
//
// 纯函数：不碰 React、不碰网络，分组与统计都能用 vitest 钉住。

import type { RowPart, ToolView } from './history';

export type WorkCategory = 'explore' | 'run' | 'change' | 'session';

export interface WorkEntry {
  part: RowPart;
  /** 在原始 parts 里的下标，用作稳定 key。 */
  index: number;
}

export type WorkRenderItem =
  | { kind: 'single'; key: string; entry: WorkEntry }
  | { kind: 'group'; key: string; entries: WorkEntry[] };

/** 工具名归一化：大小写、下划线、连字符都不参与分类。 */
function normalizeToolName(name: string): string {
  return name.toLowerCase().replace(/[^a-z0-9]/g, '');
}

const EXPLORE_TOOLS = new Set([
  'read',
  'readfile',
  'glob',
  'grep',
  'search',
  'webfetch',
  'websearch',
  'listfiles',
  'listdir',
]);

const RUN_TOOLS = new Set(['bash', 'terminal', 'shell', 'execute', 'noderepl']);

const CHANGE_TOOLS = new Set(['write', 'writefile', 'edit', 'editfile', 'applypatch']);

const SESSION_TOOLS = new Set(['todowrite', 'todo']);

/**
 * toolCategory 返回工具的分组类别；null 表示边界（不参与合并）。
 *
 * 子智能体（Agent/Task）、计划模式切换、提问、Workflow 工具都返回 null：
 * 它们不是「过程命令」，塞进「已执行 N 命令」会让用户误以为只是普通命令。
 */
export function toolCategory(name: string): WorkCategory | null {
  const key = normalizeToolName(name);
  if (EXPLORE_TOOLS.has(key)) return 'explore';
  if (RUN_TOOLS.has(key)) return 'run';
  if (CHANGE_TOOLS.has(key)) return 'change';
  if (SESSION_TOOLS.has(key)) return 'session';
  return null;
}

/** isMergeable 判断片段能否进入分组。 */
export function isMergeable(part: RowPart): boolean {
  if (part.kind === 'reasoning') return true;
  if (part.kind === 'tool') return toolCategory(part.tool.name) !== null;
  return false;
}

/**
 * groupWorkParts 把有序片段折成渲染项。
 *
 * key 用片段下标而不是内容：流式增量会不断改写最后一条片段，
 * 下标在整轮内稳定，React 不会因为文本变化重挂组件、丢掉展开态。
 */
export function groupWorkParts(parts: RowPart[]): WorkRenderItem[] {
  const items: WorkRenderItem[] = [];
  let current: WorkEntry[] = [];

  const flush = () => {
    if (current.length === 0) return;
    if (current.length === 1) {
      const entry = current[0];
      items.push({ kind: 'single', key: `p${entry.index}`, entry });
    } else {
      items.push({ kind: 'group', key: `g${current[0].index}`, entries: current });
    }
    current = [];
  };

  parts.forEach((part, index) => {
    if (isMergeable(part)) {
      current.push({ part, index });
      return;
    }
    flush();
    items.push({ kind: 'single', key: `p${index}`, entry: { part, index } });
  });
  flush();
  return items;
}

/** toolTitle 提取单行摘要的主标题：description 优先，其次命令/路径/查询。 */
export function toolTitle(tool: ToolView): string {
  const input = parseInput(tool.input);
  const description = readString(input, 'description');
  if (description) return description;

  const command = readString(input, 'command');
  if (command) return firstLine(command);

  const path = readString(input, 'file_path') || readString(input, 'path');
  if (path) return baseName(path);

  const query =
    readString(input, 'query') ||
    readString(input, 'pattern') ||
    readString(input, 'search_query') ||
    readString(input, 'url') ||
    readString(input, 'prompt');
  if (query) return firstLine(query);

  // 服务端内置工具（web_search / web_fetch）的输入是
  // {kind, action:{type, queries, url}, sources}：关键词在 action 里，
  // 不认这一层的话行标题只会显示工具名。
  const action = readRecord(input, 'action');
  if (action) {
    const queries = action.queries;
    if (Array.isArray(queries) && queries.length) {
      const first = typeof queries[0] === 'string' ? queries[0].trim() : '';
      if (first) return firstLine(first);
    }
    const actionURL = readString(action, 'url');
    if (actionURL) return firstLine(actionURL);
    const page = readRecord(input, 'page');
    if (page) {
      const title = readString(page, 'title') || readString(page, 'url');
      if (title) return firstLine(title);
    }
  }

  return tool.name;
}

/** toolActionLabel 是单行摘要左侧的动作词。 */
export function toolActionLabel(tool: ToolView): string {
  if (tool.status === 'running') return '执行中';
  if (tool.status === 'error' || tool.isError) return '执行失败';
  const category = toolCategory(tool.name);
  if (category === 'explore') return '已探索';
  if (category === 'change') return '已修改';
  return '已执行';
}

/** formatGroupStatistics 生成组头统计文案，顺序与原版一致：探索、执行、修改。 */
export function formatGroupStatistics(entries: WorkEntry[]): string {
  let explore = 0;
  let run = 0;
  let reasoning = 0;
  const files = new Set<string>();

  for (const entry of entries) {
    const part = entry.part;
    if (part.kind === 'reasoning') {
      reasoning += 1;
      continue;
    }
    if (part.kind !== 'tool') continue;
    const category = toolCategory(part.tool.name);
    if (category === 'explore') explore += 1;
    if (category === 'run' || category === 'session') run += 1;
    if (category === 'change') {
      const path = changedPath(part.tool);
      if (path) files.add(path);
      else run += 1;
    }
  }

  const parts: string[] = [];
  if (explore > 0) parts.push(`已探索 ${explore} 项`);
  if (run > 0) parts.push(`已执行 ${run} 命令`);
  if (files.size > 0) parts.push(`已修改 ${files.size} 个文件`);
  if (parts.length === 0) return reasoning > 0 ? '思考' : '过程';
  return parts.join('，');
}

/** groupIconCategory 选组头代表图标：修改 > 执行 > 探索 > 思考。 */
export function groupIconCategory(entries: WorkEntry[]): WorkCategory | 'reasoning' {
  let best: WorkCategory | 'reasoning' = 'reasoning';
  let bestRank = 0;
  const rank: Record<WorkCategory, number> = { change: 3, run: 2, session: 2, explore: 1 };
  for (const entry of entries) {
    if (entry.part.kind !== 'tool') continue;
    const category = toolCategory(entry.part.tool.name);
    if (!category) continue;
    if (rank[category] > bestRank) {
      best = category;
      bestRank = rank[category];
    }
  }
  return best;
}

/** changedPath 取修改类工具的目标路径，用于文件去重计数。 */
function changedPath(tool: ToolView): string {
  const input = parseInput(tool.input);
  return readString(input, 'file_path') || readString(input, 'path');
}

function parseInput(raw: string): Record<string, unknown> | null {
  if (!raw) return null;
  try {
    const value = JSON.parse(raw);
    return value && typeof value === 'object' ? (value as Record<string, unknown>) : null;
  } catch {
    return null;
  }
}

function readRecord(
  input: Record<string, unknown> | null,
  key: string,
): Record<string, unknown> | null {
  if (!input) return null;
  const value = input[key];
  return value && typeof value === 'object' ? (value as Record<string, unknown>) : null;
}

function readString(input: Record<string, unknown> | null, key: string): string {
  if (!input) return '';
  const value = input[key];
  return typeof value === 'string' ? value.trim() : '';
}

function firstLine(text: string): string {
  const line = text.split('\n')[0]?.trim() ?? '';
  return line.length > 80 ? `${line.slice(0, 79)}…` : line;
}

function baseName(path: string): string {
  const normalized = path.replace(/\\/g, '/');
  const index = normalized.lastIndexOf('/');
  return index >= 0 ? normalized.slice(index + 1) : normalized;
}
