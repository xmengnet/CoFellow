/**
 * applyKnowledgeCitations 把正文里的 `[cite:片段ID]` 按首次出现顺序编号成上标数字（`¹`）。
 *
 * 知识库引用由后端 loop 引导模型写在正文里（与联网 annotations 是两条链路：后者
 * 带 url、前者只带片段 ID）。Web 端没有「打开片段全文」的入口，这里只做编号展示
 * （正文色上标脚注，与桌面 superscriptNumber 同款字形），至少不把 `[cite:...]`
 * 内部标记裸露给用户。同一片段多次出现复用同一编号。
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
