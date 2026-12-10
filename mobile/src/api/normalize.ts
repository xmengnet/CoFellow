// 服务端契约的宽容归一化。
//
// /api/usage 的历史响应没有 json tag（字段是 PascalCase）；本版 Go 侧补了
// camelCase tag。手机与桌面是分开升级的：手机先装新包时可能连的是旧桌面，
// 因此这里同时接受两种写法，避免「用量页显示为空」这种假故障。

import type {
  KnowledgeBase,
  KnowledgeBaseDetail,
  KnowledgeBaseEntry,
  KnowledgeHit,
  KnowledgeImportResult,
  KnowledgeItem,
  KnowledgeStats,
  MemoryEntry,
  MemoryItem,
  MemorySettings,
  PluginCommandItem,
  PluginItem,
  UsageModel,
  UsageSnapshot,
  UsageTool,
  WorkspaceFileEntry,
  FsDirEntry,
  FsDirsResponse,
} from './types';

function asRecord(value: unknown): Record<string, unknown> {
  return value && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {};
}

function asArray(value: unknown): unknown[] {
  return Array.isArray(value) ? value : [];
}

function num(value: unknown): number {
  return typeof value === 'number' && Number.isFinite(value) ? value : 0;
}

function bool(value: unknown): boolean {
  return value === true;
}

function str(value: unknown): string {
  return typeof value === 'string' ? value : '';
}

/** pick 先读 camelCase，再回落 Go 默认导出的字段名。 */
function pick(obj: Record<string, unknown>, camel: string, pascal: string): unknown {
  return obj[camel] !== undefined ? obj[camel] : obj[pascal];
}

function normalizeModel(value: unknown): UsageModel | null {
  const model = asRecord(value);
  const modelId = str(pick(model, 'modelId', 'ModelID'));
  if (!modelId) return null;
  return {
    modelId,
    tokens: num(pick(model, 'tokens', 'Tokens')),
    input: num(pick(model, 'input', 'Input')),
    output: num(pick(model, 'output', 'Output')),
    requests: num(pick(model, 'requests', 'Requests')),
  };
}

function normalizeTool(value: unknown): UsageTool | null {
  const tool = asRecord(value);
  const name = str(pick(tool, 'name', 'Name'));
  if (!name) return null;
  return {
    name,
    calls: num(pick(tool, 'calls', 'Calls')),
    errors: num(pick(tool, 'errors', 'Errors')),
    totalTimeMs: num(pick(tool, 'totalTimeMs', 'TotalTimeMs')),
  };
}

/** normalizeUsageSnapshot 把新旧两种 /api/usage 响应折成同一份类型。 */
export function normalizeUsageSnapshot(raw: unknown): UsageSnapshot {
  const root = asRecord(raw);
  const summary = asRecord(pick(root, 'summary', 'Summary'));

  return {
    range: str(pick(root, 'range', 'Range')),
    timeZone: str(pick(root, 'timeZone', 'TimeZone')) || undefined,
    generatedAt: str(pick(root, 'generatedAt', 'GeneratedAt')) || undefined,
    summary: {
      totalTokens: num(pick(summary, 'totalTokens', 'TotalTokens')),
      inputTokens: num(pick(summary, 'inputTokens', 'InputTokens')),
      outputTokens: num(pick(summary, 'outputTokens', 'OutputTokens')),
      cacheHitRate: num(pick(summary, 'cacheHitRate', 'CacheHitRate')),
      totalSessions: num(pick(summary, 'totalSessions', 'TotalSessions')),
      totalTurns: num(pick(summary, 'totalTurns', 'TotalTurns')),
      toolCallCount: num(pick(summary, 'toolCallCount', 'ToolCallCount')),
      toolErrorRate: num(pick(summary, 'toolErrorRate', 'ToolErrorRate')),
      activeDays: num(pick(summary, 'activeDays', 'ActiveDays')),
      cacheReadTokens: num(pick(summary, 'cacheReadTokens', 'CacheReadTokens')),
      cacheWriteTokens: num(pick(summary, 'cacheWriteTokens', 'CacheWriteTokens')),
      cacheMeasuredTurns: num(pick(summary, 'cacheMeasuredTurns', 'CacheMeasuredTurns')),
      cacheExcludedTurns: num(pick(summary, 'cacheExcludedTurns', 'CacheExcludedTurns')),
      cacheHitRateKnown: bool(pick(summary, 'cacheHitRateKnown', 'CacheHitRateKnown')),
      currentStreakDays: num(pick(summary, 'currentStreakDays', 'CurrentStreakDays')),
      longestStreakDays: num(pick(summary, 'longestStreakDays', 'LongestStreakDays')),
      peakDayTokens: num(pick(summary, 'peakDayTokens', 'PeakDayTokens')),
      longestSessionMs: num(pick(summary, 'longestSessionMs', 'LongestSessionMs')),
      avgTurnDurationMs: num(pick(summary, 'avgTurnDurationMs', 'AvgTurnDurationMs')),
      favoriteModel: normalizeModel(pick(summary, 'favoriteModel', 'FavoriteModel')),
    },
    models: asArray(pick(root, 'models', 'Models'))
      .map(normalizeModel)
      .filter((model): model is UsageModel => model !== null),
    tools: asArray(pick(root, 'tools', 'Tools'))
      .map(normalizeTool)
      .filter((tool): tool is UsageTool => tool !== null),
    hasEstimated: bool(pick(root, 'hasEstimated', 'HasEstimated')),
    hasData: bool(pick(root, 'hasData', 'HasData')),
  };
}

