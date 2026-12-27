// 流式归约的回归测试。
//
// 三条最容易写错、也最难在真机上复现的规则：
//   1. seq 只在同一轮内单调，换轮归零 —— 不能拿上一轮的 lastSeq 丢新轮事件；
//   2. 重连会重放（react-native-sse 用同一个 fromSeq 重连），同一 (turnId, seq) 必须幂等；
//   3. 一条助手行内正文/思考/工具卡按真实到达顺序聚合，turn.finished 时结算。

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import {
  emptyStream,
  failureText,
  liveActivityLabel,
  markAnswered,
  mergeLiveIntoHistory,
  mergePending,
  nextPendingStamp,
  reconcilePending,
  settledCovered,
  streamApplyEvent,
  streamRows,
} from './stream';
import type { TurnEvent } from './events';
import type { Message, PendingInteraction } from './contract';
import type { HistoryRow, RowPart, ToolView } from './history';

let seq = 0;

function ev(kind: string, payload?: unknown, turnId = 't1'): TurnEvent {
  seq += 1;
  return { turnId, seq, kind, payload };
}

function resetSeq() {
  seq = 0;
}

describe('streamApplyEvent', () => {
  it('同轮正文与思考增量追加到同一行', () => {
    resetSeq();
    let s = emptyStream();
    s = streamApplyEvent(s, ev('turn.started'));
    s = streamApplyEvent(s, ev('reasoning.delta', { text: '想' }));
    s = streamApplyEvent(s, ev('reasoning.delta', { text: '一想' }));
    s = streamApplyEvent(s, ev('text.delta', { text: '你' }));
    s = streamApplyEvent(s, ev('text.delta', { text: '好' }));

    const rows = streamRows(s);
    expect(rows).toHaveLength(1);
    expect(rows[0]).toMatchObject({ kind: 'assistant', text: '你好', reasoning: '想一想' });
    expect(s.phase).toBe('running');
  });

  it('流式片段按到达顺序交错：正文 → 工具 → 正文', () => {
    resetSeq();
    let s = emptyStream();
    s = streamApplyEvent(s, ev('turn.started'));
    s = streamApplyEvent(s, ev('reasoning.delta', { text: '想' }));
    s = streamApplyEvent(s, ev('text.delta', { text: '我先看看' }));
    s = streamApplyEvent(s, ev('tool.start', { callId: 'c1', name: 'Bash', input: '{}' }));
    s = streamApplyEvent(s, ev('tool.end', { callId: 'c1', name: 'Bash', output: 'ok' }));
    s = streamApplyEvent(s, ev('reasoning.delta', { text: '再想' }));
    s = streamApplyEvent(s, ev('text.delta', { text: '答案' }));

    const row = streamRows(s)[0];
    expect(
      row.parts?.map((part) => (part.kind === 'tool' ? `tool:${part.tool.callId}` : part.kind)),
    ).toEqual(['reasoning', 'text', 'tool:c1', 'reasoning', 'text']);
    // 最后一段正文是常驻答案，前面的正文落进过程旁白。
    expect(row.text).toBe('答案');
    expect(row.processText).toBe('我先看看');
  });

  it('turn.finished 结算活动行，界面不再显示「生成中」', () => {
    resetSeq();
    let s = emptyStream();
    s = streamApplyEvent(s, ev('turn.started'));
    s = streamApplyEvent(s, ev('text.delta', { text: '答案' }));
    s = streamApplyEvent(s, ev('turn.finished', { status: 'completed' }));

    expect(s.phase).toBe('finished');
    const rows = streamRows(s);
    expect(rows).toHaveLength(1);
    expect(rows[0].text).toBe('答案');
    expect(s.failure).toBeNull();
  });

  it('结算后的行去掉 streaming 标记（折叠标题从「工作中」回到「已工作」）', () => {
    resetSeq();
    let s = emptyStream();
    s = streamApplyEvent(s, ev('turn.started'));
    s = streamApplyEvent(s, ev('text.delta', { text: '答案' }));
    s = streamApplyEvent(s, ev('turn.finished', { status: 'completed' }));
    expect(streamRows(s)[0].streaming).toBeUndefined();
  });

  it('失败轮保留分类原因，新轮开始时清空', () => {    resetSeq();
    let s = emptyStream();
    s = streamApplyEvent(s, ev('turn.started'));
    s = streamApplyEvent(
      s,
      ev('turn.finished', {
        status: 'error',
        errorTitle: '模型流返回错误',
        errorMessage: 'CodeArts: 您当前无权调用该模型',
        retryable: true,
      }),
    );
    expect(s.failure).toMatchObject({
      status: 'error',
      title: '模型流返回错误',
      message: 'CodeArts: 您当前无权调用该模型',
      retryable: true,
    });
    expect(failureText(s.failure)).toBe('CodeArts: 您当前无权调用该模型');

    s = streamApplyEvent(s, { turnId: 't2', seq: 1, kind: 'turn.started' });
    expect(s.failure).toBeNull();
  });

  it('用户停止用「已停止」表述，不算失败', () => {
    expect(failureText({ status: 'cancelled' })).toBe('已停止');
    expect(failureText(null)).toBe('');
  });

  it('换轮开新行：上一轮未结算的活动行进入 settled', () => {
    resetSeq();
    let s = emptyStream();
    s = streamApplyEvent(s, ev('turn.started', undefined, 't1'));
    s = streamApplyEvent(s, ev('text.delta', { text: '第一轮' }, 't1'));
    // 故意漏掉 turn.finished：新轮开始时也不能把上一轮内容混进新行
    s = streamApplyEvent(s, ev('turn.started', undefined, 't2'));
    s = streamApplyEvent(s, ev('text.delta', { text: '第二轮' }, 't2'));

    const rows = streamRows(s);
    expect(rows).toHaveLength(2);
    expect(rows[0].text).toBe('第一轮');
    expect(rows[1].text).toBe('第二轮');
  });

  it('换轮后 seq 归零：新轮的 seq=1 不会被当成过期事件丢弃', () => {
    resetSeq();
    let s = emptyStream();
    s = streamApplyEvent(s, ev('turn.started', undefined, 't1'));
    s = streamApplyEvent(s, ev('text.delta', { text: 'A' }, 't1'));
    s = streamApplyEvent(s, ev('turn.finished', undefined, 't1'));
    // 新轮
    s = streamApplyEvent(s, { turnId: 't2', seq: 1, kind: 'turn.started' });
    s = streamApplyEvent(s, { turnId: 't2', seq: 2, kind: 'text.delta', payload: { text: 'B' } });

    expect(streamRows(s).map((r) => r.text)).toEqual(['A', 'B']);
    expect(s.turnId).toBe('t2');
    expect(s.lastSeq).toBe(2);
  });

  it('重连重放同一 (turnId, seq) 是幂等的', () => {
    resetSeq();
    let s = emptyStream();
    s = streamApplyEvent(s, ev('turn.started'));
    const delta = ev('text.delta', { text: '不重复' });
    s = streamApplyEvent(s, delta);
    s = streamApplyEvent(s, delta);
    s = streamApplyEvent(s, { ...delta, seq: delta.seq - 1 });

    expect(streamRows(s)[0].text).toBe('不重复');
  });

  it('工具开始/结束配对：输出、错误标记与状态', () => {
    resetSeq();
    let s = emptyStream();
    s = streamApplyEvent(s, ev('turn.started'));
    s = streamApplyEvent(
      s,
      ev('tool.start', { step: 1, callId: 'c1', name: 'Bash', input: '{"command":"ls"}' }),
    );
    const running = streamRows(s)[0].tools?.[0];
    expect(running).toMatchObject({ callId: 'c1', name: 'Bash', status: 'running', output: '' });

    s = streamApplyEvent(s, ev('tool.end', { step: 1, callId: 'c1', name: 'Bash', output: 'file1' }));
    const done = streamRows(s)[0].tools?.[0];
    expect(done).toMatchObject({ status: 'done', output: 'file1', isError: false });

    s = streamApplyEvent(
      s,
      ev('tool.end', { step: 2, callId: 'c1', name: 'Bash', output: 'boom', error: 'exit 1' }),
    );
    const failed = streamRows(s)[0].tools?.[0];
    expect(failed).toMatchObject({ status: 'error', isError: true });
  });

  it('tool.end 携带 artifacts 时挂到对应工具卡', () => {
    resetSeq();
    let s = emptyStream();
    s = streamApplyEvent(s, ev('turn.started'));
    s = streamApplyEvent(s, ev('tool.start', { step: 1, callId: 'c1', name: 'browser', input: '{}' }));
    s = streamApplyEvent(
      s,
      ev('tool.end', {
        step: 1,
        callId: 'c1',
        name: 'browser',
        output: 'saved',
        artifacts: [
          { id: 'a1', kind: 'image', name: 'shot.png', mime: 'image/png', width: 800, height: 600 },
          { id: '' },
          'bad',
        ],
      }),
    );
    const tool = streamRows(s)[0].tools?.[0];
    expect(tool?.artifacts).toEqual([
      {
        id: 'a1',
        kind: 'image',
        path: undefined,
        name: 'shot.png',
        mime: 'image/png',
        bytes: undefined,
        width: 800,
        height: 600,
        label: undefined,
      },
    ]);
  });

  it('工具结束找不到 callId 时不新增工具卡', () => {
    resetSeq();
    let s = emptyStream();
    s = streamApplyEvent(s, ev('turn.started'));
    s = streamApplyEvent(s, ev('tool.end', { callId: 'gone', name: 'Bash', output: 'x' }));
    expect(streamRows(s)).toHaveLength(0);
  });

  it('tool.end 带 artifacts 时挂到工具卡', () => {
    resetSeq();
    let s = emptyStream();
    s = streamApplyEvent(s, ev('turn.started'));
    s = streamApplyEvent(s, ev('tool.start', { callId: 'c1', name: 'browser', input: {} }));
    s = streamApplyEvent(
      s,
      ev('tool.end', {
        callId: 'c1',
        name: 'browser',
        output: 'ok',
        artifacts: [{ id: 'a1', kind: 'image', name: 'shot.png' }],
      }),
    );
    expect(streamRows(s)[0].tools?.[0].artifacts?.[0]).toMatchObject({
      id: 'a1',
      kind: 'image',
    });
  });

  it('没有 turnId 的事件沿用当前轮', () => {
    resetSeq();
    let s = emptyStream();
    s = streamApplyEvent(s, { turnId: 't9', seq: 1, kind: 'turn.started' });
    s = streamApplyEvent(s, { seq: 2, kind: 'text.delta', payload: { text: '继承' } });
    expect(streamRows(s)[0].text).toBe('继承');
    expect(s.turnId).toBe('t9');
  });

  it('完全没有轮次身份的事件被丢弃', () => {
    const s = streamApplyEvent(emptyStream(), { seq: 1, kind: 'text.delta', payload: { text: 'x' } });
    expect(streamRows(s)).toHaveLength(0);
  });

  it('交互事件插入 pending 并按 requestId 去重', () => {
    let s = emptyStream();
    const ask: TurnEvent = {
      kind: 'permission.asked',
      seq: 1,
      payload: { requestId: 'r1', toolName: 'Bash', risk: 'normal' },
    };
    s = streamApplyEvent(s, ask);
    s = streamApplyEvent(s, ask);
    expect(s.pending).toHaveLength(1);
    expect(s.pending[0]).toMatchObject({ kind: 'permission', requestId: 'r1' });
  });

  it('question / plan.approval 事件映射到正确的 pending kind', () => {
    let s = emptyStream();
    s = streamApplyEvent(s, { kind: 'question.asked', seq: 1, payload: { requestId: 'q1', questions: [] } });
    s = streamApplyEvent(s, { kind: 'plan.approval.asked', seq: 2, payload: { requestId: 'p1', plan: 'x' } });
    expect(s.pending.map((p) => p.kind)).toEqual(['question', 'plan.approval']);
  });

  it('空 delta 不创建空气泡', () => {
    resetSeq();
    let s = emptyStream();
    s = streamApplyEvent(s, ev('turn.started'));
    s = streamApplyEvent(s, ev('text.delta', { text: '' }));
    expect(streamRows(s)).toHaveLength(0);
  });

  it('model.step 实时更新上下文水位与分类', () => {
    resetSeq();
    let s = emptyStream();
    s = streamApplyEvent(s, ev('turn.started'));
    s = streamApplyEvent(
      s,
      ev('model.step', {
        contextTokens: 12000,
        inputTokens: 12000,
        breakdown: { messages: 9000, systemPrompt: 3000, total: 12000 },
      }),
    );
    expect(s.liveUsage).toEqual({
      contextTokens: 12000,
      breakdown: { messages: 9000, systemPrompt: 3000, total: 12000 },
    });
  });

  it('model.step 的零值/畸形字段不覆盖已有水位', () => {
    resetSeq();
    let s = emptyStream();
    s = streamApplyEvent(s, ev('turn.started'));
    s = streamApplyEvent(
      s,
      ev('model.step', { contextTokens: 8000, breakdown: { messages: 8000, total: 8000 } }),
    );
    // contextTokens 缺失、breakdown 全零：保留上一步的值。
    s = streamApplyEvent(s, ev('model.step', { contextTokens: 0, breakdown: { total: 0 } }));
    expect(s.liveUsage).toEqual({
      contextTokens: 8000,
      breakdown: { messages: 8000, total: 8000 },
    });
  });

  it('context.compacted 立即回落水位并作废分类', () => {
    resetSeq();
    let s = emptyStream();
    s = streamApplyEvent(s, ev('turn.started'));
    s = streamApplyEvent(
      s,
      ev('model.step', { contextTokens: 90000, breakdown: { messages: 90000, total: 90000 } }),
    );
    s = streamApplyEvent(s, ev('context.compacted', { trigger: 'auto', preTokens: 90000, postTokens: 12000 }));
    expect(s.liveUsage).toEqual({ contextTokens: 12000, breakdown: null });
  });

  it('blocked 压缩通知（postTokens=0）不动水位', () => {
    resetSeq();
    let s = emptyStream();
    s = streamApplyEvent(s, ev('turn.started'));
    s = streamApplyEvent(s, ev('model.step', { contextTokens: 50000 }));
    s = streamApplyEvent(s, ev('context.compacted', { trigger: 'blocked' }));
    expect(s.liveUsage?.contextTokens).toBe(50000);
  });

  it('context.compacting started → completed 原地替换', () => {
    resetSeq();
    let s = emptyStream();
    s = streamApplyEvent(s, ev('turn.started'));
    s = streamApplyEvent(
      s,
      ev('context.compacting', { operationId: 'op1', status: 'started', trigger: 'manual' }),
    );
    expect(s.compactionNotices).toHaveLength(1);
    expect(s.compactionNotices[0].status).toBe('started');
    s = streamApplyEvent(
      s,
      ev('context.compacting', {
        operationId: 'op1',
        status: 'completed',
        trigger: 'manual',
        preTokens: 90000,
        postTokens: 12000,
      }),
    );
    expect(s.compactionNotices).toHaveLength(1);
    expect(s.compactionNotices[0].status).toBe('completed');
    expect(s.compactionNotices[0].text).toContain('手动压缩');
  });

  it('context.compacted 兼容旧服务端：补一条提示且不重复', () => {
    resetSeq();
    let s = emptyStream();
    s = streamApplyEvent(s, ev('turn.started'));
    s = streamApplyEvent(
      s,
      ev('context.compacting', {
        operationId: 'op1',
        status: 'completed',
        trigger: 'auto',
        preTokens: 90000,
        postTokens: 12000,
      }),
    );
    s = streamApplyEvent(
      s,
      ev('context.compacted', { trigger: 'auto', preTokens: 90000, postTokens: 12000 }),
    );
    expect(s.compactionNotices).toHaveLength(1);
  });

  it('换轮保留水位；同一事件重放幂等', () => {
    resetSeq();
    let s = emptyStream();
    s = streamApplyEvent(s, ev('turn.started'));
    const step = ev('model.step', { contextTokens: 7000 });
    s = streamApplyEvent(s, step);
    const replay = streamApplyEvent(s, step);
    expect(replay).toBe(s);
    // 新一轮第一步 model.step 到来前，圆环继续显示上一轮最后一步。
    s = streamApplyEvent(s, ev('turn.started', undefined, 't2'));
    expect(s.liveUsage?.contextTokens).toBe(7000);
  });
});

