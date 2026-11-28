// 高亮解析的单元测试：重点是实体转义与嵌套 span，这两处错了会显示成乱码。

import { describe, expect, it } from 'vitest';

import { codeLanguage, highlightCode, parseHljsHTML } from './highlight';

describe('parseHljsHTML', () => {
  it('普通文本', () => {
    expect(parseHljsHTML('hello')).toEqual([{ text: 'hello', cls: '' }]);
  });

  it('带类名的 span', () => {
    expect(parseHljsHTML('<span class="hljs-keyword">func</span> main')).toEqual([
      { text: 'func', cls: 'hljs-keyword' },
      { text: ' main', cls: '' },
    ]);
  });

  it('嵌套 span 取最内层类名', () => {
    const html = '<span class="hljs-function"><span class="hljs-title">Add</span>(x)</span>';
    expect(parseHljsHTML(html)).toEqual([
      { text: 'Add', cls: 'hljs-title' },
      { text: '(x)', cls: 'hljs-function' },
    ]);
  });

  it('实体转义', () => {
    expect(parseHljsHTML('a &lt; b &amp;&amp; c &gt; d')).toEqual([
      { text: 'a < b && c > d', cls: '' },
    ]);
  });

  it('错误/未知标签按文本处理', () => {
    expect(parseHljsHTML('<b>bold</b>')).toEqual([{ text: '<b>bold</b>', cls: '' }]);
  });
});

describe('highlightCode', () => {
  it('已知语言产出多个着色片段', () => {
    const spans = highlightCode('func main() {\n\tprintln("hi")\n}', 'go');
    expect(spans.length).toBeGreaterThan(1);
    expect(spans.some((s) => s.cls === 'hljs-keyword')).toBe(true);
    expect(spans.map((s) => s.text).join('')).toContain('println');
  });

  it('未知语言退化为单片段，不丢字符', () => {
    const code = 'some <unknown> syntax && stuff';
    expect(highlightCode(code, 'not-a-language')).toEqual([{ text: code, cls: '' }]);
  });

  it('别名归一化', () => {
    expect(codeLanguage('TS')).toBe('typescript');
    expect(codeLanguage('sh')).toBe('bash');
    expect(codeLanguage('html')).toBe('xml');
    expect(codeLanguage('nope')).toBe('');
  });
});
