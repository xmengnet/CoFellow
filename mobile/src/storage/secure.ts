// 配对信息的安全存储：capability 等于这台桌面的完整控制权，
// 不能放 AsyncStorage（明文 SharedPreferences）。expo-secure-store 在
// Android 上走 Keystore 加密，是这条链路的正确位置（也比 Go 版存明文文件强）。

import * as SecureStore from 'expo-secure-store';
import { parseLink, targetPersistForm, type Target } from '../api/link';

const KEY = 'cofellow.pairing.v1';

export async function savePairing(target: Target): Promise<void> {
  await SecureStore.setItemAsync(KEY, targetPersistForm(target));
}

export async function loadPairing(): Promise<Target | null> {
  const raw = await SecureStore.getItemAsync(KEY);
  if (!raw) return null;
  try {
    return parseLink(raw);
  } catch {
    // 存储内容坏了（升级/手改）：当作未配对，让用户重贴一次。
    await SecureStore.deleteItemAsync(KEY);
    return null;
  }
}

export async function clearPairing(): Promise<void> {
  await SecureStore.deleteItemAsync(KEY);
}
