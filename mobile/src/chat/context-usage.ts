// 聊天输入框右侧的「上下文」数据。
//
// 口径与桌面一致：used 取最近一轮的 ContextTokens（最后一步真正发送的输入
// token），没有时退回最近一次请求的输入分类 Total；窗口取模型目录里的
// contextWindow。窗口未知时不做百分比推导，避免伪造占用。

import type { ContextBreakdown, Session } from '../api/types';

export interface ContextUsage {
  used: number;
  window: number;
  pct: number;
}

/** sessionContextUsage 计算当前会话的上下文水位。 */
export function sessionContextUsage(session?: Session | null, window = 0): ContextUsage {
  let used = 0;
  const turns = session?.turnUsages ?? [];
  for (let i = turns.length - 1; i >= 0; i--) {
    const value = turns[i]?.contextTokens ?? 0;
    if (value > 0) {
      used = value;
      break;
    }
  }
  if (used <= 0) used = session?.lastBreakdown?.total ?? 0;
  const cap = window > 0 ? window : 0;
  const pct = cap > 0 ? Math.min(100, (used / cap) * 100) : 0;
  return { used, window: cap, pct };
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
    { key: 'messages', label: '消息', value: b.messages ?? 0 },
    { key: 'other', label: '其他', value: b.other ?? 0 },
  ].filter((row) => row.value > 0);
}
