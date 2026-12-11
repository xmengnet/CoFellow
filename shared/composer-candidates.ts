// 输入框提词器的候选构建（纯函数，Web 与手机两端共用）。
//
// 数据来自三处：本地 app 命令表、/api/skills + /api/commands、/api/sessions
// 与 /api/workspace/files。视觉顺序尽量与桌面一致：/ 面板先命令后技能，
// 空 query 时文件优先。
//
// 这里不做任何渲染与状态管理：候选是「输入 + 数据源」的纯函数结果，
// 面板怎么画由各端决定（Web 是浮层，手机是底部面板）。

import { textScore } from './composer-trigger';

export interface AppCommand {
  name: string;
  description: string;
}

/** app 命令是客户端本地执行的动作，服务端不认识它们。 */
export const APP_COMMANDS: AppCommand[] = [
  { name: 'new', description: '新建任务' },
  { name: 'model', description: '切换模型与思考档位' },
  { name: 'settings', description: '打开设置' },
  { name: 'skills', description: '查看已加载技能' },
  { name: 'stop', description: '停止当前响应' },
  { name: 'clear', description: '清空当前会话上下文（原地，不新建任务）' },
  { name: 'compact', description: '手动压缩当前会话上下文' },
];

/** ParsedAppCommand 是发送侧识别出的本地命令。 */
export interface ParsedAppCommand {
  name: string;
  args: string;
}

/**
 * parseAppCommand 解析发送侧的本机命令。
 *
 * 与桌面 resolveSlashPrompt / webapi expandComposerPrompt 同一首 token 规则：
 * 只看第一个非空白字段；未知名称（插件命令、技能）返回 null，继续交给服务端展开。
 * 手输 `/clear` 也能走本地动作，而不是被服务端当成 app command 拒绝。
 */
export function parseAppCommand(text: string): ParsedAppCommand | null {
  const trimmed = text.trimStart();
  if (!trimmed.startsWith('/')) return null;
  const match = /^(\S+)([\s\S]*)$/.exec(trimmed);
  if (!match) return null;
  const name = match[1].replace(/^\/+/, '').toLowerCase();
  if (!name || !APP_COMMANDS.some((command) => command.name === name)) return null;
  return { name, args: match[2].trim() };
}

export interface CommandCandidate {
  name: string;
  description: string;
  tag: '本地' | '插件';
  appCommand: boolean;
}

export interface SkillCandidate {
  name: string;
  description: string;
  source: string;
}

export interface FileCandidate {
  path: string;
  isDir: boolean;
}

export interface SessionCandidate {
  id: string;
  title: string;
  description: string;
}

/** 候选的数据源形状：只声明真正读到的字段，两端各自的类型都能满足。 */
export interface PluginCommandSource {
  name: string;
  fullName?: string;
  description?: string;
}

export interface SkillSource {
  name: string;
  description?: string;
  source?: string;
  enabled?: boolean;
}

export interface WorkspaceFileSource {
  path: string;
  isDir: boolean;
}

export interface SessionSource {
  id: string;
  title?: string;
  updatedAt?: string;
  workspacePath?: string;
}

function scoreCandidate(query: string, name: string, description: string): number | null {
  if (!query.trim()) return 0;
  const nameScore = textScore(name, query);
  const descriptionScore = textScore(description, query);
  let best: number | null = nameScore;
  if (descriptionScore != null) {
    const withPenalty = descriptionScore + 250;
    if (best == null || withPenalty < best) best = withPenalty;
  }
  return best;
}

/** filterAppCommands 过滤本地命令，保持固定顺序。 */
export function filterAppCommands(
  query: string,
  opts: { hideNew?: boolean } = {},
): CommandCandidate[] {
  const q = query.trim();
  return APP_COMMANDS.filter((command) => {
    // 伙伴主会话里 /new 会绕开 send_to_session 的归属与回报链路，菜单直接不展示。
    if (opts.hideNew && command.name === 'new') return false;
    return scoreCandidate(q, command.name, command.description) != null;
  }).map((command) => ({
    name: command.name,
    description: command.description,
    tag: '本地' as const,
    appCommand: true,
  }));
}

