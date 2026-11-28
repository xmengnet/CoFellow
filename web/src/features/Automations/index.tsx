import React, { useEffect, useMemo, useState } from 'react';
import {
  CalendarClock,
  ChevronDown,
  ChevronRight,
  Loader2,
  Pause,
  Play,
  Plus,
  RefreshCw,
  Trash2,
  X,
} from 'lucide-react';
import { api } from '../../services/api';
import { AutomationCreateOptions, AutomationItem, AutomationStatus } from '../../types';

const STATUS_META: Record<AutomationStatus, { label: string; color: string; bg: string }> = {
  active: { label: '运行中', color: 'var(--color-success)', bg: 'var(--color-success-bg)' },
  paused: { label: '已暂停', color: 'var(--color-warning)', bg: 'var(--color-warning-bg)' },
  completed: { label: '已完成', color: 'var(--color-text-secondary)', bg: 'var(--color-bg-container-secondary)' },
  failed: { label: '失败', color: 'var(--color-error)', bg: 'var(--color-error-bg)' },
};

function formatDateTime(value?: string | null): string {
  if (!value) return '—';
  const d = new Date(value);
  if (Number.isNaN(d.getTime()) || d.getFullYear() < 2000) return '—';
  return `${d.getMonth() + 1}/${d.getDate()} ${String(d.getHours()).padStart(2, '0')}:${String(
    d.getMinutes()
  ).padStart(2, '0')}`;
}

function describeSchedule(item: AutomationItem): string {
  if (item.cron) return `Cron: ${item.cron}`;
  if (item.recurring && item.interval_minutes) {
    const minutes = item.interval_minutes;
    if (minutes % 1440 === 0) return `每 ${minutes / 1440} 天`;
    if (minutes % 60 === 0) return `每 ${minutes / 60} 小时`;
    return `每 ${minutes} 分钟`;
  }
  if (item.delay_minutes) return `延迟 ${item.delay_minutes} 分钟后执行一次`;
  return item.recurring ? '周期执行' : '一次性执行';
}

