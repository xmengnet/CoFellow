import { describe, expect, it } from 'vitest';

import {
  applyCandidate,
  scanTokens,
  tailLength,
  textScore,
  tokenAt,
} from './composer-trigger';

describe('tokenAt', () => {
  it('slash 只在首个非空白 token 触发', () => {
    expect(tokenAt('/', 1)).toEqual({ kind: 'slash', query: '', start: 0, caret: 1 });
    expect(tokenAt('  /rev', 6)).toEqual({ kind: 'slash', query: 'rev', start: 2, caret: 6 });
    expect(tokenAt('\n\n/model', 8)).toEqual({ kind: 'slash', query: 'model', start: 2, caret: 8 });
    expect(tokenAt('hello /rev', 10)).toBeNull();
    expect(tokenAt('path/to/x.go', 13)).toBeNull();
    expect(tokenAt('/foo@bar', 8)).toBeNull();
    expect(tokenAt('/', 0)).toBeNull();
  });

  it('mention 允许空白/汉字/中文标点前缀，拒绝邮箱与汉字紧邻域名', () => {
    expect(tokenAt('look @main', 10)).toEqual({
      kind: 'mention',
      query: 'main',
      start: 5,
      caret: 10,
    });
    expect(tokenAt('look @pkg/util.go', 17)?.query).toBe('pkg/util.go');
    expect(tokenAt('看看，@main.go', 11)).toEqual({
      kind: 'mention',
      query: 'main.go',
      start: 3,
      caret: 11,
    });
    expect(tokenAt('看看@main', 7)).toEqual({
      kind: 'mention',
      query: 'main',
      start: 2,
      caret: 7,
    });
    expect(tokenAt('看看@main.go', 10)).toBeNull();
    expect(tokenAt('foo@bar.com', 11)).toBeNull();
    expect(tokenAt('@a@b', 4)).toBeNull();
    expect(tokenAt('@foo$bar', 8)).toBeNull();
  });

  it('skill 支持 ¥/￥ 别名，session 只认行首/空白后', () => {
    expect(tokenAt('$review', 7)).toEqual({
      kind: 'skill',
      query: 'review',
      start: 0,
      caret: 7,
    });
    expect(tokenAt('¥review', 7)?.kind).toBe('skill');
    expect(tokenAt('￥review', 7)?.kind).toBe('skill');
    expect(tokenAt('hello $review', 13)).toBeNull();
    expect(tokenAt('$a$b', 4)).toBeNull();

    expect(tokenAt('see #sess_1', 11)).toEqual({
      kind: 'session',
      query: 'sess_1',
      start: 4,
      caret: 11,
    });
    expect(tokenAt('看看#sess', 7)).toBeNull();
    expect(tokenAt('#a #b', 5)).toEqual({
      kind: 'session',
      query: 'b',
      start: 3,
      caret: 5,
    });
  });

  it('emoji 使用 UTF-16 下标也不影响触发位置', () => {
    expect(tokenAt('😀 @main', 8)).toEqual({
      kind: 'mention',
      query: 'main',
      start: 3,
      caret: 8,
    });
  });
});

describe('tailLength', () => {
  it('空 query 不吞后文，非空 query 只吃对得上的后缀', () => {
    expect(tailLength('slash', '', 'hello', ['new'])).toBe(0);
    expect(tailLength('slash', 'go', 'al', ['goal'])).toBe(2);
    expect(tailLength('slash', 'go', 'od bye', ['goal'])).toBe(0);
    expect(tailLength('slash', 'go', 'al', ['goal '])).toBe(2);
    expect(tailLength('mention', 'ma', 'in.go', ['main.go'])).toBe(5);
    expect(tailLength('mention', 'pkg', '/util.go', ['pkg/util.go'])).toBe(8);
    expect(tailLength('slash', 'mo', 'del@x', ['model'])).toBe(3);
  });
});

describe('textScore', () => {
  it('前缀 < 连续子串 < 子序列，中文 query 不走子序列', () => {
    const prefix = textScore('settings', 'set');
    const substring = textScore('reset', 'set');
    const subsequence = textScore('settings', 'stg');
    expect(prefix).not.toBeNull();
    expect(substring).not.toBeNull();
    expect(subsequence).not.toBeNull();
    expect(prefix! < substring! && substring! < subsequence!).toBe(true);

    expect(textScore('设置模型', '型置')).toBeNull();
    expect(textScore('设置模型', '置模')).not.toBeNull();
  });
});

describe('scanTokens', () => {
  it('识别四类 token 并返回 UTF-16 区间', () => {
    expect(scanTokens('/review @src/')).toEqual([
      { kind: 'slash', start: 0, end: 7 },
      { kind: 'mention', start: 8, end: 13 },
    ]);
    expect(scanTokens('$pdf')).toEqual([{ kind: 'skill', start: 0, end: 4 }]);
    expect(scanTokens('看 @main.go 和 @src/ 结束')).toEqual([
      { kind: 'mention', start: 2, end: 10 },
      { kind: 'mention', start: 13, end: 18 },
    ]);
    expect(scanTokens('see #sess_1')).toEqual([{ kind: 'session', start: 4, end: 11 }]);
  });

  it('邮箱、Markdown 标题与句中 / $ 不上色', () => {
    for (const input of ['foo@bar.com', '# 标题', 'hello /review', 'hello $pdf']) {
      expect(scanTokens(input)).toEqual([]);
    }
  });

  it('emoji 前缀不影响区间', () => {
    expect(scanTokens('😀 @main.go')).toEqual([{ kind: 'mention', start: 3, end: 11 }]);
  });
});

describe('applyCandidate', () => {
  it('空 query 不吞后文', () => {
    const token = tokenAt('/hello', 1)!;
    expect(applyCandidate('/hello', token, '/new ', 'new')).toEqual({
      text: '/new hello',
      caret: 5,
    });
  });

  it('只消费候选尚未输入且对得上的后缀', () => {
    const token = tokenAt('/goal', 3)!; // /go|al
    expect(applyCandidate('/goal', token, '/goal ', 'goal').text).toBe('/goal ');
    expect(applyCandidate('/good bye', tokenAt('/good bye', 3)!, '/goal ', 'goal').text).toBe(
      '/goal od bye',
    );
  });

  it('mention 补空格并保留后续正文', () => {
    const token = tokenAt('@world', 1)!;
    expect(applyCandidate('@world', token, '@main.go ', 'main.go')).toEqual({
      text: '@main.go world',
      caret: 9,
    });
  });
});
