import { describe, expect, it } from 'vitest';
import { buildHistory } from './history';
import { currentTurnFileChanges, currentTurnSubagents, latestTodos } from './status';

const msg = (role: string, extra: any = {}) => ({ role, content: 'x', ...extra });

describe('状态胶囊在 web 行数据上可用', () => {
  it('从 TodoWrite 工具卡推出待办统计', () => {
    const rows = buildHistory([
      msg('user', { content: 'hi' }),
      msg('assistant', {
        content: '',
        toolCalls: [{ id: 'c1', name: 'todo_write', input: { todos: [
          { content: 'A', status: 'completed' },
          { content: 'B', status: 'in_progress' },
        ] } }],
      }),
    ] as any);
    const todos = latestTodos(rows);
    expect(todos?.total).toBe(2);
    expect(todos?.done).toBe(1);
  });

  it('从写文件工具卡推出本轮变更', () => {
    const rows = buildHistory([
      msg('user', { content: 'hi' }),
      msg('assistant', {
        content: '',
        toolCalls: [{ id: 'c1', name: 'edit', input: { file_path: '/a/b.ts' } }],
      }),
      // 需要真实的成功输出：isSuccessfulWrite 按文案判定，
      // 随便写个 'ok' 会被当成失败（这一点由本用例顺带钉住）。
      msg('tool', { content: 'File successfully edited: /a/b.ts', toolCallId: 'c1' }),
    ] as any);
    const changes = currentTurnFileChanges(rows);
    expect(changes?.count).toBe(1);
    expect(changes?.files[0].path).toBe('/a/b.ts');
  });

  it('从 Agent 工具卡推出子智能体', () => {
    const rows = buildHistory([
      msg('user', { content: 'hi' }),
      msg('assistant', {
        content: '',
        toolCalls: [{ id: 'c1', name: 'agent', input: { description: 'explore' } }],
      }),
    ] as any);
    const sub = currentTurnSubagents(rows);
    expect(sub?.total).toBe(1);
  });

  it('没有工具卡时三个统计都是 null（胶囊行不渲染）', () => {
    const rows = buildHistory([msg('user', { content: 'hi' }), msg('assistant', { content: 'yo' })] as any);
    expect(latestTodos(rows)).toBeNull();
    expect(currentTurnFileChanges(rows)).toBeNull();
    expect(currentTurnSubagents(rows)).toBeNull();
  });
});