export const AutomationsView: React.FC = () => {
  const [items, setItems] = useState<AutomationItem[]>([]);
  const [loading, setLoading] = useState<boolean>(true);
  const [error, setError] = useState<string | null>(null);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [expandedId, setExpandedId] = useState<string | null>(null);
  const [createOpen, setCreateOpen] = useState<boolean>(false);

  const load = async () => {
    setLoading(true);
    setError(null);
    try {
      const list = await api.getAutomations();
      setItems(list);
    } catch (err: any) {
      setError(err.message || '加载自动化任务失败');
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    load();
  }, []);

  const sorted = useMemo(() => {
    const order: Record<AutomationStatus, number> = { active: 0, paused: 1, failed: 2, completed: 3 };
    return [...items].sort((a, b) => {
      const diff = (order[a.status] ?? 9) - (order[b.status] ?? 9);
      if (diff !== 0) return diff;
      return new Date(b.created_at).getTime() - new Date(a.created_at).getTime();
    });
  }, [items]);

  const handleToggle = async (item: AutomationItem) => {
    setBusyId(item.id);
    try {
      const res = await api.toggleAutomation(item.id);
      setItems((prev) =>
        prev.map((it) => (it.id === item.id ? { ...it, status: res.status } : it))
      );
    } catch (err: any) {
      setError(err.message || '切换任务状态失败');
    } finally {
      setBusyId(null);
    }
  };

  const handleDelete = async (item: AutomationItem) => {
    if (!confirm(`确定删除自动化任务「${item.title}」吗？`)) return;
    setBusyId(item.id);
    try {
      await api.deleteAutomation(item.id);
      setItems((prev) => prev.filter((it) => it.id !== item.id));
    } catch (err: any) {
      setError(err.message || '删除任务失败');
    } finally {
      setBusyId(null);
    }
  };

  const activeCount = items.filter((i) => i.status === 'active').length;

  return (
    <div
      style={{
        flex: 1,
        height: '100%',
        overflowY: 'auto',
        backgroundColor: 'transparent',
      }}
    >
      <div
        style={{
          padding: '20px 24px 16px 24px',
          borderBottom: '1px solid var(--color-border-secondary)',
          backgroundColor: 'transparent',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          gap: 12,
          flexWrap: 'wrap',
        }}
      >
        <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
          <div
            style={{
              width: 32,
              height: 32,
              borderRadius: 'var(--radius-sm)',
              backgroundColor: 'var(--color-fill-tertiary)',
              color: 'var(--color-text-secondary)',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
            }}
          >
            <CalendarClock size={17} />
          </div>
          <div>
            <div style={{ fontSize: 20, fontWeight: 600 }}>计划与自动化</div>
            <div style={{ fontSize: 12, color: 'var(--color-text-tertiary)' }}>
              {items.length} 个任务 · {activeCount} 个运行中
            </div>
          </div>
        </div>

        <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
          <button
            onClick={load}
            disabled={loading}
            title="刷新"
            style={{
              width: 28,
              height: 28,
              borderRadius: 'var(--radius-sm)',
              border: '1px solid var(--color-border-secondary)',
              color: 'var(--color-text-secondary)',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
            }}
          >
            <RefreshCw size={13} className={loading ? 'animate-spin' : ''} />
          </button>
          <button
            onClick={() => setCreateOpen(true)}
            style={{
              display: 'inline-flex',
              alignItems: 'center',
              gap: 5,
              padding: '6px 12px',
              borderRadius: 'var(--radius-sm)',
              backgroundColor: 'var(--color-primary)',
              color: 'var(--color-primary-foreground)',
              fontSize: 12,
              fontWeight: 500,
            }}
          >
            <Plus size={14} />
            新建任务
          </button>
        </div>
      </div>

      <div style={{ maxWidth: 1000, margin: '0 auto', padding: '22px 28px 48px 28px' }}>
        {error && (
          <div
            style={{
              padding: '10px 14px',
              marginBottom: 14,
              borderRadius: 'var(--radius-md)',
              backgroundColor: 'var(--color-error-bg)',
              color: 'var(--color-error)',
              fontSize: 12,
            }}
          >
            {error}
          </div>
        )}

        {loading && items.length === 0 && (
          <div style={{ padding: '48px 0', textAlign: 'center', color: 'var(--color-text-tertiary)', fontSize: 14 }}>
            正在加载自动化任务...
          </div>
        )}

        {!loading && items.length === 0 && (
          <div
            style={{
              padding: '56px 24px',
              textAlign: 'center',
              borderRadius: 'var(--radius-md)',
              backgroundColor: 'var(--color-bg-container)',
              border: '1px dashed var(--color-border)',
            }}
          >
            <div
              style={{
                width: 46,
                height: 46,
                borderRadius: 'var(--radius-md)',
                backgroundColor: 'var(--color-primary-bg)',
                color: 'var(--color-primary)',
                display: 'inline-flex',
                alignItems: 'center',
                justifyContent: 'center',
                marginBottom: 12,
              }}
            >
              <CalendarClock size={22} />
            </div>
            <div style={{ fontSize: 14, fontWeight: 600, marginBottom: 6 }}>还没有自动化任务</div>
            <div style={{ fontSize: 12, color: 'var(--color-text-secondary)', marginBottom: 16 }}>
              让 Agent 在指定时间或周期自动执行提示词，例如每日代码检查、定时周报。
            </div>
            <button
              onClick={() => setCreateOpen(true)}
              style={{
                display: 'inline-flex',
                alignItems: 'center',
                gap: 5,
                padding: '7px 14px',
                borderRadius: 'var(--radius-sm)',
                backgroundColor: 'var(--color-primary)',
                color: 'var(--color-primary-foreground)',
                fontSize: 12,
                fontWeight: 500,
              }}
            >
              <Plus size={14} />
              创建第一个任务
            </button>
          </div>
        )}

        <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
          {sorted.map((item) => {
            const meta = STATUS_META[item.status] || STATUS_META.paused;
            const expanded = expandedId === item.id;
            const busy = busyId === item.id;

            return (
              <div
                key={item.id}
                style={{
                  padding: '14px 16px',
                  borderRadius: 'var(--radius-md)',
                  backgroundColor: 'var(--color-bg-container)',
                  border: '1px solid var(--color-border-secondary)',
                  boxShadow: 'none',
                }}
              >
                <div style={{ display: 'flex', alignItems: 'flex-start', justifyContent: 'space-between', gap: 12 }}>
                  <div style={{ minWidth: 0, flex: 1 }}>
                    <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                      <span style={{ fontSize: 14, fontWeight: 600 }}>{item.title}</span>
                      <span
                        style={{
                          fontSize: 11,
                          fontWeight: 600,
                          padding: '1px 7px',
                          borderRadius: 'var(--radius-full)',
                          color: meta.color,
                          backgroundColor: meta.bg,
                        }}
                      >
                        {meta.label}
                      </span>
                      <span
                        style={{
                          fontSize: 11,
                          color: 'var(--color-text-tertiary)',
                          padding: '1px 6px',
                          borderRadius: 'var(--radius-xs)',
                          backgroundColor: 'var(--color-bg-container-secondary)',
                        }}
                      >
                        {describeSchedule(item)}
                      </span>
                      {item.max_runs ? (
                        <span style={{ fontSize: 11, color: 'var(--color-text-tertiary)' }}>
                          {item.run_count}/{item.max_runs} 次
                        </span>
                      ) : (
                        <span style={{ fontSize: 11, color: 'var(--color-text-tertiary)' }}>
                          已执行 {item.run_count} 次
                        </span>
                      )}
                    </div>

                    <div
                      style={{
                        marginTop: 6,
                        fontSize: 12,
                        color: 'var(--color-text-secondary)',
                        whiteSpace: 'pre-wrap',
                        overflow: 'hidden',
                        display: '-webkit-box',
                        WebkitLineClamp: expanded ? undefined : 2,
                        WebkitBoxOrient: 'vertical',
                      }}
                    >
                      {item.prompt}
                    </div>

                    <div
                      style={{
                        marginTop: 8,
                        display: 'flex',
                        gap: 14,
                        flexWrap: 'wrap',
                        fontSize: 11,
                        color: 'var(--color-text-tertiary)',
                      }}
                    >
                      <span>下次: {formatDateTime(item.next_run)}</span>
                      <span>上次: {formatDateTime(item.last_run)}</span>
                      {item.workspace_path && (
                        <span style={{ fontFamily: 'var(--font-mono)' }}>
                          {item.workspace_path.split('/').slice(-2).join('/')}
                        </span>
                      )}
                      {item.permission_mode && <span>权限: {item.permission_mode}</span>}
                    </div>
                  </div>

                  <div style={{ display: 'flex', alignItems: 'center', gap: 4, flexShrink: 0 }}>
                    <button
                      onClick={() => handleToggle(item)}
                      disabled={busy}
                      title={item.status === 'active' ? '暂停任务' : '启用任务'}
                      style={{
                        width: 28,
                        height: 28,
                        borderRadius: 'var(--radius-sm)',
                        border: '1px solid var(--color-border-secondary)',
                        color: item.status === 'active' ? 'var(--color-warning)' : 'var(--color-success)',
                        display: 'flex',
                        alignItems: 'center',
                        justifyContent: 'center',
                      }}
                    >
                      {busy ? (
                        <Loader2 size={13} className="animate-spin" />
                      ) : item.status === 'active' ? (
                        <Pause size={13} />
                      ) : (
                        <Play size={13} />
                      )}
                    </button>

                    <button
                      onClick={() => setExpandedId(expanded ? null : item.id)}
                      title={expanded ? '收起执行结果' : '查看执行结果'}
                      style={{
                        width: 28,
                        height: 28,
                        borderRadius: 'var(--radius-sm)',
                        border: '1px solid var(--color-border-secondary)',
                        color: 'var(--color-text-secondary)',
                        display: 'flex',
                        alignItems: 'center',
                        justifyContent: 'center',
                      }}
                    >
                      {expanded ? <ChevronDown size={13} /> : <ChevronRight size={13} />}
                    </button>

                    <button
                      onClick={() => handleDelete(item)}
                      disabled={busy}
                      title="删除任务"
                      style={{
                        width: 28,
                        height: 28,
                        borderRadius: 'var(--radius-sm)',
                        border: '1px solid var(--color-border-secondary)',
                        color: 'var(--color-error)',
                        display: 'flex',
                        alignItems: 'center',
                        justifyContent: 'center',
                      }}
                    >
                      <Trash2 size={13} />
                    </button>
                  </div>
                </div>

                {expanded && (
                  <div
                    style={{
                      marginTop: 12,
                      paddingTop: 10,
                      borderTop: '1px solid var(--color-border-secondary)',
                      display: 'flex',
                      flexDirection: 'column',
                      gap: 8,
                    }}
                  >
                    <div>
                      <div style={{ fontSize: 11, fontWeight: 600, color: 'var(--color-text-tertiary)', marginBottom: 4 }}>
                        完整提示词
                      </div>
                      <pre
                        style={{
                          margin: 0,
                          padding: '8px 10px',
                          borderRadius: 'var(--radius-xs)',
                          backgroundColor: 'var(--color-bg-container-secondary)',
                          border: '1px solid var(--color-border-secondary)',
                          fontSize: 12,
                          fontFamily: 'var(--font-mono)',
                          whiteSpace: 'pre-wrap',
                          maxHeight: 160,
                          overflowY: 'auto',
                        }}
                      >
                        {item.prompt}
                      </pre>
                    </div>

                    {item.last_error && (
                      <div>
                        <div style={{ fontSize: 11, fontWeight: 600, color: 'var(--color-error)', marginBottom: 4 }}>
                          最近错误
                        </div>
                        <pre
                          style={{
                            margin: 0,
                            padding: '8px 10px',
                            borderRadius: 'var(--radius-xs)',
                            backgroundColor: 'var(--color-error-bg)',
                            color: 'var(--color-error)',
                            fontSize: 12,
                            fontFamily: 'var(--font-mono)',
                            whiteSpace: 'pre-wrap',
                            maxHeight: 160,
                            overflowY: 'auto',
                          }}
                        >
                          {item.last_error}
                        </pre>
                      </div>
                    )}

                    {item.last_output && (
                      <div>
                        <div style={{ fontSize: 11, fontWeight: 600, color: 'var(--color-text-tertiary)', marginBottom: 4 }}>
                          最近输出
                        </div>
                        <pre
                          style={{
                            margin: 0,
                            padding: '8px 10px',
                            borderRadius: 'var(--radius-xs)',
                            backgroundColor: 'var(--color-bg-container-secondary)',
                            border: '1px solid var(--color-border-secondary)',
                            fontSize: 12,
                            fontFamily: 'var(--font-mono)',
                            whiteSpace: 'pre-wrap',
                            maxHeight: 220,
                            overflowY: 'auto',
                          }}
                        >
                          {item.last_output}
                        </pre>
                      </div>
                    )}

                    {!item.last_output && !item.last_error && (
                      <div style={{ fontSize: 12, color: 'var(--color-text-tertiary)' }}>
                        该任务尚未产生执行结果。
                      </div>
                    )}
                  </div>
                )}
              </div>
            );
          })}
        </div>
      </div>

      {createOpen && (
        <CreateAutomationModal
          onClose={() => setCreateOpen(false)}
          onCreated={(item) => {
            setItems((prev) => [item, ...prev]);
            setCreateOpen(false);
          }}
        />
      )}
    </div>
  );
};

