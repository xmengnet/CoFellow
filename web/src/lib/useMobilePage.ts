import { useCallback, useEffect, useRef, useState } from 'react';

/**
 * 手机端的两页壳：列表页（home）与内容页（content）。
 *
 * # 为什么要进 history
 *
 * 手机上最不能缺的交互是系统返回键/手势。如果页面切换只存在 React 状态里，
 * 用户在内容页按返回会**直接退出整个 App**——这是最不像原生应用的一点。
 * 把页面身份写进 history.state 后，返回键就变成「回到列表页」。
 *
 * 这个做法与 cindy 手机端、原版 ZCode 远控完全一致
 * （见 docs/ui/ui-reference/08-web-mobile.md §1.2 的源码级记录）。
 *
 * # 为什么用 state 而不是 URL hash
 *
 * 本应用是单页壳 + 侧栏切换，没有路由表。用 hash 会和「静态资源路径改写」
 * （网关把 /c/<cap>/ 前缀注入 index.html）互相干扰；history.state 不参与
 * 任何路径解析，也不出现在地址栏里，对现有部署零影响。
 */

export type MobilePage = 'home' | 'content';

const PAGE_KEY = 'cofellowMobilePage';

/** 读出 history.state 里的页面身份；没有则视为列表页。 */
function readPage(): MobilePage {
  try {
    const state = window.history.state as Record<string, unknown> | null;
    return state?.[PAGE_KEY] === 'content' ? 'content' : 'home';
  } catch {
    return 'home';
  }
}

/**
 * useMobilePage 管理手机端的两页切换，并把页面身份同步进 history。
 *
 * enabled 为 false（桌面形态）时完全不碰 history——桌面没有这个概念，
 * 写 state 只会污染用户的前进/后退栈。
 */
export function useMobilePage(enabled: boolean) {
  const [page, setPage] = useState<MobilePage>(() => (enabled ? readPage() : 'home'));

  // 用 ref 记录「当前页面是不是我们自己压进 history 的」。
  // 从列表进内容时 pushState；从内容回列表时如果是我们压的那条就用 back()，
  // 否则 replaceState——避免把用户从别处带来的历史条目当成自己的。
  const pushedRef = useRef(false);

  /** 进内容页。 */
  const openContent = useCallback(() => {
    if (!enabled) return;
    setPage((prev) => {
      if (prev === 'content') return prev;
      try {
        window.history.pushState({ [PAGE_KEY]: 'content' }, '');
        pushedRef.current = true;
      } catch {
        // history 不可用（极端环境）时退化为纯状态切换：
        // 返回键会退出 App，但至少内容页能打开。
      }
      return 'content';
    });
  }, [enabled]);

  /** 回列表页。优先消费自己压的那条历史，保持栈干净。 */
  const backToHome = useCallback(() => {
    if (!enabled) return;
    setPage('home');
    if (pushedRef.current) {
      pushedRef.current = false;
      try {
        // 交给 popstate 处理页面状态；这里不重复 setPage。
        window.history.back();
        return;
      } catch {
        // 退化为直接改 state。
      }
    }
    try {
      window.history.replaceState({ [PAGE_KEY]: 'home' }, '');
    } catch {
      /* 忽略 */
    }
  }, [enabled]);

  // 系统返回键（含 Android 的返回手势）走这里。
  useEffect(() => {
    if (!enabled) return;
    const onPop = () => {
      const next = readPage();
      pushedRef.current = next === 'content';
      setPage(next);
    };
    window.addEventListener('popstate', onPop);
    return () => window.removeEventListener('popstate', onPop);
  }, [enabled]);

  // 首次进入手机形态时，确保 history 里有一条属于我们自己的 home 记录。
  // 否则第一次 openContent 的 pushState 会把「用户来时的页面」压成一条
  // 无法返回的历史条目（点返回会回到进入 App 之前的位置，而不是列表页）。
  useEffect(() => {
    if (!enabled) {
      setPage('home');
      // 切回桌面形态时把页面身份从 history 里抹掉：
      // 否则用户之后在桌面上按返回，会莫名其妙地触发一次「回列表页」。
      pushedRef.current = false;
      try {
        const state = window.history.state as Record<string, unknown> | null;
        if (state && PAGE_KEY in state) {
          const next = { ...state };
          delete next[PAGE_KEY];
          window.history.replaceState(next, '');
        }
      } catch {
        /* 忽略 */
      }
      return;
    }
    const current = readPage();
    setPage(current);
    if (current === 'home') {
      try {
        // replaceState 而不是 pushState：不新增条目。
        window.history.replaceState({ [PAGE_KEY]: 'home' }, '');
      } catch {
        /* 忽略 */
      }
    }
  }, [enabled]);

  return { page, openContent, backToHome };
}