function normalizeMemoryItem(value: unknown): MemoryItem | null {
  const item = asRecord(value);
  const filename = str(pick(item, 'filename', 'Filename'));
  const name = str(pick(item, 'name', 'Name'));
  if (!filename && !name) return null;
  return {
    filename: filename || `${name}.md`,
    name,
    title: str(pick(item, 'title', 'Title')),
    description: str(pick(item, 'description', 'Description')),
    type: str(pick(item, 'type', 'Type')),
    updatedAt: str(pick(item, 'updatedAt', 'UpdatedAt')) || undefined,
    path: str(pick(item, 'path', 'Path')) || undefined,
  };
}

/** normalizeMemoryItems 接受信封 {memories} 或裸数组。 */
export function normalizeMemoryItems(raw: unknown): MemoryItem[] {
  const list = Array.isArray(raw)
    ? raw
    : asArray(pick(asRecord(raw), 'memories', 'Memories'));
  return list
    .map(normalizeMemoryItem)
    .filter((item): item is MemoryItem => item !== null);
}

export function normalizeMemoryEntry(raw: unknown): MemoryEntry {
  const item = normalizeMemoryItem(raw) ?? {
    filename: '',
    name: '',
    title: '',
    description: '',
    type: '',
  };
  return { ...item, content: str(pick(asRecord(raw), 'content', 'Content')) };
}

export function normalizeMemorySettings(raw: unknown): MemorySettings {
  const root = asRecord(raw);
  return {
    enabled: bool(pick(root, 'enabled', 'Enabled')),
    semanticRecall: bool(pick(root, 'semanticRecall', 'SemanticRecall')),
  };
}

function normalizePlugin(value: unknown): PluginItem | null {
  const item = asRecord(value);
  const id = str(pick(item, 'id', 'ID'));
  if (!id) return null;
  return {
    id,
    name: str(pick(item, 'name', 'Name')) || id,
    marketplace: str(pick(item, 'marketplace', 'Marketplace')),
    version: str(pick(item, 'version', 'Version')),
    installPath: str(pick(item, 'installPath', 'InstallPath')) || undefined,
    enabled: bool(pick(item, 'enabled', 'Enabled')),
    enabledSource: str(pick(item, 'enabledSource', 'EnabledSource')) || undefined,
    builtin: bool(pick(item, 'builtin', 'Builtin')),
  };
}

/** normalizePlugins 接受信封 {plugins} 或裸数组。 */
export function normalizePlugins(raw: unknown): PluginItem[] {
  const list = Array.isArray(raw)
    ? raw
    : asArray(pick(asRecord(raw), 'plugins', 'Plugins'));
  return list
    .map(normalizePlugin)
    .filter((item): item is PluginItem => item !== null);
}

/** normalizeWorkspaceFiles 接受信封 {files} 或裸数组。 */
export function normalizeWorkspaceFiles(raw: unknown): WorkspaceFileEntry[] {
  const list = Array.isArray(raw)
    ? raw
    : asArray(pick(asRecord(raw), 'files', 'Files'));
  const out: WorkspaceFileEntry[] = [];
  for (const value of list) {
    const item = asRecord(value);
    const path = str(pick(item, 'path', 'Path'));
    if (!path) continue;
    out.push({ path, isDir: bool(pick(item, 'isDir', 'IsDir')) });
  }
  return out;
}

