// 上下文水位的计算已提到 shared/context-usage.ts：Web 端要做同一个面板，
// 两端共用一份口径（运行中优先 liveUsage，否则最近一轮 ContextTokens，
// 再退回 lastBreakdown.total；窗口未知时不推导百分比）。
//
// 这里只做再导出，保留 file 路径以免调用方改动；Session 与 shared 的
// ContextUsageSource 结构兼容，无需转换。

export {
  breakdownRows,
  contextBreakdown,
  formatTokenCount,
  sessionContextUsage,
} from '@shared/context-usage';
export type { BreakdownRow, ContextUsage } from '@shared/context-usage';
