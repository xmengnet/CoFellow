// 配对记录（一台桌面多条地址）的纯逻辑用例。
//
// 这里覆盖的是「切地址不重新配对」的核心不变量：
//   - 同配对码的地址合并，不同配对码视为换电脑；
//   - 旧版单条链接能无损升级；
//   - 探活结果按「局域网优先、当前次之、网关兜底」选路。

import { describe, expect, it } from 'vitest';

import { parseLink, targetOf } from './link';
import {
  MAX_ENDPOINTS,
  activeTarget,
  chooseBestBase,
  decodePairing,
  markEndpointOk,
  recordFromTarget,
  targetFor,
  upsertEndpoint,
  withActive,
  withCapability,
  withLearnedEndpoints,
  type PairingRecord,
} from './pairing';

const cap = 'abcdefghijklmnopqrstuvwxyz0123456789_-ABCD';
const cap2 = 'zyxwvutsrqponmlkjihgfedcba9876543210_-ABCD';
const GW = 'https://gw.example';
const LAN = 'http://192.168.1.5:5735';

function record(now = 1000): PairingRecord {
  return recordFromTarget(parseLink(`${GW}/c/${cap}/`), now);
}

describe('旧版存储迁移', () => {
  it('单条网关链接升级成 v2 记录', () => {
    const r = decodePairing(`${GW}/c/${cap}/`);
    expect(r?.capability).toBe(cap);
    expect(r?.activeBase).toBe(GW);
    expect(r?.endpoints).toHaveLength(1);
    expect(r?.endpoints[0].kind).toBe('gateway');
  });

  it('单条局域网链接升级后类型正确', () => {
    const r = decodePairing(`${LAN}/c/${cap}/`);
    expect(r?.endpoints[0].kind).toBe('lan');
  });

  it('坏存储返回 null（调用方按未配对处理）', () => {
    expect(decodePairing('')).toBeNull();
    expect(decodePairing('{oops')).toBeNull();
    expect(decodePairing('{"version":2}')).toBeNull();
  });

  it('v2 JSON 往返保留地址簿', () => {
    let r = record();
    r = upsertEndpoint(r, targetOf(LAN, cap), { activate: false, kind: 'lan' });
    const decoded = decodePairing(JSON.stringify(r));
    expect(decoded).toEqual(r);
  });
});

describe('地址合并', () => {
  it('同配对码追加地址且不丢原有地址', () => {
    const r = upsertEndpoint(record(), targetOf(LAN, cap), { kind: 'lan' });
    expect(r.endpoints.map((e) => e.base)).toEqual([GW, LAN]);
    expect(r.activeBase).toBe(LAN);
    expect(r.capability).toBe(cap);
  });

  it('重复添加同一地址只更新类型，不重复入表', () => {
    let r = upsertEndpoint(record(), targetOf(LAN, cap), { kind: 'lan' });
    r = upsertEndpoint(r, targetOf(LAN, cap), { kind: 'lan' });
    expect(r.endpoints).toHaveLength(2);
  });

  it('不同配对码视为换电脑（同一网关域名也一样）', () => {
    const r = upsertEndpoint(record(), targetOf(GW, cap2));
    expect(r.capability).toBe(cap2);
    expect(r.endpoints.map((e) => e.base)).toEqual([GW]);
  });

  it('activate=false 不改变当前地址', () => {
    const r = upsertEndpoint(record(), targetOf(LAN, cap), {
      activate: false,
      kind: 'lan',
    });
    expect(r.activeBase).toBe(GW);
    expect(activeTarget(r).base).toBe(GW);
  });

  it('withActive 切到已有地址；未知地址原样返回', () => {
    const r = upsertEndpoint(record(), targetOf(LAN, cap), { activate: false });
    expect(withActive(r, LAN).activeBase).toBe(LAN);
    expect(withActive(r, 'http://10.9.9.9:1')).toBe(r);
  });

  it('withCapability 给旧版直连补配对码', () => {
    const legacy = recordFromTarget(parseLink(LAN));
    const r = withCapability(legacy, cap);
    expect(r.capability).toBe(cap);
    expect(r.endpoints[0].base).toBe(LAN);
  });

  it('地址数量有上限，且当前地址不会被淘汰', () => {
    let r = record();
    for (let i = 0; i < MAX_ENDPOINTS + 3; i++) {
      r = upsertEndpoint(r, targetOf(`http://10.0.0.${i}:5735`, cap), {
        now: 2000 + i,
        activate: false,
        kind: 'lan',
      });
    }
    r = withActive(r, GW);
    r = upsertEndpoint(r, targetOf('http://10.0.0.250:5735', cap), {
      now: 3000,
      activate: true,
      kind: 'lan',
    });
    expect(r.endpoints.length).toBeLessThanOrEqual(MAX_ENDPOINTS);
    expect(r.endpoints.some((e) => e.base === 'http://10.0.0.250:5735')).toBe(true);
  });
});

