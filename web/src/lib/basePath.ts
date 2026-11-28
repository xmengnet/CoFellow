/**
 * basePath.ts：远程模式下的资源与 API 基址。
 *
 * # 为什么需要它
 *
 * 前端的所有绝对路径（`/api/...`、`/assets/...`、`/cofellow-icon.svg`）
 * 在本地直连时天然正确——页面就在站点根。
 *
 * 但经网关 `/c/<capability>/` 访问时，浏览器把这些**以单斜杠开头**的路径
 * 解析成站点根，丢掉 capability 前缀，网关根路径返回 404。
 * 症状是「静态 HTML 里改写过的那几个 200，但 API 与运行时拼出的图片全 404」。
 *
 * 网关在转发 index.html 时注入 `window.__COFELLOW_BASE__`（见
 * internal/gateway/phone.go 的 injectBasePath），前端只读取它，
 * 不自己猜前缀——猜是不可靠的（SPA 回退可能让页面落在不同路径上）。
 */

/** 由网关注入的前缀；本地直连时为空串。 */
export const BASE_PATH: string =
  (globalThis as { __COFELLOW_BASE__?: string }).__COFELLOW_BASE__ ?? '';

/**
 * 把站点根绝对路径补上远程前缀。
 *
 * ```ts
 * assetUrl('/cofellow-icon.svg')
 * // 本地:      /cofellow-icon.svg
 * // 远程:      /c/<cap>/cofellow-icon.svg
 * ```
 *
 * 只处理单斜杠开头的路径：
 * - `//host/x`（协议相对）与 `http(s)://` 原样返回，它们指向别的站点；
 * - `data:` / `blob:` 原样返回。
 *
 * 已经带前缀的路径不会被重复加前缀（幂等），便于在多层组件里安全复用。
 */
export function assetUrl(path: string): string {
  if (!BASE_PATH) {
    return path;
  }
  if (!path.startsWith('/') || path.startsWith('//')) {
    return path;
  }
  if (path.startsWith(BASE_PATH + '/')) {
    return path;
  }
  return BASE_PATH + path;
}
