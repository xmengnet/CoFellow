import { beforeEach, describe, expect, it } from 'vitest';

import {
  ComposerDraftStore,
  DRAFT_MAX_CHARS,
  DRAFT_NEW_TASK_KEY,
  DRAFT_STORAGE_PREFIX,
  draftSlot,
  draftStorageKey,
  type DraftStorage,
} from './composer-drafts';

/** memoryStorage 用 Map 模拟平台存储；keySink 记录写入次数用于断言去抖。 */
function memoryStorage() {
  const map = new Map<string, string>();
  const writes: string[] = [];
  const storage: DraftStorage = {
    getItem: (key) => map.get(key) ?? null,
    setItem: (key, value) => {
      writes.push(key);
      map.set(key, value);
    },
    removeItem: (key) => {
      writes.push(key);
      map.delete(key);
    },
    keys: () => [...map.keys()],
  };
  return { map, writes, storage };
}

describe('draftSlot', () => {
  it('空 id 一律落到新任务槽', () => {
    expect(draftSlot('')).toBe(DRAFT_NEW_TASK_KEY);
    expect(draftSlot(undefined)).toBe(DRAFT_NEW_TASK_KEY);
    expect(draftSlot(null)).toBe(DRAFT_NEW_TASK_KEY);
    expect(draftSlot('   ')).toBe(DRAFT_NEW_TASK_KEY);
  });

  it('真实会话用会话 id，与桌面 draftKeyNewTask 对齐', () => {
    expect(draftSlot('sess_123')).toBe('sess_123');
    expect(DRAFT_NEW_TASK_KEY).toBe('__new_task__');
  });
});

describe('draftStorageKey', () => {
  it('带分区拼接，无分区时省略分区段', () => {
    expect(draftStorageKey('host#ab12', 'sess_1')).toBe(
      `${DRAFT_STORAGE_PREFIX}:host#ab12:sess_1`,
    );
    expect(draftStorageKey('', 'sess_1')).toBe(`${DRAFT_STORAGE_PREFIX}:sess_1`);
  });
});

describe('ComposerDraftStore', () => {
  let mem: ReturnType<typeof memoryStorage>;
  let store: ComposerDraftStore;

  beforeEach(() => {
    mem = memoryStorage();
    // debounceMs <= 0 走立即写，用例里不必等定时器。
    store = new ComposerDraftStore({ storage: mem.storage, scope: 'h#1', debounceMs: 0 });
  });

  it('存了能读回，空草稿视为删除', async () => {
    store.save('sess_1', '一半的字');
    await store.flush();
    expect(await store.load('sess_1')).toBe('一半的字');

    store.save('sess_1', '   ');
    await store.flush();
    expect(await store.load('sess_1')).toBe('');
    expect(mem.map.has(store.keyOf('sess_1'))).toBe(false);
  });

  it('未落盘的写优先于存储（避免 await 期间读到旧值）', async () => {
    store.save('sess_1', '新内容');
    // 还没 flush
    expect(await store.load('sess_1')).toBe('新内容');
  });

  it('按槽隔离：两个会话的草稿互不影响', async () => {
    store.save('sess_a', '草稿 A');
    store.save('sess_b', '草稿 B');
    await store.flush();
    expect(await store.load('sess_a')).toBe('草稿 A');
    expect(await store.load('sess_b')).toBe('草稿 B');
  });

  it('新任务槽与真实会话槽分开', async () => {
    store.save(draftSlot(undefined), '新任务草稿');
    store.save('sess_1', '会话草稿');
    await store.flush();
    expect(await store.load(DRAFT_NEW_TASK_KEY)).toBe('新任务草稿');
    expect(await store.load('sess_1')).toBe('会话草稿');
  });

  it('超长文本截断到上限而不是整份丢弃', async () => {
    const huge = 'x'.repeat(DRAFT_MAX_CHARS + 50);
    store.save('sess_1', huge);
    await store.flush();
    expect((await store.load('sess_1')).length).toBe(DRAFT_MAX_CHARS);
  });

  it('clearAll 只清本分区', async () => {
    const other = new ComposerDraftStore({ storage: mem.storage, scope: 'h#2', debounceMs: 0 });
    store.save('sess_1', '我的');
    other.save('sess_1', '别人的');
    await store.flush();
    await other.flush();

    await store.clearAll();
    expect(await store.load('sess_1')).toBe('');
    expect(await other.load('sess_1')).toBe('别人的');
  });

  it('去抖：连续输入合并成一次落盘', async () => {
    const store2 = new ComposerDraftStore({
      storage: mem.storage,
      scope: 'h#1',
      debounceMs: 20,
    });
    store2.save('sess_1', 'a');
    store2.save('sess_1', 'ab');
    store2.save('sess_1', 'abc');
    expect(store2.hasPending()).toBe(true);
    await new Promise((r) => setTimeout(r, 40));
    expect(mem.writes.filter((k) => k.endsWith('sess_1')).length).toBe(1);
    expect(await store2.load('sess_1')).toBe('abc');
  });
});
