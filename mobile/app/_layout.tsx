import { Stack } from 'expo-router';
import Constants from 'expo-constants';
import { StatusBar } from 'expo-status-bar';
import { useEffect, useRef } from 'react';
import { AppState, Platform, View } from 'react-native';

import { mobileUserAgentFor, setMobileDeviceIdentity, setMobileUserAgent } from '../src/api/client';
import { deviceDisplayName, ensureDeviceId } from '../src/system/device-identity';
import { isRecord, payloadString, type TurnEvent } from '@shared/events';
import { subscribeNotableEvents } from '../src/api/sse';
import type { SessionMeta } from '../src/api/types';
import {
  clearSessionNotification,
  handleInitialNotification,
  initNotifications,
  notificationAnswered,
  notificationReconciled,
  notificationSessionViewed,
  notificationTurnFinished,
  notificationTurnStarted,
  notificationWaiting,
  registerStopHandler,
  setConnection,
  setHostOnline,
} from '../src/notify/notifications';
import { useAppStore } from '../src/store/app';
import { usePreferencesStore } from '../src/settings/preferences';
import { AdaptiveShell, useSplitLayout } from '../src/ui/adaptive-shell';
import { ConnectionBubble } from '../src/ui/connection-bubble';
import { useTheme } from '../src/ui/theme';

// 启动即注入手机端 UA（`CoFellow-Mobile/0.1.0 (android)`）：
// 必须早于任何请求与 SSE 建连，而 Client 在 store.hydrate 里就构造了，
// 所以放在模块顶层而不是某个 effect 里。
setMobileUserAgent(
  mobileUserAgentFor(Platform.OS, Constants.expoConfig?.version ?? ''),
);

/** 取 question.asked 的第一道题干（通知正文用；取不到时回落到固定文案）。 */
function firstQuestion(payload: unknown): string {
  if (!isRecord(payload)) return '';
  const questions = payload.questions;
  if (!Array.isArray(questions) || questions.length === 0) return '';
  const first = questions[0];
  if (!isRecord(first)) return '';
  return typeof first.question === 'string' ? first.question : '';
}

// 根布局：启动时读配对（security store）、注册 Stack 路由、维护全局通知。
//
// 跨会话的 notable 事件放在这里订阅：列表页被聊天页盖住时也要能收到
// 「别的会话跑完了 / 需要确认」，这是本地通知与前台服务的事实来源。
// 页面级的跳转判断放在各自页面里用 <Redirect>，比在布局里抢 navigation
// ready 的时机更可靠。
//
// 连接态也在这里维护：心跳 + notable 流一起判断「桌面此刻在不在」，
// 结果写进 store.online，列表绿点、设备页、常驻通知和全局气泡共用一份事实。

