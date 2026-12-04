// 本地通知 + 前台服务保活（Android）。
//
// 目标（P0）：
//   - 常驻通知作为前台服务存活凭证，进程不在后台冻结，notable SSE 继续收事件；
//   - 通知反映真实状态：已连接 / 工作中 / 等输入 / 完成 / 失败；
//   - 完成与等输入走 HIGH 渠道横幅提醒，只在「从运行中转出」时触发；
//   - 通知可直接回到对应会话，运行中提供「停止本轮」动作。
//
// 常驻通知只有一条：由 native/live-update 的 ResidentService 发布，同时
// 承担 startForeground、Android 16 Live Updates（超级岛）与点击导航。
// Notifee 只负责 HIGH 告警，不再创建前台服务通知——两条常驻通知会让
// 通知栏出现重复条目，HyperOS 也不会把非前台服务的那条上岛。
//
// 边界（docs/status/mobile-rn-2026-11-29.md §19/§21）：
//   - 厂商私有实时通知 SDK 不在通用包范围内；
//   - iOS 灵动岛需要 ActivityKit 原生扩展，暂无 iOS 工程。

import notifee, {
  AndroidImportance,
  AuthorizationStatus,
  EventType,
} from '@notifee/react-native';
import * as SecureStore from 'expo-secure-store';
import { AppState, DeviceEventEmitter, Platform } from 'react-native';
import { router } from 'expo-router';

import { hideResident, showResident } from './resident-native';
import {
  buildResidentView,
  type ResidentOutcome,
  type ResidentSession,
  type ResidentView,
} from './resident';

const ENABLED_KEY = 'notify.enabled';
const PENDING_SESSION_KEY = 'notify.pendingSession';

/** 原生动作接收器发来的「停止本轮」事件（见 ResidentActionReceiver.kt）。 */
const STOP_TURN_EVENT = 'cofellow:stopTurn';
const ALERT_CHANNEL = 'alerts-v1';

/**
 * 完成/失败告警按会话区分：同一会话复用同一 ID（新终态替换旧通知），
 * 不同会话各占一条。全局单条 ID 会让后完成的会话覆盖先完成的，
 * 也会被任意会话的 turn.started 误撤。
 */
function alertDoneId(sessionId: string): string {
  return `alert-done-${sessionId}`;
}

/**
 * 等待告警按 requestId 区分：多个会话同时等待时互不覆盖，
 * 答复/轮次收尾时能精确撤销对应那一条。
 */
function alertWaitingId(requestId: string): string {
  return `alert-waiting-${requestId}`;
}

/** 面向通知推导的会话投影（文案规则见 resident.ts）。 */
type ActiveSession = ResidentSession;

let enabled = true;
let initialized = false;
let permissionChecked = false;
/** 最近一次权限检查结果；false 时不再尝试展示，前台服务也不启动。 */
let permissionGranted: boolean | null = null;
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
/** 已展示的等待告警：requestId → 通知 ID + 所属会话（答复/轮次收尾时精确撤销）。 */
const waitingAlerts = new Map<string, { id: string; sessionId: string }>();
/**
 * 桌面「真实查看」某会话的时刻（毫秒）。来自 session.viewed 事件与列表 viewedAt。
 *
 * 用途：PC 上已经看过结果，手机不该再弹「任务完成」。判据是「查看时刻 >= 产出时刻」，
 * 而不是「PC 窗口有没有焦点」——电脑放着没人时窗口可能一直挂在前台。
 */
const viewedAt = new Map<string, number>();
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

  // 常驻通知的「停止本轮」由原生接收器转发到这里；应用在前台/后台都能处理，
  // 因为前台服务保活时 JS 仍在运行。
  DeviceEventEmitter.addListener(STOP_TURN_EVENT, (sessionId) => {
    if (typeof sessionId === 'string' && sessionId) stopHandler?.(sessionId);
  });

  notifee.onForegroundEvent(({ type, detail }) => {
    if (type !== EventType.PRESS) return;
    const sessionId = detail.notification?.data?.sessionId;
    if (typeof sessionId === 'string' && sessionId) {
      router.push(`/chat/${sessionId}`);
    } else {
      router.push('/');
    }
  });
}

/** registerStopHandler 由根布局注册：通知栏「停止本轮」转成 JS 后直接打断。 */
export function registerStopHandler(handler: ((sessionId: string) => void) | null): void {
  stopHandler = handler;
}

