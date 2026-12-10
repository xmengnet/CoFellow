import { Redirect, router, usePathname } from 'expo-router';
import * as Haptics from 'expo-haptics';
import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  ActivityIndicator,
  Alert,
  AppState,
  FlatList,
  Pressable,
  RefreshControl,
  ScrollView,
  StyleSheet,
  Text,
  TextInput,
  View,
} from 'react-native';
import { SafeAreaView } from 'react-native-safe-area-context';
import {
  Archive,
  ChevronDown,
  ChevronRight,
  Clock,
  Folder,
  FolderGit2,
  FolderPlus,
  MoreHorizontal,
  Pin,
  Plus,
  Search,
  Settings2,
  SlidersHorizontal,
} from 'lucide-react-native';

import type {
  AvatarPreset,
  BuddyCreateInput,
  BuddyFiles,
  BuddyProfile,
  ModelsResponse,
  ProjectItem,
  SessionMeta,
} from '../api/types';
import { BuddyAvatar } from '../chat/buddy-avatar';
import {
  buddyMenuActions,
  buddySubtitle,
  visibleTaskLists,
  type BuddyMenuKey,
} from '../chat/buddies';
import { BuddyCreateSheet } from '../chat/buddy-create-sheet';
import { BuddyIdentitySheet } from '../chat/buddy-identity-sheet';
import { ProjectSheet } from '../chat/project-sheet';
import { buildRows, groupSessions, sessionRowStatus, UNGROUPED_ID, type ListRow } from '../chat/sessions';
import { formatRelativeTime } from '../chat/time';
import { useAppStore } from '../store/app';
import { useTheme, type Theme } from '../ui/theme';
import { SystemIcon } from '../ui/system-icon';
import { ErrorNote, PrimaryButton, Spinner } from '../ui/components';
import {
  CreateProjectSheet,
  MenuSheet,
  PromptSheet,
  type MenuAction,
} from '../ui/sheets';

// 会话列表：按 ZCode 手机端的形态（用户给的参考图）重做。
//
// 结构（自上而下）：工作区行（主机名 + 在线点）→ 新建任务 → 分隔线
// →「任务列表」+ 搜索/筛选 →「项目」栏 → 项目分组 →「任务」分组（未归类）
// → 底部账号条。
//
// 视觉刻意保持单色：图标与文字都是灰度，只有未读点用强调色——
// 手机上彩色越多越像网页，克制才像原生。

export interface SessionsPanelProps {
  /**
   * 宽屏双栏下左栏是常驻的：此时行点击走 replace（右栏换内容），
   * 且面板不再自己处理「未配对/连接中」等整页状态——那些由根布局负责。
   */
  docked?: boolean;
  /** 当前右栏正在展示的会话 id：左栏据此高亮。 */
  activeSessionId?: string;
  /** 窄屏路由壳传入：整页状态（未配对/连接中/待批准）要自己渲染。 */
  standalone?: boolean;
  /**
   * 面板是否处于「可见」状态。
   *
   * 双栏左栏渲染在根布局里，不在任何导航屏内，拿不到 navigation 上下文，
   * 因此不能再用 useFocusEffect 判断可见性，改由调用方显式告知。
   * 窄屏路由壳用 useFocusEffect 维护这个值，保持「被聊天页盖住就停轮询」。
   */
  focused?: boolean;
}