describe('交互结算事件', () => {
  it('settled 按 requestId 移除 pending，三类都覆盖', () => {
    let s = emptyStream();
    s = streamApplyEvent(s, { kind: 'permission.asked', seq: 1, payload: { requestId: 'r1' } });
    s = streamApplyEvent(s, { kind: 'question.asked', seq: 2, payload: { requestId: 'q1' } });
    s = streamApplyEvent(s, { kind: 'plan.approval.asked', seq: 3, payload: { requestId: 'p1' } });
    expect(s.pending).toHaveLength(3);

    s = streamApplyEvent(s, { kind: 'permission.settled', seq: 4, payload: { requestId: 'r1' } });
    s = streamApplyEvent(s, { kind: 'question.settled', seq: 5, payload: { requestId: 'q1', outcome: 'auto' } });
    s = streamApplyEvent(s, { kind: 'plan.approval.settled', seq: 6, payload: { requestId: 'p1' } });
    expect(s.pending).toHaveLength(0);
    expect(s.pendingSeenAt).toEqual({});
  });

  it('settled 只删对应 ID：别的卡片不受影响', () => {
    let s = emptyStream();
    s = streamApplyEvent(s, { kind: 'permission.asked', seq: 1, payload: { requestId: 'r1' } });
    s = streamApplyEvent(s, { kind: 'permission.asked', seq: 2, payload: { requestId: 'r2' } });
    s = streamApplyEvent(s, { kind: 'permission.settled', seq: 3, payload: { requestId: 'r1' } });
    expect(s.pending.map((p) => p.requestId)).toEqual(['r2']);
  });

  it('settled 在 asked 之前到达（乱序/重放缺口）时是无操作，不抛错', () => {
    let s = emptyStream();
    s = streamApplyEvent(s, { kind: 'permission.settled', seq: 1, payload: { requestId: 'r1' } });
    expect(s.pending).toHaveLength(0);
    // 缺 payload 的 settled 同样忽略（adapter 必须容忍畸形事件）。
    s = streamApplyEvent(s, { kind: 'permission.settled', seq: 2, payload: {} });
    expect(s.pending).toHaveLength(0);
  });

  it('重进页面重放整轮：asked → settled 抵消，旧卡片不复活', () => {
    // 服务端从 fromSeq=0 重放整轮：先 asked 后 settled，两条都会到达。
    let s = emptyStream();
    s = streamApplyEvent(s, { kind: 'turn.started', turnId: 't1', seq: 1, payload: {} });
    s = streamApplyEvent(s, { kind: 'question.asked', turnId: 't1', seq: 2, payload: { requestId: 'q1' } });
    s = streamApplyEvent(s, { kind: 'question.settled', turnId: 't1', seq: 3, payload: { requestId: 'q1' } });
    s = streamApplyEvent(s, { kind: 'text.delta', turnId: 't1', seq: 4, payload: { text: '继续执行' } });
    expect(s.pending).toHaveLength(0);
    // 正在跑的新提问仍然正常出卡。
    s = streamApplyEvent(s, { kind: 'question.asked', turnId: 't1', seq: 5, payload: { requestId: 'q2' } });
    expect(s.pending.map((p) => p.requestId)).toEqual(['q2']);
  });
});

