// 配对记录：一台桌面 + 多条接入地址。
//
// 为什么要把「配对」和「地址」拆开：桌面端的网关链接与局域网链接共用
// 同一个配对码（PairingCode），设备批准也按安装 ID 记在桌面一侧。对手机
// 来说它们只是同一台桌面的两条路；把地址当成配对，用户每次切换就得重新
// 扫码、还可能触发一次多余的「等待允许」。
//
// 本文件保持纯函数（不碰 SecureStore/AsyncStorage），便于单测：
//   - 旧版单条 Target 的迁移；
//   - 同配对码的地址合并/淘汰；
//   - 探活结果 → 选哪条路（局域网优先、当前地址次之、网关兜底）。

import {
  endpointKind,
  normalizeBase,
  parseLink,
  targetOf,
  type EndpointKind,
  type Target,
} from './link';

/** MAX_ENDPOINTS 是一台桌面最多保留的地址数（含当前地址）。 */
export const MAX_ENDPOINTS = 6;

export interface PairingEndpoint {
  /** 地址 origin（无尾斜杠）。 */
  base: string;
  /** 接入类型；桌面 /api/system 学到的值优先于主机名推断。 */
  kind: EndpointKind;
  /** 加入时间（毫秒），用于淘汰顺序。 */
  addedAt: number;
  /** 最近一次成功到达的时间（毫秒）；0 表示还没成功过。 */
  lastOkAt?: number;
}

export interface PairingRecord {
  version: 2;
  /** 配对码；空串兼容旧版无凭据直连。 */
  capability: string;
  /** 电脑名（连上后从 /api/system 学到，仅展示）。 */
  name?: string;
  endpoints: PairingEndpoint[];
  /** 当前选中的地址；始终指向 endpoints 里的一条。 */
  activeBase: string;
}

/** 桌面 /api/system 的 remote 块（只有 origin，不含配对码）。 */
export interface LearnedRemote {
  gateway?: string;
  lan?: string[];
  lanEnabled?: boolean;
}

/** recordFromTarget 把一条解析好的链接包成新记录。 */
export function recordFromTarget(t: Target, now = Date.now()): PairingRecord {
  const base = normalizeBase(t.base);
  return {
    version: 2,
    capability: t.capability,
    endpoints: [{ base, kind: endpointKind(t), addedAt: now, lastOkAt: now }],
    activeBase: base,
  };
}

/** targetFor 取记录里某条地址的连接目标；base 不存在时回落到当前地址。 */
export function targetFor(record: PairingRecord, base: string): Target {
  const known = record.endpoints.some((ep) => ep.base === base);
  return targetOf(known ? base : record.activeBase, record.capability);
}

/** activeTarget 取当前选中地址的连接目标。 */
export function activeTarget(record: PairingRecord): Target {
  return targetFor(record, record.activeBase);
}

/** withActive 只改当前地址（地址必须已存在，否则原样返回）。 */
export function withActive(record: PairingRecord, base: string): PairingRecord {
  const next = normalizeBase(base);
  if (next === record.activeBase || !record.endpoints.some((ep) => ep.base === next)) {
    return record;
  }
  return { ...record, activeBase: next };
}

/** markEndpointOk 更新某条地址的最近成功时间；变化不明显时返回原引用。 */
export function markEndpointOk(
  record: PairingRecord,
  base: string,
  now = Date.now(),
  minGapMs = 30_000,
): PairingRecord {
  const next = normalizeBase(base);
  const idx = record.endpoints.findIndex((ep) => ep.base === next);
  if (idx < 0) return record;
  const prev = record.endpoints[idx];
  if (prev.lastOkAt && now - prev.lastOkAt < minGapMs) return record;
  const endpoints = record.endpoints.slice();
  endpoints[idx] = { ...prev, lastOkAt: now };
  return { ...record, endpoints };
}

