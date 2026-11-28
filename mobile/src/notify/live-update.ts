// Android 16 Live Updates 的 JS 桥。
//
// 原生模块见 native/live-update/LiveUpdateModule.kt（prebuild 插件注入）。
// 只有 API 36+ 才真正发通知；低版本 isSupported=false，调用方继续用 Notifee。

import { NativeModules, Platform } from 'react-native';

interface LiveUpdateNative {
  isSupported(): Promise<boolean>;
  show(title: string, body: string, chip: string, sessionId: string): Promise<boolean>;
  hide(): Promise<boolean>;
}

const native: LiveUpdateNative | undefined =
  Platform.OS === 'android' ? (NativeModules.LiveUpdate as LiveUpdateNative | undefined) : undefined;

let supported: boolean | null = null;

export async function liveUpdateAvailable(): Promise<boolean> {
  if (!native || typeof native.show !== 'function') return false;
  if (supported == null) {
    try {
      supported = await native.isSupported();
    } catch {
      supported = false;
    }
  }
  return supported;
}

export interface LiveUpdateContent {
  title: string;
  body: string;
  /** 胶囊短文本（≤4 字）：工作中 / 等输入 / 已完成 / 重连中。 */
  chip: string;
  /** 点击进入的会话；空串表示任务列表。 */
  sessionId: string;
}

export async function showLiveUpdate(content: LiveUpdateContent): Promise<boolean> {
  if (!(await liveUpdateAvailable())) return false;
  try {
    return await native!.show(content.title, content.body, content.chip, content.sessionId);
  } catch {
    supported = false;
    return false;
  }
}

export async function hideLiveUpdate(): Promise<void> {
  if (!native || typeof native.hide !== 'function') return;
  try {
    await native.hide();
  } catch {
    /* ignore */
  }
}
