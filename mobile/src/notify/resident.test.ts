// 常驻通知/超级岛状态推导的回归测试。
// 状态集合对齐 zcode-remote-app 的 StatusNotifier：工作中/等输入/已完成/
// 发送失败/重连中，空闲不上岛。

import { describe, expect, it } from 'vitest';

import { buildResidentView, type ResidentSession } from './resident';

function session(overrides: Partial<ResidentSession> = {}): ResidentSession {
  return {
    id: 's1',
    title: '演示任务',
    state: 'running',
    detail: '正在思考…',
    ...overrides,
  };
}

const outcomeOk = {
  title: '演示任务',
  body: '任务已完成',
  sessionId: 's1',
  ok: true,
};

describe('buildResidentView', () => {
  it('单个运行中的会话：标题/预览/工作中', () => {
    const view = buildResidentView({
      sessions: [session({ preview: '正在写文件…' })],
      hostname: 'host',
      hostOnline: true,
      outcome: null,
    });
    expect(view).toMatchObject({
      title: '演示任务',
      body: '正在写文件…',
      sessionId: 's1',
      chip: '工作中',
      island: true,
    });
  });

  it('等输入优先展示「等输入」胶囊', () => {
    const view = buildResidentView({
      sessions: [session({ state: 'waiting', detail: '工具调用等待授权' })],
      hostname: '',
      hostOnline: true,
      outcome: null,
    });
    expect(view.body).toBe('工具调用等待授权');
    expect(view.chip).toBe('等输入');
  });

  it('多个会话：聚合标题与计数', () => {
    const view = buildResidentView({
      sessions: [
        session({ id: 'a', state: 'running' }),
        session({ id: 'b', state: 'waiting' }),
        session({ id: 'c', state: 'running' }),
      ],
      hostname: 'host',
      hostOnline: true,
      outcome: null,
    });
    expect(view.title).toBe('任务列表');
    expect(view.body).toBe('2 个工作中 · 1 个等输入');
    expect(view.chip).toBe('等输入');
    expect(view.sessionId).toBe('');
  });

  it('最近一轮完成：保留「已完成」并带上会话', () => {
    const view = buildResidentView({
      sessions: [],
      hostname: 'host',
      hostOnline: true,
      outcome: outcomeOk,
    });
    expect(view).toMatchObject({
      title: '演示任务',
      body: '任务已完成',
      sessionId: 's1',
      chip: '已完成',
      island: true,
    });
  });

  it('失败终态显示「发送失败」', () => {
    const view = buildResidentView({
      sessions: [],
      hostname: 'host',
      hostOnline: true,
      outcome: { ...outcomeOk, ok: false, body: '请求失败' },
    });
    expect(view.chip).toBe('发送失败');
    expect(view.body).toBe('请求失败');
  });

  it('断线优先于终态：显示重连中', () => {
    const view = buildResidentView({
      sessions: [],
      hostname: 'host',
      hostOnline: false,
      outcome: outcomeOk,
    });
    expect(view).toMatchObject({
      title: '演示任务',
      body: '连接中断，正在重连…',
      sessionId: 's1',
      chip: '重连中',
      island: true,
    });
  });

  it('断线也优先于进行中的会话（工作中的文案已不可信）', () => {
    const view = buildResidentView({
      sessions: [session({ preview: '旧预览' })],
      hostname: 'host',
      hostOnline: false,
      outcome: null,
    });
    expect(view).toMatchObject({
      title: '演示任务',
      body: '连接中断，正在重连…',
      sessionId: 's1',
      chip: '重连中',
    });
  });

  it('空闲且在线：普通常驻文案，不上岛', () => {
    expect(
      buildResidentView({ sessions: [], hostname: 'host', hostOnline: true, outcome: null }),
    ).toEqual({ title: 'CoFellow', body: 'host · 已连接', sessionId: '', chip: '', island: false });
    expect(
      buildResidentView({ sessions: [], hostname: '', hostOnline: true, outcome: null }).body,
    ).toBe('已连接');
  });

  it('进行中的会话优先于终态（新轮开始未被清掉也能自洽）', () => {
    const view = buildResidentView({
      sessions: [session()],
      hostname: 'host',
      hostOnline: true,
      outcome: outcomeOk,
    });
    expect(view.chip).toBe('工作中');
  });
});
