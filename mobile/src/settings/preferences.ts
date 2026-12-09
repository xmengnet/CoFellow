// 手机端本地偏好（只影响这台手机，不写桌面配置）。
//
// 为什么单独一个 store：主题与字号是「应用外观」，不属于任何一次配对，
// 也不该跟着换电脑丢失。AsyncStorage 足够（小、同步读一次即可），
// 与离线缓存分开 key，避免清缓存把用户偏好一起清掉。
//
// 纯函数（归一化/解析/明暗判定）都导出，便于 vitest 覆盖；store 只做持久化。

import AsyncStorage from '@react-native-async-storage/async-storage';
import { create } from 'zustand';

import {
  DEFAULT_PREFERENCES,
  normalizeChatFontSize,
  normalizeCodeFontSize,
  normalizeThemeMode,
  parsePreferences,
  type Preferences,
  type ThemeMode,
} from '@shared/preferences';

// 纯规则（主题模式、字号范围与归一化、明暗判定、文案）的唯一事实来源是
// shared/preferences.ts —— Web 端读同一份。这里只保留存储与 store。
export {
  CHAT_FONT_DEFAULT,
  CHAT_FONT_MAX,
  CHAT_FONT_MIN,
  CODE_FONT_DEFAULT,
  CODE_FONT_MAX,
  CODE_FONT_MIN,
  DEFAULT_PREFERENCES,
  normalizeChatFontSize,
  normalizeCodeFontSize,
  normalizeThemeMode,
  parsePreferences,
  resolveDarkMode,
  themeModeLabel,
} from '@shared/preferences';
export type { Preferences, ThemeMode } from '@shared/preferences';

/** 与离线缓存分开：清缓存不应重置外观。 */
const STORAGE_KEY = 'cofellow.prefs.v1';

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
