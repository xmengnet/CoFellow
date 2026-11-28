// 浏览器桌面通知（Web 端的 P2 能力，对齐原生宿主的 internal/notify 策略）。
//
// 分工与原生一致：
//   - 策略在 Go 侧（internal/notify.Decide）？不——Web 客户端拿不到那个判定，
//     因为它依赖窗口焦点。浏览器自己就有 document.visibilityState 与
//     document.hasFocus()，判定必须在这里做。
//   - 因此本文件是 Web 端的策略层，规则与 Go 侧一一对应：
//     ① 总开关关闭 → 静默；② 用户主动停止 → 不打扰；
//     ③ 页面可见且前台 → 终态静默；④ 交互请求仅在「可见 + 正是当前会话」时静默；
//     ⑤ 提示音关闭只影响声音。
//
// 事实来源：/api/notable-events 的跨会话 SSE 流（终态 + 三类交互请求）。
// 普通会话级 SSE 只覆盖当前显示会话，收不到别的会话跑完的事实。

import type { TurnEvent } from '../types';

// 与原生侧 internal/notify/notify.go 的 DedupeWindow 保持一致（3 秒）。
const DEDUPE_WINDOW_MS = 3000;

// 与原生侧配置同名的本地开关：浏览器通知不需要服务端配置，
// 它只影响这台浏览器。用 localStorage 而不是 config.json，
// 因为「这台机器是否想收浏览器通知」与账号级偏好是两件事。
const STORAGE_KEY = 'cofellow.webNotifications.enabled';

type NotificationPreferences = {
  enabled: boolean;
};

function readPreferences(): NotificationPreferences {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    // 缺省开启：与原生侧「旧配置按开启处理」同一口径。
    return { enabled: raw !== 'false' };
  } catch {
    return { enabled: true };
  }
}

export function isWebNotificationEnabled(): boolean {
  return readPreferences().enabled;
}

export function setWebNotificationEnabled(enabled: boolean): void {
  try {
    localStorage.setItem(STORAGE_KEY, String(enabled));
  } catch {
    // localStorage 不可用时静默忽略：通知是旁路能力，不该影响主流程。
  }
}

/** 浏览器是否具备展示通知的最低条件。 */
export function webNotificationsSupported(): boolean {
  return typeof window !== 'undefined' && 'Notification' in window;
}

/** 当前权限状态；未请求过时是 'default'。 */
export function webNotificationPermission(): NotificationPermission {
  if (!webNotificationsSupported()) return 'denied';
  return Notification.permission;
}

/**
 * 请求权限。必须在用户手势（点击）中调用，否则浏览器会直接拒绝且不再提示。
 * 返回请求后的最终权限。
 */
export async function requestWebNotificationPermission(): Promise<NotificationPermission> {
  if (!webNotificationsSupported()) return 'denied';
  if (Notification.permission !== 'default') return Notification.permission;
  try {
    return await Notification.requestPermission();
  } catch {
    return 'denied';
  }
}

/**
 * 页面是否「正在被用户看」：可见 + 有焦点。
 *
 * 两个条件都要：仅 visible 可能是被别的窗口挡住；仅 hasFocus 可能在后台标签。
 */
function pageIsBeingViewed(): boolean {
  if (typeof document === 'undefined') return false;
  if (document.visibilityState !== 'visible') return false;
  return typeof document.hasFocus === 'function' ? document.hasFocus() : true;
}

type Decision = {
  title: string;
  body: string;
  /** 通知标签：同一 key 的通知会被浏览器替换而不是堆叠。 */
  tag: string;
  sessionId: string;
  requestId?: string;
};

/**
 * 通知 ID（与 Go 侧 notify.NotificationID 的语义对齐）。
 *
 * 终态按会话复用同一个 tag：同一任务的多条「已完成」应当替换前一条；
 * 交互请求按 RequestID 独立成条：同一会话连续两次审批是两条待办。
 */
function notificationTag(kind: 'done' | 'ask' | 'auto', sessionId: string, requestId?: string): string {
  if (kind === 'ask' && requestId) return `cof:ask:${sessionId}:${requestId}`;
  if (kind === 'auto') return `cof:auto:${sessionId}`;
  return `cof:done:${sessionId}`;
}

function firstNonEmpty(...values: (string | undefined | null)[]): string {
  for (const v of values) {
    const s = (v ?? '').trim();
    if (s) return s;
  }
  return '';
}

/** 把非空片段用「 · 」拼接；全部为空时退回 fallback。 */
function bodyWithFallback(fallback: string, ...head: (string | undefined | null)[]): string {
  const parts = head.map((v) => (v ?? '').trim()).filter(Boolean);
  return parts.length > 0 ? parts.join(' · ') : fallback;
}

