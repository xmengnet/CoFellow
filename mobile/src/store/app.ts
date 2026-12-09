// 全局状态：连接目标 + 会话列表。
//
// 只放"跨页面共享的事实"；页面内的临时状态（输入框、滚动位置）留在组件里。
// 之所以不用 React Query：这里只有一个数据源和三条路径（列表/快照/流），
// 一个 zustand store 就够，还省掉一层缓存失效的心智负担。

import { create } from 'zustand';

import { Client, APIError, isPendingApproval } from '../api/client';
import { parseLink, targetLabel, type Target } from '../api/link';
import type {
  BuddyCreateInput,
  BuddyProfile,
  BuddyUpdate,
  ProjectItem,
  SessionMeta,
  SystemInfo,
} from '../api/types';
import { sessionActivitySignature } from '../chat/sessions';
import { clearCache, loadListCache, saveListCache } from '../storage/cache';
import { clearDrafts } from '../storage/drafts';
import { clearPairing, loadPairing, savePairing } from '../storage/secure';

export type Status = 'boot' | 'unpaired' | 'connecting' | 'ready' | 'pending' | 'error';

interface AppState {
  status: Status;
  target: Target | null;
  client: Client | null;
  error: string | null;
  /**
   * online 是「桌面此刻可达」的实时判断，与 status 分开：
   * status='ready' 只说明配对可用，用户后来关掉电脑时它不会自己变。
   * 由 Client 的请求回写 + 根布局心跳共同维护。
   */
  online: boolean;
  setOnline: (online: boolean) => void;

  sessions: SessionMeta[];
  sessionsLoading: boolean;
  sessionsError: string | null;
  projects: ProjectItem[];
  /** buddies 是伙伴列表；旧桌面没有 /api/buddies 时保持空数组。 */
  buddies: BuddyProfile[];
  /** system 是桌面的身份信息（主机名/版本），列表顶部与设备页用。 */
  system: SystemInfo | null;

  hydrate: () => Promise<void>;
  pair: (raw: string) => Promise<void>;
  refreshSessions: () => Promise<void>;
  /**
   * refreshActivity 只刷新列表的实时活动（运行中/待确认/未读/更新时间）：
   * 静默、不亮下拉菊花，内容没变就不替换 store。列表页聚焦时按秒轮询它。
   */
  refreshActivity: () => Promise<void>;
  /** createBuddy 新建伙伴，返回完整 Profile（含主会话 id）。 */
  createBuddy: (input: BuddyCreateInput) => Promise<BuddyProfile>;
  /** updateBuddy 更新伙伴资料或状态（暂停/恢复），返回最新 Profile。 */
  updateBuddy: (id: string, patch: BuddyUpdate) => Promise<BuddyProfile>;
  /** deleteBuddy 删除伙伴并归档主会话；Home 与工作区由桌面保留。 */
  deleteBuddy: (id: string) => Promise<void>;
  /** archiveSession 归档并从列表移除。 */
  archiveSession: (id: string) => Promise<void>;
  loadSystem: () => Promise<void>;
  /** createSession 新建会话（可指定项目），返回新会话 id。 */
  createSession: (projectId?: string) => Promise<string>;
  unpair: () => Promise<void>;
  targetText: () => string;
}