async function ensurePermission(): Promise<boolean> {
  try {
    const settings = await notifee.requestPermission();
    permissionChecked = true;
    permissionGranted =
      settings.authorizationStatus === AuthorizationStatus.AUTHORIZED ||
      settings.authorizationStatus === AuthorizationStatus.PROVISIONAL;
    return permissionGranted;
  } catch {
    permissionGranted = false;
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
      // 通知中心已被清空，撤销表也要跟着清，避免下次开启后拿着旧 ID 空撤。
      waitingAlerts.clear();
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
  // 已经是 running 说明这是重放/重复信号（聊天页 SSE 重连、列表轮询补齐）：
  // 只刷新标题与动作，不再撤上一轮的完成提醒——否则用户还没看到的通知会被撤掉。
  const alreadyRunning = previous?.state === 'running';
  active.set(sessionId, {
    id: sessionId,
    title: sessionTitle || previous?.title || '任务',
    state: 'running',
    detail: alreadyRunning ? previous?.detail || '正在思考…' : '正在思考…',
  });
  if (!alreadyRunning) {
    // 新轮开始：该会话上一轮的「任务完成/需要确认」提醒与上岛终态都已过期。
    // 只撤自己的：别的会话的完成通知不能被这一轮开始误撤。
    if (lastOutcome?.sessionId === sessionId) lastOutcome = null;
    clearWaitingAlertsForSession(sessionId);
    void notifee.cancelNotification(alertDoneId(sessionId));
  }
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

  // 用户正看着这个会话：卡片就在眼前，不再弹横幅（常驻通知仍显示「等输入」）。
  // 别的会话的阻塞即使 App 在前台也要弹，否则那一轮会一直空等。
  if (appActive && activeSessionId === sessionId) return;

  const key = requestId || `${sessionId}:${label}`;
  if (alertedRequests.has(key)) return;
  alertedRequests.add(key);
  // requestId 唯一，正常不会重复；加个上限防止长命进程里无限增长。
  if (alertedRequests.size > 200) {
    const first = alertedRequests.values().next().value;
    if (first) alertedRequests.delete(first);
  }
  const id = alertWaitingId(key);
  waitingAlerts.set(key, { id, sessionId });
  void fireAlert(
    id,
    '需要你的确认',
    `${truncate(active.get(sessionId)?.title || '任务', 40)}\n${label}`,
    sessionId,
    '#a15c00',
  );
}

/**
 * notificationAnswered 用户答复后把会话状态拉回运行中，并撤掉对应的等待告警。
 *
 * requestId 可选：本端答复与 settled 事件都带它，能精确撤一条；
 * 只有会话 ID 时（旧调用点）退化为撤该会话的全部等待告警。
 */
export function notificationAnswered(sessionId: string, requestId?: string): void {
  const current = active.get(sessionId);
  if (current && current.state === 'waiting') {
    active.set(sessionId, { ...current, state: 'running', detail: '正在处理…' });
    scheduleResident(true);
  }
  if (requestId) {
    clearWaitingAlert(requestId);
  } else {
    clearWaitingAlertsForSession(sessionId);
  }
}

export function notificationTurnFinished(params: {
  sessionId: string;
  sessionTitle: string;
  ok: boolean;
  message?: string;
  turnId?: string;
  status?: string;
  /** 服务端盖章的终态时刻（ISO）；用于与桌面查看时刻比较，判断 PC 是否已看过。 */
  at?: string;
}): void {
  // turnId 缺失时用 3 秒窗口兜底：同一轮的双源事件仍去重，但不会把
  // 同一会话后续轮次永久挡住（固定 key 会让第二次完成起就再也不弹）。
  const dedupeKey =
    params.turnId || `${params.sessionId}:finished:${Math.floor(Date.now() / 3000)}`;
  if (finishedTurns.has(dedupeKey)) return;
  finishedTurns.add(dedupeKey);
  if (finishedTurns.size > 50) {
    const first = finishedTurns.values().next().value;
    if (first) finishedTurns.delete(first);
  }

  const current = active.get(params.sessionId);
  active.delete(params.sessionId);
  // 轮次收尾：该会话的等待告警一定失效（等待者随 ctx 退出，卡片已消失）。
  clearWaitingAlertsForSession(params.sessionId);
  // 终态留在超级岛上：参考 zcode-remote-app 的状态集合，完成/失败都要可感知。
  // 用户主动停止没有「回来看结果」的语义；正在看这个会话时也不重复提示。
  const watching = appActive && activeSessionId === params.sessionId;
  // PC 已经看过这次产出（查看时刻不早于终态时刻）：同一个人已在电脑前看到结果，
  // 手机再弹就是纯噪音。判据用「查看时刻 >= 产出时刻」，不看 PC 窗口焦点。
  const finishedAt = params.at ? Date.parse(params.at) : Date.now();
  const seenAt = viewedAt.get(params.sessionId) ?? 0;
  const viewedOnPc = seenAt > 0 && Number.isFinite(finishedAt) && seenAt >= finishedAt;
  if (params.status === 'cancelled' || watching || viewedOnPc) {
    // 只清自己的上岛终态：别的会话的「已完成」不能被这一轮收尾抹掉。
    if (lastOutcome?.sessionId === params.sessionId) lastOutcome = null;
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
  // 用户主动停止不是失败：不弹红色告警，并撤掉该会话上一轮的完成提醒。
  if (params.status === 'cancelled') {
    void notifee.cancelNotification(alertDoneId(params.sessionId));
    return;
  }
  if (watching || viewedOnPc) {
    // 用户正在看这个会话（手机或 PC）：撤掉该会话上一轮的完成提醒，不弹新的。
    void notifee.cancelNotification(alertDoneId(params.sessionId));
    return;
  }
  const body = params.ok
    ? truncate(params.sessionTitle, 40)
    : `${truncate(params.sessionTitle, 40)}${params.message ? `\n${truncate(params.message)}` : ''}`;
  void fireAlert(
    alertDoneId(params.sessionId),
    params.ok ? '任务完成' : '任务失败',
    body,
    params.sessionId,
    params.ok ? '#1a7f45' : '#c4342b',
  );
}

/**
 * notificationReconciled 补发「断线期间完成」的提醒。
 *
 * notable 流按设计不重放，SSE 断线期间完成的轮次不会补发事件；重连后
 * 用会话列表对账，对「不在运行且列表有变化」的会话补一条中性提醒。
 * 列表元数据没有成功/失败状态，文案不写「完成/失败」，也不写上岛终态，
 * 避免把失败误报成已完成。turnKey 用于去重（同一份列表快照只补一次）。
 */
export function notificationReconciled(params: {
  sessionId: string;
  sessionTitle: string;
  turnKey: string;
  /** 桌面最近一次查看该会话的时刻（ISO）；不早于产出时刻说明 PC 已看过。 */
  viewedAt?: string;
  /** 该会话最近一次产出时刻（ISO，通常是 updatedAt）；用于与 viewedAt 比较。 */
  producedAt?: string;
}): void {
  const dedupeKey = `reconcile-${params.sessionId}-${params.turnKey}`;
  if (finishedTurns.has(dedupeKey)) return;
  finishedTurns.add(dedupeKey);
  if (finishedTurns.size > 50) {
    const first = finishedTurns.values().next().value;
    if (first) finishedTurns.delete(first);
  }
  if (!enabled) return;
  // 用户正看着这个会话：结果就在眼前，不补提醒。
  if (appActive && activeSessionId === params.sessionId) return;
  // PC 已经看过这次产出：断线期间人就在电脑前，手机不必再补一条。
  const seenAt = params.viewedAt ? Date.parse(params.viewedAt) : 0;
  const producedAt = params.producedAt ? Date.parse(params.producedAt) : 0;
  if (seenAt > 0 && Number.isFinite(seenAt) && Number.isFinite(producedAt) && seenAt >= producedAt) {
    return;
  }
  void fireAlert(
    alertDoneId(params.sessionId),
    '任务已结束',
    truncate(params.sessionTitle, 40),
    params.sessionId,
    '#2f6feb',
  );
}

/**
 * notificationSessionViewed 桌面正在真实查看某会话：撤掉该会话的提醒并记下查看时刻。
 *
 * 由 notable 流的 session.viewed 事件驱动。它解决「PC 上刚看完结果，手机还弹
 * 任务完成」的噪音：查看时刻不早于产出时刻时，后续 turn.finished 不再弹。
 * 同时撤掉该会话已展示的完成/等待告警——人已经在电脑前处理过了。
 */
export function notificationSessionViewed(sessionId: string, at?: string): void {
  if (!sessionId) return;
  const ms = at ? Date.parse(at) : Date.now();
  const stamp = Number.isFinite(ms) ? ms : Date.now();
  const prev = viewedAt.get(sessionId) ?? 0;
  if (stamp > prev) viewedAt.set(sessionId, stamp);
  // 该会话的完成提醒与等待告警都已过期：PC 上已经看到/处理了。
  void notifee.cancelNotification(alertDoneId(sessionId));
  clearWaitingAlertsForSession(sessionId);
  // 只有上岛终态确实属于该会话时才需要重绘常驻通知：session.viewed 每 5 秒
  // 会重复到达，无脑 scheduleResident 会让通知栏跟着抖动。
  if (lastOutcome?.sessionId === sessionId) {
    lastOutcome = null;
    scheduleResident(true);
  }
}

/** clearSessionNotification 由聊天页/列表对账在会话空闲时调用。 */
export function clearSessionNotification(sessionId: string): void {
  // 没有登记过状态就不必重绘常驻通知：列表每次刷新都会遍历全部会话，
  // 无脑 scheduleResident 会让通知栏跟着列表刷新频率抖动。
  if (!active.has(sessionId)) return;
  active.delete(sessionId);
  scheduleResident(true);
}

/** clearWaitingAlert 撤销一条等待告警（答复或请求被取消后调用）。幂等。 */
function clearWaitingAlert(requestId: string): void {
  const entry = waitingAlerts.get(requestId);
  if (!entry) return;
  waitingAlerts.delete(requestId);
  void notifee.cancelNotification(entry.id);
}

/** clearWaitingAlertsForSession 撤销某会话的全部等待告警（轮次收尾/新一轮开始）。 */
function clearWaitingAlertsForSession(sessionId: string): void {
  for (const [key, entry] of waitingAlerts) {
    if (entry.sessionId !== sessionId) continue;
    waitingAlerts.delete(key);
    void notifee.cancelNotification(entry.id);
  }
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
  await hideResident();
}

/**
 * refreshResident 重绘常驻通知（同时是前台服务通知与超级岛）。
 *
 * 内容优先级：单个会话 → 会话名 + 动作/预览；多个 → 任务列表 + 计数；
 * 空闲 → 主机名 · 已连接。只有已连接且通知开启时才是前台服务。
 */
async function refreshResident(): Promise<void> {
  if (!enabled || !connected || Platform.OS !== 'android') return;
  // 权限被拒绝后不再启动前台服务：通知不可见，服务只会白占电量。
  if (permissionGranted === false) return;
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
  // 只有运行中的单个会话提供「停止本轮」；停止由原生接收器转成 JS 事件。
  const canStop = sessions.length === 1 && sessions[0].state === 'running';

  await showResident({
    title: view.title,
    body: view.body,
    // 空闲时 chip 为空 → 不请求提升，仍保留普通常驻通知。
    chip: view.island ? view.chip : '',
    sessionId: view.sessionId,
    canStop,
  });
}

async function fireAlert(
  id: string,
  title: string,
  body: string,
  sessionId: string,
  color: string,
): Promise<void> {
  if (!enabled) return;
  // 权限被拒绝后不再尝试展示：系统会静默丢弃，调用只是空转。
  if (permissionGranted === false) return;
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

/**
 * __resetForTest 重置模块级状态，避免用例之间互相污染。
 *
 * 生产代码不调用；导出而不是用 vi.resetModules，是因为 notifee 等原生模块
 * 的 mock 在模块重载后需要重新接线，测试会变得难读。
 */
export function __resetForTest(): void {
  enabled = true;
  initialized = false;
  permissionChecked = false;
  permissionGranted = null;
  appActive = true;
  activeSessionId = null;
  connected = false;
  hostOnline = false;
  hostname = '';
  stopHandler = null;
  active.clear();
  lastOutcome = null;
  finishedTurns.clear();
  alertedRequests.clear();
  waitingAlerts.clear();
  viewedAt.clear();
  if (refreshTimer) {
    clearTimeout(refreshTimer);
    refreshTimer = null;
  }
  lastActivityAt = 0;
}
