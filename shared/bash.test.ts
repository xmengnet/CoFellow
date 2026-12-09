import { describe, expect, it } from 'vitest';

import { bashInfo, bashLines, isBashTool, stripAnsi } from './bash';

describe('isBashTool', () => {
  it('识别常见工具名与 $ 输出', () => {
    expect(isBashTool('bash')).toBe(true);
    expect(isBashTool('BASH')).toBe(true);
    expect(isBashTool('terminal')).toBe(true);
    expect(isBashTool('edit', '$ npm test')).toBe(true);
    expect(isBashTool('read', 'file content')).toBe(false);
  });
});

describe('bashInfo', () => {
  it('解析命令、说明与 cwd；坏 JSON 回落为原文', () => {
    expect(bashInfo('{"command":"npm test","description":"跑测试","cwd":"/repo"}')).toEqual({
      command: 'npm test',
      description: '跑测试',
      cwd: '/repo',
    });
    expect(bashInfo('{"cmd":["git","status"]}').command).toBe('git status');
    expect(bashInfo('ls -la').command).toBe('ls -la');
    expect(bashInfo('').command).toBe('');
  });
});

describe('stripAnsi', () => {
  it('清掉 CSI/OSC 序列', () => {
    expect(stripAnsi('\u001b[31merror\u001b[0m')).toBe('error');
    expect(stripAnsi('ok\u001b]0;title\u0007 done')).toBe('ok done');
  });
});

describe('bashLines', () => {
  it('错误/警告/命令行分类，其余保持 normal', () => {
    const lines = bashLines('$ npm test\nwarning: deprecated\nError: boom\nall good');
    expect(lines.map((line) => line.kind)).toEqual(['command', 'warning', 'error', 'normal']);
    expect(lines[2].text).toBe('Error: boom');
  });

  it('先清 ANSI 再分类', () => {
    expect(bashLines('\u001b[31mfatal: bad\u001b[0m')[0]).toEqual({
      kind: 'error',
      text: 'fatal: bad',
    });
  });
});
