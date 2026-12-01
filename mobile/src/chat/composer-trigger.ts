// 输入框触发规则（与 Go internal/composer 同一套语义）。
//
// JS 字符串是 UTF-16，用户可能输入 emoji（代理对）。内部一律按码点扫描，
// 对外返回的 start/end/caret 是 TextInput 使用的 UTF-16 下标。
//
// 规则摘要：
//   - `/`、`$`（含 ¥/￥）只认首个非空白 token；
//   - `@` 允许行首/空白/汉字/中文标点前缀，汉字紧邻的域名形态不触发；
//   - `#` 只允许行首/空白后，可出现在正文任意位置；
//   - token 内遇到其他触发符即失效。

export type TriggerKind = 'slash' | 'skill' | 'mention' | 'session';

export interface ComposerToken {
  kind: TriggerKind;
  query: string;
  /** 触发符所在位置（UTF-16）。 */
  start: number;
  /** 提取 query 时的光标位置（UTF-16）。 */
  caret: number;
}

export interface ComposerSpan {
  kind: TriggerKind;
  /** 触发符位置（UTF-16）。 */
  start: number;
  /** 片段结束位置，不含（UTF-16）。 */
  end: number;
}

interface CharInfo {
  ch: string;
  start: number;
  end: number;
}

const TRIGGERS = new Set(['/', '@', '$', '#', '¥', '￥']);
const SPACE_RE = /\s/u;
const HAN_RE = /[\u3400-\u4dbf\u4e00-\u9fff\uf900-\ufaff]/u;

function charsOf(text: string): CharInfo[] {
  const out: CharInfo[] = [];
  let offset = 0;
  for (const ch of text) {
    const end = offset + ch.length;
    out.push({ ch, start: offset, end });
    offset = end;
  }
  return out;
}

function isSpace(ch: string): boolean {
  return SPACE_RE.test(ch);
}

function isHan(ch: string): boolean {
  if (HAN_RE.test(ch)) return true;
  const cp = ch.codePointAt(0) ?? 0;
  return cp >= 0x20000 && cp <= 0x2fa1f;
}

function isCJKBoundary(ch: string): boolean {
  const cp = ch.codePointAt(0) ?? 0;
  return (cp >= 0x3000 && cp <= 0x303f) || (cp >= 0xff00 && cp <= 0xffef);
}

function isTrigger(ch: string): boolean {
  return TRIGGERS.has(ch);
}

function isQueryChar(kind: TriggerKind, ch: string): boolean {
  if (isSpace(ch)) return false;
  if (kind === 'mention') {
    return ch !== '@' && ch !== '$' && ch !== '#' && ch !== '¥' && ch !== '￥';
  }
  return !isTrigger(ch);
}

function caretCharIndex(chars: CharInfo[], caret: number): number {
  let index = 0;
  while (index < chars.length && chars[index].end <= caret) index++;
  return index;
}

function firstNonSpaceIndex(chars: CharInfo[]): number {
  for (let i = 0; i < chars.length; i++) {
    if (!isSpace(chars[i].ch)) return i;
  }
  return -1;
}

function domainLike(query: string): boolean {
  const chars = Array.from(query);
  for (let i = 1; i < chars.length - 1; i++) {
    if (chars[i] === '.') return true;
  }
  return false;
}

function isMentionBoundary(chars: CharInfo[], index: number): boolean {
  if (index === 0) return true;
  const prev = chars[index - 1].ch;
  return isSpace(prev) || isHan(prev) || isCJKBoundary(prev);
}
/** tokenAt 提取光标前的活动触发 token。 */
export function tokenAt(text: string, caret: number): ComposerToken | null {
  const chars = charsOf(text);
  const safeCaret = Math.max(0, Math.min(caret, text.length));
  const caretIndex = caretCharIndex(chars, safeCaret);
  if (caretIndex === 0) return null;

  let start = caretIndex;
  while (start > 0 && !isSpace(chars[start - 1].ch)) start--;

  let triggerIndex = -1;
  for (let i = start; i < caretIndex; i++) {
    if (isTrigger(chars[i].ch)) {
      triggerIndex = i;
      break;
    }
  }
  if (triggerIndex < 0 || caretIndex <= triggerIndex) return null;

  let kind: TriggerKind;
  switch (chars[triggerIndex].ch) {
    case '/':
      kind = 'slash';
      break;
    case '@':
      kind = 'mention';
      break;
    case '$':
    case '¥':
    case '￥':
      kind = 'skill';
      break;
    case '#':
      kind = 'session';
      break;
    default:
      return null;
  }

  for (let i = triggerIndex + 1; i < caretIndex; i++) {
    if (!isQueryChar(kind, chars[i].ch)) return null;
  }
  const query = chars
    .slice(triggerIndex + 1, caretIndex)
    .map((item) => item.ch)
    .join('');

  if (kind === 'slash' || kind === 'skill') {
    if (triggerIndex !== firstNonSpaceIndex(chars)) return null;
  } else if (kind === 'mention') {
    if (!isMentionBoundary(chars, triggerIndex)) return null;
    if (triggerIndex > 0 && isHan(chars[triggerIndex - 1].ch) && domainLike(query)) {
      return null;
    }
  } else if (kind === 'session') {
    if (triggerIndex > 0 && !isSpace(chars[triggerIndex - 1].ch)) return null;
  }

  return {
    kind,
    query,
    start: chars[triggerIndex].start,
    caret: safeCaret,
  };
}