describe('reconcilePending', () => {
  const snapshot: PendingInteraction[] = [{ kind: 'permission', requestId: 'keep' }];

  it('请求发起前收到的项、快照里没有 → 丢弃（已结算）', () => {
    const stamp = nextPendingStamp();
    let s = emptyStream();
    s = { ...s, pending: [{ kind: 'question', requestId: 'old' }], pendingSeenAt: { old: stamp } };
    s = reconcilePending(s, snapshot, stamp + 1);
    expect(s.pending).toHaveLength(0);
  });

  it('快照在途期间新到的项不被误删', () => {
    const started = Date.now();
    const late = nextPendingStamp();
    let s = emptyStream();
    s = { ...s, pending: [{ kind: 'question', requestId: 'fresh' }], pendingSeenAt: { fresh: late } };
    // 新项晚于快照请求发起时刻：快照不可能包含它，不能删。
    s = reconcilePending(s, [], started);
    expect(s.pending.map((p) => p.requestId)).toEqual(['fresh']);
  });

  it('快照里仍存在的项一律保留（哪怕它是更早收到的）', () => {
    const stamp = nextPendingStamp();
    let s = emptyStream();
    s = { ...s, pending: [{ kind: 'permission', requestId: 'keep' }], pendingSeenAt: { keep: stamp } };
    s = reconcilePending(s, snapshot, stamp + 1);
    expect(s.pending.map((p) => p.requestId)).toEqual(['keep']);
  });

  it('没给请求发起时刻时保守处理：不确定的项不删', () => {
    const stamp = nextPendingStamp();
    let s = emptyStream();
    s = { ...s, pending: [{ kind: 'permission', requestId: 'x' }], pendingSeenAt: { x: stamp } };
    s = reconcilePending(s, [], 0);
    expect(s.pending.map((p) => p.requestId)).toEqual(['x']);
  });

  it('两种来源混合：只删确认已结算的旧项', () => {
    const oldStamp = nextPendingStamp();
    const newStamp = nextPendingStamp();
    let s = emptyStream();
    s = {
      ...s,
      pending: [
        { kind: 'permission', requestId: 'spent' },
        { kind: 'question', requestId: 'live' },
      ],
      pendingSeenAt: { spent: oldStamp, live: oldStamp },
    };
    s = reconcilePending(s, [{ kind: 'question', requestId: 'live' }], newStamp);
    expect(s.pending.map((p) => p.requestId)).toEqual(['live']);
  });
});

