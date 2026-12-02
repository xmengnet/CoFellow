// 用户气泡超长内容的折叠判定。
//
// 与桌面 internal/ui/conversation.go 的 userBubbleCollapseLines 同一意图：
// 用户常把整段日志/堆栈粘进来发送，一条消息就能占满整屏，往回翻上下文时
// 很难定位。超过阈值时默认只显示前若干行，并给一个「展开全部」入口。
//
// 纯函数、不碰 React：阈值与截断规则都能用 vitest 钉住。

/** 触发折叠的视觉行数阈值（低于它的普通提问完全不受影响）。 */
export const USER_BUBBLE_COLLAPSE_LINES = 12;

/** 折叠态下显示的行数。 */
export const USER_BUBBLE_COLLAPSED_LINES = 8;

/**
 * collapseUserText 按逻辑行数折叠文本。
 *
 * 只按 `\n` 切分而不做真实排版测量：手机端正文宽度随屏幕变化，
 * 在这里估折行数必然和渲染层不一致；用逻辑行判断更稳定，
 * 且「粘了一坨日志」这种典型场景本来就是多逻辑行。
 *
 * 返回 null 表示不需要折叠（调用方原样渲染）。
 */
export function collapseUserText(
  text: string,
  collapseLines = USER_BUBBLE_COLLAPSE_LINES,
  collapsedLines = USER_BUBBLE_COLLAPSED_LINES,
): { preview: string; totalLines: number } | null {
  if (!text) return null;
  const lines = text.split('\n');
  if (lines.length <= collapseLines) return null;
  return {
    preview: lines.slice(0, collapsedLines).join('\n'),
    totalLines: lines.length,
  };
}

/**
 * userTextSizeLabel 把字符数转成「1.2 万字符」这类可读标签。
 *
 * 与桌面 humanizeRunes 同口径：用户看到总规模才能判断值不值得展开——
 * 8000 字的日志与 200 字的多段说明，处理意愿完全不同。
 */
export function userTextSizeLabel(chars: number): string {
  if (chars >= 10000) {
    const wan = chars / 10000;
    return `${wan >= 10 ? Math.round(wan) : wan.toFixed(1)} 万字符`;
  }
  return `${chars} 字符`;
}