export interface UpsertOptions {
  now?: number;
  /** 是否把这条地址设为当前地址；学习/后台添加时传 false。 */
  activate?: boolean;
  /** 显式指定接入类型；缺省按主机名推断。 */
  kind?: EndpointKind;
}

/**
 * upsertEndpoint 把一条地址合并进记录。
 *
 * 只有配对码相同才会合并：配对码是桌面身份。**不能**用「地址相同」判断
 * 同一台桌面——同一个网关域名后面可能挂着多台电脑，地址相同但配对码不同
 * 恰恰是另一台机器。不同配对码一律视为换电脑，返回只含新地址的新记录。
 */
export function upsertEndpoint(
  record: PairingRecord,
  t: Target,
  opts: UpsertOptions = {},
): PairingRecord {
  if (t.capability !== record.capability) return recordFromTarget(t, opts.now);
  const now = opts.now ?? Date.now();
  const base = normalizeBase(t.base);
  const kind = opts.kind ?? endpointKind(t);
  const idx = record.endpoints.findIndex((ep) => ep.base === base);

  const endpoints = record.endpoints.slice();
  if (idx >= 0) {
    endpoints[idx] = { ...endpoints[idx], kind };
  } else {
    endpoints.push({ base, kind, addedAt: now });
  }

  const activate = opts.activate ?? true;
  return {
    ...record,
    endpoints: pruneEndpoints(endpoints, activate ? base : record.activeBase),
    activeBase: activate ? base : record.activeBase,
  };
}

/** withLearnedEndpoints 合并桌面回报的 origin 列表（不切换当前地址）。 */
export function withLearnedEndpoints(
  record: PairingRecord,
  remote: LearnedRemote | undefined,
  now = Date.now(),
): PairingRecord {
  if (!record.capability || !remote) return record;
  if (!remote.gateway && (!remote.lan || remote.lan.length === 0)) return record;

  let next = record;
  if (remote.gateway) {
    const gateway = httpOrigin(remote.gateway);
    if (gateway) {
      next = upsertEndpoint(next, targetOf(gateway, record.capability), {
        now,
        activate: false,
        kind: 'gateway',
      });
    }
  }
  for (const origin of remote.lan ?? []) {
    const lan = httpOrigin(origin);
    if (!lan) continue;
    next = upsertEndpoint(next, targetOf(lan, record.capability), {
      now,
      activate: false,
      kind: 'lan',
    });
  }
  return next;
}

/** httpOrigin 校验并规范化一个 origin；非 http(s) 或不可解析时返回空串。 */
function httpOrigin(raw: string): string {
  const s = normalizeBase(raw);
  if (!s) return '';
  try {
    const u = new URL(s);
    if (u.protocol !== 'http:' && u.protocol !== 'https:') return '';
    if (!u.host) return '';
  } catch {
    return '';
  }
  return s;
}

/** withCapability 给旧版无凭据记录补上配对码（地址保持不变）。 */
export function withCapability(record: PairingRecord, capability: string): PairingRecord {
  const cap = capability.trim();
  if (!cap || cap === record.capability) return record;
  return { ...record, capability: cap };
}

/** withName 记录电脑名（展示用）；name 为空或没变化时返回原引用。 */
export function withName(record: PairingRecord, name: string | undefined): PairingRecord {
  const next = (name ?? '').trim();
  if (!next || next === record.name) return record;
  return { ...record, name: next };
}

export type ProbeResult = 'ok' | 'pending' | 'fail';

/**
 * chooseBestBase 根据探活结果挑一条地址。
 *
 * 顺序：局域网成功 → 当前地址成功 → 其它成功 → 等待批准（仅 hydrate 用）。
 * 返回 undefined 表示没有可用地址。
 */