export function SessionsPanel({
  docked,
  activeSessionId,
  standalone,
  focused = true,
}: SessionsPanelProps) {
  const theme = useTheme();
  const status = useAppStore((s) => s.status);
  const error = useAppStore((s) => s.error);
  const sessions = useAppStore((s) => s.sessions);
  const projects = useAppStore((s) => s.projects);
  const buddies = useAppStore((s) => s.buddies);
  const createBuddy = useAppStore((s) => s.createBuddy);
  const updateBuddy = useAppStore((s) => s.updateBuddy);
  const deleteBuddy = useAppStore((s) => s.deleteBuddy);
  const system = useAppStore((s) => s.system);
  const client = useAppStore((s) => s.client);
  const hostname = system?.hostname ?? '';
  const loading = useAppStore((s) => s.sessionsLoading);
  const listError = useAppStore((s) => s.sessionsError);
  const refresh = useAppStore((s) => s.refreshSessions);
  const refreshActivity = useAppStore((s) => s.refreshActivity);
  const online = useAppStore((s) => s.online);

  const [query, setQuery] = useState('');
  const [searchOpen, setSearchOpen] = useState(false);
  const [filterOpen, setFilterOpen] = useState(false);
  const [pinnedOnly, setPinnedOnly] = useState(false);
  const [unreadOnly, setUnreadOnly] = useState(false);
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const [collapsed, setCollapsed] = useState<Record<string, boolean>>({});
  // 「项目」栏的箭头折叠的是整个项目区块（所有项目行一起收起），
  // 不是逐个项目的会话内容；单项目内容的展开/收起由项目行自己控制。
  const [projectsCollapsed, setProjectsCollapsed] = useState(false);
  const [buddyCreateOpen, setBuddyCreateOpen] = useState(false);
  const [creatingBuddy, setCreatingBuddy] = useState(false);
  // 新建伙伴弹层的数据源：预设头像与模型目录都只在打开时拉一次
  // （旧桌面没有 avatar-presets 接口时静默隐藏头像区）。
  const [avatarPresets, setAvatarPresets] = useState<AvatarPreset[] | null>(null);
  const [avatarPresetsError, setAvatarPresetsError] = useState<string | null>(null);
  // 默认头像 token 也由桌面下发：手机端不写死 "agent:12:1"，否则桌面改默认后
  // 手机弹层仍高亮旧的那一个。
  const [defaultBuddyAvatar, setDefaultBuddyAvatar] = useState('');
  const [buddyModels, setBuddyModels] = useState<ModelsResponse | null>(null);
  const [buddyModelsLoading, setBuddyModelsLoading] = useState(false);
  const [buddyModelsError, setBuddyModelsError] = useState<string | null>(null);
  // 伙伴长按菜单与身份编辑：files 为 null 表示还在读取。
  const [menuBuddy, setMenuBuddy] = useState<BuddyProfile | null>(null);
  const [identityBuddy, setIdentityBuddy] = useState<BuddyProfile | null>(null);
  const [identityFiles, setIdentityFiles] = useState<BuddyFiles | null>(null);
  const [createProjectOpen, setCreateProjectOpen] = useState(false);
  const [creatingProject, setCreatingProject] = useState(false);

  // 长按菜单与改名/移动弹层。
  const [menuSession, setMenuSession] = useState<SessionMeta | null>(null);
  const [menuProject, setMenuProject] = useState<ProjectItem | null>(null);
  const [moveSession, setMoveSession] = useState<SessionMeta | null>(null);
  const [renameTarget, setRenameTarget] = useState<{
    kind: 'session' | 'project';
    id: string;
    name: string;
  } | null>(null);

  // 列表获得焦点时校准一次；跨会话的实时事件与通知由根布局统一订阅
  // （避免列表/聊天/根布局各开一条 notable SSE）。
  //
  // 聚焦期间再按秒轮询活动信号：notable 流按设计只发终态与交互请求，
  // 桌面刚发起一轮时手机收不到任何事件——没有轮询就看不到「运行中/待确认」，
  // 只能等跑完刷新列表。内容没变时 store 不替换 sessions，不引起重绘。
  useEffect(() => {
    if (!focused) return;
    void refresh();
    let inflight = false;
    const timer = setInterval(() => {
      // 离线时不打空请求：在线态由根布局心跳与请求钩子维护。
      if (inflight || !useAppStore.getState().online) return;
      inflight = true;
      void refreshActivity().finally(() => {
        inflight = false;
      });
    }, 3000);
    return () => clearInterval(timer);
  }, [focused, refresh, refreshActivity]);

  // 回到前台时再校准一次（后台期间的事件由根布局的订阅处理）。
  useEffect(() => {
    const sub = AppState.addEventListener('change', (state) => {
      if (state === 'active') void refresh();
    });
    return () => sub.remove();
  }, [refresh]);

  // 伙伴主会话与伙伴工作区只从「伙伴」区进入：任务列表/项目区里不再重复，
  // 否则助手看起来就像一条普通对话、一个普通项目。
  const visible = useMemo(
    () => visibleTaskLists(sessions, projects, buddies),
    [sessions, projects, buddies],
  );
  // 伙伴卡片的状态文案用主会话的未读/更新时间；只建一次 map，避免卡片里 O(n) 查找。
  const sessionMetaById = useMemo(() => {
    const map = new Map<string, SessionMeta>();
    for (const session of sessions) map.set(session.id, session);
    return map;
  }, [sessions]);
  const groups = useMemo(
    () => groupSessions(visible.sessions, visible.projects, { query, pinnedOnly, unreadOnly }),
    [visible, query, pinnedOnly, unreadOnly],
  );
  // 项目区块收起时只保留「任务」分组：原版图一就是「项目 >」下面直接接任务。
  const visibleGroups = useMemo(
    () => (projectsCollapsed ? groups.filter((g) => !g.project) : groups),
    [groups, projectsCollapsed],
  );
  const rows = useMemo(
    () => buildRows(visibleGroups, { expanded, collapsed }),
    [visibleGroups, expanded, collapsed],
  );

  // 新建任务只进草稿页：首次发送才创建会话，取消返回不会在桌面留下空会话。
  // 从项目分组的「+」进来时把项目带进草稿，等价于「在这个项目里新建」。
  /**
   * 右栏当前是否已经停在某个聊天页上。
   *
   * 双栏下切换会话必须 replace（否则返回栈会随每次点击无限增长，
   * 系统返回要按十几次才回到列表）；但第一次进会话必须 push，
   * 否则栈里只剩聊天页，Android 返回键会直接退出应用。
   */
  const onChatPage = usePathname().startsWith('/chat/');

  const navigateTo = useCallback(
    (href: string) => {
      if (docked && onChatPage) router.replace(href as never);
      else router.push(href as never);
    },
    [docked, onChatPage],
  );

  const openSession = useCallback(
    (sessionId: string) => navigateTo(`/chat/${sessionId}`),
    [navigateTo],
  );

  const onNewTask = useCallback(
    (projectId?: string) => {
      navigateTo(
        projectId ? `/chat/new?projectId=${encodeURIComponent(projectId)}` : '/chat/new',
      );
    },
    [navigateTo],
  );

  const fail = (e: unknown) => {
    Alert.alert('操作失败', e instanceof Error ? e.message : String(e));
  };

  // 打开新建伙伴弹层：同时刷新预设头像与模型目录。
  //
  // 两处都只要一次请求，但一个失败不能连累另一个：
  //   - 预设头像失败（多为旧桌面没有该接口）→ 隐藏头像区，让桌面落默认头像；
  //   - 模型目录失败 → 表单仍可提交，主会话跟随全局默认模型。
  const openBuddyCreate = () => {
    const client = useAppStore.getState().client;
    setBuddyCreateOpen(true);
    setAvatarPresets(null);
    setAvatarPresetsError(null);
    setBuddyModelsError(null);
    if (!client) return;
    setBuddyModelsLoading(true);
    client
      .listBuddyAvatarPresets()
      .then((res) => {
        setAvatarPresets(res.presets ?? []);
        setDefaultBuddyAvatar(res.default ?? '');
      })
      .catch((e) => setAvatarPresetsError(errText(e)));
    client
      .listModels()
      .then((res) => setBuddyModels(res))
      .catch((e) => setBuddyModelsError(errText(e)))
      .finally(() => setBuddyModelsLoading(false));
  };

  // 创建伙伴并直接进入它的主会话：桌面已把项目与 canonical 会话一并建好。
  const submitCreateBuddy = async (input: BuddyCreateInput) => {
    if (creatingBuddy) return;
    setCreatingBuddy(true);
    try {
      const buddy = await createBuddy(input);
      setBuddyCreateOpen(false);
      if (buddy.canonicalSessionId) openSession(buddy.canonicalSessionId);
    } catch (e) {
      // 失败时保留弹层与已填草稿：重建一次等于让用户重挑头像和模型。
      fail(e);
    } finally {
      setCreatingBuddy(false);
    }
  };

  // 新建项目：路径留空时由桌面使用当前工作区；创建成功后刷新列表。
  const submitCreateProject = async (input: { name: string; path: string }) => {
    const client = useAppStore.getState().client;
    if (!client || creatingProject) return;
    if (!input.name.trim()) {
      Alert.alert('请输入项目名称');
      return;
    }
    setCreatingProject(true);
    try {
      await client.createProject({ name: input.name, path: input.path || undefined });
      setCreateProjectOpen(false);
      await refresh();
    } catch (e) {
      fail(e);
    } finally {
      setCreatingProject(false);
    }
  };

  // 伙伴长按菜单：暂停/恢复、编辑身份、删除（删除有二次确认）。
  const openBuddyIdentity = async (buddy: BuddyProfile) => {
    const client = useAppStore.getState().client;
    if (!client) return;
    setIdentityFiles(null);
    setIdentityBuddy(buddy);
    try {
      setIdentityFiles(await client.getBuddyFiles(buddy.id));
    } catch (e) {
      setIdentityBuddy(null);
      fail(e);
    }
  };

  const onBuddyMenu = async (key: string) => {
    const buddy = menuBuddy;
    setMenuBuddy(null);
    if (!buddy) return;
    const action = key as BuddyMenuKey;
    try {
      if (action === 'pause' || action === 'resume') {
        void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light);
        await updateBuddy(buddy.id, { status: action === 'pause' ? 'paused' : 'active' });
        return;
      }
      if (action === 'identity') {
        await openBuddyIdentity(buddy);
        return;
      }
      if (action === 'delete') {
        Alert.alert(
          '删除伙伴',
          `「${buddy.displayName}」的主会话会归档，Home 与工作区保留在桌面上。`,
          [
            { text: '取消', style: 'cancel' },
            {
              text: '删除',
              style: 'destructive',
              onPress: () => void deleteBuddy(buddy.id).catch(fail),
            },
          ],
        );
      }
    } catch (e) {
      fail(e);
    }
  };

  const submitBuddyIdentity = async (patch: Partial<BuddyFiles>) => {
    const buddy = identityBuddy;
    const client = useAppStore.getState().client;
    if (!buddy || !client) return;
    if (Object.keys(patch).length === 0) {
      setIdentityBuddy(null);
      return;
    }
    try {
      await client.updateBuddyFiles(buddy.id, patch);
      setIdentityBuddy(null);
      setIdentityFiles(null);
      void Haptics.notificationAsync(Haptics.NotificationFeedbackType.Success);
    } catch (e) {
      // 失败时保留弹层与草稿，用户可以直接重试。
      fail(e);
    }
  };

  const onSessionMenu = async (key: string) => {
    const session = menuSession;
    setMenuSession(null);
    const client = useAppStore.getState().client;
    if (!session || !client) return;
    try {
      if (key === 'pin') {
        await client.updateSession(session.id, { pinned: !session.pinned });
      } else if (key === 'archive') {
        await client.updateSession(session.id, { archived: true });
      } else if (key === 'rename') {
        setRenameTarget({ kind: 'session', id: session.id, name: displayTitle(session) });
        return;
      } else if (key === 'move') {
        setMoveSession(session);
        return;
      } else if (key === 'delete') {
        Alert.alert('删除任务', '将永久删除该任务及全部对话，不可恢复。', [
          { text: '取消', style: 'cancel' },
          {
            text: '删除',
            style: 'destructive',
            onPress: () => {
              void (async () => {
                try {
                  await client.deleteSession(session.id);
                  await refresh();
                } catch (e) {
                  fail(e);
                }
              })();
            },
          },
        ]);
        return;
      }
      await refresh();
    } catch (e) {
      fail(e);
    }
  };

  const onProjectMenu = async (key: string) => {
    const project = menuProject;
    setMenuProject(null);
    const client = useAppStore.getState().client;
    if (!project || !client) return;
    try {
      if (key === 'pin') {
        await client.updateProject(project.id, { pinned: !project.pinned });
      } else if (key === 'rename') {
        setRenameTarget({ kind: 'project', id: project.id, name: project.name });
        return;
      } else if (key === 'delete') {
        Alert.alert('移除项目', '只移除项目分组，里面的任务不会删除。', [
          { text: '取消', style: 'cancel' },
          {
            text: '移除',
            style: 'destructive',
            onPress: () => {
              void (async () => {
                try {
                  await client.deleteProject(project.id);
                  await refresh();
                } catch (e) {
                  fail(e);
                }
              })();
            },
          },
        ]);
        return;
      }
      await refresh();
    } catch (e) {
      fail(e);
    }
  };

  const submitRename = async (name: string) => {
    const target = renameTarget;
    setRenameTarget(null);
    const client = useAppStore.getState().client;
    if (!target || !client || !name.trim()) return;
    try {
      if (target.kind === 'session') {
        await client.updateSession(target.id, { title: name.trim() });
      } else {
        await client.updateProject(target.id, { name: name.trim() });
      }
      await refresh();
    } catch (e) {
      fail(e);
    }
  };

  const submitMove = async (projectId: string) => {
    const session = moveSession;
    setMoveSession(null);
    const client = useAppStore.getState().client;
    if (!session || !client) return;
    try {
      await client.updateSession(session.id, { projectId });
      await refresh();
    } catch (e) {
      fail(e);
    }
  };

  const sessionActions: MenuAction[] = menuSession
    ? [
        { key: 'pin', label: menuSession.pinned ? '取消置顶' : '置顶' },
        { key: 'rename', label: '重命名' },
        { key: 'move', label: '移动到项目' },
        { key: 'archive', label: '归档' },
        { key: 'delete', label: '删除', danger: true },
      ]
    : [];
  const projectActions: MenuAction[] = menuProject
    ? [
        { key: 'pin', label: menuProject.pinned ? '取消置顶' : '置顶' },
        { key: 'rename', label: '重命名' },
        { key: 'delete', label: '移除项目', danger: true },
      ]
    : [];

  // 双栏左栏是根布局的一部分：配对/连接态由导航栈里的页面整页处理。
  // 即便如此 AdaptiveShell 也只在 ready 时才启用双栏，这里再兜一层，
  // 防止「旋转瞬间 status 恰好回落」时左栏画出空白面板。
  if (docked && status !== 'ready') {
    return (
      <View style={styles.empty}>
        <Text style={{ color: theme.textTertiary, fontSize: 13 }}>
          {status === 'error' ? '连不上桌面' : '正在连接桌面…'}
        </Text>
      </View>
    );
  }
  // 堆叠（路由页）形态下这些整页状态由自己渲染。
  if (standalone && status === 'unpaired') return <Redirect href="/pair" />;
  if (standalone && (status === 'boot' || status === 'connecting')) {
    return (
      <SafeAreaView style={[styles.root, { backgroundColor: theme.layout }]} edges={['top']}>
        <Spinner label="正在连接桌面…" color={theme.textTertiary} />
      </SafeAreaView>
    );
  }
  if (standalone && status === 'pending') {
    return (
      <SafeAreaView style={[styles.root, { backgroundColor: theme.layout }]} edges={['top']}>
        <View style={styles.centerBody}>
          <Text style={[styles.bigTitle, { color: theme.text }]}>等待你允许</Text>
          <Text style={{ color: theme.textSecondary, fontSize: 14, lineHeight: 21 }}>
            这台设备已经连上，但还没有被允许。{'\n'}
            请在电脑上打开 CoFellow →「远程设备」→ 点这台设备的「允许」，然后点下面。
          </Text>
          <PrimaryButton label="我已允许，重新检查" onPress={() => void refresh()} theme={theme} />
          <Pressable onPress={() => router.push('/settings')}>
            <Text style={{ color: theme.textTertiary, fontSize: 13 }}>换一条配对链接</Text>
          </Pressable>
        </View>
      </SafeAreaView>
    );
  }
  if (standalone && status === 'error') {
    return (
      <SafeAreaView style={[styles.root, { backgroundColor: theme.layout }]} edges={['top']}>
        <View style={styles.centerBody}>
          <Text style={[styles.bigTitle, { color: theme.text }]}>连不上桌面</Text>
          {error ? <ErrorNote text={error} theme={theme} /> : null}
          <PrimaryButton label="重试" onPress={() => void useAppStore.getState().hydrate()} theme={theme} />
          <Pressable onPress={() => router.push('/settings')}>
            <Text style={{ color: theme.textTertiary, fontSize: 13 }}>换一条配对链接</Text>
          </Pressable>
        </View>
      </SafeAreaView>
    );
  }

  return (
    <View style={styles.root}>
      {/* 设备行：显示当前连接的电脑，点进「设备/连接」页（不是折叠列表）。 */}
      <Pressable
        style={styles.workspaceRow}
        onPress={() => router.push('/settings')}
        accessibilityRole="button"
        accessibilityLabel="设备与连接"
      >
        <View style={[styles.workspaceLogo, { borderColor: theme.border }]}>
          <SystemIcon
            osId={system?.osId}
            platform={system?.os}
            theme={theme}
            size={18}
            fallbackText={hostname}
          />
        </View>
        <Text numberOfLines={1} style={[styles.workspaceName, { color: theme.text }]}>
          {hostname || '本机'}
        </Text>
        <View
          accessibilityLabel={online ? '在线' : '离线'}
          style={{
            width: 8,
            height: 8,
            borderRadius: 4,
            marginRight: 6,
            backgroundColor: online ? theme.success : theme.textTertiary,
          }}
        />
        <ChevronRight color={theme.textSecondary} size={18} />
      </Pressable>

      {/* 新建任务 */}
      <Pressable
        style={styles.newTaskRow}
        onPress={() => void onNewTask()}
        accessibilityRole="button"
        accessibilityLabel="新建任务"
      >
        <View style={[styles.roundIcon, { borderColor: theme.border }]}>
          <Plus color={theme.textSecondary} size={16} />
        </View>
        <Text style={{ color: theme.text, fontSize: 17 }}>新建任务</Text>
      </Pressable>

      <View style={[styles.divider, { backgroundColor: theme.border }]} />

      {/* 伙伴：主会话只从这里进入，任务列表里已剔除 */}
      <View style={styles.buddyHeader}>
        <Text style={{ color: theme.textSecondary, fontSize: 17 }}>伙伴</Text>
        <View style={styles.flex} />
        <Pressable
          accessibilityLabel="新建伙伴"
          onPress={openBuddyCreate}
          style={styles.iconButton}
        >
          <Plus color={theme.textSecondary} size={18} />
        </Pressable>
      </View>
      {buddies.length === 0 ? (
        <Pressable
          accessibilityLabel="创建一个长期伙伴"
          onPress={openBuddyCreate}
          style={[styles.buddyEmpty, { borderColor: theme.border }]}
        >
          <Text style={{ color: theme.textTertiary, fontSize: 13 }}>
            创建一个长期伙伴：它有自己的项目、记忆与技能。
          </Text>
        </Pressable>
      ) : (
        <ScrollView
          horizontal
          showsHorizontalScrollIndicator={false}
          style={styles.buddyScroller}
          contentContainerStyle={styles.buddyStrip}
        >
          {buddies.map((buddy) => {
            const meta = buddy.canonicalSessionId
              ? sessionMetaById.get(buddy.canonicalSessionId)
              : undefined;
            return (
              <Pressable
                accessibilityLabel={`伙伴 ${buddy.displayName}`}
                key={buddy.id}
                onPress={() => {
                  if (buddy.canonicalSessionId) openSession(buddy.canonicalSessionId);
                }}
                onLongPress={() => setMenuBuddy(buddy)}
                delayLongPress={350}
                style={[
                  styles.buddyCard,
                  {
                    backgroundColor: theme.fillSecondary,
                    borderColor: theme.border,
                    opacity: buddy.status === 'paused' ? 0.6 : 1,
                  },
                ]}
              >
                <BuddyAvatar
                  buddy={buddy}
                  size={40}
                  theme={theme}
                  // 头像动效与桌面同源：等待确认/未读 → waiting，运行中 → thinking。
                  state={
                    meta?.awaitingInteraction || meta?.unread
                      ? 'waiting'
                      : meta?.running
                        ? 'thinking'
                        : 'idle'
                  }
                  animated={buddy.status === 'active'}
                />
                <View style={styles.flex}>
                  <View style={styles.buddyNameRow}>
                    <Text
                      numberOfLines={1}
                      style={{ color: theme.text, fontSize: 15, fontWeight: '600' }}
                    >
                      {buddy.displayName}
                    </Text>
                    {meta?.awaitingInteraction ? (
                      <View style={[styles.buddyUnreadDot, { backgroundColor: theme.warning }]} />
                    ) : meta?.unread ? (
                      <View style={[styles.buddyUnreadDot, { backgroundColor: theme.primary }]} />
                    ) : null}
                  </View>
                  <Text
                    numberOfLines={1}
                    style={{
                      color: buddy.status === 'paused' ? theme.warning : theme.textTertiary,
                      fontSize: 12,
                    }}
                  >
                    {buddySubtitle(buddy, meta)}
                  </Text>
                </View>
              </Pressable>
            );
          })}
        </ScrollView>
      )}

      {/* 标题行：搜索 / 筛选 */}
      <View style={styles.listHeader}>
        <Text style={{ color: theme.textSecondary, fontSize: 17 }}>任务列表</Text>
        <View style={styles.flex} />
        <Pressable accessibilityLabel="搜索" onPress={() => setSearchOpen((v) => !v)} style={styles.iconButton}>
          <Search color={searchOpen ? theme.text : theme.textSecondary} size={19} />
        </Pressable>
        <Pressable accessibilityLabel="筛选" onPress={() => setFilterOpen((v) => !v)} style={styles.iconButton}>
          <SlidersHorizontal color={filterOpen ? theme.text : theme.textSecondary} size={19} />
        </Pressable>
      </View>

      {searchOpen ? (
        <View style={[styles.searchBox, { backgroundColor: theme.fillSecondary, borderColor: theme.border }]}>
          <Search color={theme.textTertiary} size={15} />
          <TextInput
            value={query}
            onChangeText={setQuery}
            placeholder="搜索任务"
            placeholderTextColor={theme.textTertiary}
            autoFocus
            style={{ flex: 1, color: theme.text, fontSize: 15, paddingVertical: 8 }}
          />
        </View>
      ) : null}

      {filterOpen ? (
        <View style={styles.filterRow}>
          <FilterChip label="只看置顶" active={pinnedOnly} theme={theme} onPress={() => setPinnedOnly((v) => !v)} />
          <FilterChip label="只看未读" active={unreadOnly} theme={theme} onPress={() => setUnreadOnly((v) => !v)} />
        </View>
      ) : null}

      {/* 项目栏：折叠整个项目区块 + 全局新建 */}
      <View style={styles.projectsBar}>
        <Pressable
          style={styles.projectsToggle}
          onPress={() => setProjectsCollapsed((v) => !v)}
          accessibilityLabel={projectsCollapsed ? '展开项目' : '收起项目'}
        >
          <Text style={{ color: theme.textSecondary, fontSize: 15 }}>项目</Text>
          {projectsCollapsed ? (
            <ChevronRight color={theme.textTertiary} size={16} />
          ) : (
            <ChevronDown color={theme.textTertiary} size={16} />
          )}
        </Pressable>
        <View style={styles.flex} />
        <Pressable
          accessibilityLabel="新建项目"
          onPress={() => setCreateProjectOpen(true)}
          style={styles.iconButton}
        >
          <FolderPlus color={theme.textSecondary} size={18} />
        </Pressable>
        <Pressable
          accessibilityLabel="新建任务（不属于任何项目）"
          onPress={() => void onNewTask()}
          style={styles.iconButton}
        >
          <Plus color={theme.textSecondary} size={18} />
        </Pressable>
      </View>

      <FlatList
        data={rows}
        keyExtractor={(row) => row.key}
        contentContainerStyle={styles.listContent}
        keyboardShouldPersistTaps="handled"
        refreshControl={
          <RefreshControl refreshing={loading} onRefresh={() => void refresh()} tintColor={theme.textTertiary} />
        }
        ListEmptyComponent={
          loading ? undefined : (
            <View style={styles.empty}>
              <Text style={{ color: theme.textSecondary, fontSize: 14 }}>
                {listError ? listError : '还没有任务。点「新建任务」开始。'}
              </Text>
            </View>
          )
        }
        renderItem={({ item }) => (
          <ListRowView
            row={item}
            theme={theme}
            onToggleGroup={(id) => setCollapsed((prev) => ({ ...prev, [id]: !prev[id] }))}
            onExpandGroup={(id) => setExpanded((prev) => ({ ...prev, [id]: true }))}
            onNewTaskIn={(id) => void onNewTask(id === UNGROUPED_ID ? undefined : id)}
            onSessionLongPress={(session) => {
              void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Medium);
              setMenuSession(session);
            }}
            onProjectMenu={(id) => {
              const project = projects.find((p) => p.id === id);
              if (project) {
                void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Medium);
                setMenuProject(project);
              }
            }}
            onOpen={openSession}
            active={activeSessionId}
          />
        )}
      />

      {/* 底部账号条：本机 + 设置 */}
      <View style={[styles.footer, { borderTopColor: theme.border }]}>
        <View style={[styles.avatar, { borderColor: theme.border }]}>
          <SystemIcon
            osId={system?.osId}
            platform={system?.os}
            theme={theme}
            size={18}
            fallbackText={hostname}
          />
        </View>
        <Text numberOfLines={1} style={{ color: theme.text, fontSize: 15, flex: 1 }}>
          {hostname || '本机'}
        </Text>
        <Pressable accessibilityLabel="设置" onPress={() => router.push('/settings')} style={styles.iconButton}>
          <Settings2 color={theme.textSecondary} size={20} />
        </Pressable>
      </View>

      <MenuSheet
        visible={menuSession != null}
        title={menuSession ? displayTitle(menuSession) : ''}
        actions={sessionActions}
        theme={theme}
        onClose={() => setMenuSession(null)}
        onSelect={(key) => void onSessionMenu(key)}
      />
      <MenuSheet
        visible={menuProject != null}
        title={menuProject?.name}
        actions={projectActions}
        theme={theme}
        onClose={() => setMenuProject(null)}
        onSelect={(key) => void onProjectMenu(key)}
      />
      <ProjectSheet
        visible={moveSession != null}
        onClose={() => setMoveSession(null)}
        theme={theme}
        projects={visible.projects}
        selectedId={moveSession?.projectId ?? ''}
        onSelect={(projectId) => void submitMove(projectId)}
      />
      <PromptSheet
        visible={renameTarget != null}
        title={renameTarget?.kind === 'project' ? '重命名项目' : '重命名任务'}
        initial={renameTarget?.name ?? ''}
        theme={theme}
        onCancel={() => setRenameTarget(null)}
        onSubmit={(name) => void submitRename(name)}
      />
      <CreateProjectSheet
        visible={createProjectOpen}
        theme={theme}
        client={client}
        submitting={creatingProject}
        onCancel={() => {
          if (!creatingProject) setCreateProjectOpen(false);
        }}
        onSubmit={(input) => void submitCreateProject(input)}
      />
      <BuddyCreateSheet
        visible={buddyCreateOpen}
        theme={theme}
        submitting={creatingBuddy}
        presets={avatarPresets}
        presetsLoading={buddyCreateOpen && !avatarPresets && !avatarPresetsError}
        presetsError={avatarPresetsError}
        defaultAvatar={defaultBuddyAvatar}
        models={buddyModels}
        modelsLoading={buddyModelsLoading}
        modelsError={buddyModelsError}
        onCancel={() => {
          if (!creatingBuddy) setBuddyCreateOpen(false);
        }}
        onSubmit={(input) => void submitCreateBuddy(input)}
      />
      <MenuSheet
        visible={menuBuddy != null}
        title={menuBuddy?.displayName}
        actions={menuBuddy ? buddyMenuActions(menuBuddy) : []}
        theme={theme}
        onClose={() => setMenuBuddy(null)}
        onSelect={(key) => void onBuddyMenu(key)}
      />
      <BuddyIdentitySheet
        visible={identityBuddy != null}
        buddyName={identityBuddy?.displayName ?? ''}
        files={identityFiles}
        theme={theme}
        onCancel={() => {
          setIdentityBuddy(null);
          setIdentityFiles(null);
        }}
        onSave={(patch) => void submitBuddyIdentity(patch)}
      />
    </View>
  );
}

