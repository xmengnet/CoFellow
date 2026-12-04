// 通知副作用逻辑的回归测试。
//
// 重点覆盖 2026-12-02 修复的三类缺陷：
//   1. 完成/等待告警的 ID 必须按会话/requestId 区分，多会话不互相覆盖；
//   2. 答复与轮次收尾必须撤销对应的等待告警，不能留下过期提醒；
//   3. 新一轮开始只撤自己的完成提醒，不能误撤别的会话。
//
// notifee / SecureStore / AppState 都是原生模块，这里用最小 mock 接线；
// 纯文案推导在 resident.test.ts 覆盖，不重复。

import { beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({
  displayNotification: vi.fn(async (_args: { id: string; title?: string }) => {}),
  cancelNotification: vi.fn(async (_id: string) => {}),
  cancelAllNotifications: vi.fn(async () => {}),
  requestPermission: vi.fn(async () => ({ authorizationStatus: 1 })),
  createChannel: vi.fn(async () => {}),
  onForegroundEvent: vi.fn(),
  getInitialNotification: vi.fn(async () => null),
  showResident: vi.fn(async () => true),
  hideResident: vi.fn(async () => {}),
}));

vi.mock('@notifee/react-native', () => ({
  default: {
    createChannel: mocks.createChannel,
    requestPermission: mocks.requestPermission,
    displayNotification: mocks.displayNotification,
    cancelNotification: mocks.cancelNotification,
    cancelAllNotifications: mocks.cancelAllNotifications,
    onForegroundEvent: mocks.onForegroundEvent,
    getInitialNotification: mocks.getInitialNotification,
  },
  AndroidImportance: { HIGH: 4 },
  AuthorizationStatus: { AUTHORIZED: 1, PROVISIONAL: 2 },
  EventType: { PRESS: 1 },
}));

vi.mock('expo-secure-store', () => ({
  getItemAsync: vi.fn(async () => null),
  setItemAsync: vi.fn(async () => {}),
  deleteItemAsync: vi.fn(async () => {}),
}));

vi.mock('react-native', () => ({
  AppState: {
    currentState: 'active',
    addEventListener: vi.fn(() => ({ remove: vi.fn() })),
  },
  DeviceEventEmitter: { addListener: vi.fn(() => ({ remove: vi.fn() })) },
  Platform: { OS: 'android' },
}));

vi.mock('expo-router', () => ({ router: { push: vi.fn() } }));

vi.mock('./resident-native', () => ({
  showResident: mocks.showResident,
  hideResident: mocks.hideResident,
}));

import {
  __resetForTest,
  notificationAnswered,
  notificationReconciled,
  notificationSessionViewed,
  notificationTurnFinished,
  notificationTurnStarted,
  notificationWaiting,
  setActiveSession,
} from './notifications';

/** 取第 n 次 displayNotification 的通知 ID。 */
function shownId(n: number): string {
  const call = mocks.displayNotification.mock.calls[n];
  if (!call) throw new Error(`displayNotification call ${n} missing`);
  return call[0].id;
}