export default function RootLayout() {
  const theme = useTheme();
  const preferencesHydrated = usePreferencesStore((s) => s.hydrated);
  const hydratePreferences = usePreferencesStore((s) => s.hydrate);
  const hydrate = useAppStore((s) => s.hydrate);
  const client = useAppStore((s) => s.client);
  const status = useAppStore((s) => s.status);
  const online = useAppStore((s) => s.online);
  const system = useAppStore((s) => s.system);
  const sessions = useAppStore((s) => s.sessions);
  const refreshSessions = useAppStore((s) => s.refreshSessions);
  const refreshTimer = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => {
    void hydratePreferences();
  }, [hydratePreferences]);

  useEffect(() => {
    // 先确保设备身份就绪再 hydrate：桌面按设备 ID 维护白名单，若在身份注入前
    // 就发请求，第一轮会缺设备头被判为未授权。ensureDeviceId 读 SecureStore
    // 是毫秒级，失败也会返回一个可用 ID，不会卡住启动。
    void (async () => {
      const id = await ensureDeviceId();
      setMobileDeviceIdentity(id, deviceDisplayName());
      await hydrate();
    })();
  }, [hydrate]);

  useEffect(() => {
    void initNotifications().then(() => handleInitialNotification());
  }, []);

  // 配对就绪 → 起常驻前台服务（防后台冻结，notable SSE 持续）；断开 → 停。
  // 桌面可达性单独传给通知：前台服务保持存活才能在桌面回来时自动恢复事件。
  useEffect(() => {
    setConnection(status === 'ready', system?.hostname || '');
  }, [status, system?.hostname]);

  useEffect(() => {
    setHostOnline(status === 'ready' && online);
  }, [status, online]);

  // 列表的 running/awaitingInteraction 是进程内实时信号：notable 流只发终态，
  // 桌面刚发起一轮时手机收不到 turn.started。用列表信号补齐常驻通知的
  // 「工作中/等输入」，避免只有打开过聊天页才显示。
  useEffect(() => {
    for (const session of sessions) {
      // 等确认时保持「等输入」，不要被列表刷新改回「工作中」并清掉等待告警：
      // 等审批时 seat 仍是 running，若按 running 处理会误清刚弹出的确认提醒。
      if (session.awaitingInteraction) continue;
      if (session.running) {
        notificationTurnStarted(session.id, session.title);
      } else {
        clearSessionNotification(session.id);
      }
    }
  }, [sessions]);

  // 离线时列表/聊天读的是本地缓存；桌面回来后主动拉一次，避免用户还要手动刷新。
  // 系统信息也一起刷新：桌面版本/发行版可能刚升级过，品牌图标与版本行要跟着变。
  const wasOnline = useRef(online);
  useEffect(() => {
    if (online && !wasOnline.current && status === 'ready') {
      void refreshSessions();
      void useAppStore.getState().loadSystem();
    }
    wasOnline.current = online;
  }, [online, status, refreshSessions]);

  // 心跳：前台在线 10s / 离线 3s，后台 30s。
  // 只靠 hydrate 时的探活会被「用户后来关了电脑」打脸；Client 的成功/失败
  // 会回写 store.online，这里只负责按节奏发 /api/health。
  useEffect(() => {
    if (!client || status !== 'ready') return;
    let stopped = false;
    let timer: ReturnType<typeof setTimeout> | null = null;

    const tick = () => {
      // 心跳失败不直接弹错：先让 store 试着探活其它保存的地址
      // （例如离开家后网关可用、或回到家后局域网可用）。切换成功后
      // client 变化会重建本 effect，下一拍就打到新地址。
      void client
        .health(5000)
        .then(() => {
          // 成功时也顺手看一眼能不能切回局域网（内部有 30s 冷却，
          // 且当前已经是局域网/正在跑轮次时直接返回）。
          void useAppStore.getState().preferLAN();
        })
        .catch(() => {
          void useAppStore.getState().tryFailover();
        });
    };
    const schedule = () => {
      if (stopped) return;
      const state = useAppStore.getState();
      const offline = state.status === 'ready' && !state.online;
      const delay =
        AppState.currentState === 'active' ? (offline ? 3000 : 10000) : 30000;
      timer = setTimeout(() => {
        timer = null;
        tick();
        schedule();
      }, delay);
    };

    tick();
    schedule();
    const sub = AppState.addEventListener('change', (next) => {
      if (next === 'active') {
        tick();
        // 回到前台常伴随换网络（出门/回家）：顺手看一下局域网地址是否可达。
        void useAppStore.getState().preferLAN();
      }
    });
    return () => {
      stopped = true;
      if (timer) clearTimeout(timer);
      sub.remove();
    };
  }, [client, status]);

  // 通知栏「停止本轮」：应用在前台时直接打断。后台由 index.js 处理。
  useEffect(() => {
    registerStopHandler((sessionId) => {
      void useAppStore.getState().client?.interrupt(sessionId);
    });
    return () => registerStopHandler(null);
  }, []);

  useEffect(() => {
    if (!client || status !== 'ready') return;
    let disposed = false;
    let stream: ReturnType<typeof subscribeNotableEvents> | null = null;
    let retryTimer: ReturnType<typeof setTimeout> | null = null;
    let retryDelay = 1500;
    // 断线瞬间的会话列表快照：重连后用它判断「断线期间哪些会话有了新产出」。
    // notable 流不重放，没有这份快照就只能等用户自己发现任务跑完了。
    let lostSnapshot: SessionMeta[] | null = null;

    /**
     * reconcileAfterReconnect 重连后对账补提醒。
     *
     * 只补「不在运行且列表有变化」的会话：running 说明还在跑，等终态事件；
     * 列表没变化说明断线期间没有新产出。文案保持中性（列表元数据没有
     * 成功/失败状态），不写上岛终态，避免把失败误报成已完成。
     */
    const reconcileAfterReconnect = async (before: SessionMeta[]) => {
      await refreshSessions();
      const after = useAppStore.getState().sessions;
      for (const session of after) {
        if (session.running) continue;
        const prev = before.find((item) => item.id === session.id);
        if (
          prev &&
          prev.updatedAt === session.updatedAt &&
          prev.messageCount === session.messageCount
        ) {
          continue;
        }
        notificationReconciled({
          sessionId: session.id,
          sessionTitle: session.title,
          turnKey: `${session.updatedAt}-${session.messageCount}`,
          // 断线期间 PC 可能已经看过：列表带 viewedAt，不早于产出时刻就不补提醒。
          viewedAt: session.viewedAt,
          producedAt: session.updatedAt,
        });
      }
    };

    const scheduleRefresh = () => {
      if (refreshTimer.current) return;
      refreshTimer.current = setTimeout(() => {
        refreshTimer.current = null;
        void refreshSessions();
      }, 400);
    };

    const onEvent = (ev: TurnEvent) => {
      const sessionId = ev.sessionId;
      if (!sessionId) return;
      const sessionTitle =
        useAppStore.getState().sessions.find((s) => s.id === sessionId)?.title || '任务';
      if (ev.kind === 'turn.finished') {
        const payload = isRecord(ev.payload) ? ev.payload : {};
        const ok = payload.status === 'completed';
        const message = ok ? '' : String(payload.errorTitle ?? payload.errorMessage ?? '');
        notificationTurnFinished({
          sessionId,
          sessionTitle,
          ok,
          message,
          turnId: ev.turnId,
          status: String(payload.status ?? ''),
          at: ev.at,
        });
        scheduleRefresh();
        return;
      }
      if (ev.kind === 'session.viewed') {
        // 桌面正在真实查看该会话：撤掉该会话的提醒，并记下查看时刻抑制后续推送。
        notificationSessionViewed(sessionId, ev.at);
        return;
      }
      if (ev.kind === 'permission.asked') {
        // 正文优先用审批原因，其次工具名：用户能直接从通知判断要不要现在处理。
        const toolName = payloadString(ev.payload, 'toolName');
        const reason = payloadString(ev.payload, 'reason');
        notificationWaiting(
          sessionId,
          sessionTitle,
          reason || toolName || '工具调用等待授权',
          payloadString(ev.payload, 'requestId'),
        );
        scheduleRefresh();
        return;
      }
      if (ev.kind === 'question.asked') {
        notificationWaiting(
          sessionId,
          sessionTitle,
          firstQuestion(ev.payload) || '有一个问题需要回答',
          payloadString(ev.payload, 'requestId'),
        );
        scheduleRefresh();
        return;
      }
      if (ev.kind === 'plan.approval.asked') {
        notificationWaiting(
          sessionId,
          sessionTitle,
          '方案等待批准',
          payloadString(ev.payload, 'requestId'),
        );
        scheduleRefresh();
        return;
      }
      if (
        ev.kind === 'permission.settled' ||
        ev.kind === 'question.settled' ||
        ev.kind === 'plan.approval.settled'
      ) {
        // 交互结算（可能来自 PC/Web/CLI 任一端）：撤掉对应的等待通知。
        // 手机只订阅跨会话关注流，收不到会话级 settled，所以服务端把 settled
        // 也广播进 notable；这里按 requestId 精确撤销，避免 PC 答复后手机还挂着提醒。
        notificationAnswered(sessionId, payloadString(ev.payload, 'requestId'));
        scheduleRefresh();
      }
    };

    const scheduleReconnect = () => {
      if (disposed || retryTimer) return;
      const wait = retryDelay;
      retryDelay = Math.min(retryDelay * 2, 30000);
      retryTimer = setTimeout(() => {
        retryTimer = null;
        connect();
      }, wait);
    };

    const connect = () => {
      if (disposed) return;
      stream = subscribeNotableEvents({
        client,
        onEvent,
        onStatus: (next, err) => {
          if (disposed) return;
          if (next === 'open') {
            retryDelay = 1500;
            useAppStore.getState().setOnline(true);
            // 断线重连：对账补发断线期间完成的任务（notable 流不重放）。
            if (lostSnapshot) {
              const before = lostSnapshot;
              lostSnapshot = null;
              void reconcileAfterReconnect(before);
            }
            return;
          }
          // 记录断线瞬间的列表：重连后与最新列表对比，找出断线期间的新产出。
          if (!lostSnapshot) lostSnapshot = useAppStore.getState().sessions;
          stream?.close();
          stream = null;
          // 403 是设备待批准/被吊销：状态交给 refreshSessions 切到 pending，
          // 这里不空转重连。
          if (err?.status === 403) {
            void refreshSessions();
            return;
          }
          // 网关在桌面离线时回纯文本 404；以前 4xx 直接放弃，桌面回来也
          // 不会恢复。现在探活一次并按退避重建订阅。
          void client.health(5000).catch(() => {});
          scheduleReconnect();
        },
      });
    };

    connect();
    return () => {
      disposed = true;
      if (retryTimer) clearTimeout(retryTimer);
      if (refreshTimer.current) {
        clearTimeout(refreshTimer.current);
        refreshTimer.current = null;
      }
      stream?.close();
    };
  }, [client, status, refreshSessions]);

  // 偏好没读完前先不渲染路由：深色系统 + 浅色偏好的用户会看到一帧白闪。
  // 读 AsyncStorage 是毫秒级；失败时 hydrate 也会置 hydrated，不会卡在占位。
  // 必须在任何提前 return 之前调用 hook，所以放在这里（split 只用于渲染决策）。
  const split = useSplitLayout();
  if (!preferencesHydrated) {
    return <View style={{ flex: 1, backgroundColor: theme.layout }} />;
  }

  return (
    <View style={{ flex: 1, backgroundColor: theme.layout }}>
      <StatusBar style={theme.dark ? 'light' : 'dark'} />
      {/*
        AdaptiveShell 在平板宽度下把会话列表做成常驻左栏、导航栈放右栏；
        窄屏与非 ready 状态原样透传，行为与单页形态完全一致。

        双栏下必须关掉整栈转场：左栏常驻，「切换会话」在语义上是换右栏内容，
        放 slide_from_right 会把整个根屏（含左栏）一起横向推一遍，看起来
        像左栏在动，而它与这次点击毫无关系。窄屏保留原来的滑入动画。
      */}
      <AdaptiveShell>
        <Stack
          screenOptions={{
            headerShown: false,
            animation: split ? 'none' : 'slide_from_right',
            // replace 有独立的动画开关，默认 'push'：只关 animation 仍可能在
            // 切换会话（replace）时播一次侧滑，这里一并按环境收掉。
            animationTypeForReplace: split ? 'pop' : 'push',
          }}
        />
      </AdaptiveShell>
      <ConnectionBubble />
    </View>
  );
}