function FilterChip({
  label,
  active,
  theme,
  onPress,
}: {
  label: string;
  active: boolean;
  theme: Theme;
  onPress: () => void;
}) {
  return (
    <Pressable
      onPress={onPress}
      style={[
        styles.chip,
        {
          borderColor: active ? theme.textSecondary : theme.border,
          backgroundColor: active ? theme.fillSecondary : 'transparent',
        },
      ]}
    >
      <Text style={{ color: active ? theme.text : theme.textSecondary, fontSize: 13 }}>{label}</Text>
    </Pressable>
  );
}

function ListRowView({
  row,
  theme,
  onToggleGroup,
  onExpandGroup,
  onNewTaskIn,
  onSessionLongPress,
  onProjectMenu,
  onOpen,
  active,
}: {
  row: ListRow;
  theme: Theme;
  onToggleGroup: (id: string) => void;
  onExpandGroup: (id: string) => void;
  onNewTaskIn: (id: string) => void;
  onSessionLongPress: (session: SessionMeta) => void;
  onProjectMenu: (id: string) => void;
  /** 打开会话（窄屏 push / 双栏 replace 由上层决定）。 */
  onOpen: (id: string) => void;
  /** 双栏下右栏正在展示的会话 id。 */
  active?: string;
}) {
  if (row.kind === 'group') {
    // 「任务」（未归类）在项目列表最下面，用小标题而不是文件夹行：
    // 项目才是分组主体，独立任务只是收件箱。
    if (!row.project) {
      return (
        <Pressable style={styles.taskGroupRow} onPress={() => onToggleGroup(row.groupId)}>
          <Text style={{ color: theme.textSecondary, fontSize: 15 }}>{row.name}</Text>
          {row.collapsed ? (
            <ChevronRight color={theme.textTertiary} size={16} />
          ) : (
            <ChevronDown color={theme.textTertiary} size={16} />
          )}
          <View style={styles.flex} />
          <Text style={{ color: theme.textTertiary, fontSize: 13 }}>{row.count}</Text>
          <Pressable
            accessibilityLabel="新建任务"
            onPress={() => onNewTaskIn(row.groupId)}
            hitSlop={8}
            style={styles.smallIconButton}
          >
            <Plus color={theme.textTertiary} size={16} />
          </Pressable>
        </Pressable>
      );
    }
    return (
      <Pressable
        style={styles.groupRow}
        onPress={() => onToggleGroup(row.groupId)}
        onLongPress={() => onProjectMenu(row.groupId)}
        delayLongPress={350}
      >
        <Folder color={theme.textSecondary} size={17} />
        <Text numberOfLines={1} style={{ color: theme.text, fontSize: 16, flex: 1 }}>
          {row.name}
        </Text>
        {/* 原版项目行右侧：⋯（编辑/置顶/移除）→ 文件侧栏（暂不实现）→ ＋ */}
        <Pressable
          accessibilityLabel={`${row.name} 项目菜单`}
          onPress={() => onProjectMenu(row.groupId)}
          hitSlop={6}
          style={styles.smallIconButton}
        >
          <MoreHorizontal color={theme.textTertiary} size={18} />
        </Pressable>
        <Pressable
          accessibilityLabel={`在 ${row.name} 新建任务`}
          onPress={() => onNewTaskIn(row.groupId)}
          hitSlop={6}
          style={styles.smallIconButton}
        >
          <Plus color={theme.textTertiary} size={16} />
        </Pressable>
      </Pressable>
    );
  }

  if (row.kind === 'more') {
    return (
      <Pressable style={styles.moreRow} onPress={() => onExpandGroup(row.groupId)}>
        <Text style={{ color: theme.textTertiary, fontSize: 14 }}>显示更多（还有 {row.remaining} 条）</Text>
      </Pressable>
    );
  }

  return (
    <SessionRow
      session={row.session}
      theme={theme}
      active={active === row.session.id}
      onLongPress={() => onSessionLongPress(row.session)}
      onOpen={onOpen}
    />
  );
}

