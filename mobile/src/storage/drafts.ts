// 手机端的 Composer 草稿存储：规则与读写语义在 shared/composer-drafts.ts，
// 这里只接 AsyncStorage，并按配对目标分区。
//
// 为什么按 target 分区：手机可能连过不同的桌面（换设备/重配对），旧桌面的
// 草稿不该在新配对里冒出来。分区口径与离线缓存一致（storage/cache.ts 的
// cacheScope：capability 的不可逆短哈希）；同一台桌面的局域网/网关地址
// 共用一份草稿，切换地址不会看起来像换了设备。

import AsyncStorage from '@react-native-async-storage/async-storage';

import { ComposerDraftStore, type DraftStorage } from '@shared/composer-drafts';
import type { Target } from '../api/link';
import { cacheScope } from './cache';

/** AsyncStorage 适配：读写失败静默（草稿是尽力而为的体验能力）。 */
const asyncDraftStorage: DraftStorage = {
  getItem: (key) => AsyncStorage.getItem(key),
  setItem: (key, value) => AsyncStorage.setItem(key, value),
  removeItem: (key) => AsyncStorage.removeItem(key),
  keys: () => AsyncStorage.getAllKeys(),
};

/**
 * 每个分区一个 store 实例。
 *
 * 用缓存而不是每次新建：ComposerDraftStore 内部持有去抖定时器与待写队列，
 * 每次渲染都新建会把还没落盘的字丢掉。
 */
const stores = new Map<string, ComposerDraftStore>();

/** draftsFor 取得某个配对目标的草稿 store；target 为空时落到无分区的一份。 */
export function draftsFor(target: Target | null): ComposerDraftStore {
  const scope = target ? cacheScope(target) : '';
  const existing = stores.get(scope);
  if (existing) return existing;
  const store = new ComposerDraftStore({ storage: asyncDraftStorage, scope });
  stores.set(scope, store);
  return store;
}

/** clearDrafts 清掉某配对目标的全部草稿（换设备/解除配对时调用）。 */
export async function clearDrafts(target: Target | null): Promise<void> {
  const store = draftsFor(target);
  await store.clearAll();
  // 清完把实例也丢掉：下次进来重新建，避免内存里留着旧的挂起写。
  const scope = target ? cacheScope(target) : '';
  stores.delete(scope);
}
