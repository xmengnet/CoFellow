import { describe, expect, it } from 'vitest';

import {
  normalizeFsDirs,
  normalizeKnowledgeBaseDetail,
  normalizeKnowledgeBases,
  normalizeKnowledgeHits,
  normalizeKnowledgeImport,
  normalizeKnowledgeItems,
  normalizeMemoryEntry,
  normalizeMemoryItems,
  normalizeMemorySettings,
  normalizePlugins,
  normalizeUsageSnapshot,
} from './normalize';

const camel = {
  range: '7d',
  timeZone: 'Local',
  summary: {
    totalTokens: 1200,
    inputTokens: 1000,
    outputTokens: 200,
    cacheHitRate: 0.5,
    totalSessions: 2,
    totalTurns: 3,
    toolCallCount: 4,
    toolErrorRate: 0,
    activeDays: 1,
    cacheReadTokens: 400,
    cacheWriteTokens: 100,
    cacheMeasuredTurns: 2,
    cacheExcludedTurns: 1,
    cacheHitRateKnown: true,
    currentStreakDays: 1,
    longestStreakDays: 2,
    peakDayTokens: 900,
    longestSessionMs: 5000,
    avgTurnDurationMs: 1000,
    favoriteModel: { modelId: 'a', tokens: 800, input: 700, output: 100, requests: 2 },
  },
  models: [{ modelId: 'a', tokens: 800, input: 700, output: 100, requests: 2 }],
  tools: [{ name: 'bash', calls: 3, errors: 1, totalTimeMs: 600 }],
  hasEstimated: true,
  hasData: true,
};

const pascal = {
  Range: '7d',
  TimeZone: 'Local',
  Summary: {
    TotalTokens: 1200,
    InputTokens: 1000,
    OutputTokens: 200,
    CacheHitRate: 0.5,
    TotalSessions: 2,
    TotalTurns: 3,
    ToolCallCount: 4,
    ToolErrorRate: 0,
    ActiveDays: 1,
    CacheReadTokens: 400,
    CacheWriteTokens: 100,
    CacheMeasuredTurns: 2,
    CacheExcludedTurns: 1,
    CacheHitRateKnown: true,
    CurrentStreakDays: 1,
    LongestStreakDays: 2,
    PeakDayTokens: 900,
    LongestSessionMs: 5000,
    AvgTurnDurationMs: 1000,
    FavoriteModel: { ModelID: 'a', Tokens: 800, Input: 700, Output: 100, Requests: 2 },
  },
  Models: [{ ModelID: 'a', Tokens: 800, Input: 700, Output: 100, Requests: 2 }],
  Tools: [{ Name: 'bash', Calls: 3, Errors: 1, TotalTimeMs: 600 }],
  HasEstimated: true,
  HasData: true,
};

describe('normalizeUsageSnapshot', () => {
  it('新旧两种字段名得到同一份结果', () => {
    const fromCamel = normalizeUsageSnapshot(camel);
    const fromPascal = normalizeUsageSnapshot(pascal);
    expect(fromPascal).toEqual(fromCamel);
    expect(fromCamel.summary.totalTokens).toBe(1200);
    expect(fromCamel.summary.cacheHitRateKnown).toBe(true);
    expect(fromCamel.summary.favoriteModel?.modelId).toBe('a');
    expect(fromCamel.models?.[0]?.modelId).toBe('a');
    expect(fromCamel.tools?.[0]?.totalTimeMs).toBe(600);
    expect(fromCamel.hasData).toBe(true);
    expect(fromCamel.hasEstimated).toBe(true);
  });

  it('缺字段/坏值回落为零值，不抛错', () => {
    expect(normalizeUsageSnapshot(null)).toEqual({
      range: '',
      timeZone: undefined,
      generatedAt: undefined,
      summary: {
        totalTokens: 0,
        inputTokens: 0,
        outputTokens: 0,
        cacheHitRate: 0,
        totalSessions: 0,
        totalTurns: 0,
        toolCallCount: 0,
        toolErrorRate: 0,
        activeDays: 0,
        cacheReadTokens: 0,
        cacheWriteTokens: 0,
        cacheMeasuredTurns: 0,
        cacheExcludedTurns: 0,
        cacheHitRateKnown: false,
        currentStreakDays: 0,
        longestStreakDays: 0,
        peakDayTokens: 0,
        longestSessionMs: 0,
        avgTurnDurationMs: 0,
        favoriteModel: null,
      },
      models: [],
      tools: [],
      hasEstimated: false,
      hasData: false,
    });
  });

  it('过滤没有 id/name 的坏条目', () => {
    const snap = normalizeUsageSnapshot({
      Models: [{ Tokens: 10 }, { ModelID: 'ok', Tokens: 20 }],
      Tools: [{ Calls: 1 }, { Name: 'read', Calls: 2 }],
    });
    expect(snap.models?.map((m) => m.modelId)).toEqual(['ok']);
    expect(snap.tools?.map((t) => t.name)).toEqual(['read']);
  });
});