function SessionRow({
  session,
  theme,
  active,
  onLongPress,
  onOpen,
}: {
  session: SessionMeta;
  theme: Theme;
  /** 双栏下右栏正在展示这个会话：行底色标出来，避免「点了没反应」的错觉。 */
  active: boolean;
  onLongPress: () => void;
  onOpen: (id: string) => void;
}) {
  const archive = useAppStore((s) => s.archiveSession);
  // 行首只画一个状态：待确认 > 运行中 > 未读 > 置顶 > 空圈。
  const status = sessionRowStatus(session);

  const onArchive = async () => {
    void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light);
    try {
      await archive(session.id);
    } catch (e) {
      Alert.alert('归档失败', e instanceof Error ? e.message : String(e));
    }
  };

  return (
    <Pressable
      accessibilityRole="button"
      onPress={() => onOpen(session.id)}
      onLongPress={onLongPress}
      delayLongPress={350}
      style={({ pressed }) => [
        styles.sessionRow,
        active && { backgroundColor: theme.fillSecondary },
        pressed && { backgroundColor: theme.fillSecondary },
      ]}
    >
      {/*
        左侧状态（互斥）：
          awaiting  —— 审批/提问在等用户，seat 仍是 running，但这是唯一能推进的动作
          running   —— 该会话正在执行一轮（与桌面侧栏同一个 seat 事实）
          unread    —— 未读实心点
          pinned    —— 置顶图钉
          plain     —— 空圈
      */}
      <View style={styles.statusSlot}>
        {status === 'awaiting' ? (
          <View
            accessibilityLabel="等待你确认"
            style={[styles.unreadDot, { backgroundColor: theme.warning }]}
          />
        ) : status === 'running' ? (
          <ActivityIndicator size={12} color={theme.textTertiary} accessibilityLabel="运行中" />
        ) : status === 'unread' ? (
          <View style={[styles.unreadDot, { backgroundColor: theme.text }]} />
        ) : status === 'pinned' ? (
          <Pin color={theme.textTertiary} size={13} />
        ) : (
          <View style={[styles.hollowDot, { borderColor: theme.border }]} />
        )}
      </View>

      <Text numberOfLines={1} style={{ color: theme.text, fontSize: 16, flex: 1 }}>
        {displayTitle(session)}
      </Text>

      {/* worktree 任务标记：与桌面侧栏的 FolderGit2 同义，执行目录是派生 worktree */}
      {session.worktreeRoot ? (
        <FolderGit2 color={theme.textTertiary} size={13} accessibilityLabel="worktree 任务" />
      ) : null}

      <View style={styles.meta}>
        <Clock color={theme.textTertiary} size={12} />
        <Text style={{ color: theme.textTertiary, fontSize: 12 }}>
          {formatRelativeTime(session.updatedAt)}
        </Text>
      </View>

      <Pressable accessibilityLabel="归档" onPress={() => void onArchive()} hitSlop={10} style={styles.smallIconButton}>
        <Archive color={theme.textTertiary} size={16} />
      </Pressable>
    </Pressable>
  );
}

