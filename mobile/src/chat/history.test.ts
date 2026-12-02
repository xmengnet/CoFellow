// 历史折叠的回归测试：工具结果配对与空行过滤是最容易写错的两处。

import { describe, expect, it } from 'vitest';

import type { Message } from '../api/types';
import { buildHistory, formatWorkDuration, originHint, originLabel } from './history';

const user: Message = { role: 'user', content: 'hi' };

describe('buildHistory', () => {
  it('用户消息用 displayText，空消息跳过', () => {
    const rows = buildHistory([
      { role: 'user', content: 'raw', displayText: '显示文本' },
      { role: 'user', content: '' },
    ]);
    expect(rows).toHaveLength(1);
    expect(rows[0].text).toBe('显示文本');
  });

  it('助手正文与思考分开带出', () => {
    const rows = buildHistory([
      { role: 'assistant', content: '答案', reasoning: '想一想' },
    ]);
    expect(rows[0]).toMatchObject({ kind: 'assistant', text: '答案', reasoning: '想一想' });
  });

  it('工具结果按 callId 回填到对应的助手行', () => {
    const rows = buildHistory([
      user,
      {
        role: 'assistant',
        content: '我来看看',
        toolCalls: [{ id: 'c1', name: 'Bash', input: { command: 'ls' } }],
      },
      { role: 'tool', toolCallId: 'c1', content: 'file1\nfile2' },
    ]);
    const tool = rows[1].tools?.[0];
    expect(tool?.name).toBe('Bash');
    expect(tool?.output).toBe('file1\nfile2');
    expect(tool?.isError).toBe(false);
  });

  it('工具结果先于调用出现（历史被截断）：丢弃而不炸', () => {
    const rows = buildHistory([
      { role: 'tool', toolCallId: 'gone', content: 'orphan' },
      user,
    ]);
    expect(rows).toHaveLength(1);
    expect(rows[0].kind).toBe('user');
  });

  it('同一回合的多步消息聚合成一行：过程旁白进折叠区，最后正文常驻', () => {
    const rows = buildHistory([
      user,
      {
        role: 'assistant',
        content: '我先看看',
        toolCalls: [{ id: 'c1', name: 'Read', input: {} }],
      },
      { role: 'tool', toolCallId: 'c1', content: 'A' },
      { role: 'assistant', content: '答案', toolCalls: [{ id: 'c2', name: 'Grep', input: {} }] },
      { role: 'tool', toolCallId: 'c2', content: 'Error: not found' },
      { role: 'assistant', content: '最终答案', durationMs: 5200 },
    ]);
    expect(rows).toHaveLength(2); // 用户 + 一个助手回合
    const turn = rows[1];
    expect(turn.text).toBe('最终答案');
    expect(turn.processText).toBe('我先看看\n\n答案');
    expect(turn.tools?.map((t) => t.callId)).toEqual(['c1', 'c2']);
    expect(turn.tools?.[0].output).toBe('A');
    expect(turn.tools?.[1].isError).toBe(true);
    expect(turn.durationMs).toBe(5200);
    expect(turn.sourceIndex).toBe(1);
  });

  it('内部提示不切断回合聚合（工具公告夹在两步之间）', () => {
    const rows = buildHistory([
      user,
      { role: 'assistant', content: '第一步' },
      { role: 'user', content: '[System Note: 工具公告]' },
      { role: 'assistant', content: '第二步' },
    ]);
    expect(rows).toHaveLength(2);
    expect(rows[1].processText).toBe('第一步');
    expect(rows[1].text).toBe('第二步');
  });

  it('思考过程跨多步拼接进折叠区', () => {
    const rows = buildHistory([
      user,
      { role: 'assistant', content: '', reasoning: '想一' },
      { role: 'assistant', content: '答', reasoning: '想二' },
    ]);
    expect(rows[1].reasoning).toBe('想一\n\n想二');
    expect(rows[1].text).toBe('答');
  });

  it('用户消息记录 sourceIndex，供编辑/删除使用', () => {
    const rows = buildHistory([user, { role: 'assistant', content: 'a' }]);
    expect(rows[0].sourceIndex).toBe(0);
    expect(rows[1].sourceIndex).toBe(1);
  });

  it('历史工时用提问与最后回复的 createdAt 近似', () => {
    const rows = buildHistory([
      { role: 'user', content: 'q', createdAt: '2026-11-30T10:00:00Z' },
      { role: 'assistant', content: 'a', createdAt: '2026-11-30T10:00:05Z' },
    ]);
    expect(rows[1].durationMs).toBe(5000);
  });

  it('用户行带提问时间，助手行取最后一条 assistant 的完成时间', () => {
    const rows = buildHistory([
      { role: 'user', content: 'q', createdAt: '2026-11-30T10:00:00Z' },
      { role: 'assistant', content: '第一步', createdAt: '2026-11-30T10:00:05Z', toolCalls: [{ id: 'c1', name: 'Bash', input: {} }] },
      { role: 'tool', toolCallId: 'c1', content: 'out', createdAt: '2026-11-30T10:00:08Z' },
      { role: 'assistant', content: '答', createdAt: '2026-11-30T10:00:12Z' },
    ]);
    expect(rows[0].createdAt).toBe('2026-11-30T10:00:00Z');
    expect(rows[1].createdAt).toBe('2026-11-30T10:00:12Z');
  });

  it('助手行记录回合末尾下标（含工具结果），供分支复制到本轮结束', () => {
    const rows = buildHistory([
      user,
      { role: 'assistant', content: '看看', toolCalls: [{ id: 'c1', name: 'Bash', input: {} }] },
      { role: 'tool', toolCallId: 'c1', content: 'ok' },
      { role: 'assistant', content: '答案' },
      { role: 'user', content: '下一问' },
    ]);
    const turn = rows[1];
    expect(turn.sourceIndex).toBe(1);
    expect(turn.endIndex).toBe(3);
    expect(rows[2].endIndex).toBeUndefined();
  });

  it('回合以工具结果收尾时，末尾下标落在工具消息上', () => {
    const rows = buildHistory([
      user,
      { role: 'assistant', content: '查一下', toolCalls: [{ id: 'c1', name: 'Read', input: {} }] },
      { role: 'tool', toolCallId: 'c1', content: '内容' },
    ]);
    expect(rows[1].endIndex).toBe(2);
  });

  it('迟到的旧工具结果不会推进新回合的末尾下标', () => {
    const rows = buildHistory([
      { role: 'user', content: 'q1' },
      { role: 'assistant', content: 'a1', toolCalls: [{ id: 'c1', name: 'Bash', input: {} }] },
      { role: 'user', content: 'q2' },
      { role: 'assistant', content: 'a2' },
      { role: 'tool', toolCallId: 'c1', content: 'late' },
    ]);
    expect(rows[1].endIndex).toBe(1);
    expect(rows[3].endIndex).toBe(3);
  });

  it('空的助手消息不生成空气泡', () => {
    const rows = buildHistory([{ role: 'assistant', content: '' }]);
    expect(rows).toHaveLength(0);
  });

  it('回合内片段保持真实到达顺序：思考/工具/正文交错，不再全部堆在上下面', () => {
    const rows = buildHistory([
      user,
      { role: 'assistant', content: '', reasoning: '先想一步' },
      { role: 'assistant', content: '我先看看', toolCalls: [{ id: 'c1', name: 'Read', input: {} }] },
      { role: 'tool', toolCallId: 'c1', content: 'A' },
      { role: 'assistant', content: '', reasoning: '再想一步' },
      { role: 'assistant', content: '最终答案' },
    ]);
    const turn = rows[1];
    expect(
      turn.parts?.map((part) => (part.kind === 'tool' ? `tool:${part.tool.callId}` : part.kind)),
    ).toEqual(['reasoning', 'text', 'tool:c1', 'reasoning', 'text']);
    // 派生缓存仍与旧口径一致：最后一段是常驻答案，其余正文进过程旁白。
    expect(turn.text).toBe('最终答案');
    expect(turn.processText).toBe('我先看看');
    expect(turn.tools?.map((t) => t.callId)).toEqual(['c1']);
  });

  it('顺序保持：用户与助手交替', () => {
    const rows = buildHistory([
      { role: 'user', content: 'q1' },
      { role: 'assistant', content: 'a1' },
      { role: 'user', content: 'q2' },
    ]);
    expect(rows.map((r) => r.kind)).toEqual(['user', 'assistant', 'user']);
  });

  it('模型专用提示不渲染成用户气泡（System Note / system-reminder / 中断标记）', () => {
    const rows = buildHistory([
      { role: 'user', content: '你好' },
      {
        role: 'user',
        content:
          '[System Note: 以下工具可按需加载，当前只公告名称、没有加载参数定义，直接调用会失败。]',
      },
      { role: 'user', content: '<system-reminder>\nside chat boundary\n</system-reminder>' },
      { role: 'user', content: '[Request interrupted by user]' },
      { role: 'assistant', content: '在的' },
    ]);
    expect(rows.map((r) => r.text)).toEqual(['你好', '在的']);
  });

  it('看起来像普通文本的行不受影响（前缀必须完整匹配）', () => {
    const rows = buildHistory([{ role: 'user', content: 'System Note 是什么？' }]);
    expect(rows).toHaveLength(1);
  });

  it('纯附件用户消息不再被丢掉，图片/文件都带出', () => {
    const rows = buildHistory([
      {
        role: 'user',
        content: [
          {
            type: 'image',
            name: '设计稿.png',
            mediaType: 'image/png',
            dataUrl: 'data:image/png;base64,AAA',
          },
          { type: 'file', name: '规格.pdf', mediaType: 'application/pdf', uri: '/tmp/a.pdf' },
        ],
        displayText: '',
      },
    ]);
    expect(rows).toHaveLength(1);
    expect(rows[0].text).toBe('');
    expect(rows[0].attachments).toEqual([
      {
        kind: 'image',
        name: '设计稿.png',
        mimeType: 'image/png',
        dataUrl: 'data:image/png;base64,AAA',
        uri: undefined,
      },
      {
        kind: 'file',
        name: '规格.pdf',
        mimeType: 'application/pdf',
        uri: '/tmp/a.pdf',
      },
    ]);
  });

  it('工具产出的 artifacts 回填到对应工具卡', () => {
    const rows = buildHistory([
      user,
      {
        role: 'assistant',
        content: '看看',
        toolCalls: [{ id: 'c1', name: 'browser', input: {} }],
      },
      {
        role: 'tool',
        toolCallId: 'c1',
        content: 'screenshot saved',
        artifacts: [{ id: 'a1', kind: 'image', name: 'shot.png', mime: 'image/png' }],
      },
    ]);
    expect(rows[1].tools?.[0].artifacts).toEqual([
      { id: 'a1', kind: 'image', name: 'shot.png', mime: 'image/png' },
    ]);
  });
});

