import { describe, expect, it } from 'vitest';

import type { HistoryRow, ToolView } from './history';
import {
  mergeSubagentDirectory,
  subagentChipText,
  subagentStatusLabel,
  subagentSummaryFromOutput,
  subagentTypeLabel,
} from './subagents';

function tool(extra: Partial<ToolView> & { callId: string; name: string }): ToolView {
  return { input: '', output: '', isError: false, ...extra };
}

function assistant(tools: ToolView[]): HistoryRow {
  return { kind: 'assistant', key: `a${tools.map((t) => t.callId).join('-')}`, text: '', tools };
}

function user(key = 'u1'): HistoryRow {
  return { kind: 'user', key, text: '做点事' };
}

describe('subagentStatusLabel / subagentTypeLabel', () => {
  it('状态文案统一', () => {
    expect(subagentStatusLabel('running')).toBe('运行中');
    expect(subagentStatusLabel('pending')).toBe('准备中');
    expect(subagentStatusLabel('completed')).toBe('已完成');
    expect(subagentStatusLabel('failed')).toBe('失败');
    expect(subagentStatusLabel('killed')).toBe('已停止');
    expect(subagentStatusLabel(undefined)).toBe('已完成');
  });

  it('类型文案统一', () => {
    expect(subagentTypeLabel('explore')).toBe('探索');
    expect(subagentTypeLabel('code-search')).toBe('代码搜索');
    expect(subagentTypeLabel('general-purpose')).toBe('通用');
    expect(subagentTypeLabel(undefined)).toBe('子智能体');
  });
});

describe('subagentSummaryFromOutput', () => {
  it('后台启动回执不是结果', () => {
    expect(subagentSummaryFromOutput('Subagent [agent_x] (explore) launched in background.')).toBe(
      '',
    );
  });

  it('同步回传取报告首个非空行', () => {
    expect(
      subagentSummaryFromOutput(
        '[Subagent hand-back] agent_x\n以下是报告：\n  - 未发现 modernc.org/sqlite\n细节略。',
      ),
    ).toBe('未发现 modernc.org/sqlite');
  });
});

describe('mergeSubagentDirectory', () => {
  it('本轮 Agent 用持久化目录补齐标题/终态/摘要', () => {
    const rows: HistoryRow[] = [
      user(),
      assistant([
        tool({
          callId: 'call_1',
          name: 'Agent',
          status: 'done',
          input: JSON.stringify({ description: '扫描依赖', subagent_type: 'explore' }),
          output: 'Subagent [agent_1] (explore) launched in background.',
        }),
      ]),
    ];
    const items = mergeSubagentDirectory(rows, [
      {
        agentId: 'agent_1',
        childSessionId: 'sess_child',
        parentToolCallId: 'call_1',
        subagentType: 'explore',
        title: '扫描依赖',
        status: 'completed',
        running: false,
        summary: '未发现 modernc.org/sqlite',
      },
    ]);
    expect(items).toHaveLength(1);
    expect(items[0]).toMatchObject({
      title: '扫描依赖',
      typeLabel: '探索',
      statusText: '已完成',
      running: false,
      summary: '未发现 modernc.org/sqlite',
      childSessionId: 'sess_child',
      toolCallId: 'call_1',
    });
  });

  it('失败终态不会被写成“已完成”', () => {
    const rows: HistoryRow[] = [
      user(),
      assistant([
        tool({
          callId: 'call_1',
          name: 'Agent',
          status: 'done',
          output: 'Subagent [agent_1] (explore) launched in background.',
        }),
      ]),
    ];
    const items = mergeSubagentDirectory(rows, [
      {
        parentToolCallId: 'call_1',
        status: 'failed',
        running: false,
        summary: 'provider timeout',
      },
    ]);
    expect(items[0].statusText).toBe('失败');
    expect(items[0].phase).toBe('failed');
  });

  it('运行中始终保留，即使父工具行在上一轮', () => {
    const rows: HistoryRow[] = [
      user('u1'),
      assistant([tool({ callId: 'call_old', name: 'Agent', status: 'done' })]),
      user('u2'),
      assistant([tool({ callId: 'call_new', name: 'Read', status: 'done' })]),
    ];
    const items = mergeSubagentDirectory(rows, [
      {
        parentToolCallId: 'call_old',
        childSessionId: 'sess_old',
        status: 'running',
        running: true,
        title: '后台长任务',
      },
    ]);
    expect(items.map((item) => item.title)).toEqual(['后台长任务']);
    expect(items[0].running).toBe(true);
  });

  it('上一轮已结束的子代理默认退出目录（下次发送边界）', () => {
    const rows: HistoryRow[] = [
      user('u1'),
      assistant([
        tool({
          callId: 'call_old',
          name: 'Agent',
          status: 'done',
          output: 'Subagent [agent_old] (explore) launched in background.',
        }),
      ]),
      user('u2'),
      assistant([tool({ callId: 'call_new', name: 'Read', status: 'done' })]),
    ];
    const api = [
      {
        parentToolCallId: 'call_old',
        childSessionId: 'sess_old',
        status: 'completed',
        running: false,
        title: '旧的子代理',
      },
    ];
    expect(mergeSubagentDirectory(rows, api)).toHaveLength(0);
    expect(mergeSubagentDirectory(rows, api, { includeAllEnded: true })).toHaveLength(1);
  });

  it('运行中排在前', () => {
    const rows: HistoryRow[] = [
      user(),
      assistant([
        tool({
          callId: 'done_1',
          name: 'Agent',
          status: 'done',
          output: 'Subagent [agent_1] (explore) launched in background.',
        }),
        tool({ callId: 'run_1', name: 'Agent', status: 'running' }),
      ]),
    ];
    const items = mergeSubagentDirectory(rows);
    expect(items.map((item) => item.toolCallId)).toEqual(['run_1', 'done_1']);
  });
});

describe('前台已结束子代理', () => {
  it('默认不进胶囊（结果内联在 Agent 卡上），includeAllEnded 才列', () => {
    const rows: HistoryRow[] = [
      user(),
      assistant([
        tool({
          callId: 'call_1',
          name: 'Agent',
          status: 'done',
          output: '[Subagent hand-back] agent_1\n以下是报告：\n  完成',
        }),
      ]),
    ];
    expect(mergeSubagentDirectory(rows)).toHaveLength(0);
    expect(mergeSubagentDirectory(rows, [], { includeAllEnded: true })).toHaveLength(1);
  });
});

describe('subagentChipText', () => {
  it('有运行中带运行数，否则只报总数', () => {
    expect(subagentChipText({ total: 3, running: 1 })).toBe('子智能体 3 · 1 运行中');
    expect(subagentChipText({ total: 2, running: 0 })).toBe('子智能体 2');
  });
});
