import { beforeEach, describe, expect, it, vi } from 'vitest';

import type { Snapshot } from '../api/types';
import type { Target } from '../api/link';

const { memory } = vi.hoisted(() => ({ memory: new Map<string, string>() }));

vi.mock('@react-native-async-storage/async-storage', () => ({
  default: {
    getItem: async (key: string) => memory.get(key) ?? null,
    setItem: async (key: string, value: string) => {
      memory.set(key, value);
    },
    multiRemove: async (keys: string[]) => {
      for (const key of keys) memory.delete(key);
    },
    getAllKeys: async () => [...memory.keys()],
  },
}));

const {
  cacheScope,
  clearCache,
  loadListCache,
  loadSnapshotCache,
  saveListCache,
  saveSnapshotCache,
} = await import('./cache');

const target: Target = {
  gateway: true,
  base: 'https://gateway.example',
  capability: 'a'.repeat(24),
};
const other: Target = { ...target, capability: 'b'.repeat(24) };

function snapshot(id: string): Snapshot {
  return {
    session: {
      id,
      title: id,
      messages: [
        { role: 'user', content: '看看这张图' },
        {
          role: 'user',
          content: [
            { type: 'image', mediaType: 'image/png', dataUrl: 'data:image/png;base64,AAAA' },
            { type: 'text', text: '图注' },
          ],
        },
      ],
    },
    pendingInteractions: null,
    lastTurnId: 't1',
    lastSeq: 3,
    running: false,
  };
}

beforeEach(() => memory.clear());

describe('缓存分区', () => {
  it('同一网关的不同 capability 分区不同且不暴露明文', () => {
    const a = cacheScope(target);
    const b = cacheScope(other);
    expect(a).not.toBe(b);
    expect(a).not.toContain(target.capability);
    // 分区只认配对码：同一台桌面的网关/局域网地址必须落进同一个分区。
    expect(a).not.toContain(target.base);
  });

  it('同一配对码的局域网与网关地址共用分区', () => {
    const lan = { ...target, base: 'http://192.168.1.5:5735' };
    expect(cacheScope(lan)).toBe(cacheScope(target));
  });
});

describe('会话列表缓存', () => {
  it('往返保留列表/项目/伙伴/设备信息', async () => {
    await saveListCache(target, {
      sessions: [{ id: 's1', title: '任务', messageCount: 1, updatedAt: '2026-11-30T00:00:00Z' }],
      projects: [{ id: 'p1', name: 'CoFellow' }],
      buddies: [{ id: 'b1', displayName: '小助手' } as never],
      system: { hostname: 'cachyos' },
    });
    const loaded = await loadListCache(target);
    expect(loaded?.sessions[0].title).toBe('任务');
    expect(loaded?.projects[0].name).toBe('CoFellow');
    expect(loaded?.buddies).toHaveLength(1);
    expect(loaded?.system?.hostname).toBe('cachyos');
  });

  it('不同配对互不可见', async () => {
    await saveListCache(target, { sessions: [], projects: [], buddies: [], system: null });
    expect(await loadListCache(other)).toBeNull();
  });
});

describe('会话快照缓存', () => {
  it('保存时剥掉图片 dataUrl，文本历史保留', async () => {
    await saveSnapshotCache(target, 's1', snapshot('s1'));

    const loaded = await loadSnapshotCache(target, 's1');
    const blocks = loaded?.session?.messages?.[1].content;
    expect(Array.isArray(blocks)).toBe(true);
    if (Array.isArray(blocks)) {
      expect(blocks[0].dataUrl).toBeUndefined();
      expect(blocks[0].mediaType).toBe('image/png');
      expect(blocks[1].text).toBe('图注');
    }
    expect(loaded?.session?.messages?.[0].content).toBe('看看这张图');
  });

  it('只保留最近 20 个快照', async () => {
    for (let i = 0; i < 21; i++) {
      await saveSnapshotCache(target, `s${i}`, snapshot(`s${i}`));
    }
    expect(await loadSnapshotCache(target, 's0')).toBeNull();
    expect(await loadSnapshotCache(target, 's20')).not.toBeNull();
  });
});

describe('clearCache', () => {
  it('只清当前配对目标', async () => {
    await saveListCache(target, { sessions: [], projects: [], buddies: [], system: null });
    await saveListCache(other, { sessions: [], projects: [], buddies: [], system: null });
    await saveSnapshotCache(target, 's1', snapshot('s1'));

    await clearCache(target);

    expect(await loadListCache(target)).toBeNull();
    expect(await loadSnapshotCache(target, 's1')).toBeNull();
    expect(await loadListCache(other)).not.toBeNull();
  });
});
