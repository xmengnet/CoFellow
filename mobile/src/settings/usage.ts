// 使用统计的展示逻辑（纯函数，便于 vitest 覆盖）。

import type { UsageModel, UsageSummary, UsageTool } from '../api/types';
import { formatTokenCount } from '../chat/context-usage';

export interface UsageMetric {
  key: string;
  label: string;
  value: string;
}

/** usagePercent 把 0..1 的比例折成百分比；没有实测数据时明确显示「暂无数据」。 */
export function usagePercent(rate: number, known: boolean): string {
  if (!known) return '暂无数据';
  if (!Number.isFinite(rate) || rate <= 0) return '0%';
  const pct = Math.min(1, rate) * 100;
  return `${pct.toFixed(pct >= 10 ? 0 : 1)}%`;
}

/** formatDurationMs 把毫秒折成 12s / 1m 5s / 1h 2m（只用于展示）。 */
export function formatDurationMs(ms: number): string {
  if (!Number.isFinite(ms) || ms <= 0) return '0s';
  if (ms < 1000) return '<1s';
  const total = Math.round(ms / 1000);
  if (total < 60) return `${total}s`;
  const minutes = Math.floor(total / 60);
  const seconds = total % 60;
  if (minutes < 60) return seconds ? `${minutes}m ${seconds}s` : `${minutes}m`;
  const hours = Math.floor(minutes / 60);
  return `${hours}h ${minutes % 60}m`;
}

/** summaryMetrics 生成摘要网格的固定顺序指标。 */
export function summaryMetrics(summary: UsageSummary): UsageMetric[] {
  return [
    { key: 'total', label: '总 Token', value: formatTokenCount(summary.totalTokens) },
    { key: 'cache', label: '缓存命中率', value: usagePercent(summary.cacheHitRate, summary.cacheHitRateKnown) },
    { key: 'input', label: '输入 Token', value: formatTokenCount(summary.inputTokens) },
    { key: 'output', label: '输出 Token', value: formatTokenCount(summary.outputTokens) },
    { key: 'sessions', label: '会话', value: String(summary.totalSessions) },
    { key: 'turns', label: '轮次', value: String(summary.totalTurns) },
    { key: 'tools', label: '工具调用', value: String(summary.toolCallCount) },
    { key: 'activeDays', label: '活跃天数', value: String(summary.activeDays) },
  ];
}

/** topModels 按 token 降序取前 limit 个模型。 */
export function topModels(models: UsageModel[] | null | undefined, limit = 8): UsageModel[] {
  return [...(models ?? [])]
    .filter((model) => model && model.tokens > 0)
    .sort((a, b) => b.tokens - a.tokens)
    .slice(0, limit);
}

/** modelShare 返回单模型占区间总 token 的比例（0..1）。 */
export function modelShare(model: UsageModel, totalTokens: number): number {
  if (!Number.isFinite(totalTokens) || totalTokens <= 0) return 0;
  return Math.max(0, Math.min(1, model.tokens / totalTokens));
}

/** topTools 按调用次数降序取前 limit 个工具。 */
export function topTools(tools: UsageTool[] | null | undefined, limit = 8): UsageTool[] {
  return [...(tools ?? [])]
    .filter((tool) => tool && tool.calls > 0)
    .sort((a, b) => b.calls - a.calls)
    .slice(0, limit);
}

/** toolErrorRate 返回工具失败率（0..1）。 */
export function toolErrorRate(tool: UsageTool): number {
  if (!tool || tool.calls <= 0) return 0;
  return Math.max(0, Math.min(1, tool.errors / tool.calls));
}
