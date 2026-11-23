import { useCallback, useState } from 'react';

export const SIDEBAR_WIDTH_KEY = 'cofellow.sidebar.width';
export const COLLAPSED_GROUPS_KEY = 'cofellow.sidebar.collapsedGroups';
export const GROUP_MODE_KEY = 'cofellow.sidebar.groupMode';
export const SHOW_ARCHIVED_KEY = 'cofellow.sidebar.showArchived';

export const SIDEBAR_MIN_WIDTH = 240;
export const SIDEBAR_MAX_WIDTH = 400;
export const SIDEBAR_DEFAULT_WIDTH = 280;

export function clampSidebarWidth(value: number): number {
  if (!Number.isFinite(value)) return SIDEBAR_DEFAULT_WIDTH;
  return Math.min(SIDEBAR_MAX_WIDTH, Math.max(SIDEBAR_MIN_WIDTH, Math.round(value)));
}

function readStored<T>(key: string, fallback: T): T {
  try {
    const raw = window.localStorage.getItem(key);
    if (!raw) return fallback;
    return JSON.parse(raw) as T;
  } catch {
    return fallback;
  }
}

function writeStored<T>(key: string, value: T): void {
  try {
    window.localStorage.setItem(key, JSON.stringify(value));
  } catch {
    // localStorage 不可用时忽略，UI 仍按内存状态工作。
  }
}

export function useStoredState<T>(
  key: string,
  initial: T
): [T, (next: T | ((previous: T) => T)) => void] {
  const [value, setValue] = useState<T>(() => readStored(key, initial));

  const update = useCallback(
    (next: T | ((previous: T) => T)) => {
      setValue((previous) => {
        const resolved =
          typeof next === 'function' ? (next as (value: T) => T)(previous) : next;
        writeStored(key, resolved);
        return resolved;
      });
    },
    [key]
  );

  return [value, update];
}

export function useSidebarWidth(): [number, (next: number) => void] {
  const [width, setWidth] = useStoredState<number>(SIDEBAR_WIDTH_KEY, SIDEBAR_DEFAULT_WIDTH);
  return [clampSidebarWidth(width), (next: number) => setWidth(clampSidebarWidth(next))];
}

export function useCollapsedGroups(): [
  string[],
  (id: string, collapsed: boolean) => void,
] {
  const [ids, setIds] = useStoredState<string[]>(COLLAPSED_GROUPS_KEY, []);

  const setCollapsed = useCallback(
    (id: string, collapsed: boolean) => {
      setIds((previous) => {
        const exists = previous.includes(id);
        if (collapsed === exists) return previous;
        return collapsed ? [...previous, id] : previous.filter((item) => item !== id);
      });
    },
    [setIds]
  );

  return [ids, setCollapsed];
}