describe('mergePending', () => {
  const snap: PendingInteraction[] = [
    { kind: 'permission', requestId: 'r1' },
    { kind: 'question', requestId: 'q1' },
  ];

  it('快照在前，事件里的新项追加，重复 requestId 只留一份', () => {
    const merged = mergePending(snap, [
      { kind: 'permission', requestId: 'r1' },
      { kind: 'permission', requestId: 'r2' },
    ]);
    expect(merged.map((p) => p.requestId)).toEqual(['r1', 'q1', 'r2']);
  });

  it('null 快照当空数组', () => {
    expect(mergePending(null, [{ kind: 'permission', requestId: 'r1' }])).toHaveLength(1);
  });
});

describe('markAnswered', () => {
  it('答复后本地移除，避免卡片残留', () => {
    const s = { ...emptyStream(), pending: [{ kind: 'permission' as const, requestId: 'r1' }] };
    expect(markAnswered(s, 'r1').pending).toHaveLength(0);
  });
});

describe('settledCovered', () => {
  const user: Message = { role: 'user', content: 'q' };
  const settled = [{ kind: 'assistant' as const, key: 'stream-t1', text: '答案' }];

  it('本轮新增的助手消息包含同样正文 → 已追平', () => {
    expect(settledCovered([user, { role: 'assistant', content: '\n\n答案' }], 1, settled)).toBe(true);
  });

  it('正文被拆成多条 assistant 消息：拼接后覆盖', () => {
    const messages: Message[] = [
      user,
      { role: 'assistant', content: '先看目录。' },
      { role: 'assistant', content: '结论：改这里。' },
    ];
    expect(
      settledCovered(messages, 1, [
        { kind: 'assistant', key: 'stream-t1', text: '先看目录。结论：改这里。' },
      ]),
    ).toBe(true);
  });

  it('多消息拼接时忽略空白差异', () => {
    const messages: Message[] = [
      user,
      { role: 'assistant', content: '第一段\n\n' },
      { role: 'assistant', content: '第二段' },
    ];
    expect(
      settledCovered(messages, 1, [
        { kind: 'assistant', key: 'stream-t1', text: '第一段\n\n第二段\n' },
      ]),
    ).toBe(true);
  });

  it('只有用户消息落盘 → 不算追平（这是条数判断会误判的场景）', () => {
    expect(settledCovered([user, { role: 'user', content: '下一轮' }], 1, settled)).toBe(false);
  });

  it('同文助手消息出现在本轮之前 → 不算追平', () => {
    expect(
      settledCovered(
        [{ role: 'assistant', content: '答案' }, user, { role: 'user', content: '下一轮' }],
        1,
        settled,
      ),
    ).toBe(false);
  });

  it('旧轮重放：整段历史里已有同样正文 → 判定已覆盖（用于丢弃重放轮）', () => {
    expect(
      settledCovered(
        [{ role: 'assistant', content: 'ok' }, user],
        0,
        [{ kind: 'assistant', key: 'stream-old', text: 'ok' }],
      ),
    ).toBe(true);
  });

  it('只有工具调用时按 callId 判断', () => {    const rows = [
      {
        kind: 'assistant' as const,
        key: 'stream-t1',
        text: '',
        tools: [{ callId: 'c1', name: 'Bash', input: '', output: 'x', isError: false }],
      },
    ];
    const withCall: Message = {
      role: 'assistant',
      content: '',
      toolCalls: [{ id: 'c1', name: 'Bash' }],
    };
    expect(settledCovered([user, withCall], 1, rows)).toBe(true);
    expect(settledCovered([user, { role: 'assistant', content: '' }], 1, rows)).toBe(false);
  });

  it('空的流式行（无正文无工具）不因快照而清除', () => {
    expect(settledCovered([user], 1, [{ kind: 'assistant', key: 'k', text: '' }])).toBe(false);
  });
});

