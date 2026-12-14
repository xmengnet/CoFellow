import { describe, expect, it } from 'vitest';

import { applyCitations, applyKnowledgeCitations } from './citations';
import { hasSearchCard, hostOf, parseSearchOutput } from './search-card';

describe('applyKnowledgeCitations', () => {
  it('按首次出现顺序编号，同一片段复用编号', () => {
    expect(applyKnowledgeCitations('甲。[cite:kc_a]乙。[cite:kc_b]丙。[cite:kc_a]')).toBe(
      '甲。¹乙。²丙。¹',
    );
  });
  it('无标记时原样返回', () => {
    expect(applyKnowledgeCitations('纯文本，没有引用')).toBe('纯文本，没有引用');
  });
});

describe('applyCitations', () => {
  it('按首次出现顺序编号，同一 URL 复用编号', () => {
    const text = '杭州今天有雨。明天转晴。';
    const got = applyCitations(text, [
      { url: 'https://a.example/1', start: 0, end: 7 },
      { url: 'https://b.example/2', start: 7, end: text.length },
    ]);
    expect(got).toBe(
      '杭州今天有雨。[1](https://a.example/1)明天转晴。[2](https://b.example/2)',
    );
  });

  it('同 URL 同区间只插一次（实测 DeepSeek 会重复返回）', () => {
    const got = applyCitations('一句话。', [
      { url: 'https://a.example/1', start: 0, end: 3 },
      { url: 'https://a.example/1', start: 0, end: 3 },
    ]);
    expect(got.split('https://a.example/1')).toHaveLength(2);
  });

  it('代码块与行内代码里不插角标', () => {
    const text = '看这段：\n```go\nfmt.Println("hi")\n```\n以及 `x := 1` 这行。';
    const inFence = text.indexOf('fmt.Println') + 3;
    expect(applyCitations(text, [{ url: 'https://a.example/1', start: 0, end: inFence }])).not.toContain(
      'https://a.example/1',
    );

    const inInline = text.indexOf('x := 1') + 2;
    expect(applyCitations(text, [{ url: 'https://a.example/2', start: 0, end: inInline }])).not.toContain(
      'https://a.example/2',
    );

    // 代码块之后的正文可以插
    expect(
      applyCitations(text, [{ url: 'https://a.example/3', start: 0, end: text.length }]),
    ).toContain('https://a.example/3');
  });

  it('按码点定位：emoji 不导致错位', () => {
    // '😀' 在 UTF-16 里占 2 个单元，码点里占 1 个。
    const text = '😀好天气';
    const got = applyCitations(text, [{ url: 'https://a.example/1', start: 0, end: 2 }]);
    expect(got).toBe('😀好[1](https://a.example/1)天气');
  });

  it('非法区间与空 URL 直接跳过', () => {
    const text = '短句';
    expect(
      applyCitations(text, [
        { url: '', start: 0, end: 1 },
        { url: 'https://a.example/1', start: 0, end: 999 },
        { url: 'https://a.example/2', start: 2, end: 2 },
      ]),
    ).toBe(text);
  });
});

describe('parseSearchOutput', () => {
  it('解析服务端与本地搜索共用的文本契约', () => {
    const output = [
      'Web search results for query: "杭州天气" (via DeepSeek Search)',
      '',
      'Links:',
      '- [天气网](https://t.example/a) - 今天有雨',
      '- [无摘要](https://t.example/b)',
      '',
      'REMINDER: You MUST include the sources above in your response to the user using markdown hyperlinks.',
    ].join('\n');
    const parsed = parseSearchOutput(output);
    expect(parsed.query).toBe('杭州天气');
    expect(parsed.source).toBe('DeepSeek Search');
    expect(parsed.items).toHaveLength(2);
    expect(parsed.items[0]).toEqual({
      title: '天气网',
      url: 'https://t.example/a',
      snippet: '今天有雨',
    });
    expect(parsed.items[1].snippet).toBe('');
    expect(hasSearchCard(parsed)).toBe(true);
  });

  it('解析 web_fetch 的页面形态', () => {
    const parsed = parseSearchOutput('Fetched page: 示例页\n\nURL: https://t.example/p');
    expect(parsed.pageTitle).toBe('示例页');
    expect(parsed.pageURL).toBe('https://t.example/p');
    expect(hasSearchCard(parsed)).toBe(true);
  });

  it('无法识别时返回空结构（调用方回落原文）', () => {
    const parsed = parseSearchOutput('随便一段输出');
    expect(hasSearchCard(parsed)).toBe(false);
  });
});

describe('hostOf', () => {
  it('取域名并去掉 www', () => {
    expect(hostOf('https://www.example.com/a/b?c=1')).toBe('example.com');
    expect(hostOf('http://sub.example.org:8080/x')).toBe('sub.example.org:8080');
    expect(hostOf('not-a-url')).toBe('not-a-url');
  });
});
