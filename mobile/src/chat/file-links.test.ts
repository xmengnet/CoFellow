import { describe, expect, it } from 'vitest';

import { localPathFromHref } from './file-links';

describe('localPathFromHref', () => {
  it('接管工作区相对路径与 file://', () => {
    expect(localPathFromHref('src/chat/history.ts')).toBe('src/chat/history.ts');
    expect(localPathFromHref('./README.md#L12')).toBe('./README.md');
    expect(localPathFromHref('internal/ui/chat.go:120')).toBe('internal/ui/chat.go');
    expect(localPathFromHref('file:///home/me/repo/main.go')).toBe('/home/me/repo/main.go');
  });

  it('不接管外链与锚点', () => {
    expect(localPathFromHref('https://example.com/a.ts')).toBeNull();
    expect(localPathFromHref('mailto:a@b.c')).toBeNull();
    expect(localPathFromHref('#heading')).toBeNull();
    expect(localPathFromHref('//cdn.example.com/a.png')).toBeNull();
    expect(localPathFromHref('')).toBeNull();
  });
});
