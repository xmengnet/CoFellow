import { describe, expect, it } from 'vitest';

import { OS_ICONS, resolveOsIconId } from './os-icons';

describe('resolveOsIconId', () => {
  it('识别常见发行版 ID', () => {
    expect(resolveOsIconId('cachyos', 'linux')).toBe('cachyos');
    expect(resolveOsIconId('arch', 'linux')).toBe('arch');
    expect(resolveOsIconId('archlinux', 'linux')).toBe('arch');
    expect(resolveOsIconId('ubuntu', 'linux')).toBe('ubuntu');
    expect(resolveOsIconId('debian', 'linux')).toBe('debian');
    expect(resolveOsIconId('fedora', 'linux')).toBe('fedora');
    expect(resolveOsIconId('opensuse-tumbleweed', 'linux')).toBe('opensuse');
    expect(resolveOsIconId('suse', 'linux')).toBe('opensuse');
    expect(resolveOsIconId('nixos', 'linux')).toBe('nixos');
    expect(resolveOsIconId('manjaro', 'linux')).toBe('manjaro');
    expect(resolveOsIconId('linuxmint', 'linux')).toBe('linuxmint');
    expect(resolveOsIconId('pop_os', 'linux')).toBe('pop');
  });

  it('macOS / Windows 兼容多种写法', () => {
    expect(resolveOsIconId('macos', 'darwin')).toBe('macos');
    expect(resolveOsIconId('darwin', 'darwin')).toBe('macos');
    expect(resolveOsIconId(undefined, 'darwin')).toBe('macos');
    expect(resolveOsIconId('windows', 'windows')).toBe('windows');
    expect(resolveOsIconId(undefined, 'windows')).toBe('windows');
  });

  it('未知 Linux 回落通用 Linux；完全未知返回空串', () => {
    expect(resolveOsIconId('some-new-distro', 'linux')).toBe('linux');
    expect(resolveOsIconId(undefined, 'linux')).toBe('linux');
    expect(resolveOsIconId(undefined, undefined)).toBe('');
  });
});

describe('OS_ICONS', () => {
  it('每个图标都有路径和品牌色，Windows 也有内联路径', () => {
    for (const [id, icon] of Object.entries(OS_ICONS)) {
      expect(icon.path.length, `${id} path`).toBeGreaterThan(10);
      expect(icon.hex, `${id} hex`).toMatch(/^[0-9a-f]{6}$/);
    }
    expect(OS_ICONS.windows.path).toContain('M0 3.449');
  });
});
