/**
 * 知识库引用的解析（Web / 手机端共享）。
 *
 * 与桌面 internal/chat/model/knowledge_citations.go 同一套语义：
 *   - kb_search 工具输出里每行形如 `1. [cite:kc_abc] 《标题》 片段#0 ...`；
 *   - 正文里模型引用时写 `[cite:kc_abc]`；
 *   - 按工具输出首次出现顺序编号，同一片段复用同一编号。
 *
 * 这里只做「解析 + 取用」，不涉及渲染：两端的引用角标（上标）由各自的
 * applyKnowledgeCitations 处理，来源列表用这里的 referencedKnowledgeCitations。
 */

export interface KnowledgeCitation {
  /** 片段 ID（kb_search 输出里的 chunkID）。 */
  id: string;
  /** 展示编号（1 起，按工具输出首次出现顺序）。 */
  num: number;
  /** 来源标题（工具输出里《标题》的内容，可能为空）。 */
  title: string;
}

/** 工具结果的最小形状：只需工具名与文本输出。 */
export interface KnowledgeToolResult {
  toolName?: string;
  output?: string;
}

const TOOL_CITE = /\[cite:([A-Za-z0-9_-]+)\]\s*(?:《([^》]*)》)?/g;
const CITE = /\[cite:([A-Za-z0-9_-]+)\]/g;

function isKbSearch(name?: string): boolean {
  const n = (name ?? '').trim().toLowerCase();
  return n === 'kb_search' || n === 'kbsearch';
}

/**
 * collectKnowledgeCitations 从工具结果里解析 kb_search 的引用表。
 * 返回 id → { id, num, title }；编号按工具输出首次出现顺序分配。
 */
export function collectKnowledgeCitations(
  tools: readonly KnowledgeToolResult[]
): Map<string, KnowledgeCitation> {
  const refs = new Map<string, KnowledgeCitation>();
  let next = 1;
  for (const tool of tools) {
    if (!isKbSearch(tool.toolName) || !tool.output) continue;
    for (const m of tool.output.matchAll(TOOL_CITE)) {
      const id = m[1];
      if (refs.has(id)) continue;
      refs.set(id, { id, num: next, title: (m[2] ?? '').trim() });
      next += 1;
    }
  }
  return refs;
}

/**
 * referencedKnowledgeCitations 返回正文（一个或多个正文段）里真正引用到、
 * 且有工具结果支撑的条目，按展示编号排序。用于回答下方的「引用来源」列表。
 */
export function referencedKnowledgeCitations(
  texts: readonly string[],
  refs: Map<string, KnowledgeCitation>
): KnowledgeCitation[] {
  if (refs.size === 0) return [];
  const seen = new Set<string>();
  const out: KnowledgeCitation[] = [];
  for (const text of texts) {
    if (!text || !text.includes('[cite:')) continue;
    for (const m of text.matchAll(CITE)) {
      const ref = refs.get(m[1]);
      if (ref && !seen.has(ref.id)) {
        seen.add(ref.id);
        out.push(ref);
      }
    }
  }
  out.sort((a, b) => a.num - b.num);
  return out;
}
