import { describe, expect, it } from 'vitest';

import type { Automation, AutomationRun } from '../api/types';
import {
  automationCanRun,
  automationCanToggle,
  automationStatusLabel,
  automationSubtitle,
  formatAutomationSchedule,
  formatAutomationTime,
  formatRunOutcome,
  formatRunSummary,
  formatRunTrigger,
} from './automations';

function auto(overrides: Partial<Automation> = {}): Automation {
  return {
    id: 'auto_1',
    title: '每日整理',
    prompt: '整理今天的对话',
    recurring: true,
    run_count: 0,
    scheduled_run_count: 0,
    enabled: true,
    status: 'active',
    next_run: '0001-01-01T00:00:00Z',
    running: false,
    created_at: '2026-11-30T00:00:00Z',
    updated_at: '2026-11-30T00:00:00Z',
    ...overrides,
  };
}

function run(overrides: Partial<AutomationRun> = {}): AutomationRun {
  return {
    run_id: 'run_1',
    automation_id: 'auto_1',
    trigger: 'schedule',
    dispatch_status: 'dispatched',
    outcome: 'succeeded',
    attempts: 1,
    created_at: '2026-11-30T00:00:00Z',
    updated_at: '2026-11-30T00:00:00Z',
    ...overrides,
  };
}

describe('automationStatusLabel', () => {
  it('running 优先于生命周期状态', () => {
    expect(automationStatusLabel(auto({ running: true, status: 'active' }))).toBe('执行中');
    expect(automationStatusLabel(auto({ status: 'paused' }))).toBe('已暂停');
    expect(automationStatusLabel(auto({ status: 'completed' }))).toBe('已完成');
    expect(automationStatusLabel(auto({ status: 'failed' }))).toBe('失败');
    expect(automationStatusLabel(auto({ status: 'active' }))).toBe('启用');
  });
});

describe('formatAutomationSchedule', () => {
  it('daily / weekly / monthly / hourly 规则', () => {
    expect(
      formatAutomationSchedule(
        auto({
          schedule_rule: { unit: 'daily', interval: 1, hour: 9, minute: 0, anchor_at: 0 },
        }),
      ),
    ).toBe('每天 09:00');

    expect(
      formatAutomationSchedule(
        auto({
          schedule_rule: {
            unit: 'weekly',
            interval: 1,
            hour: 9,
            minute: 30,
            anchor_at: 0,
            weekdays: [3, 1],
          },
        }),
      ),
    ).toBe('每周一、三 09:30');

    expect(
      formatAutomationSchedule(
        auto({
          schedule_rule: {
            unit: 'monthly',
            interval: 1,
            hour: 8,
            minute: 5,
            anchor_at: 0,
            month_days: [1, 15],
          },
        }),
      ),
    ).toBe('每月 1、15 日 08:05');

    expect(
      formatAutomationSchedule(
        auto({
          schedule_rule: { unit: 'hourly', interval: 2, hour: 0, minute: 30, anchor_at: 0 },
        }),
      ),
    ).toBe('每 2 小时第 30 分');
  });

  it('cron / 一次性 / 旧 interval_minutes 都能读', () => {
    expect(formatAutomationSchedule(auto({ cron: '0 9 * * 1-5' }))).toBe('Cron 0 9 * * 1-5');
    expect(formatAutomationSchedule(auto({ recurring: false }))).toBe('一次性');
    expect(formatAutomationSchedule(auto({ interval_minutes: 120 }))).toBe('每 2 小时');
  });
});

describe('时间与副标题', () => {
  it('Go 零值时间不显示', () => {
    expect(formatAutomationTime('0001-01-01T00:00:00Z')).toBe('');
    expect(formatAutomationTime('')).toBe('');
    expect(formatAutomationTime(null)).toBe('');
  });

  it('本地时间格式为 YYYY-MM-DD HH:mm', () => {
    const iso = new Date(2026, 11, 2, 9, 5).toISOString();
    expect(formatAutomationTime(iso)).toBe('2026-12-02 09:05');
  });

  it('副标题带调度、下次、上次与运行次数', () => {
    const next = new Date(2026, 11, 2, 9, 5).toISOString();
    const last = new Date(2026, 11, 1, 9, 5).toISOString();
    expect(
      automationSubtitle(
        auto({
          schedule_rule: { unit: 'daily', interval: 1, hour: 9, minute: 5, anchor_at: 0 },
          next_run: next,
          last_run: last,
          run_count: 3,
          workspace_path: '/repo/CoFellow',
        }),
      ),
    ).toBe(
      '每天 09:05 · 工作区 CoFellow · 下次 2026-12-02 09:05 · 上次 2026-12-01 09:05 · 已运行 3 次',
    );
  });
});

describe('操作门槛与历史文案', () => {
  it('只有 active/paused 能暂停/恢复，执行中不能再次触发', () => {
    expect(automationCanToggle(auto({ status: 'active' }))).toBe(true);
    expect(automationCanToggle(auto({ status: 'paused' }))).toBe(true);
    expect(automationCanToggle(auto({ status: 'completed' }))).toBe(false);
    expect(automationCanRun(auto({ running: true }))).toBe(false);
    expect(automationCanRun(auto({ running: false }))).toBe(true);
    expect(automationCanRun(auto({ status: 'completed' }))).toBe(false);
    expect(automationCanRun(auto({ status: 'failed' }))).toBe(false);
  });

  it('历史文案区分手动/定时、成功/失败/跳过/派发失败', () => {
    expect(formatRunTrigger(run())).toBe('定时');
    expect(formatRunTrigger(run({ trigger: 'manual' }))).toBe('手动');
    expect(formatRunOutcome(run())).toBe('成功');
    expect(formatRunOutcome(run({ outcome: 'failed' }))).toBe('失败');
    expect(formatRunOutcome(run({ outcome: '', dispatch_status: 'skipped' }))).toBe('已跳过');
    expect(formatRunOutcome(run({ outcome: '', dispatch_status: 'failed_to_dispatch' }))).toBe(
      '派发失败',
    );
    expect(formatRunSummary(run({ attempts: 2 }))).toContain('重试 2 次');
  });
});
