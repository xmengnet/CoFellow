// 设备身份：这台安装的稳定 ID + 人读设备名。
//
// 一码多设备模型下，桌面按设备 ID 维护白名单（逐台批准/吊销）。设备 ID 必须在
// 同一台手机上稳定（重装 App 之前不变），否则每次启动都会被当成新设备、重新要
// 批准。它存在 SecureStore（Keystore 加密）里：
//
//   - 放 AsyncStorage 也行——它不是凭据；但既然已经在用 SecureStore 存配对链接，
//     放一起更省一处实现，也避免明文 SharedPreferences 里出现设备指纹；
//   - 首启动生成一次 `m_<24 位 base36 随机>`，之后复用。
//
// 设备名取系统人读名（Constants.deviceName），缺失时退回「平台 + 型号无关的兜底
// 文案」。桌面用它作为白名单行标题；取不到真名也不影响安全（授权靠 DeviceID）。

import Constants from 'expo-constants';
import * as SecureStore from 'expo-secure-store';
import { Platform } from 'react-native';

const DEVICE_ID_KEY = 'cofellow.deviceId';

/** 生成一段随机 base36 串（不依赖 crypto：设备 ID 不是凭据，够用即可）。 */
function randomSuffix(len: number): string {
  let out = '';
  while (out.length < len) {
    out += Math.random().toString(36).slice(2);
  }
  return out.slice(0, len);
}

/** ensureDeviceId 读取或生成这台安装的稳定设备 ID（持久化到 SecureStore）。 */
export async function ensureDeviceId(): Promise<string> {
  try {
    const existing = await SecureStore.getItemAsync(DEVICE_ID_KEY);
    if (existing && existing.trim()) return existing.trim();
  } catch {
    // 读取失败（极少见）：继续生成一个新的，尽力持久化。
  }
  const id = 'm_' + randomSuffix(24);
  try {
    await SecureStore.setItemAsync(DEVICE_ID_KEY, id);
  } catch {
    // 持久化失败就退化为「本次运行有效」——桌面会把它当成一次性设备。
  }
  return id;
}

/** deviceDisplayName 返回这台设备的人读名（手机型号/系统设备名）。 */
export function deviceDisplayName(): string {
  const name = Constants.deviceName?.trim();
  if (name) return name;
  // 兜底：平台中文名。桌面仍能看到 UA 里的具体平台与版本。
  switch (Platform.OS) {
    case 'android':
      return 'Android 手机';
    case 'ios':
      return 'iPhone';
    default:
      return Platform.OS;
  }
}
