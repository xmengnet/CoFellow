// 本地通知 + 前台服务保活（Android）。
//
// 目标（P0）：
//   - 常驻通知作为前台服务存活凭证，进程不在后台冻结，notable SSE 继续收事件；
//   - 通知反映真实状态：已连接 / 工作中 / 等输入 / 完成 / 失败；
//   - 完成与等输入走 HIGH 渠道横幅提醒，只在「从运行中转出」时触发；
//   - 通知可直接回到对应会话，运行中提供「停止本轮」动作。
//
// 边界（docs/status/mobile-rn-2026-11-29.md §19）：
//   - Android 16 Live Updates（超级岛）需要 setRequestPromotedOngoing +
//     setShortCriticalText，Notifee 9.1.8 未暴露，P1 用本地原生模块补；
//   - 厂商私有实时通知 SDK 不在通用包范围内；
//   - iOS 灵动岛需要 ActivityKit 原生扩展，暂无 iOS 工程。

import notifee, {
  AndroidCategory,
  AndroidForegroundServiceType,
  AndroidImportance,
  AuthorizationStatus,
  EventType,
} from '@notifee/react-native';
import * as SecureStore from 'expo-secure-store';
import { AppState, Platform } from 'react-native';
import { router } from 'expo-router';

import { hideLiveUpdate, liveUpdateAvailable, showLiveUpdate } from './live-update';
import {
  buildResidentView,
  type ResidentOutcome,
  type ResidentSession,
  type ResidentView,
} from './resident';

const ENABLED_KEY = 'notify.enabled';
const PENDING_SESSION_KEY = 'notify.pendingSession';

const RESIDENT_ID = 'cofellow-resident';
const RESIDENT_CHANNEL = 'resident-v1';
const RESIDENT_MIN_CHANNEL = 'resident-min-v1';
const ALERT_CHANNEL = 'alerts-v1';
const ALERT_DONE_ID = 'alert-done';
const ALERT_WAITING_ID = 'alert-waiting';

/** 面向通知推导的会话投影（文案规则见 resident.ts）。 */
type ActiveSession = ResidentSession;

let enabled = true;
let initialized = false;
let permissionChecked = false;
let appActive = AppState.currentState === 'active';
let activeSessionId: string | null = null;
let connected = false;
/** 桌面此刻是否可达；只影响常驻通知文案，不影响前台服务是否存活。 */
let hostOnline = false;
let hostname = '';
let stopHandler: ((sessionId: string) => void) | null = null;

const active = new Map<string, ActiveSession>();
/** 最近一轮的终态：上岛显示「已完成/发送失败」；下轮开始或用户停止时清空。 */
let lastOutcome: ResidentOutcome | null = null;
/** 同一 turn.finished 可能同时来自会话 SSE 与 notable 流：按 turnId 去重。 */
const finishedTurns = new Set<string>();
/** 同一 requestId 的审批只提醒一次。 */
const alertedRequests = new Set<string>();
let refreshTimer: ReturnType<typeof setTimeout> | null = null;
let lastActivityAt = 0;

/** initNotifications 在根布局挂载时调用一次：建通道、恢复开关、注册点击。 */
export async function initNotifications(): Promise<void> {
  if (initialized) return;
  initialized = true;
  try {
    const saved = await SecureStore.getItemAsync(ENABLED_KEY);
    enabled = saved !== '0';
    if (Platform.OS === 'android') {
      await notifee.createChannel({
        id: RESIDENT_CHANNEL,
        name: '任务状态',
        importance: AndroidImportance.LOW,
        vibration: false,
        sound: undefined,
        badge: false,
      });
      await notifee.createChannel({
        id: RESIDENT_MIN_CHANNEL,
        name: '任务状态（超级岛）',
        importance: AndroidImportance.MIN,
        vibration: false,
        sound: undefined,
        badge: false,
      });
      await notifee.createChannel({
        id: ALERT_CHANNEL,
        name: '任务提醒',
        importance: AndroidImportance.HIGH,
        vibration: true,
      });
    }
  } catch {
    /* 通知不可用不影响主流程 */
  }

  AppState.addEventListener('change', (state) => {
    appActive = state === 'active';
    if (appActive) void drainPendingTap();
  });

  notifee.onForegroundEvent(({ type, detail }) => {
    const sessionId = detail.notification?.data?.sessionId;
    if (type === EventType.PRESS) {
      if (typeof sessionId === 'string' && sessionId) {
        router.push(`/chat/${sessionId}`);
      } else {
        router.push('/');
      }
      return;
    }
    if (type === EventType.ACTION_PRESS) {
      if (detail.pressAction?.id === 'stop' && typeof sessionId === 'string' && sessionId) {
        stopHandler?.(sessionId);
      }
    }
  });
}