export function chooseBestBase(
  record: PairingRecord,
  results: Record<string, ProbeResult>,
  opts: { includePending?: boolean } = {},
): string | undefined {
  const usable = record.endpoints.filter((ep) => results[ep.base] === 'ok');
  const lan = usable.find((ep) => ep.kind === 'lan');
  if (lan) return lan.base;
  const current = usable.find((ep) => ep.base === record.activeBase);
  if (current) return current.base;
  if (usable.length > 0) return usable[0].base;

  if (!opts.includePending) return undefined;
  const pendingLan = record.endpoints.find(
    (ep) => results[ep.base] === 'pending' && ep.kind === 'lan',
  );
  if (pendingLan) return pendingLan.base;
  return record.endpoints.find((ep) => results[ep.base] === 'pending')?.base;
}

/**
 * decodePairing 解析 SecureStore 里的原始值。
 *
 * 旧版存的是单条链接（`https://.../c/<码>/` 或 `http://ip:port`），
 * 新版存 JSON。解析失败返回 null，由调用方当作「未配对」并清理。
 */
export function decodePairing(raw: string): PairingRecord | null {
  const s = raw.trim();
  if (!s) return null;
  if (!s.startsWith('{')) {
    try {
      return recordFromTarget(parseLink(s));
    } catch {
      return null;
    }
  }
  let parsed: unknown;
  try {
    parsed = JSON.parse(s);
  } catch {
    return null;
  }
  return normalizeRecord(parsed);
}

/** normalizeRecord 校验并修正存储里的记录（手改/版本升级都可能不完整）。 */
export function normalizeRecord(raw: unknown): PairingRecord | null {
  if (!raw || typeof raw !== 'object') return null;
  const r = raw as Partial<PairingRecord>;
  if (r.version !== 2 || typeof r.capability !== 'string') return null;
  if (!Array.isArray(r.endpoints)) return null;

  const seen = new Set<string>();
  const endpoints: PairingEndpoint[] = [];
  for (const item of r.endpoints) {
    if (!item || typeof item.base !== 'string') continue;
    const base = normalizeBase(item.base);
    if (!base || seen.has(base)) continue;
    // 只接受 http(s) origin，阻止手改存储注入奇怪 scheme。
    try {
      const u = new URL(base);
      if (u.protocol !== 'http:' && u.protocol !== 'https:') continue;
    } catch {
      continue;
    }
    seen.add(base);
    endpoints.push({
      base,
      kind: item.kind === 'lan' || item.kind === 'gateway' ? item.kind : endpointKind(targetOf(base, r.capability)),
      addedAt: typeof item.addedAt === 'number' ? item.addedAt : Date.now(),
      lastOkAt: typeof item.lastOkAt === 'number' ? item.lastOkAt : undefined,
    });
  }
  if (endpoints.length === 0) return null;

  const activeBase = endpoints.some((ep) => ep.base === r.activeBase)
    ? (r.activeBase as string)
    : endpoints[0].base;
  return {
    version: 2,
    capability: r.capability,
    name: typeof r.name === 'string' && r.name.trim() ? r.name.trim() : undefined,
    endpoints,
    activeBase,
  };
}

/** pruneEndpoints 限制地址数量：优先丢「加入最久且从未成功」的地址。 */
function pruneEndpoints(endpoints: PairingEndpoint[], activeBase: string): PairingEndpoint[] {
  if (endpoints.length <= MAX_ENDPOINTS) return endpoints;
  const keep = endpoints.slice();
  while (keep.length > MAX_ENDPOINTS) {
    let victim = -1;
    let victimScore = Number.POSITIVE_INFINITY;
    for (let i = 0; i < keep.length; i++) {
      const ep = keep[i];
      if (ep.base === activeBase) continue;
      // 没成功过的按 addedAt 计分，成功过的按 lastOkAt 计分；分越低越先淘汰。
      const score = ep.lastOkAt ?? ep.addedAt;
      if (score < victimScore) {
        victim = i;
        victimScore = score;
      }
    }
    if (victim < 0) break;
    keep.splice(victim, 1);
  }
  return keep;
}