describe('normalizeMemoryItems', () => {
  it('兼容新旧字段名，缺 filename 时由 name 补 .md', () => {
    const camelItems = normalizeMemoryItems({
      memories: [
        {
          filename: 'prefer-go.md',
          name: 'prefer-go',
          title: '偏好 Go',
          description: '描述',
          type: 'feedback',
          updatedAt: '2026-11-30T12:00:00Z',
          path: '/tmp/prefer-go.md',
        },
      ],
      count: 1,
    });
    const pascalItems = normalizeMemoryItems([
      {
        Filename: 'prefer-go.md',
        Name: 'prefer-go',
        Title: '偏好 Go',
        Description: '描述',
        Type: 'feedback',
        UpdatedAt: '2026-11-30T12:00:00Z',
        Path: '/tmp/prefer-go.md',
      },
    ]);
    expect(pascalItems).toEqual(camelItems);
    expect(camelItems[0].filename).toBe('prefer-go.md');
    expect(camelItems[0].title).toBe('偏好 Go');

    const derived = normalizeMemoryItems([{ Name: 'only-name' }]);
    expect(derived[0].filename).toBe('only-name.md');
  });

  it('过滤空条目', () => {
    expect(normalizeMemoryItems({ memories: [{}, null, { name: 'ok' }] })).toHaveLength(1);
    expect(normalizeMemoryItems(null)).toEqual([]);
  });
});

describe('normalizeMemoryEntry', () => {
  it('读取正文，空值不抛错', () => {
    expect(normalizeMemoryEntry({ Filename: 'a.md', Name: 'a', Content: '# hi' }).content).toBe('# hi');
    const empty = normalizeMemoryEntry(null);
    expect(empty.filename).toBe('');
    expect(empty.content).toBe('');
  });
});

describe('normalizeMemorySettings', () => {
  it('两种字段名都接受', () => {
    expect(normalizeMemorySettings({ enabled: false, semanticRecall: true })).toEqual({
      enabled: false,
      semanticRecall: true,
    });
    expect(normalizeMemorySettings({ Enabled: true, SemanticRecall: false })).toEqual({
      enabled: true,
      semanticRecall: false,
    });
    expect(normalizeMemorySettings(null)).toEqual({ enabled: false, semanticRecall: false });
  });
});

describe('normalizePlugins', () => {
  it('兼容新旧字段名并过滤空 id', () => {
    const camelPlugins = normalizePlugins({
      plugins: [
        {
          id: 'official@market',
          name: 'Official',
          marketplace: 'market',
          version: '1.0.0',
          installPath: '/plugins/official',
          enabled: true,
          enabledSource: 'user',
          builtin: true,
        },
      ],
    });
    const pascalPlugins = normalizePlugins([
      {
        ID: 'official@market',
        Name: 'Official',
        Marketplace: 'market',
        Version: '1.0.0',
        InstallPath: '/plugins/official',
        Enabled: true,
        EnabledSource: 'user',
        Builtin: true,
      },
    ]);
    expect(pascalPlugins).toEqual(camelPlugins);
    expect(camelPlugins[0]).toMatchObject({
      id: 'official@market',
      enabled: true,
      enabledSource: 'user',
      builtin: true,
    });

    expect(normalizePlugins({ plugins: [{ Name: 'no-id' }, { ID: 'ok' }] })).toHaveLength(1);
  });
});