const CreateAutomationModal: React.FC<{
  onClose: () => void;
  onCreated: (item: AutomationItem) => void;
}> = ({ onClose, onCreated }) => {
  const [title, setTitle] = useState('');
  const [prompt, setPrompt] = useState('');
  const [recurring, setRecurring] = useState(true);
  const [intervalMinutes, setIntervalMinutes] = useState(1440);
  const [maxRuns, setMaxRuns] = useState(0);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const submit = async () => {
    if (!title.trim() || !prompt.trim()) {
      setError('任务标题与提示词不能为空');
      return;
    }
    setSubmitting(true);
    setError(null);
    // 周期执行发 interval_unit + interval（后端 createAutomationRequest 只认这一对，
    // internal/web/handlers_automation.go:19-32）；延迟一次发 delay_minutes。
    // 权限模式不在这里传：它是授权边界，服务端从目标会话或全局配置注入
    // （见 web/src/types/index.ts 对 AutomationCreateOptions 的说明）。
    const opts: AutomationCreateOptions = recurring
      ? {
          title: title.trim(),
          prompt: prompt.trim(),
          recurring: true,
          interval_unit: 'minute',
          interval: intervalMinutes,
          max_runs: maxRuns,
        }
      : {
          title: title.trim(),
          prompt: prompt.trim(),
          recurring: false,
          delay_minutes: intervalMinutes,
          // 一次性任务跑完就结束，max_runs 对它没有意义，不传。
        };
    try {
      const item = await api.createAutomation(opts);
      onCreated(item);
    } catch (err: any) {
      setError(err.message || '创建任务失败');
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div
      onClick={onClose}
      style={{
        position: 'fixed',
        inset: 0,
        backgroundColor: 'rgba(2, 6, 23, 0.55)',
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'center',
        zIndex: 200,
        padding: 20,
      }}
    >
      <div
        onClick={(e) => e.stopPropagation()}
        style={{
          width: '100%',
          maxWidth: 560,
          borderRadius: 'var(--radius-lg)',
          backgroundColor: 'var(--color-bg-elevated)',
          border: '1px solid var(--color-border-secondary)',
          boxShadow: 'var(--shadow-lg)',
          padding: 20,
        }}
      >
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: 14 }}>
          <div style={{ fontSize: 14, fontWeight: 600 }}>新建自动化任务</div>
          <button
            onClick={onClose}
            style={{
              width: 26,
              height: 26,
              borderRadius: 'var(--radius-xs)',
              color: 'var(--color-text-tertiary)',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
            }}
          >
            <X size={15} />
          </button>
        </div>

        <Field label="任务标题">
          <input
            value={title}
            onChange={(e) => setTitle(e.target.value)}
            placeholder="例如：每日依赖安全检查"
            style={inputStyle}
          />
        </Field>

        <Field label="执行提示词">
          <textarea
            value={prompt}
            onChange={(e) => setPrompt(e.target.value)}
            placeholder="Agent 到点后会执行的完整指令..."
            rows={4}
            style={{ ...inputStyle, resize: 'vertical', lineHeight: 1.55 }}
          />
        </Field>

        <div style={{ display: 'flex', gap: 12, flexWrap: 'wrap' }}>
          <Field label="调度方式" style={{ flex: 1, minWidth: 140 }}>
            <div style={{ display: 'flex', gap: 4 }}>
              <ModeButton active={recurring} onClick={() => setRecurring(true)} label="周期执行" />
              <ModeButton active={!recurring} onClick={() => setRecurring(false)} label="延迟一次" />
            </div>
          </Field>

          <Field label={recurring ? '间隔(分钟)' : '延迟(分钟)'} style={{ flex: 1, minWidth: 120 }}>
            <input
              type="number"
              value={intervalMinutes}
              min={1}
              onChange={(e) => setIntervalMinutes(Math.max(1, Number(e.target.value) || 1))}
              style={inputStyle}
            />
          </Field>

          {/* 最大次数只对周期任务有意义：一次性任务跑完即结束。 */}
          {recurring && (
            <Field label="最大次数 (0=不限)" style={{ flex: 1, minWidth: 120 }}>
              <input
                type="number"
                value={maxRuns}
                min={0}
                onChange={(e) => setMaxRuns(Math.max(0, Number(e.target.value) || 0))}
                style={inputStyle}
              />
            </Field>
          )}
        </div>

        <Field label="权限模式">
          <div style={{ fontSize: 12, color: 'var(--color-text-tertiary)', lineHeight: 1.6 }}>
            由服务端按目标会话或全局配置决定，不在此处设置。
          </div>
        </Field>

        {error && (
          <div style={{ fontSize: 12, color: 'var(--color-error)', marginBottom: 10 }}>{error}</div>
        )}

        <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8, marginTop: 6 }}>
          <button
            onClick={onClose}
            style={{
              padding: '7px 14px',
              borderRadius: 'var(--radius-sm)',
              border: '1px solid var(--color-border-secondary)',
              backgroundColor: 'var(--color-bg-container-secondary)',
              fontSize: 12,
              color: 'var(--color-text-secondary)',
            }}
          >
            取消
          </button>
          <button
            onClick={submit}
            disabled={submitting}
            style={{
              display: 'inline-flex',
              alignItems: 'center',
              gap: 5,
              padding: '7px 16px',
              borderRadius: 'var(--radius-sm)',
              backgroundColor: 'var(--color-primary)',
              color: 'var(--color-primary-foreground)',
              fontSize: 12,
              fontWeight: 500,
            }}
          >
            {submitting && <Loader2 size={13} className="animate-spin" />}
            创建任务
          </button>
        </div>
      </div>
    </div>
  );
};

