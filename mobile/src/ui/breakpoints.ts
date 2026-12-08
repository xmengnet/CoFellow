// 尺寸断点：平板（含折叠屏展开）与手机的判定，以及正文可读宽度。
//
// 为什么用「短边 >= 600dp」而不是「宽 > 高」：平板竖屏时宽 800、高 1280，
// 用宽度判会漏；手机横屏时宽 844、高 390，用宽度判会把手机当平板。
// 短边是设备「物理尺寸」的近似，与 Android 的 windowSizeClass 同一口径。
//
// 纯函数，不 import react-native：vitest 直接测这里的边界。

/** Android Material 的 compact / medium 分界：短边 600dp 起算平板。 */
export const TABLET_MIN_DP = 600;

/** 双栏布局的左栏宽度（会话列表）。 */
export const LIST_PANE_WIDTH = 340;

/**
 * 正文（聊天消息、设置内容、弹层）的最大可读宽度。
 *
 * 平板横屏有 1000dp 以上时，一行文字铺满整个屏幕会非常难读；
 * 限宽后居中，观感接近桌面版的正文栏。手机永远用不到这个上限。
 */
export const CONTENT_MAX_WIDTH = 820;

/** 弹层在宽屏下浮成居中小卡的最大宽度。 */
export const SHEET_MAX_WIDTH = 560;

/** 短边 >= 600dp 视为平板：开启常驻左栏的会话列表。 */
export function isTabletSize(width: number, height: number): boolean {
  if (!Number.isFinite(width) || !Number.isFinite(height)) return false;
  return Math.min(width, height) >= TABLET_MIN_DP;
}

/**
 * centeredPadding 算出把正文限到 CONTENT_MAX_WIDTH 所需的左右内边距。
 *
 * 用内边距而不是固定宽度容器：聊天气泡、附件格都是按父容器百分比算宽的，
 * 一旦改成固定宽度容器，这些百分比会突然按新容器重算，观感与原逻辑不一致；
 * 加内边距则等价于「内容变窄、百分比仍相对内容宽度」。
 *
 * @param width 可用宽度（双栏时是右栏宽度，不含左栏）
 * @param base  窄屏时本来的内边距，保留它以维持原有留白
 */
export function centeredPadding(width: number, base = 16): number {
  if (!Number.isFinite(width) || width <= 0) return base;
  return Math.max(base, Math.round((width - CONTENT_MAX_WIDTH) / 2));
}

/**
 * activeSessionFromPath 从路径里取右栏正在展示的会话 id。
 *
 * 只认 `/chat/<id>`：`/chat/new`（草稿）、列表页、设置页都不高亮任何行。
 * 双栏左栏用它画「当前选中」，写错的表现是「点了会话但列表没有任何反应」。
 */
export function activeSessionFromPath(pathname: string): string | undefined {
  // usePathname 本身不带查询串，但深链/手改 URL 进来的路径可能带：
  // 先切掉 ?/# 再匹配，避免「带参数就认不出是哪个会话」。
  const path = (pathname ?? '').split(/[?#]/)[0];
  const match = /^\/chat\/([^/]+)$/.exec(path);
  if (!match) return undefined;
  let id = match[1];
  try {
    id = decodeURIComponent(id);
  } catch {
    // 路径里有非法转义时按原样比较，不要因为一个坏链接把左栏拖崩。
  }
  return id === 'new' ? undefined : id;
}
