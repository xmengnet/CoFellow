import { describe, expect, it } from 'vitest';

import { deriveTitle } from './session-title';

describe('deriveTitle', () => {
  it('压缩空白、去掉行首 markdown 符号', () => {
    expect(deriveTitle('### 帮我看看\n登录流程')).toBe('帮我看看 登录流程');
    expect(deriveTitle('> - 1. 重构记忆召回')).toBe('重构记忆召回');
  });

  it('超过 40 字截断为 38 字 + 省略号', () => {
    const got = deriveTitle('标'.repeat(50));
    expect(Array.from(got)).toHaveLength(39);
    expect(got.endsWith('…')).toBe(true);
  });

  it('空输入用时间戳兜底', () => {
    expect(deriveTitle('   ', new Date(2026, 10, 30, 9, 5))).toBe('新任务 11-30 09:05');
  });
});
