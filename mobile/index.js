// 自定义入口：在 expo-router 启动前后台通知事件处理。
//
// Notifee 要求在应用入口注册 onBackgroundEvent；它运行在无界面的 JS 上下文里，
// 无法直接导航：
//   - 普通点击：把目标会话落盘，回到前台由 AppState 监听器跳转；
//   - 「停止本轮」：直接用持久化的配对信息发 POST /interrupt
//     （capability 不写进通知 data，通知栏里看不到凭据）。

import 'expo-router/entry';
import notifee, { EventType } from '@notifee/react-native';
import * as SecureStore from 'expo-secure-store';

import { Client } from './src/api/client';
import { loadPairing } from './src/storage/secure';

// 与 src/notify/notifications.ts 的 PENDING_SESSION_KEY 保持一致。
const PENDING_SESSION_KEY = 'notify.pendingSession';

// Notifee 要求先注册前台服务任务；返回一个不 resolve 的 Promise，
// 服务由 stopForegroundService() 结束（常驻通知本身是保活凭证）。
notifee.registerForegroundService(
  () =>
    new Promise(() => {
      /* 常驻服务：生命周期由通知的 stopForegroundService/cancel 控制 */
    }),
);

notifee.onBackgroundEvent(async ({ type, detail }) => {
  const sessionId = detail.notification?.data?.sessionId;
  if (type === EventType.ACTION_PRESS) {
    if (detail.pressAction?.id === 'stop' && typeof sessionId === 'string' && sessionId) {
      try {
        const target = await loadPairing();
        if (target) {
          await new Client(target).interrupt(sessionId);
        }
      } catch {
        /* 桌面不在线时静默失败，用户回应用还会看到运行态 */
      }
    }
    return;
  }
  if (type !== EventType.PRESS) return;
  if (typeof sessionId === 'string' && sessionId) {
    await SecureStore.setItemAsync(PENDING_SESSION_KEY, sessionId);
  }
});