/** registerStopHandler 由根布局注册：通知栏「停止本轮」在应用前台时直接打断。 */
export function registerStopHandler(handler: ((sessionId: string) => void) | null): void {
  stopHandler = handler;
}

async function ensurePermission(): Promise<boolean> {
  try {
    const settings = await notifee.requestPermission();
    permissionChecked = true;
    return (
      settings.authorizationStatus === AuthorizationStatus.AUTHORIZED ||
      settings.authorizationStatus === AuthorizationStatus.PROVISIONAL
    );
  } catch {
    return false;
  }
}

export async function setNotificationsEnabled(value: boolean): Promise<void> {
  enabled = value;
  try {
    await SecureStore.setItemAsync(ENABLED_KEY, value ? '1' : '0');
    if (value) {
      await ensurePermission();
      if (connected) await refreshResident();
    } else {
      await stopResident();
      await notifee.cancelAllNotifications();
    }
  } catch {
    /* ignore */
  }
}

export async function getNotificationsEnabled(): Promise<boolean> {
  try {
    const saved = await SecureStore.getItemAsync(ENABLED_KEY);
    if (saved != null) enabled = saved !== '0';
  } catch {
    /* ignore */
  }
  return enabled;
}

/** setActiveSession 由聊天页维护：正在看的会话不重复弹完成/等待提醒。 */
export function setActiveSession(sessionId: string | null): void {
  activeSessionId = sessionId;
}

/** setConnection 由根布局在配对就绪/断开时调用：控制前台服务与常驻通知。 */
export function setConnection(isConnected: boolean, host = ''): void {
  connected = isConnected;
  hostname = host || '';
  if (!connected || !enabled) {
    void stopResident();
    return;
  }
  // ready 的前提是刚探活成功；先按可达处理，真实心跳失败会再纠正。
  // 不这样做的话，启动瞬间会先闪一下「重连中」再消失。
  hostOnline = true;
  void refreshResident();
}

/**
 * setHostOnline 更新「桌面是否可达」，只改常驻通知的文案。
 *
 * 不在这里停前台服务：桌面暂时离线时，服务活着才能让 notable SSE 按退避
 * 重连、后台也能在桌面回来时立刻收到事件；停掉会让应用被系统冻结，
 * 恢复只能等用户重新打开 App。
 */
export function setHostOnline(value: boolean): void {
  if (hostOnline === value) return;
  hostOnline = value;
  if (connected && enabled) void refreshResident();
}

// ── 会话状态入口（聊天 SSE / 全局 notable 共用） ─────────────────────────────

export function notificationTurnStarted(sessionId: string, sessionTitle: string): void {
  const previous = active.get(sessionId);
  active.set(sessionId, {
    id: sessionId,
    title: sessionTitle || previous?.title || '任务',
    state: 'running',
    detail: '正在思考…',
  });
  // 新轮开始：旧的「任务完成/需要确认」提醒与上岛终态都已过期，撤掉。
  lastOutcome = null;
  void notifee.cancelNotification(ALERT_DONE_ID);
  scheduleResident(true);
}

/** notificationActivity 更新进行中的动作与最新回复预览。 */
export function notificationActivity(
  sessionId: string,
  detail: string,
  preview?: string,
): void {
  const current = active.get(sessionId);
  if (!current) return;
  active.set(sessionId, {
    ...current,
    state: 'running',
    detail,
    preview: preview?.trim() ? preview : current.preview,
  });
  scheduleResident();
}