describe('通知 ID 与撤销', () => {
  beforeEach(() => {
    __resetForTest();
    mocks.displayNotification.mockClear();
    mocks.cancelNotification.mockClear();
    mocks.cancelAllNotifications.mockClear();
    mocks.requestPermission.mockClear();
  });

  it('不同会话的完成通知使用不同 ID，互不覆盖', async () => {
    notificationTurnFinished({ sessionId: 's1', sessionTitle: 'A', ok: true, turnId: 't1' });
    notificationTurnFinished({ sessionId: 's2', sessionTitle: 'B', ok: true, turnId: 't2' });

    await vi.waitFor(() => expect(mocks.displayNotification).toHaveBeenCalledTimes(2));
    expect(shownId(0)).toBe('alert-done-s1');
    expect(shownId(1)).toBe('alert-done-s2');
  });

  it('同一会话的完成通知复用同一 ID（新终态替换旧通知）', async () => {
    notificationTurnFinished({ sessionId: 's1', sessionTitle: 'A', ok: true, turnId: 't1' });
    notificationTurnFinished({
      sessionId: 's1',
      sessionTitle: 'A',
      ok: false,
      turnId: 't2',
      message: '模型请求失败',
    });

    await vi.waitFor(() => expect(mocks.displayNotification).toHaveBeenCalledTimes(2));
    expect(shownId(0)).toBe('alert-done-s1');
    expect(shownId(1)).toBe('alert-done-s1');
  });

  it('答复后撤销对应的等待通知', async () => {
    notificationWaiting('s1', 'A', '工具调用等待授权', 'req1');
    await vi.waitFor(() => expect(mocks.displayNotification).toHaveBeenCalledTimes(1));
    expect(shownId(0)).toBe('alert-waiting-req1');

    notificationAnswered('s1', 'req1');
    expect(mocks.cancelNotification).toHaveBeenCalledWith('alert-waiting-req1');
  });

  it('轮次收尾撤销该会话的等待通知', async () => {
    notificationWaiting('s1', 'A', '工具调用等待授权', 'req1');
    await vi.waitFor(() => expect(mocks.displayNotification).toHaveBeenCalledTimes(1));

    notificationTurnFinished({ sessionId: 's1', sessionTitle: 'A', ok: true, turnId: 't1' });
    expect(mocks.cancelNotification).toHaveBeenCalledWith('alert-waiting-req1');
  });

  it('新一轮开始只撤自己的完成通知，不撤别的会话', async () => {
    notificationTurnFinished({ sessionId: 's1', sessionTitle: 'A', ok: true, turnId: 't1' });
    notificationTurnFinished({ sessionId: 's2', sessionTitle: 'B', ok: true, turnId: 't2' });
    await vi.waitFor(() => expect(mocks.displayNotification).toHaveBeenCalledTimes(2));
    mocks.cancelNotification.mockClear();

    notificationTurnStarted('s1', 'A');
    expect(mocks.cancelNotification).toHaveBeenCalledWith('alert-done-s1');
    expect(mocks.cancelNotification).not.toHaveBeenCalledWith('alert-done-s2');
  });

  it('同一 requestId 的等待通知只弹一次', async () => {
    notificationWaiting('s1', 'A', '工具调用等待授权', 'req1');
    notificationWaiting('s1', 'A', '工具调用等待授权', 'req1');

    await vi.waitFor(() => expect(mocks.displayNotification).toHaveBeenCalledTimes(1));
  });

  it('同一 turnId 的完成通知只弹一次（会话 SSE 与 notable 双源）', async () => {
    notificationTurnFinished({ sessionId: 's1', sessionTitle: 'A', ok: true, turnId: 't1' });
    notificationTurnFinished({ sessionId: 's1', sessionTitle: 'A', ok: true, turnId: 't1' });

    await vi.waitFor(() => expect(mocks.displayNotification).toHaveBeenCalledTimes(1));
  });

  it('正在看该会话时不弹完成通知，并撤掉该会话上一轮的完成提醒', async () => {
    setActiveSession('s1');
    notificationTurnFinished({ sessionId: 's1', sessionTitle: 'A', ok: true, turnId: 't1' });

    await vi.waitFor(() => expect(mocks.cancelNotification).toHaveBeenCalledWith('alert-done-s1'));
    expect(mocks.displayNotification).not.toHaveBeenCalled();
  });

  it('用户主动停止不弹通知，并撤掉该会话的完成提醒', async () => {
    notificationTurnFinished({
      sessionId: 's1',
      sessionTitle: 'A',
      ok: false,
      turnId: 't1',
      status: 'cancelled',
    });

    await vi.waitFor(() => expect(mocks.cancelNotification).toHaveBeenCalledWith('alert-done-s1'));
    expect(mocks.displayNotification).not.toHaveBeenCalled();
  });

  it('两个 requestId 的等待通知各占一条，互不覆盖', async () => {
    notificationWaiting('s1', 'A', '工具调用等待授权', 'req1');
    notificationWaiting('s2', 'B', '有一个问题需要回答', 'req2');

    await vi.waitFor(() => expect(mocks.displayNotification).toHaveBeenCalledTimes(2));
    expect(shownId(0)).toBe('alert-waiting-req1');
    expect(shownId(1)).toBe('alert-waiting-req2');
  });

  it('正在看该会话时审批请求不弹横幅（卡片就在眼前）', () => {
    setActiveSession('s1');
    notificationWaiting('s1', 'A', '工具调用等待授权', 'req1');

    expect(mocks.displayNotification).not.toHaveBeenCalled();
  });

  it('看别的会话时审批请求仍弹横幅（否则那一轮会一直空等）', async () => {
    setActiveSession('s2');
    notificationWaiting('s1', 'A', '工具调用等待授权', 'req1');

    await vi.waitFor(() => expect(mocks.displayNotification).toHaveBeenCalledTimes(1));
    expect(shownId(0)).toBe('alert-waiting-req1');
  });

  it('断线对账补发中性提醒，同一 turnKey 只补一次', async () => {
    notificationReconciled({
      sessionId: 's1',
      sessionTitle: 'A',
      turnKey: '2026-12-02T10:00:00Z-3',
    });
    notificationReconciled({
      sessionId: 's1',
      sessionTitle: 'A',
      turnKey: '2026-12-02T10:00:00Z-3',
    });

    await vi.waitFor(() => expect(mocks.displayNotification).toHaveBeenCalledTimes(1));
    expect(shownId(0)).toBe('alert-done-s1');
    expect(mocks.displayNotification.mock.calls[0][0].title).toBe('任务已结束');
  });

  it('正在看该会话时断线对账不补提醒', () => {
    setActiveSession('s1');
    notificationReconciled({ sessionId: 's1', sessionTitle: 'A', turnKey: 'k1' });

    expect(mocks.displayNotification).not.toHaveBeenCalled();
  });

  it('重复的 turn.started（SSE 重放/列表轮询）不再撤完成通知', () => {
    notificationTurnStarted('s1', 'A'); // 第一次：新一轮开始，撤上一轮
    mocks.cancelNotification.mockClear();

    notificationTurnStarted('s1', 'A'); // 第二次：重放/轮询，只刷新状态
    expect(mocks.cancelNotification).not.toHaveBeenCalledWith('alert-done-s1');
  });

  it('通知权限被拒绝后不再尝试展示', async () => {
    mocks.requestPermission.mockResolvedValueOnce({ authorizationStatus: 0 });
    notificationTurnFinished({ sessionId: 's1', sessionTitle: 'A', ok: true, turnId: 't1' });

    await vi.waitFor(() => expect(mocks.requestPermission).toHaveBeenCalledTimes(1));
    expect(mocks.displayNotification).not.toHaveBeenCalled();

    notificationTurnFinished({ sessionId: 's2', sessionTitle: 'B', ok: true, turnId: 't2' });
    await Promise.resolve();
    expect(mocks.requestPermission).toHaveBeenCalledTimes(1);
    expect(mocks.displayNotification).not.toHaveBeenCalled();
  });
});