describe('formatWorkDuration', () => {
  it('与桌面 FormatDuration 同口径', () => {
    expect(formatWorkDuration(0)).toBe('');
    expect(formatWorkDuration(800)).toBe('不到 1 秒');
    expect(formatWorkDuration(5200)).toBe('5 秒');
    expect(formatWorkDuration(65000)).toBe('1 分 5 秒');
  });
});

describe('buildHistory 多模态与产物', () => {
  it('用户消息保留图片/文件附件，纯图片消息不丢弃', () => {
    const rows = buildHistory([
      {
        role: 'user',
        content: [
          { type: 'text', text: '看这张' },
          { type: 'image', dataUrl: 'data:image/png;base64,AAA', name: 'a.png' },
        ],
      },
      {
        role: 'user',
        content: [{ type: 'image', dataUrl: 'data:image/png;base64,BBB' }],
      },
    ]);
    expect(rows).toHaveLength(2);
    expect(rows[0].attachments?.[0]).toMatchObject({
      kind: 'image',
      dataUrl: 'data:image/png;base64,AAA',
      name: 'a.png',
    });
    expect(rows[1].text).toBe('');
    expect(rows[1].attachments).toHaveLength(1);
  });

  it('助手图片块挂到回合行；工具 artifacts 挂到 ToolView', () => {
    const rows = buildHistory([
      user,
      {
        role: 'assistant',
        content: [{ type: 'image', dataUrl: 'data:image/png;base64,CCC' }],
        toolCalls: [{ id: 'c1', name: 'browser', input: {} }],
      },
      {
        role: 'tool',
        toolCallId: 'c1',
        content: 'ok',
        artifacts: [{ id: 'a1', kind: 'image', name: 'shot.png' }],
      },
    ]);
    expect(rows[1].images).toHaveLength(1);
    expect(rows[1].tools?.[0].artifacts?.[0]).toMatchObject({ id: 'a1', name: 'shot.png' });
  });
});

