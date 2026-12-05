import { describe, expect, it } from 'vitest';

import type { BuddyFiles, BuddyProfile, ProjectItem, SessionMeta } from '../api/types';
import {
  buddyAvatarImage,
  buddyAvatarText,
  buddyMenuActions,
  buddyProjectIds,
  buddySubtitle,
  buildBuddyCreateInput,
  buildBuddyFilesPatch,
  canonicalIds,
  filterBuddyCanonical,
  parseAgentAvatar,
  visibleTaskLists,
  parseMascot,
  isMascotAvatar,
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
    expect(buddySubtitle(buddy('a'))).toBe('开始对话');
    expect(buddySubtitle(buddy('a', undefined, 'paused'))).toBe('已暂停');
    expect(buddySubtitle(buddy('a', undefined, 'archived'))).toBe('已归档');
  });

  it('优先显示伙伴描述，未读时让位给新消息', () => {
    const described = { ...buddy('a'), description: 'Review a pull request' };
    expect(buddySubtitle(described)).toBe('Review a pull request');
    expect(buddySubtitle(described, { ...session('main'), unread: true })).toBe('有新消息');
  });

  it('空头像回落到机器人；预设 token 交给矢量头像渲染', () => {
    expect(buddyAvatarText({ ...buddy('a'), avatar: '' })).toBe('🤖');
    expect(buddyAvatarText({ ...buddy('a'), avatar: '🧭' })).toBe('🧭');
    expect(buddyAvatarText({ ...buddy('a'), avatar: 'agent:12:1' })).toBe('');
  });

  it('自定义头像交给 Image 渲染，不当文字显示', () => {
    const avatar = 'data:image/png;base64,AAAA';
    expect(buddyAvatarText({ ...buddy('a'), avatar })).toBe('');
    expect(buddyAvatarImage(avatar)).toBe(avatar);
    expect(buddyAvatarImage('agent:12:1')).toBeNull();
    expect(buddyAvatarImage('🧭')).toBeNull();
  });

  it('运行中/等待确认压过描述与未读', () => {
    const described = { ...buddy('a'), description: 'Review a pull request' };
    expect(buddySubtitle(described, { ...session('main'), running: true })).toBe('正在工作');
    expect(
      buddySubtitle(described, { ...session('main'), running: true, awaitingInteraction: true }),
    ).toBe('等待你确认');
    expect(
      buddySubtitle(described, { ...session('main'), unread: true, awaitingInteraction: true }),
    ).toBe('等待你确认');
  });
});

describe('parseAgentAvatar', () => {
  it('解析合法 token', () => {
    expect(parseAgentAvatar('agent:12:1')).toEqual({ shape: 12, color: 1 });
    expect(parseAgentAvatar(' agent:1:7 ')).toEqual({ shape: 1, color: 7 });
  });

  it('越界、格式不符与非数字都回落到字符头像', () => {
    expect(parseAgentAvatar('agent:0:1')).toBeNull();
    expect(parseAgentAvatar('agent:13:1')).toBeNull();
    expect(parseAgentAvatar('agent:1:0')).toBeNull();
    expect(parseAgentAvatar('agent:1:8')).toBeNull();
    expect(parseAgentAvatar('agent:1')).toBeNull();
    expect(parseAgentAvatar('agent:1:2:3')).toBeNull();
    expect(parseAgentAvatar('agent:1x:2')).toBeNull();
    expect(parseAgentAvatar('robot:1:2')).toBeNull();
    expect(parseAgentAvatar('🤖')).toBeNull();
    expect(parseAgentAvatar('')).toBeNull();
    expect(parseAgentAvatar(undefined)).toBeNull();
  });
});

describe('parseMascot', () => {
  it('解析合法 token', () => {
    expect(parseMascot('mascot:1')).toEqual({ palette: 1, state: 'idle' });
    expect(parseMascot('mascot:5')).toEqual({ palette: 5, state: 'idle' });
    expect(parseMascot(' mascot:3:think ')).toEqual({ palette: 3, state: 'think' });
    expect(parseMascot('mascot:2:happy')).toEqual({ palette: 2, state: 'happy' });
    expect(parseMascot('mascot:1:idle')).toEqual({ palette: 1, state: 'idle' });
  });

  it('越界、未知状态与格式不符都回落到字符头像', () => {
    expect(parseMascot('mascot:0')).toBeNull();
    expect(parseMascot('mascot:6')).toBeNull();
    expect(parseMascot('mascot:x')).toBeNull();
    expect(parseMascot('mascot:1:angry')).toBeNull();
    expect(parseMascot('mascot:1:2:3')).toBeNull();
    expect(parseMascot('mascot:')).toBeNull();
    expect(parseMascot('agent:12:1')).toBeNull();
    expect(parseMascot('')).toBeNull();
    expect(parseMascot(undefined)).toBeNull();
  });

  it('isMascotAvatar 与 parseMascot 结论一致', () => {
    expect(isMascotAvatar('mascot:1')).toBe(true);
    expect(isMascotAvatar('mascot:5:sleep')).toBe(true);
    expect(isMascotAvatar('agent:12:1')).toBe(false);
    expect(isMascotAvatar('🤖')).toBe(false);
    expect(isMascotAvatar('')).toBe(false);
  });

  it('mascot token 不会被当成字符显示', () => {
    expect(buddyAvatarText({ ...buddy('a'), avatar: 'mascot:1' })).toBe('');
  });
});

