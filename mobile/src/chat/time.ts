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
