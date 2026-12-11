// 候选构建已提到 shared/composer-candidates.ts（Web 端要做同一个提词器）。
// 这里保留再导出与本地适配，调用方无需改动。
//
// 唯一的适配点是时间文案：shared 不复制时间格式化，由这里注入手机端的实现。

import {
  filterSessions as sharedFilterSessions,
  type SessionCandidate,
  type SessionSource,
} from '@shared/composer-candidates';
import type { SessionMeta } from '../api/types';
import { formatRelativeTime } from './time';

export type {
  AppCommand,
  CommandCandidate,
  FileCandidate,
  ParsedAppCommand,
  SessionCandidate,
  SkillCandidate,
} from '@shared/composer-candidates';
export {
  APP_COMMANDS,
  filesToCandidates,
  filterAppCommands,
  filterPluginCommands,
  filterSessionsInWorkspace,
  filterSkills,
  parseAppCommand,
} from '@shared/composer-candidates';

/** filterSessions 带上手机端的时间文案实现。 */
export function filterSessions(
  sessions: SessionMeta[],
  query: string,
  currentId?: string,
): SessionCandidate[] {
  return sharedFilterSessions(sessions as SessionSource[], query, currentId, formatRelativeTime);
}