/**
 * normalizeFsDirs 解析 GET /api/fs/dirs。
 *
 * 目录列表本身是强类型响应，但旧桌面可能还没有这条接口：缺字段时一律
 * 折成空列表而不是抛错，让「浏览」按钮在旧桌面下退化为「只能手填」。
 */
export function normalizeFsDirs(raw: unknown): FsDirsResponse {
  const obj = asRecord(raw);
  const list = asArray(pick(obj, 'entries', 'Entries'));
  const entries: FsDirEntry[] = [];
  for (const value of list) {
    const item = asRecord(value);
    const name = str(item.name);
    const path = str(item.path);
    if (!name || !path) continue;
    entries.push({ name, path });
  }
  return {
    path: str(pick(obj, 'path', 'Path')),
    parent: str(pick(obj, 'parent', 'Parent')),
    home: str(pick(obj, 'home', 'Home')),
    entries,
    truncated: bool(pick(obj, 'truncated', 'Truncated')),
  };
}

/** normalizeCommands 接受信封 {commands} 或裸数组。 */
export function normalizeCommands(raw: unknown): PluginCommandItem[] {
  const list = Array.isArray(raw)
    ? raw
    : asArray(pick(asRecord(raw), 'commands', 'Commands'));
  const out: PluginCommandItem[] = [];
  for (const value of list) {
    const item = asRecord(value);
    const fullName = str(pick(item, 'fullName', 'FullName')) || str(pick(item, 'name', 'Name'));
    if (!fullName) continue;
    out.push({
      name: str(pick(item, 'name', 'Name')) || fullName,
      fullName,
      description: str(pick(item, 'description', 'Description')),
      argumentHint: str(pick(item, 'argumentHint', 'ArgumentHint')) || undefined,
      pluginId: str(pick(item, 'pluginId', 'PluginID')) || undefined,
    });
  }
  return out;
}

// ── 知识库 ────────────────────────────────────────────────────────────────

/** normalizeKnowledgeBase 读一个库（snake_case 与 PascalCase 都接受）。 */
function normalizeKnowledgeBase(value: unknown): KnowledgeBase | null {
  const b = asRecord(value);
  const id = str(pick(b, 'id', 'ID'));
  if (!id) return null;
  return {
    id,
    name: str(pick(b, 'name', 'Name')),
    description: str(pick(b, 'description', 'Description')),
    chunk_size: num(pick(b, 'chunk_size', 'ChunkSize')),
    chunk_overlap: num(pick(b, 'chunk_overlap', 'ChunkOverlap')),
    chunk_strategy: str(pick(b, 'chunk_strategy', 'ChunkStrategy')),
    chunk_separator: str(pick(b, 'chunk_separator', 'ChunkSeparator')),
    embedding_model: str(pick(b, 'embedding_model', 'EmbeddingModel')),
    embedding_dims: num(pick(b, 'embedding_dims', 'EmbeddingDims')),
    rerank_model: str(pick(b, 'rerank_model', 'RerankModel')),
    top_k: num(pick(b, 'top_k', 'TopK')),
    threshold: num(pick(b, 'threshold', 'Threshold')),
    created_at: str(pick(b, 'created_at', 'CreatedAt')),
    updated_at: str(pick(b, 'updated_at', 'UpdatedAt')),
  };
}

/** normalizeKnowledgeStats 读条目统计；缺字段时按 0 处理。 */
function normalizeKnowledgeStats(value: unknown): KnowledgeStats {
  const s = asRecord(value);
  return {
    total: num(pick(s, 'total', 'Total')),
    ready: num(pick(s, 'ready', 'Ready')),
    indexing: num(pick(s, 'indexing', 'Indexing')),
    failed: num(pick(s, 'failed', 'Failed')),
  };
}

/** normalizeKnowledgeBases 接受信封 {bases} 或裸数组。 */
export function normalizeKnowledgeBases(raw: unknown): KnowledgeBaseEntry[] {
  const list = Array.isArray(raw)
    ? raw
    : asArray(pick(asRecord(raw), 'bases', 'Bases'));
  const out: KnowledgeBaseEntry[] = [];
  for (const value of list) {
    const record = asRecord(value);
    const base = normalizeKnowledgeBase(record);
    if (!base) continue;
    out.push({ ...base, stats: normalizeKnowledgeStats(pick(record, 'stats', 'Stats')) });
  }
  return out;
}

