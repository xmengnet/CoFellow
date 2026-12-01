// Bash 工卡的纯函数：工具识别、命令提取、ANSI 清理与逐行分类。
//
// 手机以前把 Bash 输出当普通文本塞进横向 ScrollView：彩色转义会原样显示，
// 长行只能横滑。这里把「是什么工具、命令是什么、哪行是错误」拆出来，
// 渲染层再用纵向换行 + 限高滚动画成专用卡。

export interface BashInfo {
  command: string;
  description: string;
  cwd: string;
}

const BASH_NAMES = new Set(['bash', 'terminal', 'shell', 'exec', 'run_terminal_cmd', 'run_command']);

/** isBashTool 识别 Bash/终端类工具；输出以 $ 开头也认为是终端记录。 */
export function isBashTool(name: string, output = ''): boolean {
  const key = (name ?? '').trim().toLowerCase();
  if (BASH_NAMES.has(key)) return true;
  return /^\s*\$\s/m.test(output);
}

/** bashInfo 从工具参数 JSON 里取命令、说明与工作目录。 */
export function bashInfo(input: string): BashInfo {
  if (!input) return { command: '', description: '', cwd: '' };
  let parsed: unknown;
  try {
    parsed = JSON.parse(input);
  } catch {
    return { command: input.trim(), description: '', cwd: '' };
  }
  if (!parsed || typeof parsed !== 'object') {
    return { command: String(parsed ?? ''), description: '', cwd: '' };
  }
  const obj = parsed as Record<string, unknown>;
  const pick = (...keys: string[]): string => {
    for (const key of keys) {
      const value = obj[key];
      if (typeof value === 'string' && value.trim()) return value.trim();
      if (Array.isArray(value)) {
        const joined = value.filter((v) => typeof v === 'string').join(' ');
        if (joined.trim()) return joined.trim();
      }
    }
    return '';
  };
  return {
    command: pick('command', 'cmd', 'script'),
    description: pick('description', 'title'),
    cwd: pick('cwd', 'workdir', 'working_directory'),
  };
}

// CSI / OSC / 单字符 ESC 序列。Bash 工具默认不是 TTY，正常不会带颜色；
// 但 git/docker/npm 等子进程仍可能输出 ANSI，直接显示会是一串乱码。
const ANSI_PATTERN =
  // eslint-disable-next-line no-control-regex
  /\u001b\[[0-?]*[ -/]*[@-~]|\u001b\][^\u0007]*(?:\u0007|\u001b\\)|\u001b[@-_]/g;

export function stripAnsi(text: string): string {
  return (text ?? '').replace(ANSI_PATTERN, '');
}

export type BashLineKind = 'command' | 'error' | 'warning' | 'normal';

export interface BashLine {
  kind: BashLineKind;
  text: string;
}

const ERROR_PATTERN = /(^|\b)(error|fatal|failed|failure|traceback|panic:|exception|not found)(\b|:)/i;
const WARNING_PATTERN = /(^|\b)(warning|warn|deprecated)(\b|:)/i;
const COMMAND_PATTERN = /^\s*\$\s/;

/** bashLines 清理 ANSI 后逐行分类；只给错误/警告/命令行上色。 */
export function bashLines(output: string): BashLine[] {
  const text = stripAnsi(output).replace(/\r\n/g, '\n');
  if (!text) return [];
  return text.split('\n').map((line) => {
    if (COMMAND_PATTERN.test(line)) return { kind: 'command' as const, text: line };
    if (ERROR_PATTERN.test(line)) return { kind: 'error' as const, text: line };
    if (WARNING_PATTERN.test(line)) return { kind: 'warning' as const, text: line };
    return { kind: 'normal' as const, text: line };
  });
}