export function notificationWaiting(
  sessionId: string,
  sessionTitle: string,
  label: string,
  requestId?: string,
): void {
  const current = active.get(sessionId);
  active.set(sessionId, {
    id: sessionId,
    title: sessionTitle || current?.title || '任务',
    state: 'waiting',
    detail: label,
  });
  scheduleResident(true);

  const key = requestId || `${sessionId}:${label}`;
  if (alertedRequests.has(key)) return;
  alertedRequests.add(key);
  void fireAlert(
    ALERT_WAITING_ID,
    '需要你的确认',
    `${truncate(active.get(sessionId)?.title || '任务', 40)}\n${label}`,
    sessionId,
    '#a15c00',
  );
}

/** notificationAnswered 用户答复后把会话状态拉回运行中。 */
export function notificationAnswered(sessionId: string): void {
  const current = active.get(sessionId);
  if (!current || current.state !== 'waiting') return;
  active.set(sessionId, { ...current, state: 'running', detail: '正在处理…' });
  scheduleResident(true);
}

export function notificationTurnFinished(params: {
  sessionId: string;
  sessionTitle: string;
  ok: boolean;
  message?: string;
  turnId?: string;
  status?: string;
}): void {
  const dedupeKey = params.turnId || `${params.sessionId}:finished`;
  if (finishedTurns.has(dedupeKey)) return;
  finishedTurns.add(dedupeKey);
  if (finishedTurns.size > 50) {
    const first = finishedTurns.values().next().value;
    if (first) finishedTurns.delete(first);
  }

  const current = active.get(params.sessionId);
  active.delete(params.sessionId);
  // 终态留在超级岛上：参考 zcode-remote-app 的状态集合，完成/失败都要可感知。
  // 用户主动停止没有「回来看结果」的语义；正在看这个会话时也不重复提示。
  const watching = appActive && activeSessionId === params.sessionId;
  if (params.status === 'cancelled' || watching) {
    lastOutcome = null;
  } else {
    lastOutcome = {
      title: params.sessionTitle || current?.title || '任务',
      body: params.ok
        ? truncate(current?.preview || '任务已完成', 60)
        : truncate(params.message || '任务失败', 60),
      sessionId: params.sessionId,
      ok: params.ok,
    };
  }
  scheduleResident(true);
  if (!enabled) return;
  // 用户主动停止不是失败：不弹红色告警，并撤掉上一轮的完成提醒。
  if (params.status === 'cancelled') {
    void notifee.cancelNotification(ALERT_DONE_ID);
    return;
  }
  if (watching) return;
  const body = params.ok
    ? truncate(params.sessionTitle, 40)
    : `${truncate(params.sessionTitle, 40)}${params.message ? `\n${truncate(params.message)}` : ''}`;
  void fireAlert(
    ALERT_DONE_ID,
    params.ok ? '任务完成' : '任务失败',
    body,
    params.sessionId,
    params.ok ? '#1a7f45' : '#c4342b',
  );
}

/** clearSessionNotification 由聊天页在快照显示没有待处理交互时调用。 */
export function clearSessionNotification(sessionId: string): void {
  active.delete(sessionId);
  scheduleResident(true);
}

// ── 常驻通知 / 前台服务 ─────────────────────────────────────────────────────

function scheduleResident(immediate = false): void {
  if (immediate) {
    if (refreshTimer) {
      clearTimeout(refreshTimer);
      refreshTimer = null;
    }
    void refreshResident();
    return;
  }
  const now = Date.now();
  if (now - lastActivityAt < 600) return;
  lastActivityAt = now;
  if (refreshTimer) return;
  refreshTimer = setTimeout(() => {
    refreshTimer = null;
    void refreshResident();
  }, 400);
}

async function stopResident(): Promise<void> {
  if (refreshTimer) {
    clearTimeout(refreshTimer);
    refreshTimer = null;
  }
  // 断开/关闭通知后旧终态不再有意义，避免下次连上突然挂着一条「已完成」。
  lastOutcome = null;
  void hideLiveUpdate();
  try {
    await notifee.stopForegroundService();
    await notifee.cancelNotification(RESIDENT_ID);
  } catch {
    /* ignore */
  }
}

/**
 * refreshResident 重绘常驻通知（同时是前台服务通知）。
 *
 * 内容优先级：单个会话 → 会话名 + 动作/预览；多个 → 任务列表 + 计数；
 * 空闲 → 主机名 · 已连接。只有已连接且通知开启时才是前台服务。
 */