describe('桌面回报的地址', () => {
  it('学习网关与局域网 origin，不切换当前地址', () => {
    const r = withLearnedEndpoints(record(), { gateway: GW, lan: [LAN], lanEnabled: true }, 2000);
    expect(r.activeBase).toBe(GW);
    expect(r.endpoints.map((e) => e.base)).toEqual([GW, LAN]);
    expect(r.endpoints.find((e) => e.base === LAN)?.kind).toBe('lan');
  });

  it('没有配对码的旧记录不学习（无从拼出完整链接）', () => {
    const legacy = recordFromTarget(parseLink(LAN));
    expect(withLearnedEndpoints(legacy, { lan: ['http://10.0.0.2:5735'] })).toBe(legacy);
  });

  it('丢弃非 http(s)/不可解析的 origin', () => {
    const base = record();
    const r = withLearnedEndpoints(base, {
      gateway: 'javascript:alert(1)',
      lan: ['not a url', 'file:///etc/passwd'],
    });
    expect(r).toBe(base);
  });
});

describe('选路', () => {
  it('局域网成功优先于当前网关', () => {
    const r = upsertEndpoint(record(), targetOf(LAN, cap), {
      activate: false,
      kind: 'lan',
    });
    expect(chooseBestBase(r, { [GW]: 'ok', [LAN]: 'ok' })).toBe(LAN);
  });

  it('局域网失败时保留当前可用的网关', () => {
    const r = upsertEndpoint(record(), targetOf(LAN, cap), {
      activate: false,
      kind: 'lan',
    });
    expect(chooseBestBase(r, { [GW]: 'ok', [LAN]: 'fail' })).toBe(GW);
  });

  it('默认不返回等待批准的地址；hydrate 可显式允许', () => {
    expect(chooseBestBase(record(), { [GW]: 'pending' })).toBeUndefined();
    expect(chooseBestBase(record(), { [GW]: 'pending' }, { includePending: true })).toBe(GW);
  });

  it('全部失败返回 undefined', () => {
    const r = upsertEndpoint(record(), targetOf(LAN, cap), { kind: 'lan' });
    expect(chooseBestBase(r, { [GW]: 'fail', [LAN]: 'fail' })).toBeUndefined();
  });
});

describe('lastOkAt 节流', () => {
  it('30 秒内的重复成功不产生新记录', () => {
    const base = record(1000);
    expect(markEndpointOk(base, GW, 21_000, 30_000)).toBe(base);
  });

  it('超过阈值才更新时间', () => {
    const base = record(1000);
    const r = markEndpointOk(base, GW, 60_000, 30_000);
    expect(r.endpoints[0].lastOkAt).toBe(60_000);
    expect(r).not.toBe(base);
  });
});

describe('targetFor', () => {
  it('未知地址回落到当前地址', () => {
    const r = record();
    expect(targetFor(r, 'http://10.1.1.1:1').base).toBe(GW);
  });
});
