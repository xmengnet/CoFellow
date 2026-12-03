import { describe, expect, it } from 'vitest';

import type { BackgroundTask } from '../api/types';
import {
  backgroundOutputText,
  backgroundTaskDurationMs,
  backgroundTaskLabel,
  backgroundTaskPreview,
  backgroundTaskStatus,
  backgroundTaskStatusLabel,
  parseBackgroundTime,
  runningBackgroundTaskCount,
  sortBackgroundTasks,
} from './background-tasks';

function task(overrides: Partial<BackgroundTask> = {}): BackgroundTask {
  return {
    id: 'bg_1',
    command: 'go test ./...',
    sessionId: 'sess_1',
    startedAt: '2026-12-03T10:00:00Z',
    running: true,
    exitCode: 0,
    ...overrides,
  };
}

describe('parseBackgroundTime', () => {
  it('接受 RFC3339Nano 的 9 位小数秒', () => {
    expect(parseBackgroundTime('2026-12-03T10:00:00.123456789+08:00')).toBe(
      Date.parse('2026-12-03T10:00:00.123+08:00'),
    );
  });

  it('缺少时间或格式非法返回 null', () => {
    expect(parseBackgroundTime()).toBeNull();
    expect(parseBackgroundTime('')).toBeNull();
    expect(parseBackgroundTime('not-a-time')).toBeNull();
  });
});

describe('sortBackgroundTasks', () => {
  it('运行中优先，组内新任务在前，不改原数组', () => {
    const finishedNew = task({
      id: 'done_new',
      running: false,
      startedAt: '2026-12-03T12:00:00Z',
      finishedAt: '2026-12-03T12:01:00Z',
    });
    const runningOld = task({ id: 'run_old', startedAt: '2026-12-03T09:00:00Z' });
    const runningNew = task({ id: 'run_new', startedAt: '2026-12-03T11:00:00Z' });
    const finishedOld = task({
      id: 'done_old',
      running: false,
      startedAt: '2026-12-03T08:00:00Z',
      finishedAt: '2026-12-03T08:01:00Z',
    });

    const input = [finishedOld, runningOld, finishedNew, runningNew];
    expect(sortBackgroundTasks(input).map((t) => t.id)).toEqual([
      'run_new',
      'run_old',
      'done_new',
      'done_old',
    ]);
    expect(input.map((t) => t.id)).toEqual(['done_old', 'run_old', 'done_new', 'run_new']);
  });

  it('相同启动时间按 id 稳定排序', () => {
    const a = task({ id: 'bg_a', running: false });
    const b = task({ id: 'bg_b', running: false });
    expect(sortBackgroundTasks([b, a]).map((t) => t.id)).toEqual(['bg_a', 'bg_b']);
  });
});

describe('backgroundTaskLabel', () => {
  it('描述优先，其次命令首行并截断', () => {
    expect(backgroundTaskLabel(task({ description: 'watch build' }))).toBe('watch build');
    expect(
      backgroundTaskLabel(task({ command: '  echo hello\nsleep 30  ' })),
    ).toBe('echo hello');
    expect(backgroundTaskLabel(task({ command: 'x'.repeat(80) }), 10)).toBe('xxxxxxxxxx…');
    expect(backgroundTaskLabel(task({ command: '   ' }))).toBe('后台任务');
  });

  it('preview 只看首行', () => {
    expect(backgroundTaskPreview(task({ command: 'npm run dev\n# comment' }), 40)).toBe(
      'npm run dev',
    );
  });
});

describe('status', () => {
  it('运行中 / 已停止 / 失败 / 已完成', () => {
    expect(backgroundTaskStatus(task())).toBe('running');
    expect(backgroundTaskStatusLabel(task())).toBe('运行中');

    expect(
      backgroundTaskStatus(
        task({ running: false, canceled: true, finishedAt: '2026-12-03T10:01:00Z' }),
      ),
    ).toBe('cancelled');
    expect(
      backgroundTaskStatusLabel(
        task({ running: false, canceled: true, finishedAt: '2026-12-03T10:01:00Z' }),
      ),
    ).toBe('已停止');

    expect(backgroundTaskStatus(task({ running: false, exitCode: 2 }))).toBe('failed');
    expect(backgroundTaskStatusLabel(task({ running: false, exitCode: 2 }))).toBe(
      '失败（退出码 2）',
    );
    expect(backgroundTaskStatusLabel(task({ running: false, exitCode: 0 }))).toBe('已完成');
  });
});

describe('backgroundTaskDurationMs', () => {
  const now = Date.parse('2026-12-03T10:05:00Z');

  it('运行中按 now 计算', () => {
    expect(backgroundTaskDurationMs(task({ startedAt: '2026-12-03T10:04:30Z' }), now)).toBe(30_000);
  });

  it('已结束按 finishedAt 计算', () => {
    const done = task({
      running: false,
      startedAt: '2026-12-03T10:00:00Z',
      finishedAt: '2026-12-03T10:01:15.500Z',
    });
    expect(backgroundTaskDurationMs(done, now)).toBe(75_500);
  });

  it('时间缺失或倒挂返回 null', () => {
    expect(backgroundTaskDurationMs(task({ startedAt: '' }), now)).toBeNull();
    expect(
      backgroundTaskDurationMs(
        task({ running: false, startedAt: '2026-12-03T10:05:00Z', finishedAt: '2026-12-03T10:00:00Z' }),
        now,
      ),
    ).toBeNull();
    expect(
      backgroundTaskDurationMs(
        task({ running: false, startedAt: '2026-12-03T10:00:00Z', finishedAt: undefined }),
        now,
      ),
    ).toBeNull();
  });
});

describe('backgroundOutputText', () => {
  it('去掉 ANSI 与回车换行，并收敛末尾空行', () => {
    expect(backgroundOutputText('\u001b[31merror\u001b[0m\r\nline2\n\n\n')).toBe(
      'error\nline2',
    );
  });

  it('空输出返回空串', () => {
    expect(backgroundOutputText('')).toBe('');
    expect(backgroundOutputText('\n\n')).toBe('');
  });
});

describe('runningBackgroundTaskCount', () => {
  it('只数运行中的任务', () => {
    expect(
      runningBackgroundTaskCount([
        task({ id: 'a' }),
        task({ id: 'b', running: false, finishedAt: '2026-12-03T10:01:00Z' }),
        task({ id: 'c' }),
      ]),
    ).toBe(2);
    expect(runningBackgroundTaskCount([])).toBe(0);
  });
});
