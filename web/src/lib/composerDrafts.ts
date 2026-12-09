// Web 端的 Composer 草稿存储：规则在 shared/composer-drafts.ts，这里只接 sessionStorage。
//
// 为什么仍用 sessionStorage 而不是 localStorage：
//   - 草稿是「这个标签页里暂时没发出去的内容」，刷新后要还在，但开新标签页
//     时不该把另一个标签页没发完的话带过来——那是共享同一份 localStorage 的
//     副作用，用户会以为是串了。
//
// 顺带修掉的老问题：以前只有「已创建会话」才存草稿，新建任务页（isDraft）
// 输一半按返回/刷新就丢；现在统一走 draftSlot(undefined) → __new_task__ 槽。

import {
  ComposerDraftStore,
  type DraftStorage,
} from '@shared/composer-drafts';

/** sessionStorage 适配：隐私模式/配额满时静默失败，不打断输入。 */
const sessionDraftStorage: DraftStorage = {
  getItem: (key) => {
    try {
      return window.sessionStorage.getItem(key);
    } catch {
      return null;
    }
  },
  setItem: (key, value) => {
    try {
      window.sessionStorage.setItem(key, value);
    } catch {
      /* 写失败只影响下次恢复 */
    }
  },
  removeItem: (key) => {
    try {
      window.sessionStorage.removeItem(key);
    } catch {
      /* ignore */
    }
  },
  keys: () => {
    try {
      return Array.from({ length: window.sessionStorage.length }, (_, i) =>
        window.sessionStorage.key(i) ?? '',
      ).filter(Boolean);
    } catch {
      return [];
    }
  },
};

/** 单例：Web 端只有一个浏览器分区，草稿不分设备。 */
export const composerDrafts = new ComposerDraftStore({
  storage: sessionDraftStorage,
  debounceMs: 300,
});
