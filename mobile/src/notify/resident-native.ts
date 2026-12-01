// 常驻通知（Android 前台服务 + HyperOS 超级岛）的 JS 桥。
//
// 原生实现见 native/live-update/：一条通知同时承担 startForeground 凭证、
// 常驻状态展示和 Android 16 Live Updates 提升请求。不要在这里再叠一条
// Notifee 常驻通知——那正是 2026-12-01 之前通知栏出现两条的原因。

import { NativeModules, Platform } from 'react-native';

interface ResidentNative {
  show(
    title: string,
    body: string,
    chip: string,
    sessionId: string,
    canStop: boolean,
  ): Promise<boolean>;
  hide(): Promise<boolean>;
}

const native: ResidentNative | undefined =
  Platform.OS === 'android' ? (NativeModules.LiveUpdate as ResidentNative | undefined) : undefined;

export interface ResidentContent {
  title: string;
  body: string;
  /** 胶囊短文本（≤4 字）；空串表示空闲、不请求上岛。 */
  chip: string;
  /** 点击进入的会话；空串表示回任务列表。 */
  sessionId: string;
  /** 是否在通知里显示「停止本轮」。 */
  canStop: boolean;
}

/** showResident 更新常驻通知；原生模块缺席（未 prebuild 的旧工程）时返回 false。 */
export async function showResident(content: ResidentContent): Promise<boolean> {
  if (!native || typeof native.show !== 'function') return false;
  try {
    return await native.show(
      content.title,
      content.body,
      content.chip,
      content.sessionId,
      content.canStop,
    );
  } catch {
    return false;
  }
}

export async function hideResident(): Promise<void> {
  if (!native || typeof native.hide !== 'function') return;
  try {
    await native.hide();
  } catch {
    /* 通知不可用不影响主流程 */
  }
}