/** displayTitle 去掉「项目 · 」前缀：分组头已经表达了项目。 */
function displayTitle(s: SessionMeta): string {
  const title = s.title || '未命名任务';
  const prefix = s.projectId ? `${s.projectId} · ` : '';
  return prefix && title.startsWith(prefix) ? title.slice(prefix.length) : title;
}

/** errText 只取错误的可读文案（新建伙伴弹层的次级错误行用）。 */
function errText(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

const styles = StyleSheet.create({
  root: { flex: 1 },
  flex: { flex: 1 },
  workspaceRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
    paddingHorizontal: 18,
    paddingTop: 10,
    paddingBottom: 8,
  },
  workspaceLogo: {
    width: 30,
    height: 30,
    borderRadius: 8,
    borderWidth: StyleSheet.hairlineWidth,
    alignItems: 'center',
    justifyContent: 'center',
  },
  workspaceName: { fontSize: 20, fontWeight: '600', maxWidth: '70%' },
  newTaskRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
    paddingHorizontal: 18,
    paddingVertical: 12,
  },
  roundIcon: {
    width: 26,
    height: 26,
    borderRadius: 13,
    borderWidth: StyleSheet.hairlineWidth,
    alignItems: 'center',
    justifyContent: 'center',
  },
  divider: { height: StyleSheet.hairlineWidth, marginTop: 4 },
  buddyHeader: {
    flexDirection: 'row',
    alignItems: 'center',
    paddingHorizontal: 18,
    paddingTop: 10,
    paddingBottom: 4,
  },
  // ScrollView 默认 flexGrow:1，会把横向伙伴条拉满剩余高度（卡片变成一大块空白）。
  // 显式只占内容高度；内容按顶部对齐，卡片保持自身 padding 的高度。
  buddyScroller: { flexGrow: 0, flexShrink: 0 },
  buddyStrip: { paddingHorizontal: 16, paddingBottom: 10, gap: 12, alignItems: 'center' },
  buddyCard: {
    width: 190,
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 14,
    paddingHorizontal: 12,
    paddingVertical: 10,
  },
  buddyNameRow: { flexDirection: 'row', alignItems: 'center', gap: 6 },
  buddyUnreadDot: { width: 6, height: 6, borderRadius: 3 },
  buddyEmpty: {
    marginHorizontal: 16,
    marginBottom: 8,
    borderWidth: StyleSheet.hairlineWidth,
    borderStyle: 'dashed',
    borderRadius: 12,
    paddingHorizontal: 12,
    paddingVertical: 10,
  },
  listHeader: {
    flexDirection: 'row',
    alignItems: 'center',
    paddingHorizontal: 18,
    paddingTop: 14,
    paddingBottom: 6,
  },
  iconButton: { width: 40, height: 40, alignItems: 'center', justifyContent: 'center' },
  smallIconButton: { width: 32, height: 32, alignItems: 'center', justifyContent: 'center' },
  searchBox: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
    marginHorizontal: 16,
    marginBottom: 6,
    paddingHorizontal: 10,
    borderRadius: 10,
    borderWidth: StyleSheet.hairlineWidth,
  },
  filterRow: { flexDirection: 'row', gap: 8, paddingHorizontal: 16, paddingBottom: 6 },
  chip: { paddingHorizontal: 10, paddingVertical: 6, borderRadius: 999, borderWidth: StyleSheet.hairlineWidth },
  projectsBar: {
    flexDirection: 'row',
    alignItems: 'center',
    paddingHorizontal: 18,
    paddingVertical: 2,
  },
  projectsToggle: { flexDirection: 'row', alignItems: 'center', gap: 4, paddingVertical: 6 },
  listContent: { paddingBottom: 24 },
  // 与顶部「项目」栏同构：小号灰字 + 折叠箭头，没有文件夹图标。
  taskGroupRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 4,
    paddingHorizontal: 18,
    paddingTop: 16,
    paddingBottom: 2,
  },
  groupRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
    paddingHorizontal: 18,
    paddingTop: 14,
    paddingBottom: 4,
  },
  sessionRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
    paddingLeft: 18,
    paddingRight: 10,
    minHeight: 48,
  },
  statusSlot: { width: 18, alignItems: 'center' },
  unreadDot: { width: 7, height: 7, borderRadius: 4 },
  hollowDot: { width: 9, height: 9, borderRadius: 5, borderWidth: 1 },
  meta: { flexDirection: 'row', alignItems: 'center', gap: 3 },
  moreRow: { paddingLeft: 46, paddingVertical: 10 },
  empty: { padding: 32, alignItems: 'center' },
  footer: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
    paddingHorizontal: 16,
    paddingTop: 8,
    paddingBottom: 6,
    borderTopWidth: StyleSheet.hairlineWidth,
  },
  avatar: {
    width: 32,
    height: 32,
    borderRadius: 16,
    borderWidth: StyleSheet.hairlineWidth,
    alignItems: 'center',
    justifyContent: 'center',
  },
  centerBody: { flex: 1, justifyContent: 'center', gap: 14, paddingHorizontal: 28 },
  bigTitle: { fontSize: 22, fontWeight: '700' },
});