/** filterPluginCommands 过滤插件命令；空 query 保持服务端顺序。 */
export function filterPluginCommands(
  commands: PluginCommandSource[],
  query: string,
): CommandCandidate[] {
  const q = query.trim();
  return commands
    .filter(
      (command) => scoreCandidate(q, command.fullName || command.name, command.description || '') != null,
    )
    .map((command) => ({
      name: command.fullName || command.name,
      description: command.description || '插件命令',
      tag: '插件' as const,
      appCommand: false,
    }));
}

/** filterSkills 只列已启用技能；保持技能目录顺序。 */
export function filterSkills<T extends SkillSource>(skills: T[], query: string): SkillCandidate[] {
  const q = query.trim();
  return skills
    .filter((skill) => skill.enabled)
    .filter((skill) => scoreCandidate(q, skill.name, skill.description || '') != null)
    .map((skill) => ({
      name: skill.name,
      description: skill.description || '',
      source: skill.source || '',
    }));
}

/** filesToCandidates 把服务端扁平条目转成面板行；服务端已排序。 */
export function filesToCandidates<T extends WorkspaceFileSource>(files: T[]): FileCandidate[] {
  const seen = new Set<string>();
  const out: FileCandidate[] = [];
  for (const file of files) {
    if (!file.path || seen.has(file.path)) continue;
    seen.add(file.path);
    out.push({ path: file.path, isDir: file.isDir });
  }
  return out;
}

/**
 * filterSessionsInWorkspace 只保留指定工作区的会话。
 *
 * 对齐原版 @ 面板的 current-workspace 口径（mentions/mentionPanelRouting.ts
 * 的 getSessionMentionWorkspaceScope：@ 收窄、# 放宽）。workspacePath 缺省时
 * 不过滤：草稿没有工作区，列表不能凭空变空。
 */
export function filterSessionsInWorkspace<T extends SessionSource>(
  sessions: T[],
  workspacePath?: string,
): T[] {
  const root = normalizeWorkspacePath(workspacePath);
  if (!root) return sessions;
  return sessions.filter((session) => normalizeWorkspacePath(session.workspacePath) === root);
}

function normalizeWorkspacePath(path?: string): string {
  return (path ?? '').trim().replace(/[\\/]+$/, '');
}

/**
 * filterSessions 排除当前会话，按更新时间倒序，最多 20 条。
 *
 * relativeTime 由调用方注入：两端的时间文案实现各自独立（手机在 time.ts，
 * Web 在 lib/format.ts），这里只负责排序与筛选，不复制一份时间格式化。
 */
export function filterSessions<T extends SessionSource>(
  sessions: T[],
  query: string,
  currentId?: string,
  relativeTime: (iso?: string) => string = () => '',
): SessionCandidate[] {
  const sorted = [...sessions]
    .filter((session) => session.id !== currentId)
    .sort((a, b) => Date.parse(b.updatedAt || '') - Date.parse(a.updatedAt || ''));

  const candidates = sorted.map((session) => ({
    id: session.id,
    title: session.title?.trim() || '未命名任务',
    description: [workspaceName(session.workspacePath), relativeTime(session.updatedAt)]
      .filter(Boolean)
      .join(' · '),
  }));

  const q = query.trim();
  if (!q) return candidates.slice(0, 20);

  const scored = candidates
    .map((candidate) => ({
      candidate,
      score: scoreCandidate(q, candidate.title, candidate.description),
    }))
    .filter((item) => item.score != null)
    .sort((a, b) => (a.score ?? 0) - (b.score ?? 0));

  return scored.slice(0, 20).map((item) => item.candidate);
}

function workspaceName(path: string | undefined): string {
  if (!path) return '';
  const parts = path.split(/[\\/]/).filter(Boolean);
  return parts.length ? parts[parts.length - 1] : '';
}