describe('桌面已查看抑制', () => {
  beforeEach(() => {
    __resetForTest();
    mocks.displayNotification.mockClear();
    mocks.cancelNotification.mockClear();
    mocks.cancelAllNotifications.mockClear();
    mocks.requestPermission.mockClear();
  });

  it('PC 查看时刻不早于终态时刻时，完成通知不弹并撤掉旧提醒', async () => {
    notificationSessionViewed('s1', '2026-12-04T10:00:05Z');
    mocks.cancelNotification.mockClear();

    notificationTurnFinished({
      sessionId: 's1',
      sessionTitle: 'A',
      ok: true,
      turnId: 't1',
      at: '2026-12-04T10:00:00Z',
    });

    await vi.waitFor(() => expect(mocks.cancelNotification).toHaveBeenCalledWith('alert-done-s1'));
    expect(mocks.displayNotification).not.toHaveBeenCalled();
  });

  it('PC 查看早于终态时刻（看完后又跑完一轮）时仍要弹', async () => {
    notificationSessionViewed('s1', '2026-12-04T10:00:00Z');

    notificationTurnFinished({
      sessionId: 's1',
      sessionTitle: 'A',
      ok: true,
      turnId: 't2',
      at: '2026-12-04T10:05:00Z',
    });

    await vi.waitFor(() => expect(mocks.displayNotification).toHaveBeenCalledTimes(1));
    expect(shownId(0)).toBe('alert-done-s1');
  });

  it('session.viewed 撤掉该会话的等待告警', async () => {
    notificationWaiting('s1', 'A', '工具调用等待授权', 'req1');
    await vi.waitFor(() => expect(mocks.displayNotification).toHaveBeenCalledTimes(1));
    mocks.cancelNotification.mockClear();

    notificationSessionViewed('s1', '2026-12-04T10:00:00Z');
    expect(mocks.cancelNotification).toHaveBeenCalledWith('alert-waiting-req1');
  });

  it('断线对账时 PC 已看过（viewedAt >= producedAt）不补提醒', () => {
    notificationReconciled({
      sessionId: 's1',
      sessionTitle: 'A',
      turnKey: 'k1',
      viewedAt: '2026-12-04T10:00:05Z',
      producedAt: '2026-12-04T10:00:00Z',
    });

    expect(mocks.displayNotification).not.toHaveBeenCalled();
  });

  it('断线对账时 PC 查看早于产出仍补提醒', async () => {
    notificationReconciled({
      sessionId: 's1',
      sessionTitle: 'A',
      turnKey: 'k2',
      viewedAt: '2026-12-04T10:00:00Z',
      producedAt: '2026-12-04T10:05:00Z',
    });

    await vi.waitFor(() => expect(mocks.displayNotification).toHaveBeenCalledTimes(1));
    expect(shownId(0)).toBe('alert-done-s1');
  });
});
