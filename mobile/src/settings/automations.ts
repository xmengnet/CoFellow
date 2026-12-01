// 自动化任务的展示规则（纯函数）。
//
// 手机端只做「看一眼 + 暂停/恢复 + 立即运行 + 历史」，不编辑调度规则；
// 但列表必须把 cron / ScheduleRule / 一次性任务讲清楚，否则用户不知道
// 这条任务到底什么时候跑。这里集中处理，页面只负责排版。

import type { Automation, AutomationRun, AutomationScheduleRule } from '../api/types';

const WEEKDAY_LABELS = ['日', '一', '二', '三', '四', '五', '六'];

export type AutomationTone = 'running' | 'active' | 'paused' | 'done' | 'failed';

/** automationStatusLabel 列表状态文案；running 优先于生命周期状态。 */
export function automationStatusLabel(a: Automation): string {
  if (a.running) return '执行中';
  switch (a.status) {
    case 'active':
      return '启用';
    case 'paused':
      return '已暂停';
    case 'completed':
      return '已完成';
    case 'failed':
      return '失败';
    default:
      return a.status || '未知';
  }
}

/** automationTone 给页面选状态色：运行中>失败>完成>暂停>启用。 */
export function automationTone(a: Automation): AutomationTone {
  if (a.running) return 'running';
  if (a.status === 'failed') return 'failed';
  if (a.status === 'completed') return 'done';
  if (a.status === 'paused') return 'paused';
  return 'active';
}

/** formatAutomationSchedule 把调度定义折成一句人读文案。 */
export function formatAutomationSchedule(a: Automation): string {
  if (a.schedule_rule) return formatScheduleRule(a.schedule_rule);
  if (a.cron?.trim()) return `Cron ${a.cron.trim()}`;
  if (a.recurring) {
    const minutes = a.interval_minutes ?? 0;
    if (minutes > 0) return `每 ${formatMinutes(minutes)}`;
    return '周期任务';
  }
  return '一次性';
}

function formatScheduleRule(rule: AutomationScheduleRule): string {
  const interval = Math.max(1, rule.interval || 1);
  const time = `${pad(rule.hour)}:${pad(rule.minute)}`;
  switch (rule.unit) {
    case 'minute':
      return interval === 1 ? '每分钟' : `每 ${interval} 分钟`;
    case 'hourly':
      return interval === 1 ? `每小时第 ${rule.minute} 分` : `每 ${interval} 小时第 ${rule.minute} 分`;
    case 'daily':
      return interval === 1 ? `每天 ${time}` : `每 ${interval} 天 ${time}`;
    case 'weekly': {
      const days = (rule.weekdays ?? [])
        .filter((d) => d >= 0 && d <= 6)
        .sort((a, b) => a - b)
        .map((d) => WEEKDAY_LABELS[d])
        .join('、');
      const base = interval === 1 ? '每周' : `每 ${interval} 周`;
      return days ? `${base}${days} ${time}` : `${base} ${time}`;
    }
    case 'monthly': {
      const days = (rule.month_days ?? []).filter((d) => d >= 1 && d <= 31).join('、');
      const base = interval === 1 ? '每月' : `每 ${interval} 个月`;
      return days ? `${base} ${days} 日 ${time}` : `${base} ${time}`;
    }
    case 'yearly': {
      const months = (rule.months ?? []).filter((m) => m >= 1 && m <= 12).join('、');
      const days = (rule.month_days ?? []).filter((d) => d >= 1 && d <= 31).join('、');
      if (months && days) return `每年 ${months} 月 ${days} 日 ${time}`;
      if (months) return `每年 ${months} 月 ${time}`;
      return `每年 ${time}`;
    }
    default:
      return `每 ${interval} ${rule.unit}`;
  }
}

function formatMinutes(total: number): string {
  if (total % 1440 === 0) return `${total / 1440} 天`;
  if (total % 60 === 0) return `${total / 60} 小时`;
  if (total > 60) return `${Math.floor(total / 60)} 小时 ${total % 60} 分钟`;
  return `${total} 分钟`;
}

/**
 * formatAutomationTime 把 RFC3339 转成本地 `YYYY-MM-DD HH:mm`。
 *
 * Go 的零值时间会序列化成 `0001-01-01T00:00:00Z`；这类值必须当成空，
 * 否则列表会显示「1 年 1 月 1 日」。
 */
export function formatAutomationTime(iso?: string | null): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime()) || d.getFullYear() <= 1) return '';
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(
    d.getMinutes(),
  )}`;
}

/** automationNextRunLabel 下次运行文案；零值时不伪造时间。 */
export function automationNextRunLabel(a: Automation): string {
  return formatAutomationTime(a.next_run);
}

/** automationSubtitle 列表第二行：调度 + 下次/上次 + 已运行次数。 */
export function automationSubtitle(a: Automation): string {
  const parts = [formatAutomationSchedule(a)];
  const workspace = workspaceName(a.workspace_path);
  if (workspace) parts.push(workspace);
  const next = automationNextRunLabel(a);
  if (next && a.status === 'active') parts.push(`下次 ${next}`);
  const last = formatAutomationTime(a.last_run);
  if (last) parts.push(`上次 ${last}`);
  if (a.run_count > 0) parts.push(`已运行 ${a.run_count} 次`);
  return parts.join(' · ');
}

function workspaceName(path?: string): string {
  const parts = (path ?? '').split(/[\\/]/).filter(Boolean);
  return parts.length ? `工作区 ${parts[parts.length - 1]}` : '';
}

/** automationCanToggle 只有 active/paused 允许暂停/恢复。 */
export function automationCanToggle(a: Automation): boolean {
  return a.status === 'active' || a.status === 'paused';
}

/**
 * automationCanRun 只有 active/paused 能手动触发。
 *
 * 服务端 RunNow 对 completed/failed 返回 ErrInvalidLifecycle，且 running 时
 * 单飞锁会拒绝；UI 先按同一口径隐藏按钮，避免点下去只看到一条错误。
 */
export function automationCanRun(a: Automation): boolean {
  return !a.running && (a.status === 'active' || a.status === 'paused');
}

/** formatRunTrigger 触发来源。 */
export function formatRunTrigger(run: AutomationRun): string {
  return run.trigger === 'manual' ? '手动' : '定时';
}

/** formatRunOutcome 单次运行的终态；派发失败与跳过优先于 outcome。 */
export function formatRunOutcome(run: AutomationRun): string {
  switch (run.outcome) {
    case 'running':
      return '执行中';
    case 'succeeded':
      return '成功';
    case 'failed':
      return '失败';
    case 'stopped':
      return '已停止';
    default:
      break;
  }
  switch (run.dispatch_status) {
    case 'failed_to_dispatch':
      return '派发失败';
    case 'skipped':
      return '已跳过';
    case 'claimed':
      return '已认领';
    default:
      return '等待执行';
  }
}

/** formatRunSummary 历史行的一行摘要。 */
export function formatRunSummary(run: AutomationRun): string {
  const parts = [formatRunTrigger(run), formatRunOutcome(run)];
  const at = formatAutomationTime(run.created_at);
  if (at) parts.push(at);
  if (run.attempts > 1) parts.push(`重试 ${run.attempts} 次`);
  return parts.join(' · ');
}

/** runPreview 历史详情里的正文/错误摘要。 */
export function runPreview(run: AutomationRun): string {
  const text = (run.error || run.output || '').trim();
  if (!text) return '';
  return text.length > 400 ? `${text.slice(0, 400)}…` : text;
}

function pad(n: number): string {
  return String(Math.trunc(n)).padStart(2, '0');
}
