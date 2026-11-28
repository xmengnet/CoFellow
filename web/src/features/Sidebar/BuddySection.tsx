import { Bot, Plus } from 'lucide-react';
import type { BuddyProfile } from '../../types';
import { IconButton, NavRow } from '../../ui/primitives';

interface BuddySectionProps {
  buddies: BuddyProfile[];
  activeSessionId: string | null;
  onOpen: (buddy: BuddyProfile) => void;
  onCreate: () => void;
}

/**
 * 侧栏「伙伴」区。
 *
 * 伙伴的主会话是普通 session，但它只从这里进入（任务列表里被过滤掉），
 * 所以这里必须显示暂停态与最近活跃，用户才能判断点进去是不是同一个时间线。
 */
export function BuddySection({ buddies, activeSessionId, onOpen, onCreate }: BuddySectionProps) {
  if (buddies.length === 0) {
    return (
      <div className="app-sidebar__section">
        <div className="ui-section-header">
          <span className="ui-section-title">伙伴</span>
          <span className="ui-section-count">0</span>
          <IconButton label="新建伙伴" onClick={onCreate}>
            <Plus size={14} />
          </IconButton>
        </div>
        <div className="ui-empty-state">
          <span className="ui-empty-state__hint">还没有伙伴。创建一个，让它有自己的项目与长期记忆。</span>
        </div>
      </div>
    );
  }

  return (
    <div className="app-sidebar__section">
      <div className="ui-section-header">
        <span className="ui-section-title">伙伴</span>
        <span className="ui-section-count">{buddies.length}</span>
        <IconButton label="新建伙伴" onClick={onCreate}>
          <Plus size={14} />
        </IconButton>
      </div>
      <div className="ui-group-children ui-group-children--flat">
        {buddies.map((buddy) => (
          <NavRow
            active={!!buddy.canonicalSessionId && buddy.canonicalSessionId === activeSessionId}
            icon={
              buddy.avatar ? (
                <span
                  style={{
                    alignItems: 'center',
                    background: 'var(--ui-surface-tertiary, rgba(127,127,127,0.16))',
                    borderRadius: '50%',
                    display: 'inline-flex',
                    fontSize: 12,
                    height: 18,
                    justifyContent: 'center',
                    width: 18,
                  }}
                >
                  {buddy.avatar}
                </span>
              ) : (
                <Bot size={18} strokeWidth={1.75} />
              )
            }
            key={buddy.id}
            meta={
              buddy.status === 'paused' ? <span>已暂停</span> : undefined
            }
            title={buddy.displayName}
            onClick={() => {
              if (buddy.canonicalSessionId) onOpen(buddy);
            }}
          />
        ))}
      </div>
    </div>
  );
}