async function refreshResident(): Promise<void> {
  if (!enabled || !connected || Platform.OS !== 'android') return;
  if (!permissionChecked) {
    const granted = await ensurePermission();
    // 没有通知权限时前台服务通知也不可见；不强行占用电量。
    if (!granted) return;
  }

  const sessions = [...active.values()];
  const view: ResidentView = buildResidentView({
    sessions,
    hostname,
    hostOnline,
    outcome: lastOutcome,
  });
  // 有 Live Updates（超级岛）可见时，FGS 通知降到 MIN 通道：
  // 岛/胶囊负责可见展示，避免通知栏出现两份同样内容。
  const live = await liveUpdateAvailable();
  const residentChannel = live && view.island ? RESIDENT_MIN_CHANNEL : RESIDENT_CHANNEL;
  const actions =
    sessions.length === 1 && sessions[0].state === 'running'
      ? [{ title: '停止本轮', pressAction: { id: 'stop' } }]
      : undefined;

  try {
    await notifee.displayNotification({
      id: RESIDENT_ID,
      title: view.title,
      body: view.body,
      android: {
        channelId: residentChannel,
        smallIcon: 'ic_notification',
        ongoing: true,
        onlyAlertOnce: true,
        autoCancel: false,
        asForegroundService: true,
        foregroundServiceTypes: [
          AndroidForegroundServiceType.FOREGROUND_SERVICE_TYPE_CONNECTED_DEVICE,
        ],
        category: AndroidCategory.PROGRESS,
        progress: {
          max: 100,
          current: 100,
          indeterminate: sessions.length > 0,
        },
        showTimestamp: true,
        timestamp: Date.now(),
        pressAction: { id: 'default', launchActivity: 'default' },
        actions,
      },
      data: { sessionId: view.sessionId, kind: 'resident', chip: view.chip },
    });
  } catch {
    /* 前台服务启动失败不影响聊天 */
  }

  // Android 16 Live Updates（超级岛）：运行中/等输入/已完成/发送失败/重连中；
  // 空闲时撤掉。API < 36 由原生模块返回 false，自动回退普通通知。
  if (view.island && view.chip) {
    void showLiveUpdate({
      title: view.title,
      body: view.body,
      chip: view.chip,
      sessionId: view.sessionId,
    });
  } else {
    void hideLiveUpdate();
  }
}

async function fireAlert(
  id: string,
  title: string,
  body: string,
  sessionId: string,
  color: string,
): Promise<void> {
  if (!enabled) return;
  try {
    if (!permissionChecked) {
      const granted = await ensurePermission();
      if (!granted) return;
    }
    await notifee.displayNotification({
      id,
      title,
      body,
      android: {
        channelId: ALERT_CHANNEL,
        smallIcon: 'ic_notification',
        autoCancel: true,
        color,
        pressAction: { id: 'default', launchActivity: 'default' },
      },
      data: { sessionId, kind: 'alert' },
    });
  } catch {
    /* ignore */
  }
}

function truncate(text: string, max = 120): string {
  const value = String(text ?? '').replace(/\s+/g, ' ').trim();
  const runes = Array.from(value);
  return runes.length > max ? `${runes.slice(0, max - 1).join('')}…` : value;
}

// ── 点击通知的导航 ─────────────────────────────────────────────────────────

export async function handleInitialNotification(): Promise<void> {
  try {
    const initial = await notifee.getInitialNotification();
    const sessionId = initial?.notification?.data?.sessionId;
    setTimeout(() => {
      if (typeof sessionId === 'string' && sessionId) router.push(`/chat/${sessionId}`);
    }, 600);
  } catch {
    /* ignore */
  }
}

async function drainPendingTap(): Promise<void> {
  try {
    const sessionId = await SecureStore.getItemAsync(PENDING_SESSION_KEY);
    if (!sessionId) return;
    await SecureStore.deleteItemAsync(PENDING_SESSION_KEY);
    setTimeout(() => router.push(`/chat/${sessionId}`), 300);
  } catch {
    /* ignore */
  }
}

/** index.js 的后台任务也用这个键（避免把 capability 写进通知 data）。 */
export { PENDING_SESSION_KEY };
