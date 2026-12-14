// 引用角标：把服务端联网工具返回的 annotations 插进正文。
//
// 与桌面 internal/chat/model/citations.go 同一套语义（那边是 Go 实现）：
//   - 编号按 URL 首次出现顺序分配，同一 URL 复用同一编号；
//   - 角标形态是 Markdown 链接 [n](url)，两端渲染器都原生支持；
//   - 落在代码块 / 行内代码里的跳过；
//   - 同 (url,start,end) 去重（实测 DeepSeek 会重复返回）。
//
// 关键差异：Go 侧区间是**码点**下标，而 JS 字符串索引是 UTF-16 单元。
// 中文在 BMP 内两者相同，但 emoji 等星平面字符会让它们错位，
// 因此这里一律先 Array.from 成码点数组再切。

import type { Citation } from '../api/types';

/** applyCitations 把角标插进正文，返回新的 Markdown 文本。 */
export function applyCitations(text: string, citations?: Citation[]): string {
  if (!text || !citations?.length) return text;

  const chars = Array.from(text);
  const protectedRanges = codeRanges(chars);

  type Marker = { pos: number; num: number; url: string };
  const markers: Marker[] = [];
  const numbers = new Map<string, number>();
  const seen = new Set<string>();
  let next = 1;

  for (const c of citations) {
    const url = (c.url ?? '').trim();
    if (!url) continue;
    if (!Number.isFinite(c.start) || !Number.isFinite(c.end)) continue;
    if (c.start < 0 || c.end > chars.length || c.end <= c.start) continue;

    const key = `${url}\u0000${c.start}\u0000${c.end}`;
    if (seen.has(key)) continue;
    seen.add(key);

    if (isProtected(protectedRanges, c.end)) continue;

    let num = numbers.get(url);
    if (num === undefined) {
      num = next;
      next += 1;
      numbers.set(url, num);
    }
    markers.push({ pos: c.end, num, url });
  }

  if (!markers.length) return text;

  // 模型返回的 annotations 顺序不保证与正文一致，排序后再单次游标扫描。
  markers.sort((a, b) => a.pos - b.pos);

  let out = '';
  let cursor = 0;
  for (const m of markers) {
    out += chars.slice(cursor, m.pos).join('');
    cursor = m.pos;
    out += `[${m.num}](${m.url})`;
  }
  out += chars.slice(cursor).join('');
  return out;
}

/**
 * codeRanges 返回「属于代码」的码点区间，用于跳过代码里的角标。
 *
 * 只覆盖围栏代码块与行内代码：目标是「不要把链接塞进代码里」，
 * 误判成代码最多让一个角标不显示，比在代码里露出 [1](url) 好得多。
 */
function codeRanges(chars: string[]): Array<[number, number]> {
  const out: Array<[number, number]> = [];
  let inFence = false;
  let fenceStart = 0;
  let lineStart = 0;

  for (let i = 0; i <= chars.length; i += 1) {
    if (i < chars.length && chars[i] !== '\n') continue;

    const line = chars.slice(lineStart, i).join('');
    const trimmed = line.replace(/^[ \t]+/, '');
    if (trimmed.startsWith('```') || trimmed.startsWith('~~~')) {
      if (inFence) {
        out.push([fenceStart, i]);
        inFence = false;
      } else {
        inFence = true;
        fenceStart = lineStart;
      }
    } else if (!inFence) {
      out.push(...inlineCodeRanges(chars, lineStart, i));
    }
    lineStart = i + 1;
  }

  // 未闭合的围栏按「到文末都是代码」处理：流式渲染时经常停在这里。
  if (inFence) out.push([fenceStart, chars.length]);
  return out;
}

/** inlineCodeRanges 找一行里的 `...` 区间（连续反引号按整体处理）。 */
function inlineCodeRanges(chars: string[], from: number, to: number): Array<[number, number]> {
  const out: Array<[number, number]> = [];
  let open = -1;
  for (let i = from; i < to; i += 1) {
    if (chars[i] !== '`') continue;
    let j = i;
    while (j < to && chars[j] === '`') j += 1;
    if (open < 0) {
      open = i;
    } else {
      out.push([open, j]);
      open = -1;
    }
    i = j - 1;
  }
  if (open >= 0) out.push([open, to]);
  return out;
}

/** isProtected 判断位置是否落在任一代码区间内。 */
function isProtected(ranges: Array<[number, number]>, pos: number): boolean {
  return ranges.some(([start, end]) => pos >= start && pos < end);
}

/**
 * applyKnowledgeCitations 把正文里的 `[cite:片段ID]` 按首次出现顺序编号成上标数字（`¹`）。
 *
 * 知识库引用由后端 loop 引导模型写在正文里（与联网 annotations 是两条链路：
 * 后者带 url、前者只带片段 ID）。手机端没有「打开片段全文」的入口，这里只做
 * 编号展示（正文色上标脚注，与桌面 superscriptNumber 同款字形），至少不把
 * `[cite:...]` 内部标记裸露给用户；桌面端才是可点开全文的版本。同一片段复用同一编号。
 */
export function applyKnowledgeCitations(text: string): string {
  if (!text || !text.includes('[cite:')) return text;
  const numbers = new Map<string, number>();
  let next = 1;
  return text.replace(/\[cite:([A-Za-z0-9_-]+)\]/g, (_m, id: string) => {
    let num = numbers.get(id);
    if (num === undefined) {
      num = next;
      next += 1;
      numbers.set(id, num);
    }
    return toSuperscript(num);
  });
}

const SUPERSCRIPT_DIGITS: Record<string, string> = {
  '0': '⁰',
  '1': '¹',
  '2': '²',
  '3': '³',
  '4': '⁴',
  '5': '⁵',
  '6': '⁶',
  '7': '⁷',
  '8': '⁸',
  '9': '⁹',
};

/** toSuperscript 把正整数逐位转成 Unicode 上标字形（12 → ¹²），与桌面 superscriptNumber 一致。 */
function toSuperscript(n: number): string {
  return String(n)
    .split('')
    .map((d) => SUPERSCRIPT_DIGITS[d] ?? d)
    .join('');
}