const inputStyle: React.CSSProperties = {
  width: '100%',
  padding: '7px 10px',
  borderRadius: 'var(--radius-sm)',
  border: '1px solid var(--color-border-secondary)',
  backgroundColor: 'var(--color-bg-container-secondary)',
  fontSize: 12,
  color: 'var(--color-text)',
};

const Field: React.FC<{ label: string; children: React.ReactNode; style?: React.CSSProperties }> = ({
  label,
  children,
  style,
}) => (
  <div style={{ marginBottom: 12, ...style }}>
    <div style={{ fontSize: 11, fontWeight: 600, color: 'var(--color-text-tertiary)', marginBottom: 5 }}>
      {label}
    </div>
    {children}
  </div>
);

const ModeButton: React.FC<{ active: boolean; onClick: () => void; label: string }> = ({
  active,
  onClick,
  label,
}) => (
  <button
    onClick={onClick}
    style={{
      padding: '5px 11px',
      borderRadius: 'var(--radius-sm)',
      fontSize: 12,
      border: `1px solid ${active ? 'var(--color-primary)' : 'var(--color-border)'}`,
      backgroundColor: active ? 'var(--color-primary-bg)' : 'var(--color-bg-container-secondary)',
      color: active ? 'var(--color-primary)' : 'var(--color-text-secondary)',
      fontWeight: active ? 600 : 400,
    }}
  >
    {label}
  </button>
);