// 聊天输入框右侧的「上下文」数据。
//
// 口径与桌面一致：运行中优先用 model.step / context.compacted 事件带来的
// 实时水位（LiveContextUsage），没有时退回最近一轮的 ContextTokens（最后一步
// 真正发送的输入 token），再退回最近一次请求的输入分类 Total；窗口取模型
// 目录里的 contextWindow。窗口未知时不做百分比推导，避免伪造占用。

import type { ContextBreakdown } from './contract';
import type { LiveContextUsage } from './stream';

/**
 * ContextUsageSource 是水位计算需要的最小会话投影。
 *
 * 只声明这里真正读到的字段：手机端的 Session 与 Web 的快照 session 都能
 * 结构性地满足它，不必为两端各写一份参数表。
 */
export interface ContextUsageSource {
  /** 逐轮用量明细（时间 / 逐步模型归属 / 工具结算）。 */
  turnUsages?: Array<{ contextTokens?: number }> | null;
  /** 最近一次真实请求的输入分类（随会话落盘）。 */
  lastBreakdown?: ContextBreakdown | null;
}

export interface ContextUsage {
  used: number;
  window: number;
  pct: number;
}

/** sessionContextUsage 计算当前会话的上下文水位。 */
export function sessionContextUsage(
  session?: ContextUsageSource | null,
  window = 0,
  live?: LiveContextUsage | null,
): ContextUsage {
  let used = 0;
  if (live && live.contextTokens > 0) {
    // 运行中：该步真实发送的输入就是当前上下文占用。
    used = live.contextTokens;
  } else {
    const turns = session?.turnUsages ?? [];
    for (let i = turns.length - 1; i >= 0; i--) {
      const value = turns[i]?.contextTokens ?? 0;
      if (value > 0) {
        used = value;
        break;
      }
    }
    if (used <= 0) used = session?.lastBreakdown?.total ?? 0;
  }
  const cap = window > 0 ? window : 0;
  const pct = cap > 0 ? Math.min(100, (used / cap) * 100) : 0;
  return { used, window: cap, pct };
}

/**
 * contextBreakdown 返回当前应展示的输入分类。
 *
 * 运行中优先事件里的拆解；压缩后 live.breakdown 为 null 表示「已作废」，
 * 此时不能回落快照的 lastBreakdown（那是压缩前的旧投影），直接不展示，
 * 等下一步 model.step 重估。undefined 表示旧版桌面没下发拆解，回落快照。
 */
export function contextBreakdown(
  session?: ContextUsageSource | null,
  live?: LiveContextUsage | null,
): ContextBreakdown | null {
  if (live && live.contextTokens > 0) {
    if (live.breakdown === undefined) return session?.lastBreakdown ?? null;
    return live.breakdown;
  }
  return session?.lastBreakdown ?? null;
}

/** formatTokenCount 把 token 数折成 12.3k / 1.2M（只用于展示）。 */
export function formatTokenCount(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return '0';
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(n >= 10_000_000 ? 0 : 1)}M`;
  if (n >= 10_000) return `${(n / 1000).toFixed(0)}k`;
  if (n >= 1000) return `${(n / 1000).toFixed(1)}k`;
  return String(Math.round(n));
}

export interface BreakdownRow {
  key: string;
  label: string;
  value: number;
}

/** breakdownRows 把输入分类折成展示行（只保留非零项，顺序与桌面一致）。 */
export function breakdownRows(b?: ContextBreakdown | null): BreakdownRow[] {
  if (!b) return [];
  return [
    { key: 'systemPrompt', label: '系统提示词', value: b.systemPrompt ?? 0 },
    { key: 'systemTools', label: '系统工具', value: b.systemTools ?? 0 },
    { key: 'mcpTools', label: 'MCP 工具', value: b.mcpTools ?? 0 },
    { key: 'skills', label: '技能', value: b.skills ?? 0 },
    // 「上下文注入」= 原版 meta_user_context（旧版把它并进残差「其他」）。
    { key: 'metaUserContext', label: '上下文注入', value: b.metaUserContext ?? 0 },
    { key: 'messages', label: '消息', value: b.messages ?? 0 },
    // 只有旧会话快照里还有残差；新数据由桌面等比收敛到各来源。
    { key: 'other', label: '其他', value: b.other ?? 0 },
  ].filter((row) => row.value > 0);
}