/** normalizeKnowledgeBaseDetail 读 {base, embedding}。 */
export function normalizeKnowledgeBaseDetail(raw: unknown): KnowledgeBaseDetail | null {
  const root = asRecord(raw);
  const base = normalizeKnowledgeBase(pick(root, 'base', 'Base') ?? root);
  if (!base) return null;
  const e = asRecord(pick(root, 'embedding', 'Embedding'));
  return {
    base,
    embedding: {
      model: str(pick(e, 'model', 'Model')) || undefined,
      dims: num(pick(e, 'dims', 'Dims')),
      indexed: num(pick(e, 'indexed', 'Indexed')),
      total: num(pick(e, 'total', 'Total')),
    },
  };
}

function normalizeKnowledgeItem(value: unknown): KnowledgeItem | null {
  const i = asRecord(value);
  const id = str(pick(i, 'id', 'ID'));
  if (!id) return null;
  return {
    id,
    kb_id: str(pick(i, 'kb_id', 'KBID')),
    title: str(pick(i, 'title', 'Title')),
    item_type: str(pick(i, 'item_type', 'ItemType')),
    source_path: str(pick(i, 'source_path', 'SourcePath')),
    relative_path: str(pick(i, 'relative_path', 'RelativePath')),
    content: str(pick(i, 'content', 'Content')) || undefined,
    size_bytes: num(pick(i, 'size_bytes', 'SizeBytes')),
    progress: num(pick(i, 'progress', 'Progress')),
    status: str(pick(i, 'status', 'Status')),
    error: str(pick(i, 'error', 'Error')) || undefined,
    embedding_error: str(pick(i, 'embedding_error', 'EmbeddingError')) || undefined,
    created_at: str(pick(i, 'created_at', 'CreatedAt')) || undefined,
    updated_at: str(pick(i, 'updated_at', 'UpdatedAt')) || undefined,
  };
}

/** normalizeKnowledgeItems 接受信封 {items} 或裸数组。 */
export function normalizeKnowledgeItems(raw: unknown): KnowledgeItem[] {
  const list = Array.isArray(raw)
    ? raw
    : asArray(pick(asRecord(raw), 'items', 'Items'));
  const out: KnowledgeItem[] = [];
  for (const value of list) {
    const item = normalizeKnowledgeItem(value);
    if (item) out.push(item);
  }
  return out;
}

/** normalizeKnowledgeHits 接受信封 {hits} 或裸数组。 */
export function normalizeKnowledgeHits(raw: unknown): KnowledgeHit[] {
  const list = Array.isArray(raw)
    ? raw
    : asArray(pick(asRecord(raw), 'hits', 'Hits'));
  const out: KnowledgeHit[] = [];
  for (const value of list) {
    const h = asRecord(value);
    const chunkId = str(pick(h, 'chunk_id', 'ChunkID'));
    if (!chunkId) continue;
    out.push({
      chunk_id: chunkId,
      item_id: str(pick(h, 'item_id', 'ItemID')),
      kb_id: str(pick(h, 'kb_id', 'KBID')),
      title: str(pick(h, 'title', 'Title')),
      index: num(pick(h, 'index', 'Index')),
      char_start: num(pick(h, 'char_start', 'CharStart')),
      char_end: num(pick(h, 'char_end', 'CharEnd')),
      text: str(pick(h, 'text', 'Text')),
      score: num(pick(h, 'score', 'Score')),
      source: str(pick(h, 'source', 'Source')) || undefined,
      reranked: bool(pick(h, 'reranked', 'Reranked')),
    });
  }
  return out;
}

/** normalizeKnowledgeImport 读导入回执（文件导入与文本导入共用）。 */
export function normalizeKnowledgeImport(raw: unknown): KnowledgeImportResult {
  const root = asRecord(raw);
  return {
    added: num(pick(root, 'added', 'Added')),
    failed: asArray(pick(root, 'failed', 'Failed')).map((v) => String(v)),
    count: num(pick(root, 'count', 'Count')),
    items: normalizeKnowledgeItems(pick(root, 'items', 'Items')),
  };
}