describe('知识库归一化', () => {
  it('库列表接受 {bases} 信封并展开条目统计', () => {
    const bases = normalizeKnowledgeBases({
      bases: [
        {
          id: 'kb_1',
          name: '部署手册',
          description: '上线流程',
          chunk_size: 1024,
          top_k: 6,
          stats: { total: 12, ready: 10, indexing: 1, failed: 1 },
        },
      ],
      count: 1,
    });
    expect(bases).toHaveLength(1);
    expect(bases[0].id).toBe('kb_1');
    expect(bases[0].name).toBe('部署手册');
    expect(bases[0].chunk_size).toBe(1024);
    expect(bases[0].stats).toEqual({ total: 12, ready: 10, indexing: 1, failed: 1 });
  });

  it('缺 id 的库被丢弃，缺 stats 的按零处理', () => {
    const bases = normalizeKnowledgeBases([{ name: '无 id' }, { id: 'kb_2' }]);
    expect(bases).toHaveLength(1);
    expect(bases[0].id).toBe('kb_2');
    expect(bases[0].stats.total).toBe(0);
  });

  it('PascalCase（旧版桌面）也能读', () => {
    const bases = normalizeKnowledgeBases([
      { ID: 'kb_3', Name: '旧字段', ChunkSize: 512, Stats: { Total: 3, Ready: 3 } },
    ]);
    expect(bases[0].name).toBe('旧字段');
    expect(bases[0].chunk_size).toBe(512);
    expect(bases[0].stats.total).toBe(3);
  });

  it('详情解开 {base, embedding}', () => {
    const detail = normalizeKnowledgeBaseDetail({
      base: { id: 'kb_1', name: '库' },
      embedding: { model: 'text-embedding-3-small', dims: 1536, indexed: 8, total: 10 },
    });
    expect(detail?.base.id).toBe('kb_1');
    expect(detail?.embedding.model).toBe('text-embedding-3-small');
    expect(detail?.embedding.indexed).toBe(8);
    expect(detail?.embedding.total).toBe(10);
  });

  it('条目接受 {items} 信封并保留正文可选性', () => {
    const items = normalizeKnowledgeItems({
      items: [
        { id: 'it_1', title: '标题', size_bytes: 2048, status: 'ready', progress: 100 },
        { title: '没有 id' },
      ],
    });
    expect(items).toHaveLength(1);
    expect(items[0].size_bytes).toBe(2048);
    expect(items[0].content).toBeUndefined();
  });

  it('命中片段缺 chunk_id 时丢弃', () => {
    const hits = normalizeKnowledgeHits({
      hits: [
        { chunk_id: 'c1', item_id: 'i1', text: '片段', score: 0.75, source: 'hybrid' },
        { item_id: 'i2', text: '无分块 id' },
      ],
    });
    expect(hits).toHaveLength(1);
    expect(hits[0].chunk_id).toBe('c1');
    expect(hits[0].score).toBe(0.75);
    expect(hits[0].source).toBe('hybrid');
  });

  it('导入回执：failed 转成字符串数组，items 一并归一', () => {
    const result = normalizeKnowledgeImport({
      added: 1,
      failed: ['bad.pdf: unsupported'],
      count: 1,
      items: [{ id: 'it_9', title: 'x' }],
    });
    expect(result.added).toBe(1);
    expect(result.failed).toEqual(['bad.pdf: unsupported']);
    expect(result.items?.[0].id).toBe('it_9');
  });
});

describe('normalizeFsDirs', () => {
  it('解析目录信封，丢弃缺 name/path 的行', () => {
    const res = normalizeFsDirs({
      path: '/home/u',
      parent: '/home',
      home: '/home/u',
      entries: [
        { name: 'VSCode', path: '/home/u/VSCode' },
        { name: '', path: '/broken' },
        { name: 'noPath' },
      ],
      truncated: true,
    });
    expect(res.path).toBe('/home/u');
    expect(res.parent).toBe('/home');
    expect(res.home).toBe('/home/u');
    expect(res.entries).toEqual([{ name: 'VSCode', path: '/home/u/VSCode' }]);
    expect(res.truncated).toBe(true);
  });

  it('缺字段时折成空列表而不抛错（旧桌面没有该接口的降级路径）', () => {
    const res = normalizeFsDirs({});
    expect(res.path).toBe('');
    expect(res.parent).toBe('');
    expect(res.home).toBe('');
    expect(res.entries).toEqual([]);
    expect(res.truncated).toBe(false);
  });
});
