import { describe, expect, it } from 'vitest';
import {
  USER_BUBBLE_COLLAPSED_LINES,
  USER_BUBBLE_COLLAPSE_LINES,
  collapseUserText,
  userTextSizeLabel,
} from './user-bubble-collapse';

describe('collapseUserText', () => {
  it('普通提问不折叠', () => {
    const text = Array.from({ length: 5 }, (_, i) => `第 ${i + 1} 行`).join('\n');
    expect(collapseUserText(text)).toBeNull();
  });

  it('刚好等于阈值不折叠', () => {
    const text = Array.from({ length: USER_BUBBLE_COLLAPSE_LINES }, (_, i) => `L${i}`).join('\n');
    expect(collapseUserText(text)).toBeNull();
  });

  it('超过阈值折叠到指定行数', () => {
    const text = Array.from({ length: 50 }, (_, i) => `L${i}`).join('\n');
    const got = collapseUserText(text);
    expect(got).not.toBeNull();
    expect(got!.preview.split('\n')).toHaveLength(USER_BUBBLE_COLLAPSED_LINES);
    expect(got!.totalLines).toBe(50);
  });

  it('空文本不折叠', () => {
    expect(collapseUserText('')).toBeNull();
  });
});

describe('userTextSizeLabel', () => {
  it('小数值直接显示字符数', () => {
    expect(userTextSizeLabel(200)).toBe('200 字符');
  });

  it('上万显示万字符', () => {
    expect(userTextSizeLabel(12000)).toBe('1.2 万字符');
  });

  it('十万以上取整', () => {
    expect(userTextSizeLabel(123456)).toBe('12 万字符');
  });
});
