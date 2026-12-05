import { Bot, Plus } from 'lucide-react';
import type { BuddyProfile } from '../../types';
import { IconButton, NavRow } from '../../ui/primitives';
import { mascotDataURL, type MascotPalette, type MascotState } from '../../lib/mascot-assets';

const MASCOT_STATES: MascotState[] = ['idle', 'work', 'think', 'wow', 'happy', 'sleep'];

/**
 * parseMascot 解析 "mascot:<palette>[:<state>]"，与桌面
 * internal/buddy/avatar_mascot.go 的 ParseMascot 同一套规则。
 */
function parseMascot(avatar: string): { palette: MascotPalette; state: MascotState } | null {
  if (!avatar.startsWith('mascot:')) return null;
  const parts = avatar.slice('mascot:'.length).split(':');
  if (parts.length < 1 || parts.length > 2) return null;
  if (!/^\d+$/.test(parts[0])) return null;
  const palette = Number(parts[0]);
  if (palette < 1 || palette > 5) return null;
  if (parts.length === 1 || !parts[1].trim()) {
    return { palette: palette as MascotPalette, state: 'idle' };
  }
  const state = parts[1].trim() as MascotState;
  if (!MASCOT_STATES.includes(state)) return null;
  return { palette: palette as MascotPalette, state };
}

/**
 * BuddyAvatarMark 画侧栏头像：自定义图片与官方 mascot 直接用 data URL；
 * 程序化 agent 预设（agent:<shape>:<color>）没有 Web 版矢量实现，回落到
 * 机器人图标；其它值按 emoji/字符显示。data URL 绝不能当文字渲染——
 * 它会把整行撑爆。
 */
function BuddyAvatarMark({ avatar }: { avatar?: string }) {
  const value = (avatar || '').trim();
  if (value.startsWith('data:image/')) {
    return (
      <img
        alt=""
        draggable={false}
        src={value}
        style={{
          borderRadius: '50%',
          height: 18,
          objectFit: 'cover',
          width: 18,
        }}
      />
    );
  }
  const mascot = parseMascot(value);
  if (mascot) {
    const src = mascotDataURL(mascot.palette, mascot.state);
    if (src) {
      return (
        <img
          alt=""
          draggable={false}
          src={src}
          style={{ height: 18, objectFit: 'contain', width: 18 }}
        />
      );
    }
  }
  if (!value || value.startsWith('agent:')) {
    return <Bot size={18} strokeWidth={1.75} />;
  }
  return (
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
      {value}
    </span>
  );
}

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
            icon={<BuddyAvatarMark avatar={buddy.avatar} />}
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
