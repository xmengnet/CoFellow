import { describe, expect, it } from 'vitest';

import type { HistoryRow, ToolView } from './history';
import {
  currentTurnFileChanges,
  currentTurnSubagents,
  latestTodos,
} from './status';

function tool(extra: Partial<ToolView> & { callId: string; name: string }): ToolView {
  return { input: '', output: '', isError: false, ...extra };
}

function assistant(tools: ToolView[]): HistoryRow {
  return { kind: 'assistant', key: `a${Math.random()}`, text: '', tools };
}

function user(key = 'u1'): HistoryRow {
  return { kind: 'user', key, text: '做点事' };
}

describe('latestTodos', () => {
  it('取最近一次可解析的待办列表（支持 {todos} 与裸数组）', () => {
    const rows: HistoryRow[] = [
      assistant([
        tool({
          callId: 't1',
          name: 'TodoWrite',
          input: JSON.stringify({
            todos: [
              { content: '旧任务', status: 'pending' },
              { content: '已做', status: 'completed' },
            ],
          }),
        }),
      ]),
      assistant([
        tool({
          callId: 't2',
          name: 'mcp__todo__write',
          input: JSON.stringify([
            { content: '读代码', status: 'completed' },
            { content: '改代码', status: 'in_progress' },
            { content: '跑测试', status: 'pending' },
          ]),
        }),
      ]),
    ];
    const summary = latestTodos(rows);
    expect(summary).not.toBeNull();
    expect(summary?.total).toBe(3);
    expect(summary?.done).toBe(1);
    expect(summary?.items[1].content).toBe('改代码');
  });

  it('没有待办工具时返回 null', () => {
    expect(latestTodos([assistant([tool({ callId: 'x', name: 'bash' })])])).toBeNull();
  });
});

describe('currentTurnFileChanges', () => {
  it('只统计最后一条 user 之后成功的写文件工具，按路径去重', () => {
    const rows: HistoryRow[] = [
      user('u0'),
      assistant([
        tool({
          callId: 'old',
          name: 'edit',
          input: JSON.stringify({ file_path: '/repo/old.go', old_string: 'a', new_string: 'b' }),
          output: 'successfully edited',
        }),
      ]),
      user('u1'),
      assistant([
        tool({
          callId: 'e1',
          name: 'edit',
          input: JSON.stringify({ file_path: '/repo/a.go', old_string: 'a\nb', new_string: 'a\nb\nc' }),
          output: '@@ -1,2 +1,3 @@\n a\n b\n+c',
        }),
        tool({
          callId: 'w1',
          name: 'write',
          input: JSON.stringify({ file_path: '/repo/b.go', content: 'x\ny' }),
          output: 'File successfully written',
        }),
      ]),
      assistant([
        tool({
          callId: 'e2',
          name: 'edit',
          input: JSON.stringify({ file_path: '/repo/a.go', old_string: 'x', new_string: 'y\nz' }),
          output: 'successfully edited',
        }),
      ]),
    ];

    const summary = currentTurnFileChanges(rows);
    expect(summary?.count).toBe(2);
    expect(summary?.files.find((f) => f.path === '/repo/a.go')).toEqual({
      path: '/repo/a.go',
      added: 2,
      removed: 1,
    });
    expect(summary?.files.find((f) => f.path === '/repo/b.go')).toEqual({
      path: '/repo/b.go',
      added: 2,
      removed: 0,
    });
    expect(summary?.added).toBe(4);
    expect(summary?.removed).toBe(1);
  });

  it('保留 unified diff 正文，供手机点开查看', () => {
    const diff = '@@ -1,2 +1,3 @@\n a\n b\n+c';
    const rows: HistoryRow[] = [
      user(),
      assistant([
        tool({
          callId: 'e1',
          name: 'edit',
          input: JSON.stringify({ file_path: '/repo/a.go', old_string: 'a', new_string: 'a\nc' }),
          output: diff,
        }),
      ]),
    ];
    const file = currentTurnFileChanges(rows)?.files[0];
    expect(file?.diff).toBe(diff);
  });

  it('失败的工具不计入', () => {
    const rows: HistoryRow[] = [
      user(),
      assistant([
        tool({
          callId: 'e1',
          name: 'edit',
          input: JSON.stringify({ file_path: '/repo/a.go', old_string: 'a', new_string: 'b' }),
          output: 'Error: old_string not found',
        }),
      ]),
    ];
    expect(currentTurnFileChanges(rows)).toBeNull();
  });
});

describe('currentTurnSubagents', () => {
  it('统计本轮 Agent/Task 与运行数', () => {
    const rows: HistoryRow[] = [
      user(),
      assistant([
        tool({ callId: 'a1', name: 'Agent', status: 'running', input: '{"subagent_type":"explore"}' }),
        tool({ callId: 't1', name: 'Task', status: 'done' }),
      ]),
    ];
    const summary = currentTurnSubagents(rows);
    expect(summary?.total).toBe(2);
    expect(summary?.running).toBe(1);
  });

  it('普通工具不算子智能体', () => {
    const rows: HistoryRow[] = [user(), assistant([tool({ callId: 'b', name: 'bash' })])];
    expect(currentTurnSubagents(rows)).toBeNull();
  });
});
