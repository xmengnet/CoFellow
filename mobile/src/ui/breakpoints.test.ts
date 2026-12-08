// 断点判定的回归测试：这几条边界决定了「手机横屏会不会被当成平板」，
// 写错的表现是手机横屏突然出现左栏、或者平板横屏还是单列。

import { describe, expect, it } from 'vitest';

import {
  activeSessionFromPath,
  centeredPadding,
  CONTENT_MAX_WIDTH,
  isTabletSize,
  TABLET_MIN_DP,
} from './breakpoints';

describe('isTabletSize', () => {
  it('手机竖屏/横屏都算手机（短边不足 600）', () => {
    expect(isTabletSize(390, 844)).toBe(false);
    expect(isTabletSize(844, 390)).toBe(false);
    expect(isTabletSize(430, 932)).toBe(false);
  });

  it('平板竖屏与横屏都算平板', () => {
    expect(isTabletSize(800, 1280)).toBe(true);
    expect(isTabletSize(1280, 800)).toBe(true);
    expect(isTabletSize(1024, 600)).toBe(true);
  });

  it('短边刚好卡在断点上', () => {
    expect(isTabletSize(TABLET_MIN_DP, 900)).toBe(true);
    expect(isTabletSize(TABLET_MIN_DP - 1, 900)).toBe(false);
  });

  it('非法尺寸不误判', () => {
    expect(isTabletSize(Number.NaN, 800)).toBe(false);
    expect(isTabletSize(0, 0)).toBe(false);
  });
});

describe('centeredPadding', () => {
  it('窄屏保持原有内边距', () => {
    expect(centeredPadding(390)).toBe(16);
    // 调用方本来留白更窄时尊重它：限宽不该在窄屏上凭空加边距。
    expect(centeredPadding(390, 10)).toBe(10);
  });

  it('宽屏按剩余空间对半分', () => {
    expect(centeredPadding(1280)).toBe((1280 - CONTENT_MAX_WIDTH) / 2);
  });

  it('刚好等于上限时不留额外内边距', () => {
    expect(centeredPadding(CONTENT_MAX_WIDTH)).toBe(16);
  });

  it('非法宽度回落到基础内边距', () => {
    expect(centeredPadding(Number.NaN)).toBe(16);
    expect(centeredPadding(0, 12)).toBe(12);
  });
});

describe('activeSessionFromPath', () => {
  it('会话路径取出会话 id', () => {
    expect(activeSessionFromPath('/chat/s_123')).toBe('s_123');
    expect(activeSessionFromPath('/chat/a%2Fb')).toBe('a/b');
  });

  it('草稿页不高亮任何会话', () => {
    expect(activeSessionFromPath('/chat/new')).toBeUndefined();
  });

  it('列表页与设置页不高亮', () => {
    expect(activeSessionFromPath('/')).toBeUndefined();
    expect(activeSessionFromPath('/settings/model')).toBeUndefined();
  });

  it('带查询串的会话路径仍能取出 id', () => {
    expect(activeSessionFromPath('/chat/s_123?readOnly=1')).toBe('s_123');
  });

  it('非法转义不抛错，按原样返回', () => {
    expect(activeSessionFromPath('/chat/%zz')).toBe('%zz');
  });

  it('空值安全', () => {
    expect(activeSessionFromPath('')).toBeUndefined();
  });
});
