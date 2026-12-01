import { Stack } from 'expo-router';
import { StatusBar } from 'expo-status-bar';
import { useEffect, useRef } from 'react';
import { AppState, View } from 'react-native';

import { isRecord, payloadString, type TurnEvent } from '../src/api/events';
import { subscribeNotableEvents } from '../src/api/sse';
import {
  handleInitialNotification,
  initNotifications,
  notificationTurnFinished,
  notificationWaiting,
  registerStopHandler,
  setConnection,
  setHostOnline,
} from '../src/notify/notifications';
import { useAppStore } from '../src/store/app';
import { usePreferencesStore } from '../src/settings/preferences';
import { ConnectionBubble } from '../src/ui/connection-bubble';
import { useTheme } from '../src/ui/theme';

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
  const refreshSessions = useAppStore((s) => s.refreshSessions);
  const refreshTimer = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => {
    void hydratePreferences();
  }, [hydratePreferences]);

  useEffect(() => {
    void hydrate();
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
      void client.health(5000).catch(() => {});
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
      if (next === 'active') tick();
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
        });
        scheduleRefresh();
        return;
      }
      if (ev.kind === 'permission.asked') {
        notificationWaiting(
          sessionId,
          sessionTitle,
          '工具调用等待授权',
          payloadString(ev.payload, 'requestId'),
        );
        scheduleRefresh();
        return;
      }
      if (ev.kind === 'question.asked') {
        notificationWaiting(
          sessionId,
          sessionTitle,
          '有一个问题需要回答',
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
            return;
          }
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
  if (!preferencesHydrated) {
    return <View style={{ flex: 1, backgroundColor: theme.layout }} />;
  }

  return (
    <View style={{ flex: 1, backgroundColor: theme.layout }}>
      <StatusBar style={theme.dark ? 'light' : 'dark'} />
      <Stack screenOptions={{ headerShown: false, animation: 'slide_from_right' }} />
      <ConnectionBubble />
    </View>
  );
}
