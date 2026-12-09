import {
  DEFAULT_PREFERENCES,
  normalizeChatFontSize,
  normalizeCodeFontSize,
  normalizeThemeMode,
  parsePreferences,
  resolveDarkMode,
  type Preferences,
  type ThemeMode,
} from '@shared/preferences';

/**
 * Web 端外观偏好的存储与生效。
 *
 * 规则（字号范围、归一化、明暗判定）全部来自 shared/preferences.ts ——
 * 手机端读同一份，因此「字号能调到多大」「非法值怎么回落」两端一致。
 * 这里只负责两件事：localStorage 持久化，把字号写成 CSS 变量。
 *
 * 与主题分开存：主题模式决定配色（shared/theme），字号决定排版，
 * 它们互相独立，混在一个 key 里会让「只改字号」也重写主题。
 */

const STORAGE_KEY = 'cofellow_prefs';

/** loadPreferences 宽容读取（坏 JSON / 缺字段都回落默认值）。 */
export function loadPreferences(): Preferences {
  try {
    return parsePreferences(localStorage.getItem(STORAGE_KEY));
  } catch {
    return { ...DEFAULT_PREFERENCES };
  }
}

export function savePreferences(prefs: Preferences): void {
  try {
    localStorage.setItem(
      STORAGE_KEY,
      JSON.stringify({
        themeMode: normalizeThemeMode(prefs.themeMode),
        chatFontSize: normalizeChatFontSize(prefs.chatFontSize),
        codeFontSize: normalizeCodeFontSize(prefs.codeFontSize),
      })
    );
  } catch {
    // 写失败只影响下次启动，不打断当前交互。
  }
}

/**
 * applyTypography 把字号写成 CSS 变量。
 *
 * markdown.css 里的正文与代码块读这两个变量，因此改一次全站生效，
 * 不用逐个组件传 prop。
 */
export function applyTypography(prefs: Preferences): void {
  const root = document.documentElement;
  root.style.setProperty('--chat-font-size', `${normalizeChatFontSize(prefs.chatFontSize)}px`);
  root.style.setProperty('--code-font-size', `${normalizeCodeFontSize(prefs.codeFontSize)}px`);
}

/** resolveThemeFromPrefs 把偏好 + 系统明暗折成 'dark' | 'light'。 */
export function resolveThemeFromPrefs(prefs: Preferences): 'dark' | 'light' {
  const system = window.matchMedia?.('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
  return resolveDarkMode(prefs.themeMode, system) ? 'dark' : 'light';
}

/** setThemeModePreference 写入主题模式并返回持久化后的偏好。 */
export function setThemeModePreference(mode: ThemeMode): Preferences {
  const next = { ...loadPreferences(), themeMode: normalizeThemeMode(mode) };
  savePreferences(next);
  return next;
}
