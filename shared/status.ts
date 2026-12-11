// 输入框上方状态胶囊的纯推导：待办 / 本轮文件变更 / 子智能体。
//
// 数据只来自渲染行里的工具卡（历史 + 流式共用同一结构），不新增接口字段：
//   - 待办：最近一次 TodoWrite 类工具调用里的列表（跨轮保留，直到被新列表覆盖）；
//   - 文件变更：本轮（最后一条 user 之后）成功的写文件工具，按路径去重；
//   - 子智能体：本轮 Agent/Task 工具调用及运行态。
//
// 口径尽量对齐桌面 internal/ui/tool_cards.go 与 turn_file_changes.go。

import { diffStats, isUnifiedDiffText } from './diff';
import type { HistoryRow, ToolView } from './history';
import { mergeSubagentDirectory } from './subagents';

// ── 待办 ─────────────────────────────────────────────────────────────────────

export interface TodoItemView {
  content: string;
  status: string;
}

export interface TodoSummary {
  done: number;
  total: number;
  items: TodoItemView[];
}

/** latestTodos 取最近一次可解析的待办列表（含跨轮的历史列表）。 */
export function latestTodos(rows: HistoryRow[]): TodoSummary | null {
  let latest: TodoItemView[] | null = null;
  for (const row of rows) {
    for (const tool of row.tools ?? []) {
      if (!/todo/i.test(tool.name)) continue;
      const items = parseTodoList(tool.input) ?? parseTodoList(tool.output);
      if (items?.length) latest = items;
    }
  }
  if (!latest) return null;
  const done = latest.filter((item) => item.status === 'completed').length;
  return { done, total: latest.length, items: latest };
}

function parseTodoList(raw: string): TodoItemView[] | null {
  if (!raw?.trim()) return null;
  try {
    const parsed: unknown = JSON.parse(raw);
    const record = parsed && typeof parsed === 'object' ? (parsed as { todos?: unknown }) : null;
    const list = Array.isArray(parsed)
      ? parsed
      : Array.isArray(record?.todos)
        ? record.todos
        : null;
    if (!list) return null;
    const items = list
      .map((value) => {
        const item = value && typeof value === 'object' ? (value as Record<string, unknown>) : {};
        return {
          content: typeof item.content === 'string' ? item.content : '',
          status: typeof item.status === 'string' ? item.status : '',
        };
      })
      .filter((item) => item.content);
    return items.length ? items : null;
  } catch {
    // 流式中的工具入参可能是半截 JSON：等下一次渲染再试。
    return null;
  }
}

// ── 文件变更 ─────────────────────────────────────────────────────────────────

export interface FileChangeView {
  path: string;
  added: number;
  removed: number;
  /** 本轮的 unified diff 正文；有值时手机可点开查看具体改动。 */
  diff?: string;
}

export interface FileChangesSummary {
  count: number;
  added: number;
  removed: number;
  files: FileChangeView[];
}

const WRITE_TOOLS = new Set(['write', 'write_to_file', 'create_file', 'edit', 'apply_patch', 'patch']);

/** currentTurnFileChanges 汇总最后一条 user 之后的写文件工具。 */
export function currentTurnFileChanges(rows: HistoryRow[]): FileChangesSummary | null {
  const start = lastUserRowIndex(rows) + 1;
  const outputs = new Map<string, string>();
  for (let i = start; i < rows.length; i++) {
    for (const tool of rows[i].tools ?? []) {
      if (tool.output) outputs.set(tool.callId, tool.output);
    }
  }

  const byPath = new Map<string, FileChangeView>();
  for (let i = start; i < rows.length; i++) {
    for (const tool of rows[i].tools ?? []) {
      const name = tool.name.toLowerCase();
      if (!WRITE_TOOLS.has(name)) continue;
      // 流式行里 output 可能已挂在工具卡上；历史行则通过 callId 配对。
      const output = tool.output || outputs.get(tool.callId) || '';
      if (!isSuccessfulWrite(name, output)) continue;
      const path = parseWritePath(tool.input, output);
      if (!path) continue;
      const stats = diffStats(output) ?? inputStats(name, tool.input) ?? { added: 0, removed: 0 };
      // 同一路径后来居上：摘要表达本轮结束时的最终结果。
      byPath.set(path, {
        path,
        added: stats.added,
        removed: stats.removed,
        diff: isUnifiedDiffText(output) ? output : undefined,
      });
    }
  }

  if (byPath.size === 0) return null;
  const files = [...byPath.values()].sort((a, b) => a.path.localeCompare(b.path));
  let added = 0;
  let removed = 0;
  for (const file of files) {
    added += file.added;
    removed += file.removed;
  }
  return { count: files.length, added, removed, files };
}

