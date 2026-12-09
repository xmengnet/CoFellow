import { useEffect, useRef, useState } from 'react';
import {
  breakdownRows,
  contextBreakdown,
  formatTokenCount,
  sessionContextUsage,
} from '@shared/context-usage';
import { useAppStore } from '../../store/useAppStore';

/**
 * ContextUsageRing 是输入框右上角的上下文水位环。
 *
 * 为什么单独成组件：水位随每条 model.step 变化，把它绑进 ChatInput 会让整个
 * 输入框（含附件预览、模型选择器）每次模型调用都重渲染。这里只订阅自己需要
 * 的两项状态，重渲染范围收敛到一个 svg。
 *
 * 口径全部来自 shared/context-usage（与手机端同一个实现）：
 *   - 运行中取事件流的 liveUsage（该步真实发送的输入 token）；
 *   - 空闲时取快照最近一轮的 turnUsages.contextTokens；
 *   - 窗口取当前模型的 contextWindow。窗口未知时不画百分比——伪造占用比不显示更糟。
 */
export function ContextUsageRing() {
  const activeSnapshot = useAppStore((s) => s.activeSnapshot);
  const liveUsage = useAppStore((s) => s.stream.liveUsage);
  const modelsData = useAppStore((s) => s.modelsData);
  const [open, setOpen] = useState(false);
  const rootRef = useRef<HTMLDivElement>(null);

  // 点外面收起：与模型选择器/权限选择器同一交互口径，不额外引入弹窗组件。
  useEffect(() => {
    if (!open) return;
    const onPointerDown = (event: MouseEvent) => {
      if (!rootRef.current?.contains(event.target as Node)) setOpen(false);
    };
    document.addEventListener('mousedown', onPointerDown);
    return () => document.removeEventListener('mousedown', onPointerDown);
  }, [open]);

  const session = activeSnapshot?.session;
  const sessionModelId = session?.modelId || modelsData?.selection?.modelId;
  const sessionProviderId = session?.providerId || modelsData?.selection?.providerId;
  const model = modelsData?.providers
    .find((provider) => provider.id === sessionProviderId)
    ?.models.find((item) => item.id === sessionModelId);
  const window = model?.contextWindow ?? 0;

  const usage = sessionContextUsage(session, window, liveUsage);
  const rows = breakdownRows(contextBreakdown(session, liveUsage));
  const breakdownTotal = rows.reduce((sum, row) => sum + row.value, 0);

  // 没有任何用量时整块隐藏：空会话里挂一个 0% 的圆环只会让人疑惑。
  if (usage.used <= 0) return null;

  const pct = usage.pct;
  const danger = pct >= 80;
  const radius = 7;
  const circumference = 2 * Math.PI * radius;
  // 未知窗口时画满圈但不给百分比：视觉上表示「有占用、不知道上限」。
  const ratio = usage.window > 0 ? pct / 100 : 1;

  const label =
    usage.window > 0
      ? `上下文 ${formatTokenCount(usage.used)} / ${formatTokenCount(usage.window)}（${pct.toFixed(1)}%）`
      : `上下文 ${formatTokenCount(usage.used)}`;

  return (
    <div className="composer__context" ref={rootRef}>
      <button
        aria-expanded={open}
        aria-label={label}
        className="composer__context-btn"
        data-danger={danger || undefined}
        onClick={() => setOpen((value) => !value)}
        title={label}
        type="button"
      >
        <svg aria-hidden="true" height="18" viewBox="0 0 18 18" width="18">
          <circle
            cx="9"
            cy="9"
            fill="none"
            r={radius}
            stroke="var(--color-fill-tertiary)"
            strokeWidth="2.5"
          />
          <circle
            cx="9"
            cy="9"
            fill="none"
            r={radius}
            stroke={danger ? 'var(--color-warning)' : 'var(--color-primary)'}
            strokeDasharray={`${circumference * ratio} ${circumference}`}
            strokeLinecap="round"
            strokeWidth="2.5"
            transform="rotate(-90 9 9)"
          />
        </svg>
      </button>

      {open && (
        <div className="composer__context-panel">
          <div className="composer__context-head">
            <span className="composer__context-head-label">已用</span>
            <span className="composer__context-head-value">
              {formatTokenCount(usage.used)}
              {usage.window > 0 ? ` / ${formatTokenCount(usage.window)}` : ''}
            </span>
            {usage.window > 0 && (
              <span className="composer__context-head-pct">{pct.toFixed(1)}%</span>
            )}
          </div>

          {rows.length > 0 && (
            <div className="composer__context-rows">
              {rows.map((row) => {
                const share = breakdownTotal > 0 ? (row.value / breakdownTotal) * 100 : 0;
                return (
                  <div className="composer__context-row" key={row.key}>
                    <span className="composer__context-row-label">{row.label}</span>
                    <span className="composer__context-row-value">
                      {formatTokenCount(row.value)} · {share.toFixed(0)}%
                    </span>
                  </div>
                );
              })}
            </div>
          )}

          <p className="composer__context-hint">
            「已用」随每次模型调用实时更新（取该步真实发送的输入 token）；
            来源拆分是字符估算，用于判断谁在吃上下文。
          </p>
        </div>
      )}
    </div>
  );
}
