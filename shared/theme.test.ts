import { describe, expect, it } from 'vitest';

import {
  CHAT_THEME_DARK,
  CHAT_THEME_LIGHT,
  chatThemeFor,
  themeCssVariables,
  type ChatThemeColors,
} from './theme';

const COLOR_KEYS: Array<keyof ChatThemeColors> = [
  'layout',
  'container',
  'containerSecondary',
  'elevated',
  'spotlight',
  'text',
  'textSecondary',
  'textTertiary',
  'textQuaternary',
  'border',
  'borderSecondary',
  'fill',
  'fillSecondary',
  'fillTertiary',
  'fillQuaternary',
  'primary',
  'primaryHover',
  'onPrimary',
  'primaryBg',
  'success',
  'successBg',
  'warning',
  'warningBg',
  'error',
  'errorBg',
  'info',
  'infoBg',
  'link',
  'purple',
  'cyan',
];

describe('theme 完整性', () => {
  it('深浅两套都定义了全部颜色字段', () => {
    for (const [name, theme] of [
      ['light', CHAT_THEME_LIGHT],
      ['dark', CHAT_THEME_DARK],
    ] as const) {
      for (const key of COLOR_KEYS) {
        const value = theme.colors[key];
        expect(value, `${name}.${key} 缺失`).toBeTruthy();
        expect(typeof value).toBe('string');
      }
    }
  });

  it('两个主题的字段集合完全一致', () => {
    expect(Object.keys(CHAT_THEME_LIGHT.colors).sort()).toEqual(
      Object.keys(CHAT_THEME_DARK.colors).sort(),
    );
  });

  it('chatThemeFor 按 dark 标记选择', () => {
    expect(chatThemeFor(true).dark).toBe(true);
    expect(chatThemeFor(false).dark).toBe(false);
  });
});

describe('themeCssVariables', () => {
  it('覆盖 Web 端依赖的全部 CSS 变量', () => {
    const vars = themeCssVariables(CHAT_THEME_DARK);
    // 这些名字被 21 个 CSS 文件引用，少一个就会静默回落到默认值。
    const required = [
      '--color-bg-layout',
      '--color-bg-container',
      '--color-bg-container-secondary',
      '--color-bg-elevated',
      '--color-bg-spotlight',
      '--color-text',
      '--color-text-secondary',
      '--color-text-tertiary',
      '--color-text-quaternary',
      '--color-border',
      '--color-border-secondary',
      '--color-fill',
      '--color-fill-secondary',
      '--color-fill-tertiary',
      '--color-fill-quaternary',
      '--color-primary',
      '--color-primary-hover',
      '--color-primary-foreground',
      '--color-primary-bg',
      '--color-success',
      '--color-success-bg',
      '--color-warning',
      '--color-warning-bg',
      '--color-error',
      '--color-error-bg',
      '--color-info',
      '--color-info-bg',
      '--color-link',
      '--color-purple',
      '--color-cyan',
      '--radius-sm',
      '--radius-md',
      '--radius-lg',
      '--radius-bubble',
    ];
    for (const name of required) {
      expect(vars[name], `${name} 未生成`).toBeTruthy();
    }
  });

  it('圆角以 px 结尾（CSS 需要单位）', () => {
    const vars = themeCssVariables(CHAT_THEME_LIGHT);
    for (const name of ['--radius-sm', '--radius-md', '--radius-lg', '--radius-bubble']) {
      expect(vars[name]).toMatch(/^\d+px$/);
    }
  });

  it('深浅两套的 layout 不同（否则切主题无效）', () => {
    expect(themeCssVariables(CHAT_THEME_LIGHT)['--color-bg-layout']).not.toBe(
      themeCssVariables(CHAT_THEME_DARK)['--color-bg-layout'],
    );
  });
});
