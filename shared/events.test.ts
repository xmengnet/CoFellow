// TurnEvent 线格式的回归测试。
//
// SSE 的 data 是整条 TurnEvent JSON，解析失败只能静默丢弃（不能打断整条流），
// 所以这里把「什么算可接受」钉死：kind 必须是非空字符串、seq 必须是数字。

import { describe, expect, it } from 'vitest';

import { parseTurnEvent, SESSION_EVENT_KINDS } from './events';

describe('parseTurnEvent', () => {
  it('解析整条 TurnEvent', () => {
    const ev = parseTurnEvent(
      JSON.stringify({
        sessionId: 's1',
        turnId: 't1',
        seq: 7,
        at: '2026-11-30T01:00:00Z',
        kind: 'text.delta',
        payload: { text: '你' },
      }),
    );
    expect(ev).toMatchObject({ sessionId: 's1', turnId: 't1', seq: 7, kind: 'text.delta' });
    expect(ev?.payload).toEqual({ text: '你' });
  });

  it('空 data / 非 JSON / 非对象 返回 null 而不是抛错', () => {
    expect(parseTurnEvent(null)).toBeNull();
    expect(parseTurnEvent('')).toBeNull();
    expect(parseTurnEvent('not json')).toBeNull();
    expect(parseTurnEvent('[]')).toBeNull();
    expect(parseTurnEvent('"str"')).toBeNull();
  });

  it('缺 kind 或 kind 不是字符串 → null', () => {
    expect(parseTurnEvent(JSON.stringify({ seq: 1 }))).toBeNull();
    expect(parseTurnEvent(JSON.stringify({ seq: 1, kind: 2 }))).toBeNull();
    expect(parseTurnEvent(JSON.stringify({ seq: 1, kind: '' }))).toBeNull();
  });

  it('seq 缺失或非法时归零（重放去重不生效，但事件仍可渲染）', () => {
    expect(parseTurnEvent(JSON.stringify({ kind: 'text.delta' }))?.seq).toBe(0);
    expect(parseTurnEvent(JSON.stringify({ kind: 'text.delta', seq: 'x' }))?.seq).toBe(0);
    expect(parseTurnEvent(JSON.stringify({ kind: 'text.delta', seq: -3 }))?.seq).toBe(0);
  });

  it('turnId 为空串等价于没有轮次身份', () => {
    expect(parseTurnEvent(JSON.stringify({ kind: 'text.delta', turnId: '' }))?.turnId).toBeUndefined();
  });
});

describe('SESSION_EVENT_KINDS', () => {
  it('必须显式注册所有流式/交互事件（漏一个就被静默丢弃）', () => {
    for (const kind of [
      'turn.started',
      'text.delta',
      'reasoning.delta',
      'tool.start',
      'tool.end',
      'turn.finished',
      'permission.asked',
      'question.asked',
      'plan.approval.asked',
      // 结算事件漏注册 = 已答复的卡片在手机上永远撤不掉。
      'permission.settled',
      'question.settled',
      'plan.approval.settled',
      // 压缩生命周期漏注册 = 手机端看不到「正在压缩」，只能等结果。
      'context.compacting',
      'context.compacted',
    ]) {
      expect(SESSION_EVENT_KINDS).toContain(kind);
    }
  });
});
