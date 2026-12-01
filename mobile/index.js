// 自定义入口：在 expo-router 启动前后台通知事件处理。
//
// 常驻通知（含超级岛、点击直达会话、「停止本轮」）由原生 ResidentService
// 自己处理，不经过 Notifee；这里只处理 HIGH 告警（完成/等输入）的后台点击。
// Notifee 的后台事件运行在无界面的 JS 上下文里，无法直接导航：把目标会话
// 落盘，回到前台由 AppState 监听器跳转。

import 'expo-router/entry';
import notifee, { EventType } from '@notifee/react-native';
import * as SecureStore from 'expo-secure-store';

// 与 src/notify/notifications.ts 的 PENDING_SESSION_KEY 保持一致。
const PENDING_SESSION_KEY = 'notify.pendingSession';

notifee.onBackgroundEvent(async ({ type, detail }) => {
  if (type !== EventType.PRESS) return;
  const sessionId = detail.notification?.data?.sessionId;
  if (typeof sessionId === 'string' && sessionId) {
    await SecureStore.setItemAsync(PENDING_SESSION_KEY, sessionId);
  }
});
