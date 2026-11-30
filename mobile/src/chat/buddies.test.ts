import { describe, expect, it } from 'vitest';

import type { BuddyFiles, BuddyProfile, SessionMeta } from '../api/types';
import {
  buddyAvatarText,
  buddyMenuActions,
  buddySubtitle,
  buildBuddyFilesPatch,
  canonicalIds,
  filterBuddyCanonical,
} from './buddies';

function session(id: string, title = id): SessionMeta {
  return { id, title, messageCount: 0, updatedAt: '2026-11-30T00:00:00Z' };
}

function buddy(id: string, canonicalSessionId?: string, status: BuddyProfile['status'] = 'active'): BuddyProfile {
  return { id, displayName: id, description: '', avatar: '🤖', status, canonicalSessionId };
}

describe('canonicalIds', () => {
  it('只收集非空的主会话 id', () => {
    const ids = canonicalIds([buddy('a', 's1'), buddy('b'), buddy('c', 's3')]);
    expect([...ids].sort()).toEqual(['s1', 's3']);
  });
});

describe('filterBuddyCanonical', () => {
  it('剔除伙伴主会话，保留普通任务与委派任务', () => {
    const sessions = [session('main'), session('task'), session('delegated')];
    const out = filterBuddyCanonical(sessions, [buddy('a', 'main')]);
    expect(out.map((s) => s.id)).toEqual(['task', 'delegated']);
  });

  it('没有伙伴时返回原数组（避免无谓的重新分组）', () => {
    const sessions = [session('task')];
    expect(filterBuddyCanonical(sessions, [])).toBe(sessions);
  });

  it('伙伴没有主会话时也不复制数组', () => {
    const sessions = [session('task')];
    expect(filterBuddyCanonical(sessions, [buddy('a')])).toBe(sessions);
  });

  it('没有命中时返回原数组', () => {
    const sessions = [session('task')];
    expect(filterBuddyCanonical(sessions, [buddy('a', 'other')])).toBe(sessions);
  });

  it('不修改入参', () => {
    const sessions = [session('main'), session('task')];
    filterBuddyCanonical(sessions, [buddy('a', 'main')]);
    expect(sessions.map((s) => s.id)).toEqual(['main', 'task']);
  });
});

describe('buddy presentation', () => {
  it('状态文案', () => {
    expect(buddySubtitle(buddy('a'))).toBe('伙伴');
    expect(buddySubtitle(buddy('a', undefined, 'paused'))).toBe('已暂停');
    expect(buddySubtitle(buddy('a', undefined, 'archived'))).toBe('已归档');
  });

  it('空头像与桌面预设 token 回落到机器人', () => {
    expect(buddyAvatarText({ ...buddy('a'), avatar: '' })).toBe('🤖');
    expect(buddyAvatarText({ ...buddy('a'), avatar: '🧭' })).toBe('🧭');
    expect(buddyAvatarText({ ...buddy('a'), avatar: 'agent:12:1' })).toBe('🤖');
  });
});

describe('buddyMenuActions', () => {
  it('活跃伙伴显示暂停', () => {
    const actions = buddyMenuActions(buddy('a'));
    expect(actions.map((a) => a.key)).toEqual(['pause', 'identity', 'delete']);
    expect(actions.find((a) => a.key === 'delete')?.danger).toBe(true);
  });

  it('已暂停伙伴显示恢复，不重复出现暂停', () => {
    const keys = buddyMenuActions(buddy('a', undefined, 'paused')).map((a) => a.key);
    expect(keys).toEqual(['resume', 'identity', 'delete']);
  });
});

describe('buildBuddyFilesPatch', () => {
  const base: BuddyFiles = { soul: 's', userProfile: 'u', overlay: 'o' };

  it('只回传改动过的槽位', () => {
    expect(buildBuddyFilesPatch(base, { ...base, soul: 'new' })).toEqual({ soul: 'new' });
    expect(buildBuddyFilesPatch(base, { ...base, userProfile: 'new', overlay: '' })).toEqual({
      userProfile: 'new',
      overlay: '',
    });
  });

  it('没有改动时返回空补丁（保存按钮据此禁用）', () => {
    expect(buildBuddyFilesPatch(base, { ...base })).toEqual({});
  });
});
