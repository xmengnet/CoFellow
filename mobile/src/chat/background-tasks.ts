// 后台 bash 任务的纯展示逻辑：排序、状态文案、耗时与输出清洗。
//
// 全部不依赖 React/网络，UI（胶囊与详情面板）只做渲染，测试直接钉边界。

import type { BackgroundTask } from '../api/types';
import { stripAnsi } from '@shared/bash';

/**
 * parseBackgroundTime 解析服务端的 RFC3339Nano 时间。
 *
 * Go 的时间戳可能带 9 位小数秒，而 ECMAScript 的 ISO 格式只保证 3 位；
 * V8 碰巧能吞掉多余位数，但不能指望 Hermes 与未来引擎同样宽松。
 * 这里先截到毫秒再交给 Date.parse，解析失败返回 null。
 */
export function parseBackgroundTime(value?: string | null): number | null {
  if (!value) return null;
  const normalized = value.replace(/(\.\d{3})\d+/, '$1');
  const ms = Date.parse(normalized);
  return Number.isFinite(ms) ? ms : null;
}

/** backgroundTaskRunning 判断任务是否仍在运行。 */
export function backgroundTaskRunning(task: BackgroundTask): boolean {
  return Boolean(task.running);
}

/** runningBackgroundTaskCount 数正在运行的任务（胶囊上的数字）。 */
export function runningBackgroundTaskCount(tasks: BackgroundTask[]): number {
  return tasks.filter(backgroundTaskRunning).length;
}

/**
 * sortBackgroundTasks 按「运行中优先，组内新任务在前」排序。
 *
 * 服务端按启动时间升序返回，客户端倒过来更符合手机从上往下扫的习惯；
 * 运行中排最前，避免刚启动的任务被一条刚结束的长任务压在下面。
 */
export function sortBackgroundTasks(tasks: BackgroundTask[]): BackgroundTask[] {
  return [...tasks].sort((a, b) => {
    if (a.running !== b.running) return a.running ? -1 : 1;
    const at = parseBackgroundTime(a.startedAt) ?? 0;
    const bt = parseBackgroundTime(b.startedAt) ?? 0;
    if (at !== bt) return bt - at;
    return a.id.localeCompare(b.id);
  });
}

/** commandFirstLine 取命令首行：列表与胶囊只展示首行，避免多行换行撑高。 */
export function commandFirstLine(command: string): string {
  const text = (command ?? '').replace(/\r\n/g, '\n').trim();
  if (!text) return '';
  return text.split('\n')[0].trim();
}

/** truncateLabel 按字符数截断并加省略号。 */
function truncateLabel(text: string, max: number): string {
  const runes = Array.from(text);
  return runes.length <= max ? text : `${runes.slice(0, max).join('')}…`;
}

/**
 * backgroundTaskLabel 是任务的人类可读标题：描述优先，退回命令首行。
 * max 只影响命令回落；描述是用户/模型写的短句，原样展示。
 */
export function backgroundTaskLabel(task: BackgroundTask, max = 60): string {
  const description = (task.description ?? '').trim();
  if (description) return description;
  const command = truncateLabel(commandFirstLine(task.command), max);
  return command || '后台任务';
}

/** backgroundTaskPreview 是任务详情里的命令预览（保留首行并截断）。 */
export function backgroundTaskPreview(task: BackgroundTask, max = 120): string {
  return truncateLabel(commandFirstLine(task.command), max);
}

export type BackgroundTaskStatus = 'running' | 'cancelled' | 'failed' | 'completed';

/** backgroundTaskStatus 把快照折成四态，与桌面胶囊同口径。 */
export function backgroundTaskStatus(task: BackgroundTask): BackgroundTaskStatus {
  if (task.running) return 'running';
  if (task.canceled) return 'cancelled';
  if (task.exitCode !== 0) return 'failed';
  return 'completed';
}

/** backgroundTaskStatusLabel 是状态的中文文案；失败带上退出码。 */
export function backgroundTaskStatusLabel(task: BackgroundTask): string {
  switch (backgroundTaskStatus(task)) {
    case 'running':
      return '运行中';
    case 'cancelled':
      return '已停止';
    case 'failed':
      return `失败（退出码 ${task.exitCode}）`;
    default:
      return '已完成';
  }
}

/**
 * backgroundTaskDurationMs 计算耗时：运行中取 now - startedAt，
 * 已结束取 finishedAt - startedAt。时间缺失或倒挂返回 null。
 */
export function backgroundTaskDurationMs(
  task: BackgroundTask,
  now: number = Date.now(),
): number | null {
  const started = parseBackgroundTime(task.startedAt);
  if (started === null) return null;
  const end = task.running ? now : parseBackgroundTime(task.finishedAt);
  if (end === null) return null;
  const ms = end - started;
  return ms >= 0 ? ms : null;
}

/**
 * backgroundOutputText 清洗输出：去掉 ANSI 转义与 \r，
 * 并把末尾多余空行收掉（面板底部不该留一条空白）。
 */
export function backgroundOutputText(text: string): string {
  const cleaned = stripAnsi(text ?? '').replace(/\r\n/g, '\n').replace(/\r/g, '\n');
  return cleaned.replace(/\n+$/, '');
}
