// 手机端本地偏好（只影响这台手机，不写桌面配置）。
//
// 为什么单独一个 store：主题与字号是「应用外观」，不属于任何一次配对，
// 也不该跟着换电脑丢失。AsyncStorage 足够（小、同步读一次即可），
// 与离线缓存分开 key，避免清缓存把用户偏好一起清掉。
//
// 纯函数（归一化/解析/明暗判定）都导出，便于 vitest 覆盖；store 只做持久化。

import AsyncStorage from '@react-native-async-storage/async-storage';
import { create } from 'zustand';

export type ThemeMode = 'system' | 'light' | 'dark';

export const CHAT_FONT_MIN = 13;
export const CHAT_FONT_MAX = 20;
export const CHAT_FONT_DEFAULT = 15;

export const CODE_FONT_MIN = 10;
export const CODE_FONT_MAX = 18;
export const CODE_FONT_DEFAULT = 12.5;

export interface Preferences {
  themeMode: ThemeMode;
  chatFontSize: number;
  codeFontSize: number;
}

export const DEFAULT_PREFERENCES: Preferences = {
  themeMode: 'system',
  chatFontSize: CHAT_FONT_DEFAULT,
  codeFontSize: CODE_FONT_DEFAULT,
};

/** 与离线缓存分开：清缓存不应重置外观。 */
const STORAGE_KEY = 'cofellow.prefs.v1';

export function normalizeThemeMode(value: unknown): ThemeMode {
  switch (value) {
    case 'light':
    case 'dark':
    case 'system':
      return value;
    default:
      return 'system';
  }
}

/** 聊天正文字号：整数 px，越界收敛到最近边界。 */
export function normalizeChatFontSize(value: unknown): number {
  if (typeof value !== 'number' || !Number.isFinite(value)) return CHAT_FONT_DEFAULT;
  return Math.round(Math.min(CHAT_FONT_MAX, Math.max(CHAT_FONT_MIN, value)));
}

/** 代码字号允许 0.5 步进（等宽字体小一号时的观感差异明显）。 */
export function normalizeCodeFontSize(value: unknown): number {
  if (typeof value !== 'number' || !Number.isFinite(value)) return CODE_FONT_DEFAULT;
  const clamped = Math.min(CODE_FONT_MAX, Math.max(CODE_FONT_MIN, value));
  return Math.round(clamped * 2) / 2;
}

/** parsePreferences 宽容读取：缺字段/坏 JSON 都回落到默认值。 */
export function parsePreferences(raw: string | null): Preferences {
  if (!raw) return { ...DEFAULT_PREFERENCES };
  try {
    const data = JSON.parse(raw) as Partial<Preferences> | null;
    return {
      themeMode: normalizeThemeMode(data?.themeMode),
      chatFontSize: normalizeChatFontSize(data?.chatFontSize),
      codeFontSize: normalizeCodeFontSize(data?.codeFontSize),
    };
  } catch {
    return { ...DEFAULT_PREFERENCES };
  }
}

/**
 * resolveDarkMode 把「主题模式 + 系统当前明暗」折成一个布尔值。
 *
 * 主题只决定聊天/列表用浅色还是深色令牌，不改变系统其它 App。
 */
export function resolveDarkMode(
  mode: ThemeMode,
  system: 'light' | 'dark' | null | undefined,
): boolean {
  if (mode === 'dark') return true;
  if (mode === 'light') return false;
  return system === 'dark';
}

/** themeModeLabel 是设置首页/外观页共用的中文文案。 */
export function themeModeLabel(mode: ThemeMode): string {
  switch (mode) {
    case 'light':
      return '浅色';
    case 'dark':
      return '深色';
    default:
      return '跟随系统';
  }
}

interface PreferencesState extends Preferences {
  /** hydrated 为 false 时根布局先不渲染，避免深色系统下闪一帧浅色。 */
  hydrated: boolean;
  hydrate: () => Promise<void>;
  setThemeMode: (mode: ThemeMode) => void;
  setChatFontSize: (size: number) => void;
  setCodeFontSize: (size: number) => void;
  reset: () => void;
}

export const usePreferencesStore = create<PreferencesState>((set, get) => {
  const persist = () => {
    const { themeMode, chatFontSize, codeFontSize } = get();
    void AsyncStorage.setItem(
      STORAGE_KEY,
      JSON.stringify({ version: 1, themeMode, chatFontSize, codeFontSize }),
    ).catch(() => {
      /* 偏好写失败只影响下次启动，不打断当前交互 */
    });
  };

  return {
    ...DEFAULT_PREFERENCES,
    hydrated: false,

    hydrate: async () => {
      if (get().hydrated) return;
      try {
        const raw = await AsyncStorage.getItem(STORAGE_KEY);
        set({ ...parsePreferences(raw), hydrated: true });
      } catch {
        set({ hydrated: true });
      }
    },

    setThemeMode: (mode) => {
      set({ themeMode: normalizeThemeMode(mode) });
      persist();
    },
    setChatFontSize: (size) => {
      set({ chatFontSize: normalizeChatFontSize(size) });
      persist();
    },
    setCodeFontSize: (size) => {
      set({ codeFontSize: normalizeCodeFontSize(size) });
      persist();
    },
    reset: () => {
      set({ ...DEFAULT_PREFERENCES });
      persist();
    },
  };
});