function lastUserRowIndex(rows: HistoryRow[]): number {
  for (let i = rows.length - 1; i >= 0; i--) {
    if (rows[i].kind === 'user') return i;
  }
  return -1;
}

function isSuccessfulWrite(name: string, output: string): boolean {
  const lower = output.trim().toLowerCase();
  if (!lower) return false;
  if (isUnifiedDiffText(output)) return true;
  switch (name) {
    case 'write':
    case 'write_to_file':
    case 'create_file':
      return (
        lower.includes('file successfully written') ||
        lower.includes('successfully wrote') ||
        lower.includes('successfully created')
      );
    case 'edit':
      return lower.includes('successfully edited');
    case 'apply_patch':
    case 'patch':
      return lower.includes('success');
    default:
      return false;
  }
}

function parseWritePath(input: string, output: string): string {
  try {
    const obj = JSON.parse(input) as Record<string, unknown>;
    for (const key of ['file_path', 'filePath', 'path']) {
      const value = obj[key];
      if (typeof value === 'string' && value.trim()) return value.trim();
    }
  } catch {
    /* 半截 JSON 或纯文本参数 */
  }
  // apply_patch 的 *** Update File: / *** Add File: 头
  const patch = /^\*\*\* (?:Update|Add|Delete) File: (.+)$/m.exec(input);
  if (patch?.[1]) return patch[1].trim();
  // 工具输出首行 "--- path"
  const first = output.split('\n', 1)[0];
  if (first?.startsWith('--- ')) return first.slice(4).trim();
  return '';
}

function inputStats(name: string, input: string): { added: number; removed: number } | null {
  let obj: Record<string, unknown>;
  try {
    obj = JSON.parse(input) as Record<string, unknown>;
  } catch {
    return null;
  }
  const countLines = (value: unknown): number => {
    if (typeof value !== 'string' || value === '') return 0;
    return value.split('\n').length;
  };
  if (name === 'edit') {
    const removed = countLines(obj.old_string ?? obj.oldString);
    const added = countLines(obj.new_string ?? obj.newString);
    return added || removed ? { added, removed } : null;
  }
  if (name === 'write' || name === 'write_to_file' || name === 'create_file') {
    const added = countLines(obj.content);
    return added ? { added, removed: 0 } : null;
  }
  return null;
}

// ── 子智能体 ─────────────────────────────────────────────────────────────────

export interface SubagentView {
  /** 展示标题（任务描述 / 类型中文），不再是原始工具名。 */
  name: string;
  status?: string;
  /** 统一状态文案（运行中 / 已完成 / 失败 / 已停止）。 */
  statusText?: string;
  running?: boolean;
  toolCallId?: string;
  childSessionId?: string;
  summary?: string;
}

export interface SubagentSummary {
  total: number;
  running: number;
  items: SubagentView[];
}

/**
 * currentTurnSubagents 汇总本轮 Agent/Task 工具调用。
 *
 * 兼容保留的薄适配层：真正的规则在 shared/subagents（两端标题/状态/保留
 * 口径的唯一来源）。需要 childSessionId / 持久化目录时直接调用
 * mergeSubagentDirectory(rows, apiItems)。
 */
export function currentTurnSubagents(rows: HistoryRow[]): SubagentSummary | null {
  const directory = mergeSubagentDirectory(rows, [], { includeAllEnded: true });
  if (directory.length === 0) return null;
  return {
    total: directory.length,
    running: directory.filter((item) => item.running).length,
    items: directory.map((item) => ({
      name: item.title,
      status: item.status,
      statusText: item.statusText,
      running: item.running,
      toolCallId: item.toolCallId,
      childSessionId: item.childSessionId,
      summary: item.summary,
    })),
  };
}

/** collectToolViews 展平所有行里的工具卡（测试/调试用）。 */
export function collectToolViews(rows: HistoryRow[]): ToolView[] {
  const tools: ToolView[] = [];
  for (const row of rows) tools.push(...(row.tools ?? []));
  return tools;
}