export const useAppStore = create<AppState>((set, get) => ({
  status: 'boot',
  target: null,
  client: null,
  error: null,
  online: false,
  setOnline: (online) => {
    if (get().online !== online) set({ online });
  },

  sessions: [],
  sessionsLoading: false,
  sessionsError: null,
  projects: [],
  buddies: [],
  system: null,

  /** hydrate 在启动时读安全存储：有配对就探活，没有就进配对页。 */
  hydrate: async () => {
    const saved = await loadPairing();
    if (!saved) {
      set({ status: 'unpaired', online: false });
      return;
    }
    const client = makeClient(saved);
    set({ target: saved, client, status: 'connecting', error: null, online: false });
    try {
      await client.health();
      set({ status: 'ready' });
      void get().refreshSessions();
      void get().loadSystem();
    } catch (e) {
      if (isPendingApproval(e)) {
        set({ status: 'pending', error: null });
        return;
      }
      // 连不上不删配对：可能只是桌面没开/网断了。有本地缓存就直接进列表
      // （status=ready + online=false），让用户离线也能翻看历史；没有缓存
      // 才回落到全屏错误。
      const cached = await loadListCache(saved);
      if (cached) {
        set({
          status: 'ready',
          online: false,
          error: null,
          sessions: cached.sessions,
          projects: cached.projects,
          buddies: cached.buddies,
          system: cached.system,
        });
        return;
      }
      set({ status: 'error', error: errText(e) });
    }
  },

  /** pair 解析并验证一条新链接；成功后持久化并加载列表。 */
  pair: async (raw) => {
    set({ status: 'connecting', error: null, online: false });
    let target: Target;
    try {
      target = parseLink(raw);
    } catch (e) {
      set({ status: 'unpaired', error: errText(e) });
      throw e;
    }
    const client = makeClient(target);
    try {
      await client.health();
    } catch (e) {
      if (isPendingApproval(e)) {
        // 链接本身是好的，只是等桌面点头：存下来，切到待批准态。
        await savePairing(target);
        set({ target, client, status: 'pending', error: null });
        return;
      }
      set({ status: 'unpaired', error: errText(e) });
      throw e;
    }
    await savePairing(target);
    set({ target, client, status: 'ready', error: null });
    void get().loadSystem();
    await get().refreshSessions();
  },

  /** refreshSessions 拉列表；403 会切到待批准态。 */
  refreshSessions: async () => {
    const client = get().client;
    if (!client) return;
    set({ sessionsLoading: true, sessionsError: null });
    try {
      const [sessions, projects, buddies] = await Promise.all([
        client.listSessions(),
        client.listProjects().catch(() => []),
        // 旧桌面没有伙伴接口：返回 404 时静默当空列表，不影响任务列表。
        client.listBuddies().catch(() => []),
      ]);
      set({ sessions, projects, buddies, sessionsLoading: false });
      persistCurrentList(get());
    } catch (e) {
      if (isPendingApproval(e)) {
        set({ sessionsLoading: false, status: 'pending', sessionsError: null });
        return;
      }
      set({ sessionsLoading: false, sessionsError: errText(e) });
    }
  },

  /**
   * refreshActivity 静默刷新列表实时信号。
   *
   * 与 refreshSessions 的区别：
   *   - 不置 sessionsLoading（轮询若亮下拉菊花会像一直有人在拉）；
   *   - 不重拉项目/伙伴（它们不随时间变化，只有活动信号会变）；
   *   - 签名不变就不替换 sessions，避免 FlatList 每 3 秒整表重绘。
   * 失败静默：在线态由请求钩子与根布局心跳维护，这里不重复打扰用户。
   */
  refreshActivity: async () => {
    const client = get().client;
    if (!client || get().status !== 'ready') return;
    try {
      const sessions = await client.listSessions();
      if (sessionActivitySignature(get().sessions) === sessionActivitySignature(sessions)) return;
      set({ sessions });
    } catch {
      /* 心跳负责在线态，轮询失败不弹错 */
    }
  },

  /** loadSystem 失败静默：设备页/顶部少一块信息，不影响任何功能。 */
  loadSystem: async () => {
    const client = get().client;
    if (!client) return;
    try {
      const system = await client.systemInfo();
      set({ system });
      persistCurrentList(get());
    } catch {
      /* ignore */
    }
  },

  /** archiveSession 归档：先打请求，成功后本地移除（失败要能看出来）。 */
  archiveSession: async (id) => {
    const client = get().client;
    if (!client) return;
    await client.archiveSession(id);
    set({ sessions: get().sessions.filter((s) => s.id !== id) });
    persistCurrentList(get());
  },

  /** createSession 新建后插入列表最前，由调用方决定是否跳转。 */
  /** createBuddy 新建伙伴：桌面会同时建项目与主会话，这里只刷新列表。 */
  createBuddy: async (input) => {
    const client = get().client;
    if (!client) throw new Error('未连接');
    const buddy = await client.createBuddy(input);
    await get().refreshSessions();
    return buddy;
  },

  /** updateBuddy 原地替换列表项（暂停/恢复不改变顺序）。 */
  updateBuddy: async (id, patch) => {
    const client = get().client;
    if (!client) throw new Error('未连接');
    const buddy = await client.updateBuddy(id, patch);
    set({ buddies: get().buddies.map((b) => (b.id === id ? buddy : b)) });
    persistCurrentList(get());
    return buddy;
  },

  /** deleteBuddy 删除后立即移出列表，再拉一次会话（主会话已归档）。 */
  deleteBuddy: async (id) => {
    const client = get().client;
    if (!client) throw new Error('未连接');
    await client.deleteBuddy(id);
    set({ buddies: get().buddies.filter((b) => b.id !== id) });
    persistCurrentList(get());
    void get().refreshSessions();
  },

  createSession: async (projectId) => {
    const client = get().client;
    if (!client) throw new Error('未连接');
    const sess = await client.createSession(undefined, undefined, projectId);
    const meta: SessionMeta = {
      id: sess.id,
      title: sess.title || '新任务',
      projectId: sess.projectId,
      messageCount: sess.messages?.length ?? 0,
      updatedAt: sess.updatedAt ?? new Date().toISOString(),
    };
    set({ sessions: [meta, ...get().sessions] });
    persistCurrentList(get());
    return sess.id;
  },

  /** unpair 清掉凭据（吊销后本机也立刻失效）。 */
  unpair: async () => {
    const target = get().target;
    await clearPairing();
    // 换设备/吊销后旧缓存不能再显示，避免把上一台电脑的历史带过去。
    if (target) await clearCache(target);
    // 草稿同理：旧桌面没发出去的话不该出现在新配对里。
    await clearDrafts(target);
    set({
      status: 'unpaired',
      target: null,
      client: null,
      error: null,
      online: false,
      sessions: [],
      sessionsError: null,
      projects: [],
      buddies: [],
      system: null,
    });
  },

  targetText: () => {
    const t = get().target;
    return t ? targetLabel(t) : '';
  },
}));

/** persistCurrentList 把当前列表状态写进离线缓存（失败静默）。 */
function persistCurrentList(state: {
  client: Client | null;
  sessions: SessionMeta[];
  projects: ProjectItem[];
  buddies: BuddyProfile[];
  system: SystemInfo | null;
}): void {
  if (!state.client) return;
  void saveListCache(state.client.target, {
    sessions: state.sessions,
    projects: state.projects,
    buddies: state.buddies,
    system: state.system,
  });
}

/** makeClient 给 Client 挂上可达性回写：任何请求都能校准列表顶部的圆点。 */
function makeClient(target: Target): Client {
  return new Client(target, undefined, {
    onReachable: () => useAppStore.getState().setOnline(true),
    // 只在配对已就绪时改在线态：boot/connecting 由 status 自己表达，
    // 启动探活失败会走 status='error' 的全屏提示。
    onUnreachable: () => {
      if (useAppStore.getState().status === 'ready') useAppStore.getState().setOnline(false);
    },
  });
}

function errText(e: unknown): string {
  if (e instanceof APIError) return e.message;
  if (e instanceof Error) return e.message;
  return String(e);
}
