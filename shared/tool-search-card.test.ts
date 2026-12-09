import { describe, expect, it } from 'vitest';

import {
  hasSearchCard,
  hostOf,
  isSearchTool,
  parseSearchOutput,
} from './tool-search-card';

describe('parseSearchOutput', () => {
  it('解析标准搜索结果契约', () => {
    const output = [
      'Web search results for query: "cofellow" (via tavily)',
      '',
      'Links:',
      '- [CoFellow](https://example.com/cofellow) - 纯 Go 的 AI 编程助手',
      '- [Docs](https://example.com/docs) - 文档首页',
      '',
      'REMINDER: 引用时请标注来源。',
    ].join('\n');

    const parsed = parseSearchOutput(output);
    expect(parsed.query).toBe('cofellow');
    expect(parsed.source).toBe('tavily');
    expect(parsed.items).toHaveLength(2);
    expect(parsed.items[0]).toEqual({
      title: 'CoFellow',
      url: 'https://example.com/cofellow',
      snippet: '纯 Go 的 AI 编程助手',
    });
  });

  it('解析抓取类输出（Fetched page / URL）', () => {
    const parsed = parseSearchOutput('Fetched page: 示例站点\n\nURL: https://example.com/page');
    expect(parsed.pageTitle).toBe('示例站点');
    expect(parsed.pageURL).toBe('https://example.com/page');
    // 抓取类没有列表项，items 为空但 hasSearchCard 仍应为真。
    expect(parsed.items).toHaveLength(0);
    expect(hasSearchCard(parsed)).toBe(true);
  });

  it('解析 Status 与 Notice', () => {
    const parsed = parseSearchOutput('Status: partial\nNotice: 部分来源超时');
    expect(parsed.status).toBe('partial');
    expect(parsed.notice).toBe('部分来源超时');
  });

  // 这一条是合并时保留的关键能力：Web 端原先比手机端多认行内链接，
  // 删掉会让这类输出退化成纯文本。
  it('兜底解析没有前导破折号的行内链接', () => {
    const parsed = parseSearchOutput(
      '参考 [Go 官网](https://go.dev) - 官方站点\n另外 [Rust](https://rust-lang.org)',
    );
    expect(parsed.items).toHaveLength(2);
    expect(parsed.items[0]).toEqual({
      title: 'Go 官网',
      url: 'https://go.dev',
      snippet: '官方站点',
    });
    expect(parsed.items[1].title).toBe('Rust');
  });

  it('空输出返回空结构', () => {
    const parsed = parseSearchOutput('');
    expect(parsed.items).toHaveLength(0);
    expect(parsed.query).toBe('');
    expect(hasSearchCard(parsed)).toBe(false);
  });

  it('无结果但有 Notice 时不画卡片', () => {
    const parsed = parseSearchOutput('Web search results for query: "zzz"\n\nNotice: 没有找到结果');
    expect(hasSearchCard(parsed)).toBe(false);
    expect(parsed.notice).toBe('没有找到结果');
  });

  it('重复的标题行只取第一次的 query（后续只更新 source）', () => {
    const parsed = parseSearchOutput(
      'Web search results for query: "a" (via x)\nWeb search results for query: "b" (via y)',
    );
    expect(parsed.query).toBe('a');
    expect(parsed.source).toBe('y');
  });
});

describe('hostOf', () => {
  it('默认只给主机名（手机端口径）', () => {
    expect(hostOf('https://www.example.com/a/b')).toBe('example.com');
  });

  it('withPath 时带路径（Web 端口径）', () => {
    expect(hostOf('https://example.com/a/b', true)).toBe('example.com/a/b');
    expect(hostOf('https://example.com', true)).toBe('example.com');
    expect(hostOf('https://example.com/', true)).toBe('example.com');
  });

  it('非 URL 原样返回', () => {
    expect(hostOf('not-a-url')).toBe('not-a-url');
  });
});

describe('isSearchTool', () => {
  it('识别搜索与抓取工具（忽略大小写与分隔符）', () => {
    for (const name of ['web_search', 'WebSearch', 'web-fetch', 'webfetch', 'fetch']) {
      expect(isSearchTool(name), name).toBe(true);
    }
  });

  it('普通工具不误判', () => {
    for (const name of ['bash', 'read', 'search', 'grep']) {
      expect(isSearchTool(name), name).toBe(false);
    }
  });
});