/**
 * 纯判定：这条事件要不要弹、弹成什么样。返回 null 表示静默。
 *
 * 与 Go 侧 `notify.Decide` 逐条对齐，便于两端口径一致地演进。
 */
export function decideNotification(
  event: TurnEvent,
  ctx: {
    activeSessionId: string | null;
    sessionTitle?: string;
    enabled: boolean;
  },
): Decision | null {
  if (!ctx.enabled) return null;

  const payload = (event.payload ?? {}) as Record<string, unknown>;
  const sessionId = event.sessionId || '';
  const viewed = pageIsBeingViewed();

  switch (event.kind) {
    case 'turn.finished': {
      const status = String(payload.status ?? '');
      // 用户自己按的停止不该反过来打扰用户；未知状态同样不弹。
      if (status !== 'completed' && status !== 'error') return null;
      if (viewed) return null;
      const title = status === 'error' ? '任务出错' : '任务已完成';
      const body =
        status === 'error'
          ? bodyWithFallback('任务出错', ctx.sessionTitle, String(payload.errorTitle ?? ''))
          : `任务：${firstNonEmpty(ctx.sessionTitle, '任务已完成')}`;
      return { title, body, tag: notificationTag('done', sessionId), sessionId };
    }

    case 'permission.asked': {
      // 卡片就在眼前时不重复打扰；别的会话的阻塞即使页面在前台也要弹，
      // 否则那一轮会一直空等。
      if (viewed && sessionId === ctx.activeSessionId) return null;
      const requestId = String(payload.requestId ?? '');
      const reason = String(payload.reason ?? '');
      const tool = String(payload.toolName ?? '');
      return {
        title: '需要你的确认',
        body: bodyWithFallback('需要你的确认', ctx.sessionTitle, reason || tool),
        tag: notificationTag('ask', sessionId, requestId),
        sessionId,
        requestId,
      };
    }

    case 'question.asked': {
      if (viewed && sessionId === ctx.activeSessionId) return null;
      const requestId = String(payload.requestId ?? '');
      const questions = (payload.questions ?? []) as Array<{ question?: string }>;
      return {
        title: '需要你的回复',
        body: bodyWithFallback('需要你的回复', ctx.sessionTitle, questions[0]?.question),
        tag: notificationTag('ask', sessionId, requestId),
        sessionId,
        requestId,
      };
    }

    case 'plan.approval.asked': {
      if (viewed && sessionId === ctx.activeSessionId) return null;
      const requestId = String(payload.requestId ?? '');
      return {
        title: '计划等待确认',
        body: '请确认计划后继续执行',
        tag: notificationTag('ask', sessionId, requestId),
        sessionId,
        requestId,
      };
    }

    default:
      return null;
  }
}

/** 去重记录：tag → 上次展示时间。 */
const recentTags = new Map<string, number>();

function shouldSkipByDedupe(tag: string, now: number): boolean {
  for (const [key, at] of recentTags) {
    if (now - at > DEDUPE_WINDOW_MS) recentTags.delete(key);
  }
  const last = recentTags.get(tag);
  if (last != undefined && now - last < DEDUPE_WINDOW_MS) return true;
  recentTags.set(tag, now);
  return false;
}

/** 点击通知时的路由回调（由 store 注入，切换会话）。 */
let onClickTarget: ((sessionId: string) => void) | null = null;

export function setNotificationClickHandler(fn: (sessionId: string) => void): void {
  onClickTarget = fn;
}

/**
 * 展示一条已判定的通知。
 *
 * 权限未授予时静默返回：浏览器不允许我们弹，也不能弹错误框。
 * 页面可见时浏览器本身就不会显示通知（各浏览器行为一致），因此调用方
 * 已经用 visibility 判过一次；这里不重复判断。
 */
export function showWebNotification(decision: Decision): boolean {
  if (!webNotificationsSupported()) return false;
  if (Notification.permission !== 'granted') return false;
  if (shouldSkipByDedupe(decision.tag, Date.now())) return false;

  try {
    // tag 相同 → 浏览器替换旧通知，避免同一任务刷屏。
    const n = new Notification(decision.title, {
      body: decision.body,
      tag: decision.tag,
      // 用应用图标作为通知图标；浏览器不可用时静默降级。
      icon: '/favicon.svg',
    });
    n.onclick = () => {
      // 用户点了通知：把标签页带到前台并切到对应会话。
      try {
        window.focus();
      } catch {
        // 某些环境下 focus 被拒绝，忽略。
      }
      if (decision.sessionId && onClickTarget) onClickTarget(decision.sessionId);
      n.close();
    };
    return true;
  } catch {
    // 构造 Notification 也可能抛（部分浏览器在非安全上下文下限制）。
    return false;
  }
}

/** 测试用：清空去重状态。 */
export function resetWebNotificationStateForTest(): void {
  recentTags.clear();
}
