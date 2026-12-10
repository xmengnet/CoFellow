// 配对信息的安全存储：capability 等于这台桌面的完整控制权，
// 不能放 AsyncStorage（明文 SharedPreferences）。expo-secure-store 在
// Android 上走 Keystore 加密，是这条链路的正确位置（也比 Go 版存明文文件强）。
//
// 值可能是两种形态：
//   - v2 JSON：一台桌面 + 多条地址（网关/局域网共存，见 api/pairing.ts）；
//   - 旧版单条链接：读到时自动升级成 v2，下一次写入即落成 JSON。

import * as SecureStore from 'expo-secure-store';

import { decodePairing, type PairingRecord } from '../api/pairing';

const KEY = 'cofellow.pairing.v1';

// 串行化写入：心跳会按分钟级节流更新 lastOkAt，与「添加地址/切换」这类
// 显式写入可能并发；两个 setItem 不保证顺序，后写的旧值会覆盖新值。
let writeChain: Promise<void> = Promise.resolve();

export function savePairing(record: PairingRecord): Promise<void> {
  const raw = JSON.stringify(record);
  writeChain = writeChain
    .catch(() => {
      /* 上一次写失败不阻塞后续写入 */
    })
    .then(() => SecureStore.setItemAsync(KEY, raw));
  return writeChain;
}

export async function loadPairing(): Promise<PairingRecord | null> {
  const raw = await SecureStore.getItemAsync(KEY);
  if (!raw) return null;
  const record = decodePairing(raw);
  if (!record) {
    // 存储内容坏了（升级/手改）：当作未配对，让用户重贴一次。
    await SecureStore.deleteItemAsync(KEY);
    return null;
  }
  return record;
}

export async function clearPairing(): Promise<void> {
  // 先等排队中的写入落盘，再删除；否则「删除 → 旧 setItem 晚到」会把凭据写回来。
  writeChain = writeChain.catch(() => {});
  await writeChain.catch(() => {});
  await SecureStore.deleteItemAsync(KEY);
}
