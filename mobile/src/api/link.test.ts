// 用例逐条移植自 Go 版 internal/mobile/link/link_test.go。
//
// 这些用例不是"覆盖率凑数"：每一条都对应真机上发生过的一类粘贴方式
// （全角冒号、键盘插空格、误粘网关端点、公网网址当成局域网）。

import { describe, expect, it } from 'vitest';

import {
  LinkError,
  parseLink,
  targetLabel,
  targetLabelOf,
  targetPersistForm,
  targetPrefix,
} from './link';

const testCap = 'abcdefghijklmnopqrstuvwxyz0123456789_-ABCD';

describe('parseLink · 网关形态', () => {
  const cases: Array<[string, string]> = [
    ['标准网关链接', `https://cofellow-gateway.your-domain.example/c/${testCap}/`],
    ['无尾斜杠', `https://gw.example/c/${testCap}`],
    ['前端 hash 路由', `https://gw.example/c/${testCap}/#/chat`],
    ['带 query', `https://gw.example/c/${testCap}/?from=qr`],
    ['前后空白与换行', `  https://gw.example/c/${testCap}/ \n`],
    ['被尖括号包裹', `<https://gw.example/c/${testCap}/>`],
  ];

  for (const [name, input] of cases) {
    it(name, () => {
      expect(parseLink(input)).toEqual({
        gateway: true,
        base: input.includes('cofellow') ? 'https://cofellow-gateway.your-domain.example' : 'https://gw.example',
        capability: testCap,
      });
    });
  }
});

describe('parseLink · 局域网直连', () => {
  const cases: Array<[string, string]> = [
    ['私网 IP 带端口', 'http://192.168.1.5:5735'],
    ['回环', 'http://127.0.0.1:5735'],
    ['localhost', 'http://localhost:5735'],
    ['mDNS .local', 'http://workstation.local:5735'],
    ['10/8 无端口', 'http://10.0.0.7'],
    ['172.16/12', 'http://172.20.1.9:5735'],
    ['公网域名但显式端口（用户反代）', 'https://home.example.com:8443'],
  ];

  for (const [name, input] of cases) {
    it(name, () => {
      const t = parseLink(input);
      expect(t.gateway).toBe(false);
      expect(t.capability).toBe('');
      expect(t.base).toBe(input);
    });
  }
});

describe('parseLink · 错误分类', () => {
  const cases: Array<[string, string, string]> = [
    ['空串', '', 'empty'],
    ['只有空白', '   \n\t', 'empty'],
    ['非 http 协议', `ftp://gw.example/c/${testCap}/`, 'unsupported-scheme'],
    ['缺 host', `https:///c/${testCap}/`, 'unsupported-scheme'],
    ['公网域名无 capability 且无端口', 'https://example.com', 'no-capability'],
    ['有 /c/ 但段太短', 'https://gw.example/c/short/', 'bad-capability'],
    ['有 /c/ 但段含非法字符', 'https://gw.example/c/not-a-valid-capability-because-of.spaces/', 'bad-capability'],
    ['有 /c/ 但段为空', 'https://gw.example/c//', 'bad-capability'],
    ['误粘桌面网关端点', 'wss://gw.example/agent', 'desktop-endpoint'],
    ['误粘桌面网关端点（ws）', 'ws://gw.example/agent', 'desktop-endpoint'],
  ];

  for (const [name, input, code] of cases) {
    it(name, () => {
      try {
        parseLink(input);
        throw new Error('expected a LinkError');
      } catch (e) {
        expect(e).toBeInstanceOf(LinkError);
        expect((e as LinkError).code).toBe(code);
      }
    });
  }
});

describe('parseLink · 全角标点与键盘空格', () => {
  it('中文输入法的全角冒号/斜杠', () => {
    expect(parseLink(`http：／／localhost：5735`)).toEqual({
      gateway: false,
      base: 'http://localhost:5735',
      capability: '',
    });
  });

  it('键盘把空格插在标点后', () => {
    expect(parseLink('http: //10.0.2.2: 5735')).toEqual({
      gateway: false,
      base: 'http://10.0.2.2:5735',
      capability: '',
    });
  });

  it('链接后面跟着一句人话：按第一个词截断', () => {
    expect(parseLink(`https://gw.example/c/${testCap}/ 这是配对链接`).capability).toBe(testCap);
  });
});

describe('target helpers', () => {
  const gateway = { gateway: true, base: 'https://gw.example', capability: testCap };
  const direct = { gateway: false, base: 'http://192.168.1.5:5735', capability: '' };

  it('prefix', () => {
    expect(targetPrefix(gateway)).toBe(`/c/${testCap}`);
    expect(targetPrefix(direct)).toBe('');
  });

  it('persistForm 能被 parseLink 读回', () => {
    for (const t of [gateway, direct]) {
      expect(parseLink(targetPersistForm(t))).toEqual(t);
    }
  });

  it('label', () => {
    expect(targetLabel(gateway)).toBe('网关 · gw.example');
    expect(targetLabel(direct)).toBe('局域网 · 192.168.1.5:5735');
  });

  it('带凭据的局域网链接仍显示为局域网', () => {
    const lan = parseLink(`http://192.168.1.5:5735/c/${testCap}/`);
    expect(lan.gateway).toBe(true); // /c/ 前缀还在，API 路径要带
    expect(targetLabel(lan)).toBe('局域网 · 192.168.1.5:5735');
  });

  it('labelOf 以记录里的 kind 为准，不按主机名猜', () => {
    // 198.18.x 是代理/VPN 网段，主机名推断会当成网关；桌面回报的 kind 才是准的。
    expect(targetLabelOf('http://198.18.0.1:5735', 'lan')).toBe('局域网 · 198.18.0.1:5735');
    expect(targetLabelOf('http://192.168.4.21:5735', 'gateway')).toBe(
      '网关 · 192.168.4.21:5735',
    );
  });
});