describe('buddyProjectIds / visibleTaskLists', () => {
  function project(id: string, name = id): ProjectItem {
    return { id, name };
  }

  it('主会话的 projectId 与 proj_<buddyId> 都算伙伴项目', () => {
    const sessions: SessionMeta[] = [
      { ...session('main'), projectId: 'custom_project' },
      session('task'),
    ];
    const ids = buddyProjectIds([buddy('a', 'main')], sessions);
    expect(ids.has('proj_a')).toBe(true);
    expect(ids.has('custom_project')).toBe(true);
    expect(ids.has('task')).toBe(false);
  });

  it('没有主会话时只靠 id 前缀兜底', () => {
    const ids = buddyProjectIds([buddy('a')], []);
    expect([...ids]).toEqual(['proj_a']);
  });

  it('没有伙伴时原样返回两份列表', () => {
    const sessions = [session('task')];
    const projects = [project('p1')];
    const out = visibleTaskLists(sessions, projects, []);
    expect(out.sessions).toBe(sessions);
    expect(out.projects).toBe(projects);
  });

  it('剔除伙伴主会话与伙伴项目；工作区里的委派任务落到「任务」收件箱', () => {
    const sessions: SessionMeta[] = [
      { ...session('main'), projectId: 'proj_a' },
      { ...session('buddyWork'), projectId: 'proj_a' },
      { ...session('task'), projectId: 'repo' },
      session('inbox'),
    ];
    const projects = [project('proj_a', '小满'), project('repo')];
    const out = visibleTaskLists(sessions, projects, [buddy('a', 'main')]);
    expect(out.sessions.map((s) => s.id)).toEqual(['buddyWork', 'task', 'inbox']);
    // 委派任务仍在列表，但不再挂在伙伴项目下（否则「小满」会重新出现在项目区）。
    expect(out.sessions[0].projectId).toBeUndefined();
    expect(out.sessions[1].projectId).toBe('repo');
    expect(out.projects.map((p) => p.id)).toEqual(['repo']);
    // 不修改入参。
    expect(sessions[1].projectId).toBe('proj_a');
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

describe('buildBuddyCreateInput', () => {
  it('只有名字时只发 name：头像与模型都由桌面兜底', () => {
    expect(buildBuddyCreateInput({ name: '  小满  ' })).toEqual({ name: '小满' });
    expect(buildBuddyCreateInput({ name: '小满', avatar: '   ' })).toEqual({ name: '小满' });
  });

  it('自定义头像优先：传了图片路径就不再传预设 token', () => {
    const crop = { centerX: 0.4, centerY: 0.6, radius: 0.3 };
    expect(
      buildBuddyCreateInput({
        name: '小满',
        avatar: 'agent:3:2',
        avatarImagePath: '/home/u/attachments/a.png',
        avatarCrop: crop,
      }),
    ).toEqual({
      name: '小满',
      avatarImagePath: '/home/u/attachments/a.png',
      avatarCrop: crop,
    });
    // 没有裁剪框时落默认居中裁剪，避免桌面收到一个空矩形。
    expect(
      buildBuddyCreateInput({ name: '小满', avatarImagePath: '/tmp/a.png' }),
    ).toEqual({
      name: '小满',
      avatarImagePath: '/tmp/a.png',
      avatarCrop: { centerX: 0.5, centerY: 0.5, radius: 0.5 },
    });
  });

  it('模型三件套齐了才发（providerId/modelId 缺一就整组丢掉）', () => {
    const full = buildBuddyCreateInput({
      name: '小满',
      avatar: 'agent:3:2',
      model: { providerId: 'kiro', modelId: 'm2.1', reasoningLevel: 'medium' },
    });
    expect(full).toEqual({
      name: '小满',
      avatar: 'agent:3:2',
      providerId: 'kiro',
      modelId: 'm2.1',
      reasoningLevel: 'medium',
    });
    expect(
      buildBuddyCreateInput({ name: '小满', model: { providerId: 'kiro', modelId: '' } }),
    ).toEqual({ name: '小满' });
    expect(
      buildBuddyCreateInput({ name: '小满', model: { providerId: '', modelId: 'm2.1' } }),
    ).toEqual({ name: '小满' });
  });

  it('没有显式档位时不发 reasoningLevel（让桌面按模型能力取默认）', () => {
    const input = buildBuddyCreateInput({
      name: '小满',
      model: { providerId: 'kiro', modelId: 'm2.1' },
    });
    expect(input).toEqual({ name: '小满', providerId: 'kiro', modelId: 'm2.1' });
    expect('reasoningLevel' in input).toBe(false);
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
