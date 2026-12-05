const DAY_MS = 24 * 60 * 60 * 1000;

function pad(value: number): string {
  return String(value).padStart(2, '0');
}

function sameDay(a: Date, b: Date): boolean {
  return (
    a.getFullYear() === b.getFullYear() &&
    a.getMonth() === b.getMonth() &&
    a.getDate() === b.getDate()
  );
}

/** 取路径最后一段，兼容 POSIX / Windows 分隔符。 */
export function baseName(path?: string): string {
  if (!path) return '';
  const cleaned = path.replace(/[\\/]+$/, '');
  if (!cleaned) return path;
  const parts = cleaned.split(/[\\/]/);
  return parts[parts.length - 1] || cleaned;
}

/**
 * 项目组内去掉与项目名重复的标题前缀，仅影响展示。
 * 例：`cofellow · 修一下侧栏` → `修一下侧栏`。
 */
export function cleanSessionTitle(title: string, projectName?: string): string {
  const raw = (title || '').trim();
  if (!raw) return '未命名任务';
  const name = (projectName || '').trim();
  if (!name) return raw;
  const prefix = `${name} · `;
  if (raw.startsWith(prefix)) {
    const rest = raw.slice(prefix.length).trim();
    return rest || raw;
  }
  return raw;
}

/** 侧栏相对时间：刚刚 / N 分钟前 / HH:mm / 昨天 / N 天前 / M月D日 / YYYY/M/D。 */
export function formatRelativeTime(value?: string, now = new Date()): string {
  if (!value) return '';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return '';

  const diff = Math.max(0, now.getTime() - date.getTime());
  if (diff < 60_000) return '刚刚';
  if (diff < 3_600_000) return `${Math.floor(diff / 60_000)} 分钟前`;
  if (sameDay(date, now)) return `${pad(date.getHours())}:${pad(date.getMinutes())}`;

  const yesterday = new Date(now);
  yesterday.setDate(now.getDate() - 1);
  if (sameDay(date, yesterday)) return '昨天';

  if (diff < 7 * DAY_MS) return `${Math.floor(diff / DAY_MS)} 天前`;
  if (date.getFullYear() === now.getFullYear()) {
    return `${date.getMonth() + 1}月${date.getDate()}日`;
  }
  return `${date.getFullYear()}/${date.getMonth() + 1}/${date.getDate()}`;
}

/** 判断键盘事件是否落在可编辑元素上，避免全局快捷键抢占输入。 */
export function isEditableTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  const tag = target.tagName;
  return (
    tag === 'INPUT' ||
    tag === 'TEXTAREA' ||
    tag === 'SELECT' ||
    target.isContentEditable
  );
}

export function isMacOS(): boolean {
  return typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.userAgent);
}

export function shortcutLabel(key: string): string {
  return isMacOS() ? `⌘${key}` : `Ctrl ${key}`;
}
