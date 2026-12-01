// 时间文案：与 web/src 的 formatRelativeTime 同口径。
//
// 单独一个文件而不是散在页面里：列表和聊天头都要用，两处口径一旦不同
// 就会出现「列表说 3 分钟前、聊天说 5 分钟前」这种自相矛盾。

export function formatRelativeTime(iso: string | undefined): string {
  if (!iso) return '';
  const t = new Date(iso);
  if (Number.isNaN(t.getTime())) return '';
  const diffMs = Date.now() - t.getTime();
  const min = Math.floor(diffMs / 60000);
  if (min < 1) return '刚刚';
  if (min < 60) return `${min} 分钟前`;
  const hours = Math.floor(min / 60);
  if (hours < 24) return `${hours} 小时前`;
  const days = Math.floor(hours / 24);
  if (days < 7) return `${days} 天前`;
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${pad(t.getMonth() + 1)}-${pad(t.getDate())}`;
}

/**
 * formatMessageTime 是气泡下方的时间戳文案，口径对齐桌面
 * internal/ui/conversation.go 的 formatMessageTimeLabel：
 * 今天只给时分，昨天加「昨天」，同年带月日，跨年带年份。
 *
 * now 可注入：测试用固定时钟，避免 23:59 跑用例时跨天。
 */
export function formatMessageTime(iso: string | undefined, now: Date = new Date()): string {
  if (!iso) return '';
  const t = new Date(iso);
  if (Number.isNaN(t.getTime())) return '';
  const pad = (n: number) => String(n).padStart(2, '0');
  const hm = `${pad(t.getHours())}:${pad(t.getMinutes())}`;
  if (sameDay(t, now)) return hm;
  const yesterday = new Date(now);
  yesterday.setDate(yesterday.getDate() - 1);
  if (sameDay(t, yesterday)) return `昨天 ${hm}`;
  const md = `${pad(t.getMonth() + 1)}-${pad(t.getDate())}`;
  if (t.getFullYear() === now.getFullYear()) return `${md} ${hm}`;
  return `${t.getFullYear()}-${md} ${hm}`;
}

function sameDay(a: Date, b: Date): boolean {
  return (
    a.getFullYear() === b.getFullYear() &&
    a.getMonth() === b.getMonth() &&
    a.getDate() === b.getDate()
  );
}
