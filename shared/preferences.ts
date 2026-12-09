// 外观偏好的纯规则：主题模式、正文字号、代码字号。
//
// # 为什么抽到 shared
//
// 这几条规则决定了「字号能调到多大、0.5 步进还是整数步进、非法值怎么回落」。
// 两端各写一份的话，用户在手机上调到 17px、在网页上却卡在 20px 上限，
// 或者同一份偏好在一端被夹紧、另一端原样接受——都是很难察觉的不一致。
//
// 这里是**纯函数**，不含存储：手机用 AsyncStorage，Web 用 localStorage，
// 各自负责持久化，只共用「怎么归一化、怎么判明暗、文案叫什么」。

export type ThemeMode = 'system' | 'light' | 'dark';

/** 正文字号范围（整数 px）。 */
export const CHAT_FONT_MIN = 13;
export const CHAT_FONT_MAX = 20;
export const CHAT_FONT_DEFAULT = 15;

/**
 * 代码字号范围。
 *
 * 允许 0.5 步进：等宽字体比正文小一号时，0.5px 的差异在观感上很明显
 * （12 与 12.5 在代码块里能一眼看出行高变化）。
 */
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

/** normalizeThemeMode 收敛主题模式；未知值一律回落「跟随系统」。 */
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

/** normalizeChatFontSize 收敛正文字号：整数 px，越界夹到最近边界。 */
export function normalizeChatFontSize(value: unknown): number {
  if (typeof value !== 'number' || !Number.isFinite(value)) return CHAT_FONT_DEFAULT;
  return Math.round(Math.min(CHAT_FONT_MAX, Math.max(CHAT_FONT_MIN, value)));
}

/** normalizeCodeFontSize 收敛代码字号：0.5 步进，越界夹到最近边界。 */
export function normalizeCodeFontSize(value: unknown): number {
  if (typeof value !== 'number' || !Number.isFinite(value)) return CODE_FONT_DEFAULT;
  const clamped = Math.min(CODE_FONT_MAX, Math.max(CODE_FONT_MIN, value));
  return Math.round(clamped * 2) / 2;
}

/** parsePreferences 宽容解析：缺字段/坏 JSON 都回落到默认值。 */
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
 * 主题只决定应用自身的配色，不改变系统其它 App。
 */
export function resolveDarkMode(
  mode: ThemeMode,
  system: 'light' | 'dark' | null | undefined,
): boolean {
  if (mode === 'dark') return true;
  if (mode === 'light') return false;
  return system === 'dark';
}

/** themeModeLabel 是设置页共用中文文案。 */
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
