// 过程分组的回归测试：分组边界、统计口径与单条标题是最容易写错的三处。

import { describe, expect, it } from 'vitest';

import type { RowPart, ToolView } from './history';
import {
  formatGroupStatistics,
  groupIconCategory,
  groupWorkParts,
  toolActionLabel,
  toolCategory,
  toolTitle,
} from './work-groups';

function tool(name: string, input: Record<string, unknown> = {}, extra: Partial<ToolView> = {}): ToolView {
  return {
    callId: `${name}-${Math.random().toString(36).slice(2, 8)}`,
    name,
    input: JSON.stringify(input),
    output: '',
    isError: false,
    ...extra,
  };
}

function toolPart(name: string, input: Record<string, unknown> = {}): RowPart {
  return { kind: 'tool', tool: tool(name, input) };
}

describe('toolCategory', () => {
  it('按工具名归类，大小写与下划线不敏感', () => {
    expect(toolCategory('Read')).toBe('explore');
    expect(toolCategory('read_file')).toBe('explore');
    expect(toolCategory('WebSearch')).toBe('explore');
    expect(toolCategory('Bash')).toBe('run');
    expect(toolCategory('node-repl')).toBe('run');
    expect(toolCategory('Edit')).toBe('change');
    expect(toolCategory('TodoWrite')).toBe('session');
  });

  it('子智能体、计划模式与未知工具是边界', () => {
    expect(toolCategory('Agent')).toBeNull();
    expect(toolCategory('Task')).toBeNull();
    expect(toolCategory('EnterPlanMode')).toBeNull();
    expect(toolCategory('ExitPlanMode')).toBeNull();
    expect(toolCategory('AskUserQuestion')).toBeNull();
    expect(toolCategory('mcp__custom__thing')).toBeNull();
  });
});

describe('groupWorkParts', () => {
  it('连续思考与工具合并成组', () => {
    const parts: RowPart[] = [
      { kind: 'reasoning', text: '想' },
      toolPart('Read', { file_path: '/a/b.ts' }),
      toolPart('Bash', { command: 'ls' }),
    ];
    const items = groupWorkParts(parts);
    expect(items).toHaveLength(1);
    expect(items[0].kind).toBe('group');
    if (items[0].kind === 'group') expect(items[0].entries).toHaveLength(3);
  });

  it('正文是硬边界，前后各自成组', () => {
    const parts: RowPart[] = [
      toolPart('Read', { file_path: '/a' }),
      toolPart('Grep', { pattern: 'x' }),
      { kind: 'text', text: '中间旁白' },
      toolPart('Bash', { command: 'ls' }),
      toolPart('Bash', { command: 'pwd' }),
    ];
    const items = groupWorkParts(parts);
    expect(items.map((item) => item.kind)).toEqual(['group', 'single', 'group']);
  });

  it('子智能体是边界，不被并进工具组', () => {
    const parts: RowPart[] = [
      toolPart('Read', { file_path: '/a' }),
      toolPart('Agent', { description: '排查' }),
      toolPart('Bash', { command: 'ls' }),
    ];
    const items = groupWorkParts(parts);
    expect(items.map((item) => item.kind)).toEqual(['single', 'single', 'single']);
  });

  it('连续可合并项只有一条时退化为单条', () => {
    const parts: RowPart[] = [
      { kind: 'text', text: '旁白' },
      toolPart('Read', { file_path: '/a' }),
      { kind: 'text', text: '答案' },
    ];
    const items = groupWorkParts(parts);
    expect(items.map((item) => item.kind)).toEqual(['single', 'single', 'single']);
  });

  it('key 用片段下标，流式改写文本不改变身份', () => {
    const before = groupWorkParts([
      { kind: 'reasoning', text: '想' },
      toolPart('Read', { file_path: '/a' }),
    ]);
    const after = groupWorkParts([
      { kind: 'reasoning', text: '想得更久了' },
      toolPart('Read', { file_path: '/a' }),
    ]);
    expect(before[0].key).toBe(after[0].key);
  });
});

describe('formatGroupStatistics', () => {
  it('按探索、执行、修改顺序拼接', () => {
    const entries = groupWorkParts([
      toolPart('Read', { file_path: '/a' }),
      toolPart('Bash', { command: 'ls' }),
      toolPart('Edit', { file_path: '/b' }),
      toolPart('Edit', { file_path: '/b' }),
    ]);
    const group = entries[0];
    if (group.kind !== 'group') throw new Error('expected group');
    expect(formatGroupStatistics(group.entries)).toBe('已探索 1 项，已执行 1 命令，已修改 1 个文件');
  });

  it('只有思考时显示「思考」', () => {
    const entries = groupWorkParts([
      { kind: 'reasoning', text: '想' },
      { kind: 'reasoning', text: '再想' },
    ]);
    const group = entries[0];
    if (group.kind !== 'group') throw new Error('expected group');
    expect(formatGroupStatistics(group.entries)).toBe('思考');
  });

  it('会话工具计入执行数量', () => {
    const entries = groupWorkParts([
      toolPart('TodoWrite', {}),
      toolPart('Bash', { command: 'ls' }),
    ]);
    const group = entries[0];
    if (group.kind !== 'group') throw new Error('expected group');
    expect(formatGroupStatistics(group.entries)).toBe('已执行 2 命令');
  });
});

describe('groupIconCategory', () => {
  it('修改优先于执行，执行优先于探索', () => {
    const entries = groupWorkParts([
      toolPart('Read', { file_path: '/a' }),
      toolPart('Bash', { command: 'ls' }),
      toolPart('Edit', { file_path: '/b' }),
    ]);
    const group = entries[0];
    if (group.kind !== 'group') throw new Error('expected group');
    expect(groupIconCategory(group.entries)).toBe('change');
  });
});

describe('toolTitle', () => {
  it('description 优先', () => {
    expect(toolTitle(tool('Bash', { command: 'ls -la', description: '列出目录' }))).toBe('列出目录');
  });

  it('没有 description 时用命令首行', () => {
    expect(toolTitle(tool('Bash', { command: 'ls -la\npwd' }))).toBe('ls -la');
  });

  it('文件工具用文件名', () => {
    expect(toolTitle(tool('Read', { file_path: '/home/a/b.ts' }))).toBe('b.ts');
  });

  it('搜索工具用查询词', () => {
    expect(toolTitle(tool('Grep', { pattern: 'TODO' }))).toBe('TODO');
  });

  it('无法解析时回退工具名', () => {
    expect(toolTitle(tool('mcp__custom__thing', {}))).toBe('mcp__custom__thing');
  });
});

describe('toolActionLabel', () => {
  it('运行中与失败优先于类别', () => {
    expect(toolActionLabel(tool('Bash', {}, { status: 'running' }))).toBe('执行中');
    expect(toolActionLabel(tool('Bash', {}, { status: 'error' }))).toBe('执行失败');
  });

  it('完成态按类别给动作词', () => {
    expect(toolActionLabel(tool('Read', {}, { status: 'done' }))).toBe('已探索');
    expect(toolActionLabel(tool('Edit', {}, { status: 'done' }))).toBe('已修改');
    expect(toolActionLabel(tool('Bash', {}, { status: 'done' }))).toBe('已执行');
  });
});