describe('跨会话来源', () => {
  it('来源随消息带到行上：UI 靠它改左对齐并加标签', () => {
    const rows = buildHistory([
      {
        role: 'user',
        content: '把登录接口修一下',
        origin: {
          kind: 'buddy_dispatch',
          sessionId: 'sess_buddy',
          sessionTitle: '小满',
          buddyId: 'buddy_1',
          buddyName: '小满',
        },
      },
      { role: 'user', content: '我自己说的' },
    ]);
    expect(rows).toHaveLength(2);
    expect(rows[0].origin?.kind).toBe('buddy_dispatch');
    expect(rows[0].origin?.buddyName).toBe('小满');
    expect(rows[1].origin).toBeUndefined();
  });

  it('身份文案与桌面同口径：伙伴名 > 标题 > 通用', () => {
    expect(originLabel({ kind: 'buddy_dispatch', buddyName: '小满', sessionTitle: '别处' })).toBe('小满');
    expect(originLabel({ kind: 'buddy_dispatch', sessionTitle: '主会话' })).toBe('主会话');
    expect(originLabel({ kind: 'buddy_dispatch' })).toBe('伙伴派来的任务');
    expect(originLabel({ kind: 'buddy_report', sessionTitle: '修复登录' })).toBe('任务「修复登录」');
    expect(originLabel({ kind: 'buddy_report' })).toBe('任务回报');
    expect(originLabel({ kind: 'future' })).toBe('伙伴派来的任务');
    expect(originLabel(undefined)).toBe('');
  });

  it('角色词区分派活与回报', () => {
    expect(originHint({ kind: 'buddy_dispatch' })).toBe('由伙伴派来的任务');
    expect(originHint({ kind: 'buddy_report' })).toBe('回报结果');
    expect(originHint({ kind: 'future' })).toBe('来自其他会话');
    expect(originHint(undefined)).toBe('');
  });
});
