import React, { useEffect, useMemo, useState } from 'react';
import {
  Activity,
  BarChart3,
  Coins,
  Flame,
  RefreshCw,
  Terminal,
  Zap,
} from 'lucide-react';
import { api } from '../../services/api';
import { UsageSnapshot } from '../../types';

type RangeKey = '7d' | '30d' | 'all';

const RANGE_LABELS: Array<{ key: RangeKey; label: string }> = [
  { key: '7d', label: '近 7 天' },
  { key: '30d', label: '近 30 天' },
  { key: 'all', label: '全部' },
];

// 千分位与 K/M 缩写
function formatNumber(n?: number): string {
  if (!n) return '0';
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}K`;
  return String(n);
}

function formatPercent(v?: number): string {
  if (!v || v <= 0) return '0%';
  return `${(v * 100).toFixed(1)}%`;
}

function formatDuration(ms?: number): string {
  if (!ms || ms <= 0) return '0s';
  if (ms >= 60_000) return `${(ms / 60_000).toFixed(1)}min`;
  return `${(ms / 1000).toFixed(1)}s`;
}

export const UsageView: React.FC = () => {
  const [range, setRange] = useState<RangeKey>('7d');
  const [snapshot, setSnapshot] = useState<UsageSnapshot | null>(null);
  const [loading, setLoading] = useState<boolean>(true);
  const [error, setError] = useState<string | null>(null);

  const load = async (r: RangeKey) => {
    setLoading(true);
    setError(null);
    try {
      const data = await api.getUsage(r);
      setSnapshot(data);
    } catch (err: any) {
      setError(err.message || '加载使用统计失败');
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    load(range);
  }, [range]);

  // 热力图按周排列（每列 7 天）
  const weeks = useMemo(() => snapshot?.heatmap?.weeks || [], [snapshot]);

  const maxModelTokens = useMemo(() => {
    const list = snapshot?.models || [];
    return list.reduce((acc, m) => Math.max(acc, m.tokens), 0);
  }, [snapshot]);

  const summary = snapshot?.summary;

  return (
    <div
      style={{
        flex: 1,
        height: '100%',
        overflowY: 'auto',
        backgroundColor: 'transparent',
      }}
    >
      {/* 页头 */}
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
            <BarChart3 size={17} />
          </div>
          <div>
            <div style={{ fontSize: 20, fontWeight: 600 }}>使用统计</div>
            <div style={{ fontSize: 12, color: 'var(--color-text-tertiary)' }}>
              逐轮 Token 消耗、模型分布与工具调用效率
              {snapshot?.timeZone ? ` · ${snapshot.timeZone}` : ''}
            </div>
          </div>
        </div>

        <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
          <div
            style={{
              display: 'flex',
              gap: 2,
              padding: 2,
              borderRadius: 'var(--radius-sm)',
              backgroundColor: 'var(--color-bg-container-secondary)',
              border: '1px solid var(--color-border-secondary)',
            }}
          >
            {RANGE_LABELS.map((item) => {
              const active = item.key === range;
              return (
                <button
                  key={item.key}
                  onClick={() => setRange(item.key)}
                  style={{
                    padding: '4px 10px',
                    borderRadius: 'var(--radius-xs)',
                    fontSize: 12,
                    fontWeight: active ? 600 : 400,
                    backgroundColor: active ? 'var(--color-bg-container)' : 'transparent',
                    color: active ? 'var(--color-text)' : 'var(--color-text-secondary)',
                    boxShadow: active ? 'var(--shadow-sm)' : 'none',
                  }}
                >
                  {item.label}
                </button>
              );
            })}
          </div>

          <button
            onClick={() => load(range)}
            disabled={loading}
            title="刷新统计"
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
        </div>
      </div>

      <div style={{ maxWidth: 1000, margin: '0 auto', padding: '22px 28px 48px 28px' }}>
        {error && (
          <div
            style={{
              padding: '10px 14px',
              borderRadius: 'var(--radius-md)',
              backgroundColor: 'var(--color-error-bg)',
              color: 'var(--color-error)',
              fontSize: 12,
              marginBottom: 16,
            }}
          >
            {error}
          </div>
        )}

        {loading && !snapshot && (
          <div style={{ padding: '48px 0', textAlign: 'center', color: 'var(--color-text-tertiary)', fontSize: 14 }}>
            正在聚合使用数据...
          </div>
        )}

        {snapshot && !snapshot.hasData && (
          <EmptyState />
        )}

        {snapshot && snapshot.hasData && (
          <>
            {/* 摘要指标卡 */}
            <div
              style={{
                display: 'grid',
                gridTemplateColumns: 'repeat(auto-fit, minmax(170px, 1fr))',
                gap: 12,
                marginBottom: 20,
              }}
            >
              <StatCard
                icon={<Coins size={14} />}
                label="总 Token"
                value={formatNumber(summary?.totalTokens)}
                hint={`输入 ${formatNumber(summary?.inputTokens)} · 输出 ${formatNumber(summary?.outputTokens)}`}
              />
              <StatCard
                icon={<Activity size={14} />}
                label="会话 / 轮次"
                value={`${summary?.totalSessions ?? 0} / ${summary?.totalTurns ?? 0}`}
                hint={`平均每轮 ${formatDuration(summary?.avgTurnDurationMs)}`}
              />
              <StatCard
                icon={<Terminal size={14} />}
                label="工具调用"
                value={formatNumber(summary?.toolCallCount)}
                hint={`失败率 ${formatPercent(summary?.toolErrorRate)}`}
              />
              <StatCard
                icon={<Flame size={14} />}
                label="活跃天数"
                value={`${summary?.activeDays ?? 0} 天`}
                hint={`当前连续 ${summary?.currentStreakDays ?? 0} 天 · 最长 ${summary?.longestStreakDays ?? 0} 天`}
              />
            </div>

            {/* 补充信息条 */}
            <div
              style={{
                display: 'flex',
                flexWrap: 'wrap',
                gap: 16,
                padding: '10px 14px',
                borderRadius: 'var(--radius-md)',
                backgroundColor: 'var(--color-bg-container)',
                border: '1px solid var(--color-border-secondary)',
                fontSize: 12,
                color: 'var(--color-text-secondary)',
                marginBottom: 20,
              }}
            >
              <span>
                缓存命中率 <strong style={{ color: 'var(--color-text)' }}>{formatPercent(summary?.cacheHitRate)}</strong>
              </span>
              <span>
                峰值单日 <strong style={{ color: 'var(--color-text)' }}>{formatNumber(summary?.peakDayTokens)}</strong> tokens
              </span>
              {summary?.favoriteModel && (
                <span style={{ display: 'inline-flex', alignItems: 'center', gap: 4 }}>
                  主力模型{' '}
                  <strong style={{ color: 'var(--color-text)' }}>
                    {summary.favoriteModel.modelId.split('/').pop()}
                  </strong>
                </span>
              )}
              {snapshot.hasEstimated && (
                <span style={{ color: 'var(--color-warning)' }}>
                  含供应商未返回 usage 的估算轮次
                </span>
              )}
            </div>

            {/* 热力图 */}
            <Section title="Token 活动热力图" desc={`${snapshot.heatmap.startDate} → ${snapshot.heatmap.endDate}`}>
              <Heatmap weeks={weeks} />
            </Section>

            {/* 模型分布 */}
            <Section title="模型消耗分布" desc={`共 ${snapshot.models.length} 个模型`}>
              {snapshot.models.length === 0 ? (
                <EmptyRow text="本区间没有模型调用记录" />
              ) : (
                <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
                  {snapshot.models.map((m) => {
                    const ratio = maxModelTokens > 0 ? m.tokens / maxModelTokens : 0;
                    return (
                      <div key={m.modelId}>
                        <div
                          style={{
                            display: 'flex',
                            justifyContent: 'space-between',
                            fontSize: 12,
                            marginBottom: 4,
                            gap: 12,
                          }}
                        >
                          <span
                            style={{
                              fontFamily: 'var(--font-mono)',
                              whiteSpace: 'nowrap',
                              overflow: 'hidden',
                              textOverflow: 'ellipsis',
                            }}
                          >
                            {m.modelId}
                          </span>
                          <span style={{ color: 'var(--color-text-tertiary)', flexShrink: 0 }}>
                            {formatNumber(m.tokens)} tokens · {m.requests} 次
                          </span>
                        </div>
                        <div
                          style={{
                            height: 6,
                            borderRadius: 'var(--radius-full)',
                            backgroundColor: 'var(--color-bg-container-secondary)',
                            overflow: 'hidden',
                          }}
                        >
                          <div
                            style={{
                              width: `${Math.max(ratio * 100, 2)}%`,
                              height: '100%',
                              borderRadius: 'var(--radius-full)',
                              backgroundColor: 'var(--color-primary)',
                            }}
                          />
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}
            </Section>

            {/* 工具排行 */}
            <Section title="工具调用排行" desc="按调用次数排序">
              {snapshot.tools.length === 0 ? (
                <EmptyRow text="本区间没有工具调用记录" />
              ) : (
                <table style={{ width: '100%', borderCollapse: 'collapse', fontSize: 12 }}>
                  <thead>
                    <tr style={{ color: 'var(--color-text-tertiary)', textAlign: 'left' }}>
                      <th style={{ padding: '6px 8px', fontWeight: 500 }}>工具</th>
                      <th style={{ padding: '6px 8px', fontWeight: 500, textAlign: 'right' }}>调用</th>
                      <th style={{ padding: '6px 8px', fontWeight: 500, textAlign: 'right' }}>失败</th>
                      <th style={{ padding: '6px 8px', fontWeight: 500, textAlign: 'right' }}>总耗时</th>
                      <th style={{ padding: '6px 8px', fontWeight: 500, textAlign: 'right' }}>平均耗时</th>
                    </tr>
                  </thead>
                  <tbody>
                    {snapshot.tools.map((t) => (
                      <tr key={t.name} style={{ borderTop: '1px solid var(--color-border-secondary)' }}>
                        <td style={{ padding: '7px 8px', fontFamily: 'var(--font-mono)' }}>
                          <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
                            <Zap size={11} color="var(--color-primary)" />
                            {t.name}
                          </span>
                        </td>
                        <td style={{ padding: '7px 8px', textAlign: 'right' }}>{t.calls}</td>
                        <td
                          style={{
                            padding: '7px 8px',
                            textAlign: 'right',
                            color: t.errors > 0 ? 'var(--color-error)' : 'var(--color-text-tertiary)',
                          }}
                        >
                          {t.errors}
                        </td>
                        <td style={{ padding: '7px 8px', textAlign: 'right', color: 'var(--color-text-secondary)' }}>
                          {formatDuration(t.totalTimeMs)}
                        </td>
                        <td style={{ padding: '7px 8px', textAlign: 'right', color: 'var(--color-text-secondary)' }}>
                          {formatDuration(t.calls > 0 ? t.totalTimeMs / t.calls : 0)}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              )}
            </Section>
          </>
        )}
      </div>
    </div>
  );
};

const StatCard: React.FC<{
  icon: React.ReactNode;
  label: string;
  value: string;
  hint?: string;
}> = ({ icon, label, value, hint }) => (
  <div
    style={{
      padding: '14px 16px',
      borderRadius: 'var(--radius-md)',
      backgroundColor: 'var(--color-bg-container)',
      border: '1px solid var(--color-border-secondary)',
      boxShadow: 'none',
    }}
  >
    <div
      style={{
        display: 'flex',
        alignItems: 'center',
        gap: 6,
        fontSize: 12,
        color: 'var(--color-text-tertiary)',
        marginBottom: 6,
      }}
    >
      <span style={{ color: 'var(--color-primary)', display: 'inline-flex' }}>{icon}</span>
      {label}
    </div>
    <div style={{ fontSize: 20, fontWeight: 600, letterSpacing: '-0.01em' }}>{value}</div>
    {hint && (
      <div style={{ fontSize: 11, color: 'var(--color-text-tertiary)', marginTop: 4 }}>{hint}</div>
    )}
  </div>
);

const Section: React.FC<{ title: string; desc?: string; children: React.ReactNode }> = ({
  title,
  desc,
  children,
}) => (
  <div
    style={{
      padding: '16px 18px',
      borderRadius: 'var(--radius-md)',
      backgroundColor: 'var(--color-bg-container)',
      border: '1px solid var(--color-border-secondary)',
      boxShadow: 'none',
      marginBottom: 16,
    }}
  >
    <div style={{ display: 'flex', alignItems: 'baseline', justifyContent: 'space-between', marginBottom: 12 }}>
      <div style={{ fontSize: 14, fontWeight: 600 }}>{title}</div>
      {desc && <div style={{ fontSize: 11, color: 'var(--color-text-tertiary)' }}>{desc}</div>}
    </div>
    {children}
  </div>
);

const EmptyRow: React.FC<{ text: string }> = ({ text }) => (
  <div style={{ padding: '22px 0', textAlign: 'center', fontSize: 12, color: 'var(--color-text-tertiary)' }}>
    {text}
  </div>
);

const EmptyState: React.FC = () => (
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
      <BarChart3 size={22} />
    </div>
    <div style={{ fontSize: 14, fontWeight: 600, marginBottom: 6 }}>本区间还没有使用记录</div>
    <div style={{ fontSize: 12, color: 'var(--color-text-secondary)' }}>
      发起一轮对话后，Token 消耗、模型分布与工具调用会自动出现在这里。
    </div>
  </div>
);

// 52 周 × 7 天活动网格（无第三方图表依赖）
const Heatmap: React.FC<{ weeks: UsageSnapshot['heatmap']['weeks'] }> = ({ weeks }) => {
  const [hover, setHover] = useState<{ date: string; tokens: number; turns: number } | null>(null);

  if (!weeks || weeks.length === 0) {
    return <EmptyRow text="暂无热力图数据" />;
  }

  const levelColor = (level: number): string => {
    switch (level) {
      case 0:
        return 'var(--color-bg-container-secondary)';
      case 1:
        return 'rgba(59, 130, 246, 0.25)';
      case 2:
        return 'rgba(59, 130, 246, 0.45)';
      case 3:
        return 'rgba(59, 130, 246, 0.68)';
      default:
        return 'var(--color-primary)';
    }
  };

  return (
    <div>
      <div style={{ display: 'flex', gap: 3, overflowX: 'auto', paddingBottom: 4 }}>
        {weeks.map((week) => (
          <div key={week.weekIndex} style={{ display: 'flex', flexDirection: 'column', gap: 3 }}>
            {week.days.map((day, dayIdx) => (
              <div
                key={`${week.weekIndex}-${dayIdx}`}
                onMouseEnter={() =>
                  setHover({ date: day.date, tokens: day.tokens, turns: day.turns })
                }
                onMouseLeave={() => setHover(null)}
                style={{
                  width: 11,
                  height: 11,
                  borderRadius: 2,
                  backgroundColor: levelColor(day.level),
                  opacity: day.empty ? 0.45 : 1,
                  cursor: 'default',
                }}
              />
            ))}
          </div>
        ))}
      </div>

      <div
        style={{
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          marginTop: 8,
          fontSize: 11,
          color: 'var(--color-text-tertiary)',
          minHeight: 16,
        }}
      >
        <span>
          {hover
            ? `${hover.date} · ${formatNumber(hover.tokens)} tokens · ${hover.turns} 轮`
            : '悬停查看单日消耗'}
        </span>
        <span style={{ display: 'inline-flex', alignItems: 'center', gap: 4 }}>
          少
          {[0, 1, 2, 3, 4].map((lv) => (
            <span
              key={lv}
              style={{
                width: 9,
                height: 9,
                borderRadius: 2,
                backgroundColor: levelColor(lv),
                display: 'inline-block',
              }}
            />
          ))}
          多
        </span>
      </div>
    </div>
  );
};