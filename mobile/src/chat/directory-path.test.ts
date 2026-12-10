import { describe, expect, it } from 'vitest';

import {
  abbreviateHome,
  canGoUp,
  directoryBaseName,
  expandHome,
  parentDirectory,
} from './directory-path';

describe('abbreviateHome', () => {
  it('家目录本身缩成 ~', () => {
    expect(abbreviateHome('/home/u', '/home/u')).toBe('~');
    expect(abbreviateHome('/home/u/', '/home/u')).toBe('~');
  });

  it('家目录下的子路径缩成 ~/xxx', () => {
    expect(abbreviateHome('/home/u/VSCode/CoFellow', '/home/u')).toBe('~/VSCode/CoFellow');
  });

  it('前缀相似但不是子路径时不缩写', () => {
    expect(abbreviateHome('/home/other', '/home/u')).toBe('/home/other');
    expect(abbreviateHome('/home/u2', '/home/u')).toBe('/home/u2');
  });

  it('家目录为空时原样返回', () => {
    expect(abbreviateHome('/srv/x', '')).toBe('/srv/x');
  });
});

describe('expandHome', () => {
  it('~ 展开为家目录', () => {
    expect(expandHome('~', '/home/u')).toBe('/home/u');
  });

  it('~/xxx 展开为家目录下的路径', () => {
    expect(expandHome('~/VSCode', '/home/u')).toBe('/home/u/VSCode');
  });

  it('非 ~ 开头原样返回', () => {
    expect(expandHome('/srv/x', '/home/u')).toBe('/srv/x');
  });

  it('家目录未知时保留 ~ 原样（交给服务端再展开）', () => {
    expect(expandHome('~/x', '')).toBe('~/x');
  });
});

describe('parentDirectory', () => {
  it('普通目录取上一级', () => {
    expect(parentDirectory('/home/u/VSCode')).toBe('/home/u');
  });

  it('去掉末尾分隔符后取上一级', () => {
    expect(parentDirectory('/home/u/VSCode/')).toBe('/home/u');
  });

  it('根目录没有上一级', () => {
    expect(parentDirectory('/')).toBe('');
    expect(parentDirectory('/home')).toBe('');
  });

  it('盘符根没有上一级', () => {
    expect(parentDirectory('C:\\Users')).toBe('C:');
    expect(parentDirectory('C:\\')).toBe('');
  });

  it('空输入返回空串', () => {
    expect(parentDirectory('')).toBe('');
  });
});

describe('directoryBaseName', () => {
  it('取最后一级目录名', () => {
    expect(directoryBaseName('/home/u/VSCode/CoFellow')).toBe('CoFellow');
    expect(directoryBaseName('/home/u/VSCode/CoFellow/')).toBe('CoFellow');
  });

  it('根目录没有名字', () => {
    expect(directoryBaseName('/')).toBe('');
  });
});

describe('canGoUp', () => {
  it('非根目录可以上一级', () => {
    expect(canGoUp('/home/u')).toBe(true);
  });

  it('根目录不能上一级', () => {
    expect(canGoUp('/')).toBe(false);
  });
});
