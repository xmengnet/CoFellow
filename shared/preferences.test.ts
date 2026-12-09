import { describe, expect, it } from 'vitest';

import {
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
} from './preferences';

describe('normalizeThemeMode', () => {
  it('只接受三个合法值，其余回落 system', () => {
    expect(normalizeThemeMode('light')).toBe('light');
    expect(normalizeThemeMode('dark')).toBe('dark');
    expect(normalizeThemeMode('system')).toBe('system');
    expect(normalizeThemeMode('auto')).toBe('system');
    expect(normalizeThemeMode(undefined)).toBe('system');
  });
});

describe('normalizeChatFontSize', () => {
  it('越界收敛到边界，小数四舍五入', () => {
    expect(normalizeChatFontSize(15)).toBe(15);
    expect(normalizeChatFontSize(15.6)).toBe(16);
    expect(normalizeChatFontSize(1)).toBe(CHAT_FONT_MIN);
    expect(normalizeChatFontSize(99)).toBe(CHAT_FONT_MAX);
  });

  it('非法输入用默认值', () => {
    expect(normalizeChatFontSize('15')).toBe(CHAT_FONT_DEFAULT);
    expect(normalizeChatFontSize(Number.NaN)).toBe(CHAT_FONT_DEFAULT);
    expect(normalizeChatFontSize(null)).toBe(CHAT_FONT_DEFAULT);
  });
});

describe('normalizeCodeFontSize', () => {
  it('允许 0.5 步进并收敛到边界', () => {
    expect(normalizeCodeFontSize(12.5)).toBe(12.5);
    expect(normalizeCodeFontSize(12.3)).toBe(12.5);
    expect(normalizeCodeFontSize(12.2)).toBe(12);
    expect(normalizeCodeFontSize(0)).toBe(CODE_FONT_MIN);
    expect(normalizeCodeFontSize(99)).toBe(CODE_FONT_MAX);
    expect(normalizeCodeFontSize(undefined)).toBe(CODE_FONT_DEFAULT);
  });
});

describe('parsePreferences', () => {
  it('坏 JSON / 缺字段都回落到默认值', () => {
    expect(parsePreferences(null)).toEqual(DEFAULT_PREFERENCES);
    expect(parsePreferences('{oops')).toEqual(DEFAULT_PREFERENCES);
    expect(parsePreferences('{}')).toEqual(DEFAULT_PREFERENCES);
  });

  it('合法字段逐项读取，非法字段单独回落', () => {
    expect(
      parsePreferences(
        JSON.stringify({ themeMode: 'dark', chatFontSize: 18, codeFontSize: 14 }),
      ),
    ).toEqual({ themeMode: 'dark', chatFontSize: 18, codeFontSize: 14 });

    expect(
      parsePreferences(JSON.stringify({ themeMode: 'neon', chatFontSize: 'big' })),
    ).toEqual({
      themeMode: 'system',
      chatFontSize: CHAT_FONT_DEFAULT,
      codeFontSize: CODE_FONT_DEFAULT,
    });
  });
});

describe('resolveDarkMode', () => {
  it('显式模式优先于系统，system 跟随系统', () => {
    expect(resolveDarkMode('light', 'dark')).toBe(false);
    expect(resolveDarkMode('dark', 'light')).toBe(true);
    expect(resolveDarkMode('system', 'dark')).toBe(true);
    expect(resolveDarkMode('system', 'light')).toBe(false);
    expect(resolveDarkMode('system', null)).toBe(false);
  });
});

describe('themeModeLabel', () => {
  it('返回中文文案', () => {
    expect(themeModeLabel('system')).toBe('跟随系统');
    expect(themeModeLabel('light')).toBe('浅色');
    expect(themeModeLabel('dark')).toBe('深色');
  });
});
