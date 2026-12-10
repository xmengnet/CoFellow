// 手机端离线缓存：会话列表 + 最近快照（AsyncStorage）。
//
// 口径与旧 Go/WebView 壳的离线方案一致：network-first + 失败回落。
// 缓存只是「看历史」的只读副本：
//   - 会话列表/项目/伙伴/设备信息一份（小）；
//   - 每个会话最近一次快照一份，按最近使用保留 N 个；
//   - 图片的 dataUrl 不落缓存（体积大且离线 UI 暂不渲染图片），只保留文本历史。
//
// capability 是凭据：缓存 key 用不可逆哈希区分同一网关下的不同配对，
// 不把明文 capability 写进 AsyncStorage。

import AsyncStorage from '@react-native-async-storage/async-storage';

import type { ContentBlock, BuddyProfile, ProjectItem, SessionMeta, Snapshot, SystemInfo } from '../api/types';
import type { Target } from '../api/link';

const VERSION = 1;
const PREFIX = 'cofellow.cache.v1';
/** 最多保留多少个会话快照；超出按最近使用淘汰。 */
const MAX_SNAPSHOTS = 20;

export interface ListCache {
  sessions: SessionMeta[];
  projects: ProjectItem[];
  buddies: BuddyProfile[];
  system: SystemInfo | null;
}

interface StoredList extends ListCache {
  version: number;
  savedAt: number;
}

interface StoredSnapshot {
  version: number;
  savedAt: number;
  snapshot: Snapshot;
}

/**
 * cacheScope 生成缓存分区。
 *
 * 按「桌面身份」而不是「当前地址」分桶：网关与局域网是同一台桌面的两条路，
 * 切换地址后历史/草稿必须还在。capability 是每台桌面唯一且稳定的配对码，
 * 所以用它的不可逆哈希做分区键；旧版无凭据直连才退回 base。
 */
export function cacheScope(target: Target): string {
  if (!target.capability) return target.base;
  return fnv1a(target.capability);
}

/** fnv1a 只用于分区键，不用于安全用途。 */
function fnv1a(value: string): string {
  let hash = 0x811c9dc5;
  for (let i = 0; i < value.length; i++) {
    hash ^= value.charCodeAt(i);
    hash = Math.imul(hash, 0x01000193);
  }
  return (hash >>> 0).toString(36);
}

function listKey(scope: string): string {
  return `${PREFIX}:${scope}:list`;
}

function snapshotKey(scope: string, sessionId: string): string {
  return `${PREFIX}:${scope}:snapshot:${sessionId}`;
}

function snapshotIndexKey(scope: string): string {
  return `${PREFIX}:${scope}:snapshots`;
}

/** saveListCache 存会话列表/项目/伙伴/设备信息；失败静默（缓存是尽力而为）。 */
export async function saveListCache(target: Target, data: ListCache): Promise<void> {
  try {
    const stored: StoredList = { version: VERSION, savedAt: Date.now(), ...data };
    await AsyncStorage.setItem(listKey(cacheScope(target)), JSON.stringify(stored));
  } catch {
    /* 空间不足/序列化失败不影响在线功能 */
  }
}

export async function loadListCache(target: Target): Promise<ListCache | null> {
  try {
    const raw = await AsyncStorage.getItem(listKey(cacheScope(target)));
    if (!raw) return null;
    const stored = JSON.parse(raw) as Partial<StoredList>;
    if (stored.version !== VERSION) return null;
    return {
      sessions: Array.isArray(stored.sessions) ? stored.sessions : [],
      projects: Array.isArray(stored.projects) ? stored.projects : [],
      buddies: Array.isArray(stored.buddies) ? stored.buddies : [],
      system: stored.system ?? null,
    };
  } catch {
    return null;
  }
}

/**
 * saveSnapshotCache 存单个会话快照，并按最近使用淘汰旧快照。
 * 写入前剥掉图片 dataUrl，避免一次多图会话把缓存撑到几十 MB。
 */
export async function saveSnapshotCache(
  target: Target,
  sessionId: string,
  snapshot: Snapshot,
): Promise<void> {
  try {
    const scope = cacheScope(target);
    const stored: StoredSnapshot = {
      version: VERSION,
      savedAt: Date.now(),
      snapshot: slimSnapshot(snapshot),
    };
    await AsyncStorage.setItem(snapshotKey(scope, sessionId), JSON.stringify(stored));

    const rawIndex = await AsyncStorage.getItem(snapshotIndexKey(scope));
    const index = parseIndex(rawIndex);
    const next = [sessionId, ...index.filter((id) => id !== sessionId)];
    const evicted = next.slice(MAX_SNAPSHOTS);
    if (evicted.length) {
      await AsyncStorage.multiRemove(evicted.map((id) => snapshotKey(scope, id)));
    }
    await AsyncStorage.setItem(
      snapshotIndexKey(scope),
      JSON.stringify(next.slice(0, MAX_SNAPSHOTS)),
    );
  } catch {
    /* ignore */
  }
}

export async function loadSnapshotCache(
  target: Target,
  sessionId: string,
): Promise<Snapshot | null> {
  try {
    const raw = await AsyncStorage.getItem(snapshotKey(cacheScope(target), sessionId));
    if (!raw) return null;
    const stored = JSON.parse(raw) as Partial<StoredSnapshot>;
    if (stored.version !== VERSION || !stored.snapshot) return null;
    return stored.snapshot;
  } catch {
    return null;
  }
}

/** clearCache 清掉某个配对目标的全部分区（换设备/吊销时调用）。 */
export async function clearCache(target: Target): Promise<void> {
  try {
    const prefix = `${PREFIX}:${cacheScope(target)}:`;
    const keys = await AsyncStorage.getAllKeys();
    const mine = keys.filter((key) => key.startsWith(prefix));
    if (mine.length) await AsyncStorage.multiRemove(mine);
  } catch {
    /* ignore */
  }
}

function parseIndex(raw: string | null): string[] {
  if (!raw) return [];
  try {
    const parsed: unknown = JSON.parse(raw);
    return Array.isArray(parsed) ? parsed.filter((id): id is string => typeof id === 'string') : [];
  } catch {
    return [];
  }
}

/** slimSnapshot 去掉图片 base64，文本历史完整保留（编辑/删除的 sourceIndex 不变）。 */
function slimSnapshot(snapshot: Snapshot): Snapshot {
  const session = snapshot.session;
  if (!session?.messages) return snapshot;
  return {
    ...snapshot,
    session: {
      ...session,
      messages: session.messages.map((message) => {
        if (!Array.isArray(message.content)) return message;
        return {
          ...message,
          content: message.content.map((block) =>
            block.dataUrl ? ({ ...block, dataUrl: undefined } as ContentBlock) : block,
          ),
        };
      }),
    },
  };
}
