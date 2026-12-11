// 全局状态：连接目标 + 会话列表。
//
// 只放"跨页面共享的事实"；页面内的临时状态（输入框、滚动位置）留在组件里。
// 之所以不用 React Query：这里只有一个数据源和三条路径（列表/快照/流），
// 一个 zustand store 就够，还省掉一层缓存失效的心智负担。
//
// 连接模型（2026-12-10 起）：一台桌面 = 一条 PairingRecord，里面可以有多条
// 接入地址（网关/局域网）。地址是「哪条路能到」，配对码才是「哪台电脑」；
// 切换地址不重新配对、不重新批准，也不换离线缓存分区。

import { create } from 'zustand';

import { Client, APIError, isPendingApproval } from '../api/client';
import { parseLink, targetLabel, type Target } from '../api/link';
import {
  activeTarget,
  chooseBestBase,
  markEndpointOk,
  recordFromTarget,
  targetFor,
  upsertEndpoint,
  withActive,
  withCapability,
  withLearnedEndpoints,
  withName,
  type PairingRecord,
  type ProbeResult,
} from '../api/pairing';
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
  /** record 是一台桌面的完整配对记录（含全部地址），设置页与自动选路用。 */
  record: PairingRecord | null;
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
  /**
   * addEndpoint 把「同一台桌面的另一条链接」加进地址簿（不要求可达）。
   * 返回这次探活是否成功；失败时地址仍然保存，下次会自动重试。
   */
  addEndpoint: (raw: string) => Promise<{ reachable: boolean }>;
  /** switchEndpoint 手动切到地址簿里的某条地址（用户点选）。 */
  switchEndpoint: (base: string) => Promise<void>;
  /** tryFailover 在当前地址连续不可达时，探活其它地址并自动切换。 */
  tryFailover: () => Promise<void>;
  /** preferLAN 在局域网地址可达时优先切回局域网（不打断运行中的轮次）。 */
  preferLAN: () => Promise<void>;
  /** noteReachable 记录某条地址刚刚成功到达（心跳/任意请求都会回调）。 */
  noteReachable: (base: string) => void;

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

// 自动选路的节流：探活要打真实网络，不能每个心跳都来一轮。
// 切换本身是单飞的（switching），避免局域网探测与失败回退同时改连接。
let switching = false;
let lastFailoverAt = 0;
let lastLanProbeAt = 0;
let lastReachPersistAt = 0;

const FAILOVER_COOLDOWN_MS = 20_000;
const LAN_PROBE_COOLDOWN_MS = 30_000;
const REACH_PERSIST_GAP_MS = 60_000;
const PROBE_TIMEOUT_MS = 1800;