describe('思考时长', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-01-01T00:00:00Z'));
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  function reasoningDuration(state: ReturnType<typeof emptyStream>): number | undefined {
    const part = state.parts.find((candidate) => candidate.kind === 'reasoning');
    return part?.kind === 'reasoning' ? part.durationMs : undefined;
  }

  it('正文开始意味着思考结束：结算耗时', () => {
    resetSeq();
    let s = emptyStream();
    s = streamApplyEvent(s, ev('turn.started'));
    s = streamApplyEvent(s, ev('reasoning.delta', { text: '想' }));
    vi.advanceTimersByTime(3000);
    s = streamApplyEvent(s, ev('text.delta', { text: '答' }));
    expect(reasoningDuration(s)).toBe(3000);
  });

  it('工具开始意味着思考结束：结算耗时', () => {
    resetSeq();
    let s = emptyStream();
    s = streamApplyEvent(s, ev('turn.started'));
    s = streamApplyEvent(s, ev('reasoning.delta', { text: '想' }));
    vi.advanceTimersByTime(1500);
    s = streamApplyEvent(s, ev('tool.start', { callId: 'c1', name: 'Bash', input: {} }));
    expect(reasoningDuration(s)).toBe(1500);
  });

  it('轮末结算最后一段思考', () => {
    resetSeq();
    let s = emptyStream();
    s = streamApplyEvent(s, ev('turn.started'));
    s = streamApplyEvent(s, ev('reasoning.delta', { text: '想' }));
    vi.advanceTimersByTime(2000);
    s = streamApplyEvent(s, ev('turn.finished', { status: 'completed' }));
    const settled = s.settled.at(-1);
    const part = settled?.parts?.find((candidate) => candidate.kind === 'reasoning');
    expect(part?.kind === 'reasoning' ? part.durationMs : undefined).toBe(2000);
  });

  it('多段思考各自结算，互不覆盖', () => {
    resetSeq();
    let s = emptyStream();
    s = streamApplyEvent(s, ev('turn.started'));
    s = streamApplyEvent(s, ev('reasoning.delta', { text: '第一段' }));
    vi.advanceTimersByTime(1000);
    s = streamApplyEvent(s, ev('tool.start', { callId: 'c1', name: 'Bash', input: {} }));
    s = streamApplyEvent(s, ev('reasoning.delta', { text: '第二段' }));
    vi.advanceTimersByTime(4000);
    s = streamApplyEvent(s, ev('text.delta', { text: '答' }));
    const durations = s.parts
      .filter((part) => part.kind === 'reasoning')
      .map((part) => (part.kind === 'reasoning' ? part.durationMs : undefined));
    expect(durations).toEqual([1000, 4000]);
  });
});

