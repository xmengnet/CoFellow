import { describe, expect, it } from 'vitest';

import type {
  PluginCommandSource as PluginCommandItem,
  SessionSource as SessionMeta,
  SkillSource as SkillItem,
  WorkspaceFileSource as WorkspaceFileEntry,
} from './composer-candidates';
import {
  APP_COMMANDS,
  filesToCandidates,
  filterAppCommands,
  filterPluginCommands,
  filterSessions,
  filterSessionsInWorkspace,
  filterSkills,
  parseAppCommand,
} from './composer-candidates';

function skill(overrides: Partial<SkillItem>): SkillItem {
  return {
    name: 'skill',
    description: '',
    source: 'user-cofellow',
    enabled: true,
    ...overrides,
  };
}

function session(overrides: Partial<SessionMeta>): SessionMeta {
  return {
    id: 's1',
    title: 'Task',
    updatedAt: '2026-11-30T10:00:00Z',
    ...overrides,
  };
}

describe('APP_COMMANDS', () => {
  it('只包含移动端能执行的动作', () => {
    expect(APP_COMMANDS.map((c) => c.name)).toEqual([
      'new',
      'model',
      'settings',
      'skills',
      'stop',
      'clear',
      'compact',
    ]);
  });
});

describe('filterAppCommands', () => {
  it('空 query 返回固定顺序，query 过滤', () => {
    expect(filterAppCommands('').map((c) => c.name)).toEqual([
      'new',
      'model',
      'settings',
      'skills',
      'stop',
      'clear',
      'compact',
    ]);
    expect(filterAppCommands('set').map((c) => c.name)).toEqual(['settings']);
    expect(filterAppCommands('zzz')).toEqual([]);
  });

  it('伙伴主会话隐藏 /new，其余命令保留', () => {
    expect(filterAppCommands('', { hideNew: true }).map((c) => c.name)).toEqual([
      'model',
      'settings',
      'skills',
      'stop',
      'clear',
      'compact',
    ]);
  });
});

describe('parseAppCommand', () => {
  it('只认首个非空白 token 的本地命令', () => {
    expect(parseAppCommand('/clear')).toEqual({ name: 'clear', args: '' });
    expect(parseAppCommand('  /COMPACT  ')).toEqual({ name: 'compact', args: '' });
    expect(parseAppCommand('/model opus')).toEqual({ name: 'model', args: 'opus' });
    expect(parseAppCommand('hello /clear')).toBeNull();
    expect(parseAppCommand('/unknown')).toBeNull();
    expect(parseAppCommand('/skill args')).toBeNull();
    expect(parseAppCommand('plain text')).toBeNull();
  });
});

describe('filterPluginCommands', () => {
  const commands: PluginCommandItem[] = [
    { name: 'run', fullName: 'ralph:run', description: '跑循环' },
    { name: 'lint', fullName: 'quality:lint', description: '代码检查' },
  ];

  it('按完整命令名匹配并打插件标签', () => {
    expect(filterPluginCommands(commands, 'ralph')).toEqual([
      { name: 'ralph:run', description: '跑循环', tag: '插件', appCommand: false },
    ]);
    expect(filterPluginCommands(commands, '检查').map((c) => c.name)).toEqual(['quality:lint']);
  });
});

describe('filterSkills', () => {
  const skills = [
    skill({ name: 'review', description: '代码审查' }),
    skill({ name: 'pdf', description: 'PDF 处理', source: 'plugin' }),
    skill({ name: 'paused', enabled: false }),
  ];

  it('过滤停用技能并按名称/描述匹配', () => {
    expect(filterSkills(skills, '').map((s) => s.name)).toEqual(['review', 'pdf']);
    expect(filterSkills(skills, '审查').map((s) => s.name)).toEqual(['review']);
    expect(filterSkills(skills, 'paused')).toEqual([]);
  });
});

describe('filesToCandidates', () => {
  it('去重并保留文件/文件夹标记', () => {
    const files: WorkspaceFileEntry[] = [
      { path: 'src', isDir: true },
      { path: 'src/util.go', isDir: false },
      { path: 'src', isDir: true },
    ];
    expect(filesToCandidates(files)).toEqual([
      { path: 'src', isDir: true },
      { path: 'src/util.go', isDir: false },
    ]);
  });
});

describe('filterSessions', () => {
  const sessions = [
    session({ id: 'old', title: '旧任务', updatedAt: '2026-11-29T10:00:00Z' }),
    session({
      id: 'new',
      title: '新任务',
      updatedAt: '2026-11-30T12:00:00Z',
      workspacePath: '/home/me/project',
    }),
    session({ id: 'current', title: '当前' }),
  ];

  it('排除当前会话并按更新时间倒序', () => {
    const got = filterSessions(sessions, '', 'current');
    expect(got.map((s) => s.id)).toEqual(['new', 'old']);
    expect(got[0].description).toContain('project');
  });

  it('query 按标题/描述过滤', () => {
    expect(filterSessions(sessions, '旧', 'current').map((s) => s.id)).toEqual(['old']);
    expect(filterSessions(sessions, 'project', 'current').map((s) => s.id)).toEqual(['new']);
    expect(filterSessions(sessions, 'nope', 'current')).toEqual([]);
  });
});


describe('filterSessionsInWorkspace', () => {
  const sessions = [
    session({ id: 'a', workspacePath: '/home/me/project' }),
    session({ id: 'b', workspacePath: '/home/me/project/' }),
    session({ id: 'c', workspacePath: '/home/me/other' }),
    session({ id: 'd' }),
  ];

  it('只保留同一工作区，忽略尾部分隔符', () => {
    expect(
      filterSessionsInWorkspace(sessions, '/home/me/project').map((s) => s.id),
    ).toEqual(['a', 'b']);
  });

  it('工作区缺省时不过滤', () => {
    expect(filterSessionsInWorkspace(sessions, undefined)).toHaveLength(4);
    expect(filterSessionsInWorkspace(sessions, '  ')).toHaveLength(4);
  });
});
