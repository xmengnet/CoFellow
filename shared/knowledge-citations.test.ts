import { describe, expect, it } from 'vitest';

import { collectKnowledgeCitations, referencedKnowledgeCitations } from './knowledge-citations';

describe('collectKnowledgeCitations', () => {
  it('按工具输出顺序编号并抓标题', () => {
    const refs = collectKnowledgeCitations([
      {
        toolName: 'kb_search',
        output: '1. [cite:kc_a] 《手册》 片段#0 字节 0-10\n正文\n2. [cite:kc_b] 《FAQ》 片段#3',
      },
    ]);
    expect(refs.get('kc_a')).toEqual({ id: 'kc_a', num: 1, title: '手册' });
    expect(refs.get('kc_b')).toEqual({ id: 'kc_b', num: 2, title: 'FAQ' });
  });

  it('忽略非 kb_search 工具', () => {
    const refs = collectKnowledgeCitations([{ toolName: 'bash', output: '[cite:kc_a] 《x》' }]);
    expect(refs.size).toBe(0);
  });
});

describe('referencedKnowledgeCitations', () => {
  it('只返回正文引用到、有工具结果支撑的条目，按编号排序', () => {
    const refs = collectKnowledgeCitations([
      { toolName: 'kb_search', output: '1. [cite:kc_a] 《手册》\n2. [cite:kc_b] 《FAQ》\n3. [cite:kc_c] 《未用》' },
    ]);
    const got = referencedKnowledgeCitations(['甲。[cite:kc_b]乙。[cite:kc_a]', '再来。[cite:kc_a]'], refs);
    expect(got.map((c) => c.id)).toEqual(['kc_a', 'kc_b']);
  });

  it('无 refs 时返回空', () => {
    expect(referencedKnowledgeCitations(['[cite:kc_a]'], new Map())).toEqual([]);
  });
});
