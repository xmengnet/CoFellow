import { useEffect, useState } from 'react';

/**
 * useMediaQuery 订阅一条 CSS 媒体查询的匹配状态。
 *
 * 为什么需要它：两页壳（列表页 / 内容页）必须知道当前是不是手机形态。
 * 用 JS 判断而不是纯 CSS，是因为页面**身份**要进浏览器 history——
 * 系统返回键才能从内容页回到列表页（纯 CSS 做不到）。
 *
 * 断点与 CSS 里的 900px 保持一致，避免两套阈值漂移。
 */
export function useMediaQuery(query: string): boolean {
  const [matches, setMatches] = useState(() => {
    // SSR / 测试环境没有 matchMedia：按「不匹配」处理，即桌面形态。
    if (typeof window === 'undefined' || !window.matchMedia) return false;
    return window.matchMedia(query).matches;
  });

  useEffect(() => {
    if (typeof window === 'undefined' || !window.matchMedia) return;
    const mql = window.matchMedia(query);
    // 立即同步一次：初次渲染与 effect 之间窗口可能已经变化。
    setMatches(mql.matches);

    const sync = () => setMatches(mql.matches);

    // resize 兜底：`change` 在规范上应当派发，但实测有环境（含某些
    // WebView 与自动化工具的视口调整）不触发它，表现是「拖窄窗口后
    // 布局不跟着变」。resize 一定会触发，两个都听；setMatches 传相同值
    // 不会引起重渲染，所以重复触发无害。
    mql.addEventListener('change', sync);
    window.addEventListener('resize', sync);
    return () => {
      mql.removeEventListener('change', sync);
      window.removeEventListener('resize', sync);
    };
  }, [query]);

  return matches;
}

/** 手机形态断点，与 ui.css / chat.css / mobile.css 的 900px 同源。 */
export const MOBILE_QUERY = '(max-width: 900px)';

/** useIsMobile 报告当前是否手机形态。 */
export function useIsMobile(): boolean {
  return useMediaQuery(MOBILE_QUERY);
}
