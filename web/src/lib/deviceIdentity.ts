/**
 * 设备身份（Web 端）。
 *
 * 一码多设备模型下，桌面按设备 ID 维护白名单（逐台批准/吊销）。Web 端的设备 ID
 * 是浏览器里生成、存 localStorage 的稳定随机串（同一浏览器同一 origin 稳定）。
 *
 * 为什么用 cookie 而不是请求头：EventSource 不能设自定义请求头，SSE 建连只能靠
 * cookie 带设备 ID。所以这里把它写成 `cofellow_device_id` cookie（Path=/），
 * 让页面内所有请求（含 SSE）自动带上。REST fetch 另加 `X-CoFellow-Device-Id`
 * 头作为双保险（cookie 被禁用时仍可工作）。
 *
 * 设备名由桌面从 User-Agent 归纳，这里不单独上报——浏览器拿不到「设备名」这种东西。
 */

const STORAGE_KEY = 'cofellow_device_id';
export const DEVICE_COOKIE_NAME = 'cofellow_device_id';
export const DEVICE_ID_HEADER = 'X-CoFellow-Device-Id';

function randomSuffix(len: number): string {
  let out = '';
  while (out.length < len) {
    out += Math.random().toString(36).slice(2);
  }
  return out.slice(0, len);
}

/** getOrCreateDeviceId 读取或生成这台浏览器的稳定设备 ID。 */
export function getOrCreateDeviceId(): string {
  try {
    const existing = localStorage.getItem(STORAGE_KEY);
    if (existing && existing.trim()) return existing.trim();
  } catch {
    // localStorage 不可用（隐私模式）：退化为本次会话有效的随机 ID。
  }
  const id = 'w_' + randomSuffix(24);
  try {
    localStorage.setItem(STORAGE_KEY, id);
  } catch {
    // 忽略：用内存里的 id。
  }
  return id;
}

/** writeDeviceCookie 把设备 ID 写成 cookie，供 EventSource 携带。 */
export function writeDeviceCookie(id: string): void {
  // SameSite=Lax + Path=/：同源请求自动带；不设 HttpOnly（前端要读/写同一值）。
  // 局域网是明文 HTTP，Secure 不设（否则浏览器会丢弃）。
  document.cookie = `${DEVICE_COOKIE_NAME}=${encodeURIComponent(id)}; Path=/; SameSite=Lax`;
}

/** initDeviceIdentity 生成并落定设备身份；返回设备 ID。应在任何请求前调用一次。 */
export function initDeviceIdentity(): string {
  const id = getOrCreateDeviceId();
  writeDeviceCookie(id);
  return id;
}