describe('liveActivityLabel', () => {
  function tool(status: ToolView['status'], input = '{"command":"ls -la"}'): ToolView {
    return { callId: 'c1', name: 'Bash', input, output: '', isError: false, status };
  }

  it('没有片段时返回 null（调用方回退「工作中」）', () => {
    expect(liveActivityLabel([])).toBeNull();
  });

  it('最后一段是思考：正在思考', () => {
    const parts: RowPart[] = [{ kind: 'reasoning', text: '想' }];
    expect(liveActivityLabel(parts)).toBe('正在思考');
  });

  it('最后一条工具仍在跑：正在执行 <标题>', () => {
    const parts: RowPart[] = [{ kind: 'tool', tool: tool('running') }];
    expect(liveActivityLabel(parts)).toBe('正在执行 ls -la');
  });

  it('最后一条工具已结束：不再声称在执行', () => {
    const parts: RowPart[] = [{ kind: 'tool', tool: tool('done') }];
    expect(liveActivityLabel(parts)).toBeNull();
  });

  it('最后一段是正文：模型在写答案，没有具体活动', () => {
    const parts: RowPart[] = [{ kind: 'text', text: '答案' }];
    expect(liveActivityLabel(parts)).toBeNull();
  });
});

describe('mergeLiveIntoHistory', () => {
  const messages: Message[] = [
    { role: 'user', content: 'q' },
    { role: 'assistant', content: '第一段' },
  ];

  function historyRow(parts: RowPart[], sourceIndex = 1): HistoryRow {
    return { kind: 'assistant', key: 'a1', text: '', parts, sourceIndex, endIndex: sourceIndex };
  }

  function liveRow(parts: RowPart[]): HistoryRow {
    return { kind: 'assistant', key: 'live', text: '', parts, streaming: true };
  }

  it('快照已含当前轮部分消息：合并成一行，沿用流式标记与实时工时', () => {
    const result = mergeLiveIntoHistory(
      [historyRow([{ kind: 'text', text: '第一段' }])],
      liveRow([{ kind: 'text', text: '第二段' }]),
      messages,
    );
    expect(result.live).toBeNull();
    expect(result.history).toHaveLength(1);
    expect(result.history[0]).toMatchObject({
      key: 'live',
      streaming: true,
      sourceIndex: 1,
      endIndex: 1,
    });
    expect(result.history[0].parts).toEqual([
      { kind: 'text', text: '第一段' },
      { kind: 'text', text: '第二段' },
    ]);
  });

  it('合成轮刚起跑、快照还停在上一轮收尾：不合并', () => {
    const withSynthetic: Message[] = [
      ...messages,
      { role: 'user', content: '后台任务完成', synthetic: true },
    ];
    const live = liveRow([{ kind: 'text', text: '继续' }]);
    const result = mergeLiveIntoHistory(
      [historyRow([{ kind: 'text', text: '第一段' }])],
      live,
      withSynthetic,
    );
    expect(result.live).toBe(live);
    expect(result.history).toHaveLength(1);
  });

  it('没有历史助手行：不合并', () => {
    const live = liveRow([{ kind: 'text', text: '答案' }]);
    const result = mergeLiveIntoHistory([], live, messages);
    expect(result.live).toBe(live);
  });

  it('重复片段按工具 callId 与文本内容去重', () => {
    const tool: ToolView = {
      callId: 'c1',
      name: 'Bash',
      input: '{}',
      output: '',
      isError: false,
    };
    const result = mergeLiveIntoHistory(
      [historyRow([{ kind: 'tool', tool }, { kind: 'text', text: '同一段' }])],
      liveRow([
        { kind: 'tool', tool },
        { kind: 'text', text: '同一段' },
        { kind: 'text', text: '新一段' },
      ]),
      messages,
    );
    expect(result.history[0].parts).toEqual([
      { kind: 'tool', tool },
      { kind: 'text', text: '同一段' },
      { kind: 'text', text: '新一段' },
    ]);
  });
});
