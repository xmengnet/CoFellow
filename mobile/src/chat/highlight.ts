// 代码高亮：highlight.js core + 常用语言，输出「文字片段 + 语义类名」。
//
// 为什么不用现成的 RN 高亮组件：
//   - 它们大多把 HTML 塞进 WebView，或者依赖不维护的库；
//   - 我们只需要「片段着色」，自己解析 highlight.js 的输出最可控，
//     也能测（parseHljsHTML 是纯函数）。
//
// highlight.js 的输出是**良构的** `<span class="hljs-x">…</span>` 与实体转义，
// 所以用一个小栈解析器就够，不需要通用 HTML 解析器。

import hljs from 'highlight.js/lib/core';
import bash from 'highlight.js/lib/languages/bash';
import css from 'highlight.js/lib/languages/css';
import go from 'highlight.js/lib/languages/go';
import java from 'highlight.js/lib/languages/java';
import javascript from 'highlight.js/lib/languages/javascript';
import json from 'highlight.js/lib/languages/json';
import kotlin from 'highlight.js/lib/languages/kotlin';
import markdown from 'highlight.js/lib/languages/markdown';
import python from 'highlight.js/lib/languages/python';
import rust from 'highlight.js/lib/languages/rust';
import sql from 'highlight.js/lib/languages/sql';
import typescript from 'highlight.js/lib/languages/typescript';
import xml from 'highlight.js/lib/languages/xml';
import yaml from 'highlight.js/lib/languages/yaml';

let registered = false;

/** 别名 → 规范语言名。highlight.js 的 getLanguage 对别名返回同一对象，
 * 但取不到规范名；自己维护一张表最省事，也让 codeLanguage 可测。 */
const canonical = new Map<string, string>();

function ensureRegistered() {
  if (registered) return;
  registered = true;
  const langs: Array<[string, unknown, string[]?]> = [
    ['bash', bash, ['sh', 'shell', 'zsh']],
    ['css', css],
    ['go', go, ['golang']],
    ['java', java],
    ['javascript', javascript, ['js', 'jsx']],
    ['json', json],
    ['kotlin', kotlin, ['kt']],
    ['markdown', markdown, ['md']],
    ['python', python, ['py']],
    ['rust', rust, ['rs']],
    ['sql', sql],
    ['typescript', typescript, ['ts', 'tsx']],
    ['xml', xml, ['html', 'svg']],
    ['yaml', yaml, ['yml']],
  ];
  for (const [name, def, aliases] of langs) {
    hljs.registerLanguage(name, def as never);
    canonical.set(name, name);
    if (aliases) {
      hljs.registerAliases(aliases, { languageName: name });
      for (const alias of aliases) canonical.set(alias, name);
    }
  }
}

export interface CodeSpan {
  text: string;
  /** highlight.js 的语义类名，如 hljs-keyword；空串表示普通文本。 */
  cls: string;
}

/** codeLanguage 归一化语言名；不认识的返回空串（按纯文本渲染）。 */
export function codeLanguage(raw: string | undefined): string {
  ensureRegistered();
  const lang = (raw ?? '').trim().toLowerCase();
  if (!lang) return '';
  return canonical.get(lang) ?? '';
}

/**
 * highlightCode 把代码切成片段。语言未知或高亮失败时退化为单片段纯文本。
 */
export function highlightCode(code: string, lang: string): CodeSpan[] {
  ensureRegistered();
  const language = codeLanguage(lang);
  if (!language) return [{ text: code, cls: '' }];
  try {
    const { value } = hljs.highlight(code, { language, ignoreIllegals: true });
    return parseHljsHTML(value);
  } catch {
    return [{ text: code, cls: '' }];
  }
}

/**
 * parseHljsHTML 把 highlight.js 的 HTML 输出解析成片段。
 *
 * 只处理它实际会产出的形态：`<span class="hljs-x">`、嵌套、实体转义。
 * 其它标签原样当作文本（防御性，正常不会出现）。
 */
export function parseHljsHTML(html: string): CodeSpan[] {
  const out: CodeSpan[] = [];
  const stack: string[] = [];
  let i = 0;
  let buf = '';

  const flush = () => {
    if (!buf) return;
    out.push({ text: unescapeEntities(buf), cls: stack[stack.length - 1] ?? '' });
    buf = '';
  };

  while (i < html.length) {
    if (html.startsWith('<span', i)) {
      flush();
      const classMatch = /^<span\s+class="([^"]*)"/.exec(html.slice(i));
      const cls = classMatch ? classMatch[1].split(/\s+/).find((c) => c.startsWith('hljs-')) ?? '' : '';
      stack.push(cls);
      const end = html.indexOf('>', i);
      i = end < 0 ? html.length : end + 1;
      continue;
    }
    if (html.startsWith('</span>', i)) {
      flush();
      stack.pop();
      i += '</span>'.length;
      continue;
    }
    buf += html[i];
    i += 1;
  }
  flush();
  return out;
}

function unescapeEntities(s: string): string {
  return s
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&quot;/g, '"')
    .replace(/&#x27;/g, "'")
    .replace(/&#39;/g, "'")
    .replace(/&nbsp;/g, ' ')
    .replace(/&amp;/g, '&');
}