export const useAppStore = create<AppState>((set, get) => ({
  status: 'boot',
  target: null,
  record: null,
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

  /** hydrate 在启动时读安全存储：先试上次的地址，不可达再并发探活其它地址。 */
  hydrate: async () => {
    const saved = await loadPairing();
    if (!saved) {
      set({ status: 'unpaired', online: false });
      return;
    }
    const target = activeTarget(saved);
    const client = makeClient(target);
    set({ record: saved, target, client, status: 'connecting', error: null, online: false });
    try {
      await client.health();
      set({ status: 'ready' });
      void get().refreshSessions();
      void get().loadSystem();
      void get().preferLAN();
      return;
    } catch (e) {
      if (isPendingApproval(e)) {
        set({ status: 'pending', error: null });
        return;
      }
      // 上次的地址不可达（换了网络/桌面换了 IP）：并发试其它地址。
      // 局域网优先由 chooseBestBase 统一决定，启动路径不做特殊判断。
      const results = await probeRecord(saved);
      const best = chooseBestBase(saved, results, { includePending: true });
      if (best) {
        const pending = results[best] === 'pending';
        applyConnection(saved, best, pending ? 'pending' : 'ready', { online: false });
        if (!pending) {
          void get().refreshSessions();
          void get().loadSystem();
          void get().preferLAN();
        }
        return;
      }
      // 连不上不删配对：可能只是桌面没开/网断了。有本地缓存就直接进列表
      // （status=ready + online=false），让用户离线也能翻看历史；没有缓存
      // 才回落到全屏错误。
      const cached = await loadListCache(target);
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
        const prev = get().record;
        const merged = prev ? upsertEndpoint(prev, target) : recordFromTarget(target);
        await savePairing(merged);
        set({ record: merged, target, client, status: 'pending', error: null });
        return;
      }
      set({ status: 'unpaired', error: errText(e) });
      throw e;
    }
    const prev = get().record;
    const merged = prev ? upsertEndpoint(prev, target) : recordFromTarget(target);
    const record = markEndpointOk(merged, target.base);
    await savePairing(record);
    set({ record, target, client, status: 'ready', error: null });
    void get().loadSystem();
    await get().refreshSessions();
    void get().preferLAN();
  },

  addEndpoint: async (raw) => {
    const current = get().record;
    if (!current) throw new Error('还没有配对，请先连接一次');
    const target = parseLink(raw); // LinkError 由调用方展示（文案已可操作）
    let record = current;
    if (!record.capability && target.capability) {
      // 旧版无凭据直连升级到「一码多设备」：补上凭据后按普通合并处理。
      record = withCapability(record, target.capability);
    }
    if (record.capability && !target.capability) {
      throw new Error('这条链接没有配对码。请到桌面「远程设备」里复制完整配对链接');
    }
    if (record.capability && target.capability !== record.capability) {
      throw new Error('这条链接属于另一台电脑。要换电脑请用「换一台电脑（重新配对）」');
    }

    const result = await probeTarget(target);
    const next = upsertEndpoint(record, target, { activate: false });
    await savePairing(next);
    set({ record: next });
    if (result === 'ok') {
      // 这里刚刚探活过，直接激活，避免 switchEndpoint 再探一次。
      applyConnection(next, target.base, 'ready', { online: true });
      void get().refreshSessions();
      void get().loadSystem();
    }
    return { reachable: result === 'ok' };
  },

  switchEndpoint: async (base) => {
    const { record, client } = get();
    if (!record || !record.endpoints.some((ep) => ep.base === base)) return;
    if (client?.target.base === base) return;
    // 先探活再切：手工切到一个连不上的地址会立刻进入「重连中」，
    // 用户只能等下一次 failover，观感就是「切了局域网一直转圈」。
    const result = await probeTarget(targetFor(record, base));
    if (result === 'fail') {
      throw new Error(
        '连不上这个地址。请确认手机和电脑在同一网络、桌面已开启局域网访问；网关地址不受影响。',
      );
    }
    applyConnection(record, base, result === 'pending' ? 'pending' : 'ready', {
      online: result === 'ok',
    });
    void get().refreshSessions();
    void get().loadSystem();
  },

  tryFailover: async () => {
    const { record, status } = get();
    if (status !== 'ready' || !record || record.endpoints.length < 2 || switching) return;
    const now = Date.now();
    if (now - lastFailoverAt < FAILOVER_COOLDOWN_MS) return;
    lastFailoverAt = now;
    switching = true;
    try {
      const results = await probeRecord(record);
      const best = chooseBestBase(record, results);
      if (!best || best === record.activeBase) return;
      applyConnection(record, best, 'ready');
      // 自动切换是后台行为：静默刷新列表，不亮下拉菊花。
      void get().refreshActivity();
      void get().loadSystem();
    } finally {
      switching = false;
    }
  },

  preferLAN: async () => {
    const { record, status, sessions } = get();
    if (status !== 'ready' || !record || switching) return;
    // 用记录里的 kind 判断当前是不是局域网（198.18.x 这类代理网段按主机名
    // 会推断成网关，但桌面明确回报它是局域网候选）。
    const activeKind = record.endpoints.find((ep) => ep.base === record.activeBase)?.kind;
    if (activeKind === 'lan') return;
    // 正在跑轮次时不主动换路：断流重连会打断用户对输出的观察。
    // 当前地址真的死了会走 tryFailover，那条路径不受这个限制。
    if (sessions.some((s) => s.running)) return;
    const now = Date.now();
    if (now - lastLanProbeAt < LAN_PROBE_COOLDOWN_MS) return;
    lastLanProbeAt = now;
    const lan = record.endpoints.filter(
      (ep) => ep.kind === 'lan' && ep.base !== record.activeBase,
    );
    if (lan.length === 0) return;
    switching = true;
    try {
      const results = await Promise.all(
        lan.map((ep) => probeTarget(targetFor(record, ep.base))),
      );
      const ok = lan.find((_, i) => results[i] === 'ok');
      if (!ok) return;
      applyConnection(record, ok.base, 'ready');
      // 同一台桌面只是换了条路：列表内容不变，静默刷新即可。
      void get().refreshActivity();
      void get().loadSystem();
    } finally {
      switching = false;
    }
  },

  noteReachable: (base) => {
    const { record } = get();
    if (!record) return;
    const now = Date.now();
    const next = markEndpointOk(record, base, now);
    if (next === record) return;
    set({ record: next });
    // 心跳每 10s 一次；lastOkAt 只是展示信息，按分钟级落到 SecureStore 即可。
    if (now - lastReachPersistAt >= REACH_PERSIST_GAP_MS) {
      lastReachPersistAt = now;
      void savePairing(next);
    }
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
      // 请求期间可能已经切到另一台桌面/另一条地址：旧响应不能覆盖新连接。
      if (get().client !== client) return;
      set({ sessions, projects, buddies, sessionsLoading: false });
      persistCurrentList(get());
    } catch (e) {
      if (get().client !== client) return;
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
      if (get().client !== client || get().status !== 'ready') return;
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
      if (get().client !== client) return;
      set({ system });
      persistCurrentList(get());
      // 桌面回报的接入地址（网关 + 局域网 origin）：自动补全地址簿。
      // 扫任意一条链接就够，DHCP 换 IP 也能经网关自愈。
      const { record } = get();
      if (record && record.capability === client.target.capability && system.remote) {
        const learned = withLearnedEndpoints(withName(record, system.hostname), system.remote);
        if (learned !== record) {
          set({ record: learned });
          void savePairing(learned);
          void get().preferLAN();
        }
      }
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
    lastFailoverAt = 0;
    lastLanProbeAt = 0;
    lastReachPersistAt = 0;
    set({
      status: 'unpaired',
      record: null,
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

/**
 * applyConnection 把当前连接切到记录里的某条地址。
 *
 * 只重建 Client，不重新配对：配对码、设备批准、离线缓存分区都不变。
 * 保存 activeBase 让下次启动直接走这条地址。
 */
function applyConnection(
  record: PairingRecord,
  base: string,
  status: Status,
  extra: Partial<AppState> = {},
): void {
  const active = withActive(record, base);
  // 切过去之前已经探活成功（或 hydrate 健康检查通过）：顺手记一次可用，
  // 地址列表不会出现「当前使用 · 尚未连接过」这种自相矛盾的状态。
  const next = status === 'ready' ? markEndpointOk(active, base) : active;
  const target = targetFor(next, base);
  if (status === 'ready') {
    // 新的健康连接窗口：下一次心跳失败应立即允许回退，不再吃旧的 20s 冷却。
    lastFailoverAt = 0;
  }
  useAppStore.setState({
    record: next,
    target,
    client: makeClient(target),
    status,
    error: null,
    ...extra,
  });
  void savePairing(next);
}

/** probeRecord 并发探活记录里的全部地址（短超时，不触发 store 的在线态回调）。 */
async function probeRecord(record: PairingRecord): Promise<Record<string, ProbeResult>> {
  const entries = await Promise.all(
    record.endpoints.map(async (ep) => {
      const result = await probeTarget(targetFor(record, ep.base));
      return [ep.base, result] as const;
    }),
  );
  return Object.fromEntries(entries);
}

/** probeTarget 探一条地址：ok / pending（凭据对但未批准）/ fail。 */
async function probeTarget(target: Target): Promise<ProbeResult> {
  const client = new Client(target, PROBE_TIMEOUT_MS);
  try {
    await client.health(PROBE_TIMEOUT_MS);
    return 'ok';
  } catch (e) {
    return isPendingApproval(e) ? 'pending' : 'fail';
  }
}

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
    onReachable: () => {
      const state = useAppStore.getState();
      state.setOnline(true);
      state.noteReachable(target.base);
    },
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
