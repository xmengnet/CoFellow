import { Clock, Play, Trash2, X } from 'lucide-react';
import { useAppStore } from '../../store/useAppStore';
import type { QueuedItem } from '../../types';

/** formatSubmitTime 只显示时分：队列项都在几分钟内，日期是噪音。 */
function formatSubmitTime(iso?: string): string {
  if (!iso) return '';
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return '';
  return date.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
}

/**
 * QueuePanel 是「已排队」浮层。
 *
 * 为什么需要它：轮次运行中提交的消息会进队列等轮末（SubmitResponse.queued），
 * 而此前 Web 端**把这个字段静默忽略了**——用户以为消息发出去了，
 * 实际上还排在后面，轮次一结束就突然冒出来。面板让「排在后面」这件事可见，
 * 并给出删除 / 立即发送 / 恢复三个动作。
 *
 * 暂停态是「用户点了停止」的结果：内核停下当前轮时会把队列冻结，
 * 否则用户一停手，下一条排队消息立刻又跑起来，看起来像没停成功。
 */
export function QueuePanel({ onClose }: { onClose: () => void }) {
  const queue = useAppStore((s) => s.queue);
  const removeQueued = useAppStore((s) => s.removeQueued);
  const sendQueuedNow = useAppStore((s) => s.sendQueuedNow);
  const resumeQueue = useAppStore((s) => s.resumeQueue);

  return (
    <div className="composer-queue">
      <div className="composer-queue__head">
        <Clock size={13} />
        <span className="composer-queue__title">
          已排队 {queue.items.length > 0 && `(${queue.items.length})`}
        </span>
        {queue.paused && <span className="composer-queue__badge">已暂停</span>}
        <span style={{ flex: 1 }} />
        <button
          aria-label="关闭排队面板"
          className="composer-queue__icon-btn"
          onClick={onClose}
          title="收起"
          type="button"
        >
          <X size={12} />
        </button>
      </div>

      {queue.paused && (
        <div className="composer-queue__paused">
          <span>
            队列已暂停：上一轮被停止时冻结了后续消息，恢复后按原顺序继续。
          </span>
          <button
            className="ui-button ui-button--primary ui-button--sm"
            onClick={() => void resumeQueue()}
            type="button"
          >
            恢复队列
          </button>
        </div>
      )}

      {queue.items.length === 0 ? (
        <div className="composer-queue__empty">
          没有排队消息。轮次运行中发送的内容会先排在这里，等本轮结束后按序发出。
        </div>
      ) : (
        <div className="composer-queue__list">
          {queue.items.map((item) => (
            <QueueRow
              item={item}
              key={item.ref}
              onRemove={() => void removeQueued(item.ref)}
              onSendNow={() => void sendQueuedNow(item.ref)}
            />
          ))}
        </div>
      )}
    </div>
  );
}

function QueueRow({
  item,
  onSendNow,
  onRemove,
}: {
  item: QueuedItem;
  onSendNow: () => void;
  onRemove: () => void;
}) {
  const time = formatSubmitTime(item.submittedAt);
  // Held 表示这条正被某个输入框原位编辑冻结：此时服务端会拒绝删除与抢发，
  // 所以按钮直接禁用，而不是让用户点了才失败。
  const busy = item.held;

  return (
    <div className="composer-queue__row" data-held={busy || undefined}>
      <div className="composer-queue__row-main">
        <div className="composer-queue__text">
          {item.displayText || '(无正文)'}
        </div>
        <div className="composer-queue__meta">
          <span>{time}</span>
          {item.origin && <span>· {item.origin}</span>}
          {item.attachments && item.attachments.length > 0 && (
            <span>· {item.attachments.length} 个附件</span>
          )}
          {item.held && <span>· 正在编辑</span>}
        </div>
      </div>
      <div className="composer-queue__actions">
        <button
          aria-label="立即发送"
          className="composer-queue__icon-btn"
          disabled={busy}
          onClick={onSendNow}
          title="立即发送（会打断当前轮）"
          type="button"
        >
          <Play size={12} />
        </button>
        <button
          aria-label="删除这条排队消息"
          className="composer-queue__icon-btn composer-queue__icon-btn--danger"
          disabled={busy}
          onClick={onRemove}
          title="删除"
          type="button"
        >
          <Trash2 size={12} />
        </button>
      </div>
    </div>
  );
}

/**
 * QueueBadge 是输入框左侧的队列入口，只在有排队或有暂停时出现。
 *
 * 平时不渲染：没有排队消息时它只是个无意义的图标，占着输入框的空间。
 */
export function QueueBadge({ onOpen }: { onOpen: () => void }) {
  const queue = useAppStore((s) => s.queue);
  if (queue.items.length === 0 && !queue.paused) return null;

  return (
    <button
      className="composer__tool-icon-btn composer__queue-btn"
      data-paused={queue.paused || undefined}
      onClick={onOpen}
      title={queue.paused ? '队列已暂停' : `${queue.items.length} 条消息排队中`}
      type="button"
    >
      <Clock size={15} />
      {queue.items.length > 0 && (
        <span className="composer__queue-count">{queue.items.length}</span>
      )}
    </button>
  );
}
