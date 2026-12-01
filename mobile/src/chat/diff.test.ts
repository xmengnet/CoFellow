import { describe, expect, it } from 'vitest';

import { diffStats, isUnifiedDiffText, parseUnifiedDiff } from './diff';

const SAMPLE = [
  'Successfully edited /repo/a.ts (replaced 1 occurrence(s)):',
  '--- /repo/a.ts',
  '+++ /repo/a.ts',
  '@@ -1,3 +1,3 @@',
  ' const a = 1;',
  '-const b = 2;',
  '+const b = 3;',
  ' const c = 4;',
].join('\n');

const GIT_SAMPLE = [
  'diff --git a/a.ts b/a.ts',
  'index 111..222 100644',
  '--- a/a.ts',
  '+++ b/a.ts',
  '@@ -1,3 +1,3 @@',
  ' const a = 1;',
  '-const b = 2;',
  '+const b = 3;',
].join('\n');

describe('isUnifiedDiffText', () => {
  it('识别 diff/edit 工具与含 hunk 的文本', () => {
    expect(isUnifiedDiffText('anything', 'edit')).toBe(true);
    expect(isUnifiedDiffText('anything', 'diff')).toBe(true);
    expect(isUnifiedDiffText(SAMPLE)).toBe(true);
    expect(isUnifiedDiffText(GIT_SAMPLE)).toBe(true);
    expect(isUnifiedDiffText('@@ -1 +1 @@\n-a\n+b')).toBe(true);
    expect(isUnifiedDiffText('diff --git a/a b/a\nindex 1..2')).toBe(true);
    expect(isUnifiedDiffText('File successfully written to /a')).toBe(false);
    expect(isUnifiedDiffText('hello')).toBe(false);
    expect(isUnifiedDiffText('', 'bash')).toBe(false);
  });
});

describe('parseUnifiedDiff', () => {
  it('摘要行算上下文，文件头算 meta，hunk 内 +/- 分类', () => {
    const lines = parseUnifiedDiff(SAMPLE);
    expect(lines[0]).toEqual({
      kind: 'context',
      text: 'Successfully edited /repo/a.ts (replaced 1 occurrence(s)):',
    });
    expect(lines[1].kind).toBe('meta');
    expect(lines[2].kind).toBe('meta');
    expect(lines[3].kind).toBe('hunk');
    expect(lines[4].kind).toBe('context');
    expect(lines[5]).toEqual({ kind: 'del', text: '-const b = 2;' });
    expect(lines[6]).toEqual({ kind: 'add', text: '+const b = 3;' });
    expect(lines[7].kind).toBe('context');
  });

  it('git diff 的 index/文件头全部归为 meta', () => {
    const lines = parseUnifiedDiff(GIT_SAMPLE);
    expect(lines.slice(0, 4).map((line) => line.kind)).toEqual([
      'meta',
      'meta',
      'meta',
      'meta',
    ]);
    expect(lines[4].kind).toBe('hunk');
    expect(lines[6].text).toBe('-const b = 2;');
    expect(lines[7].text).toBe('+const b = 3;');
  });

  it('多个 hunk 都保留头部', () => {
    const text = '@@ -1 +1 @@\n-a\n+b\n@@ -10 +10 @@\n-c\n+d';
    const lines = parseUnifiedDiff(text);
    expect(lines.filter((line) => line.kind === 'hunk')).toHaveLength(2);
    expect(diffStats(text)).toEqual({ added: 2, removed: 2 });
  });

  it('空行保留为空 context，不做伪造', () => {
    const lines = parseUnifiedDiff('@@ -1 +1 @@\n+a\n\n-b');
    expect(lines[2]).toEqual({ kind: 'context', text: '' });
  });
});

describe('diffStats', () => {
  it('只统计 hunk 内的 +/- 正文行', () => {
    expect(diffStats(SAMPLE)).toEqual({ added: 1, removed: 1 });
    expect(diffStats(GIT_SAMPLE)).toEqual({ added: 1, removed: 1 });
  });

  it('没有 hunk 时不伪造增删统计', () => {
    expect(diffStats('File successfully written to /a')).toBeNull();
    expect(diffStats('not a diff')).toBeNull();
  });
});