/** tailLength 返回补全时应从光标后一起替换的 UTF-16 长度。 */
export function tailLength(
  kind: TriggerKind,
  query: string,
  textAfter: string,
  candidates: string[],
): number {
  if (!query || !textAfter) return 0;
  const afterChars = charsOf(textAfter);
  let tailEnd = 0;
  while (tailEnd < afterChars.length && isQueryChar(kind, afterChars[tailEnd].ch)) {
    tailEnd++;
  }
  if (tailEnd === 0) return 0;

  const tailChars = Array.from(
    afterChars
      .slice(0, tailEnd)
      .map((item) => item.ch)
      .join('')
      .toLowerCase(),
  );
  const queryChars = Array.from(query.toLowerCase());
  let matched = 0;

  for (const raw of candidates) {
    const candidate = raw.trim().replace(/^[/@$#¥￥]+/u, '');
    if (!candidate) continue;
    const candidateChars = Array.from(candidate.toLowerCase());
    if (candidateChars.length < queryChars.length) continue;
    if (!hasPrefix(candidateChars, queryChars)) continue;
    const expected = candidateChars.slice(queryChars.length);
    if (expected.length === 0) continue;
    const comparable = Math.min(tailChars.length, expected.length);
    if (comparable > matched && hasPrefix(expected, tailChars.slice(0, comparable))) {
      matched = comparable;
    }
  }

  return afterChars
    .slice(0, matched)
    .reduce((total, item) => total + item.ch.length, 0);
}

/** textScore 给候选文本打分：前缀 < 连续子串 < 子序列；中文 query 不走子序列。 */
export function textScore(text: string, query: string): number | null {
  const textChars = Array.from(text.trim().toLowerCase());
  const queryChars = Array.from(query.trim().toLowerCase());
  if (queryChars.length === 0) return 0;
  if (textChars.length === 0) return null;

  if (hasPrefix(textChars, queryChars)) {
    return textChars.length - queryChars.length;
  }
  for (let i = 0; i + queryChars.length <= textChars.length; i++) {
    if (hasPrefix(textChars.slice(i), queryChars)) {
      return 100 + i;
    }
  }
  if (queryChars.some(isHan)) return null;

  let score = 200;
  let searchStart = 0;
  for (const q of queryChars) {
    let found = -1;
    for (let i = searchStart; i < textChars.length; i++) {
      if (textChars[i] === q) {
        found = i;
        break;
      }
    }
    if (found < 0) return null;
    score += found - searchStart;
    searchStart = found + 1;
  }
  return score + (textChars.length - queryChars.length);
}

function hasPrefix(chars: string[], prefix: string[]): boolean {
  if (prefix.length > chars.length) return false;
  for (let i = 0; i < prefix.length; i++) {
    if (chars[i] !== prefix[i]) return false;
  }
  return true;
}

/** scanTokens 扫描整段输入，返回需要上色的片段（UTF-16 区间）。 */
export function scanTokens(text: string): ComposerSpan[] {
  const chars = charsOf(text);
  const first = firstNonSpaceIndex(chars);
  const out: ComposerSpan[] = [];

  for (let i = 0; i < chars.length; i++) {
    const ch = chars[i].ch;
    if (ch !== '@' && ch !== '/' && ch !== '$' && ch !== '¥' && ch !== '￥' && ch !== '#') {
      continue;
    }

    let kind: TriggerKind;
    if (ch === '@') {
      if (!isMentionBoundary(chars, i)) continue;
      kind = 'mention';
    } else if (ch === '/') {
      if (i !== first) continue;
      kind = 'slash';
    } else if (ch === '#' ) {
      if (i > 0 && !isSpace(chars[i - 1].ch)) continue;
      kind = 'session';
    } else {
      if (i !== first) continue;
      kind = 'skill';
    }

    let end = i + 1;
    while (end < chars.length && isQueryChar(kind, chars[end].ch)) end++;
    if (end === i + 1) continue;
    if (end < chars.length && !isSpace(chars[end].ch)) continue;

    const value = chars
      .slice(i + 1, end)
      .map((item) => item.ch)
      .join('');
    if (kind === 'mention' && i > 0 && isHan(chars[i - 1].ch) && domainLike(value)) {
      i = end - 1;
      continue;
    }
    if (kind === 'session' && !isSessionRef(value)) {
      i = end - 1;
      continue;
    }

    out.push({ kind, start: chars[i].start, end: chars[end - 1].end });
    i = end - 1;
  }
  return out;
}

/** isSessionRef 只认 canonical 会话引用，避免把 Markdown 标题染成会话色。 */
export function isSessionRef(token: string): boolean {
  return token.startsWith('sess_') || token.startsWith('session_');
}

/** applyCandidate 按 tail 规则替换活动 token，返回新文本与光标。 */
export function applyCandidate(
  text: string,
  token: ComposerToken,
  replacement: string,
  candidate: string,
): { text: string; caret: number } {
  const start = Math.max(0, Math.min(token.start, text.length));
  const base = Math.max(token.caret, start + 1);
  const tail = tailLength(token.kind, token.query, text.slice(base), [candidate]);
  const end = Math.min(text.length, base + tail);
  return {
    text: text.slice(0, start) + replacement + text.slice(end),
    caret: start + replacement.length,
  };
}
