import { create } from 'zustand';
import { api } from '../services/api';
import {
  AttachmentMeta,
  BuddyProfile,
  ModelsResponse,
  ModelMessage,
  PendingInteraction,
  ProjectItem,
  QueueResponse,
  SessionMeta,
  SkillInfo,
  SnapshotResponse,
  ToolInfo,
  TurnEvent,
} from '../types';
import {
  decideNotification,
  isWebNotificationEnabled,
  setNotificationClickHandler,
  showWebNotification,
} from '../lib/webNotifications';
import {
  emptyStream,
  markAnswered,
  reconcilePending,
  settledCovered,
  streamApplyEvent,
  streamIsRunning,
  type StreamState,
} from '@shared/stream';
import { isRecord, payloadString } from '@shared/events';
import { CHAT_THEME_DARK, CHAT_THEME_LIGHT } from '@shared/theme';
import { applyChatTheme } from '../lib/theme';
import {
  applyTypography,
  loadPreferences,
  resolveThemeFromPrefs,
  savePreferences,
  setThemeModePreference,
} from '../lib/prefs';
import {
  DEFAULT_PREFERENCES,
  normalizeChatFontSize,
  normalizeCodeFontSize,
  type Preferences,
  type ThemeMode,
} from '@shared/preferences';
import type { Message as SharedMessage } from '@shared/contract';

export type AppView =
  | 'chat'
  | 'usage'
  | 'automations'
  | 'memory'
  | 'knowledge'
  | 'archives'
  | 'settings'
  | 'plugins';
export type SidePaneTab = 'files' | 'changes' | 'graph';

/**
 * ConnectionState 是到桌面端的实时连接状态。
 *
 * 与 error 分开：error 是「某个操作失败了」，一次性、要用户处理；
 * connection 是「管道通不通」，持续存在、会自动恢复。
 * 混在一起会让用户分不清「刚才发消息失败了」和「现在断网了」。
 */
export type ConnectionState = 'online' | 'reconnecting' | 'offline';

interface AppState {
  theme: 'dark' | 'light';
  activeView: AppView;
  sessions: SessionMeta[];
  projects: ProjectItem[];
  buddies: BuddyProfile[];
  sessionsLoading: boolean;
  projectsLoading: boolean;
  buddiesLoading: boolean;
  sessionsError: string | null;
  projectsError: string | null;
  buddiesError: string | null;
  activeSessionId: string | null;
  activeSnapshot: SnapshotResponse | null;
  isDraft: boolean;
  draftProject: ProjectItem | null;
  draftExecution?: {
    permissionMode?: string;
    /** 计划模式是独立开关（不是权限档位），与桌面/手机同语义。 */
    planEnabled?: boolean;
    providerId?: string;
    modelId?: string;
    reasoningLevel?: string;
  };
  /**
   * stream 是当前轮的实时归约状态（@shared/stream 的 StreamState）。
   *
   * 为什么不是「一个拼装好的 assistant 消息」：
   *   - 片段顺序必须是模型真实产出顺序（思考 / 正文 / 工具交错），拼成单条
   *     消息后再按类型分组会丢掉这个顺序；
   *   - 事件重放与断流恢复需要 (turnId, seq) 幂等归约、按码点倒摘半截正文、
   *     增量的去重拼接——这些逻辑与手机端完全相同，共用一份才不会两端漂移。
   *
   * 渲染侧用 streamRows(stream) 取「已结算行 + 活动行」，再与历史行合并。
   */
  stream: StreamState;
  /**
   * queue 是当前会话的排队消息（轮次运行中提交的先排在这里）。
   *
   * 为什么放进 store 而不是某个组件的 useState：它与 stream 一样是
   * 「服务端状态的实时投影」——轮末、插话、删除都会在别处改变它。
   * 放在组件里，切会话就会丢掉，重新挂载又要重拉一次。
   */
  queue: QueueResponse;
  // compactionNotices 按会话保存上下文压缩提示。
  // 与 messages 分开：提示不是对话内容，不能进入模型历史或消息快照。
  compactionNotices: Record<string, string[]>;
  // compacting 按会话记录正在进行的压缩（context.compacting started）。
  // 终态到达后清除；UI 可用它显示「正在压缩」而不是空白等待。
  compacting: Record<string, { operationId: string; status: string; trigger: string }>;
  isGenerating: boolean;
  isLoadingSession: boolean;
  searchQuery: string;
  composerDraft: string;
  config: any;
  // hostname 是当前连接桌面电脑的主机名，取不到时为空。
  // 手机端顶部用它显示「连的是哪台机器」——用户可能同时连多台。
  hostname: string;
  /**
   * connection 是实时连接状态，供顶部横幅显示。
   *
   * 三个值各有含义，不能合并：
   *   - online      正常，不显示任何东西
   *   - reconnecting 正在重连（断线了但会自己恢复），显示转圈横幅
   *   - offline     重连失败，需要用户知道「现在看到的可能是旧的」
   * 只在 online → 其它 的切换时提示，避免抖动时反复闪。
   */
  connection: ConnectionState;
  modelsData: ModelsResponse | null;
  skills: SkillInfo[];
  tools: ToolInfo[];
  error: string | null;
  terminalDrawerOpen: boolean;
  terminalDrawerHeight: number;
  sidePaneOpen: boolean;
  sidePaneTab: SidePaneTab;
  sidePaneWidth: number;

  // Actions
  setTheme: (theme: 'dark' | 'light') => void;
  // 外观：主题模式（含跟随系统）、正文字号、代码字号。
  prefs: Preferences;
  setThemeMode: (mode: ThemeMode) => void;
  setChatFontSize: (size: number) => void;
  setCodeFontSize: (size: number) => void;
  resetAppearance: () => void;
  setActiveView: (view: AppView) => void;
  toggleTerminalDrawer: (open?: boolean) => void;
  setTerminalDrawerHeight: (height: number) => void;
  toggleSidePane: (open?: boolean) => void;
  setSidePaneTab: (tab: SidePaneTab) => void;
  setSidePaneWidth: (width: number) => void;
  setSearchQuery: (query: string) => void;
  setComposerDraft: (draft: string) => void;
  startDraftSession: (project?: ProjectItem) => void;
  setDraftExecution: (execution: Partial<NonNullable<AppState['draftExecution']>>) => void;
  init: () => Promise<void>;
  loadSessions: () => Promise<void>;
  loadProjects: () => Promise<void>;
  loadBuddies: () => Promise<void>;
  createBuddy: (name: string, description?: string) => Promise<BuddyProfile>;
  createProject: (name: string, path?: string) => Promise<ProjectItem>;
  updateProject: (id: string, updates: Partial<ProjectItem>) => Promise<ProjectItem>;
  deleteProject: (id: string) => Promise<void>;
  loadModels: () => Promise<void>;
  loadSkillsAndTools: () => Promise<void>;
  selectSession: (id: string) => Promise<void>;
  // startNotableEvents 建立跨会话关注流（浏览器通知）。幂等：重复调用不会重复订阅。
  startNotableEvents: () => void;
  // stopNotableEvents 解除订阅（应用卸载/测试清理用）。
  stopNotableEvents: () => void;
  createSession: (title?: string, workspacePath?: string, projectId?: string) => Promise<string>;
  deleteSession: (id: string) => Promise<void>;
  forkSession: (id: string, messageIndex?: number) => Promise<string>;
  switchSessionModel: (
    providerId: string,
    modelId: string,
    reasoningLevel?: string
  ) => Promise<void>;
  updateSessionMeta: (
    id: string,
    updates: {
      title?: string;
      pinned?: boolean;
      archived?: boolean;
      projectId?: string;
      groupId?: string;
      providerId?: string;
      modelId?: string;
      reasoningLevel?: string;
      permissionMode?: string;
      /** 计划模式独立开关：与 permissionMode 分开提交（桌面/手机同语义）。 */
      planEnabled?: boolean;
    }
  ) => Promise<void>;
  sendMessage: (text: string, attachments?: AttachmentMeta[]) => Promise<void>;
  // recoverSession 在页面重新可见/恢复联网后追平当前会话（重拉快照 + 重订 SSE）。
  recoverSession: () => Promise<void>;
  editAndResend: (messageIndex: number, newText: string) => Promise<void>;
  interrupt: () => Promise<void>;
  retry: () => Promise<void>;
  respondPermission: (
    requestId: string,
    kind: 'allow' | 'deny',
    scope: 'once' | 'session',
    reason?: string
  ) => Promise<void>;
  respondQuestions: (
    requestId: string,
    answers: Record<string, string>
  ) => Promise<void>;
  respondPlanApproval: (
    requestId: string,
    approved: boolean,
    reason?: string,
    declined?: boolean
  ) => Promise<void>;
  // 排队消息：轮次运行中提交的会先进队列，由内核在轮末按序发送。
  refreshQueue: () => Promise<void>;
  removeQueued: (ref: string) => Promise<void>;
  sendQueuedNow: (ref: string) => Promise<void>;
  resumeQueue: () => Promise<void>;
  // steer 插话：把这段文本注入正在跑的轮次，而不是排到下一轮。
  steer: (text: string) => Promise<void>;
}

let activeEventUnsub: (() => void) | null = null;
// recovering 标记「已排队一次断线恢复」，防止 EventSource 连续 error 反复重入。
let recovering = false;
// notableEventUnsub 是跨会话关注流的订阅（浏览器通知的事实来源）。
// 它在应用生命周期内只建一次，不随会话切换重建：通知要覆盖所有会话。
let notableEventUnsub: (() => void) | null = null;

// subscribeActiveSession 把事件流接到「当前显示的会话」上。
//
// 抽成独立函数而不是内联在 selectSession 里：selectSession 与 recoverSession
// 都要做同一件事（先解旧订阅、再按游标重订），两处各写一遍迟早漂移——
// 其中一处忘了解旧订阅，就会出现「两个会话的事件同时往一个界面推」。
function subscribeActiveSession(
  sessionId: string,
  fromSeq: number,
  set: (partial: any) => void,
  get: () => any,
  turnId?: string
) {
  if (activeEventUnsub) {
    activeEventUnsub();
    activeEventUnsub = null;
  }
  activeEventUnsub = api.subscribeEvents(
    sessionId,
    fromSeq,
    (event: TurnEvent) => {
      handleIncomingEvent(event, set, get);
    },
    (err) => {
      console.warn('SSE stream notice:', err);
      // EventSource 会自己重连，但**重连不会补回断线期间的事件**：
      // 它只从服务端当前的游标继续，中间错过的 turn.finished 永远不会再来。
      // 所以断线时主动走一次恢复（重拉快照 + 从新游标重订）。
      //
      // 两道防抖缺一不可：
      //   - 延迟 1.5 秒，与 EventSource 自己的重连错开；
      //   - recovering 标志防止「服务端整个不可用」时反复排队恢复
      //     （EventSource 在彻底断网时会持续触发 error，不挡住就是死循环）。
      if (recovering || get().activeSessionId !== sessionId) return;
      recovering = true;
      // 断线时立刻把横幅打出来：用户需要知道「现在是断的」，
      // 而不是等到恢复失败才意识到。
      set({ connection: 'reconnecting' });
      window.setTimeout(() => {
        recovering = false;
        if (get().activeSessionId === sessionId) {
          void get().recoverSession();
        }
      }, 1500);
    },
    turnId
  );
}

// applyTheme 把主题应用到文档，并同步浏览器/系统状态栏的配色。
//
// 三处需要一致：data-theme 属性（CSS）、theme-color meta（手机状态栏）、
// localStorage（index.html 的首帧脚本读取）。集中在这里，
// 避免「切了主题但状态栏还是旧颜色」这类只在手机上可见的偏差。
function applyTheme(theme: 'dark' | 'light') {
  const dark = theme === 'dark';
  document.documentElement.setAttribute('data-theme', theme);
  // 颜色变量的唯一来源是 shared/theme.ts（手机端读同一份），
  // 这里把对应的一套写进 CSS 变量。data-theme 仍然保留：
  // 少数 CSS 用它做非颜色的分支（例如阴影强度）。
  applyChatTheme(dark);
  const meta = document.querySelector('meta[name="theme-color"]');
  if (meta) {
    // 与页面底色同值：手机浏览器状态栏与页面连成一片。
    // 取 shared 里的 layout，而不是再写死一个色值。
    const colors = (dark ? CHAT_THEME_DARK : CHAT_THEME_LIGHT).colors;
    meta.setAttribute('content', colors.layout);
  }
}

// 主题只由 store 拥有；首次加载优先用户选择，其次跟随系统。
function initialTheme(): 'dark' | 'light' {
  try {
    const saved = localStorage.getItem('cofellow_theme');
    if (saved === 'dark' || saved === 'light') return saved;
    return window.matchMedia?.('(prefers-color-scheme: dark)').matches
      ? 'dark'
      : 'light';
  } catch {
    return 'dark';
  }
}

function initialSidePaneOpen(): boolean {
  try {
    const saved = localStorage.getItem('cofellow_sidepane_open');
    return saved === 'true';
  } catch {
    return false;
  }
}

function initialSidePaneWidth(): number {
  try {
    const saved = localStorage.getItem('cofellow_sidepane_width');
    const val = Number(saved);
    if (val >= 300 && val <= 1200) return val;
  } catch {}
  return 420;
}

function initialTerminalDrawerOpen(): boolean {
  try {
    const saved = localStorage.getItem('cofellow_terminal_open');
    return saved === 'true';
  } catch {
    return false;
  }
}

function initialTerminalDrawerHeight(): number {
  try {
    const saved = localStorage.getItem('cofellow_terminal_height');
    const val = Number(saved);
    if (val >= 140 && val <= 800) return val;
  } catch {}
  return 280;
}

export const useAppStore = create<AppState>((set, get) => ({
  theme: initialTheme(),
  prefs: loadPreferences(),
  activeView: 'chat',
  terminalDrawerOpen: initialTerminalDrawerOpen(),
  terminalDrawerHeight: initialTerminalDrawerHeight(),
  sidePaneOpen: initialSidePaneOpen(),
  sidePaneTab: 'files',
  sidePaneWidth: initialSidePaneWidth(),
  sessions: [],
  projects: [],
  buddies: [],
  sessionsLoading: false,
  projectsLoading: false,
  buddiesLoading: false,
  sessionsError: null,
  projectsError: null,
  buddiesError: null,
  activeSessionId: null,
  activeSnapshot: null,
  isDraft: false,
  draftProject: null,
  draftExecution: undefined,
  stream: emptyStream(),
  queue: { items: [], paused: false },
  compactionNotices: {},
  compacting: {},
  isGenerating: false,
  isLoadingSession: false,
  searchQuery: '',
  composerDraft: '',
  config: null,
  hostname: '',
  connection: 'online',
  modelsData: null,
  skills: [],
  tools: [],
  error: null,

  setTheme: (theme) => {
    localStorage.setItem('cofellow_theme', theme);
    applyTheme(theme);
    set({ theme });
  },

  setThemeMode: (mode) => {
    const prefs = setThemeModePreference(mode);
    const theme = resolveThemeFromPrefs(prefs);
    applyTheme(theme);
    localStorage.setItem('cofellow_theme', theme);
    set({ prefs, theme });
  },

  setChatFontSize: (size) => {
    const prefs = { ...get().prefs, chatFontSize: normalizeChatFontSize(size) };
    savePreferences(prefs);
    applyTypography(prefs);
    set({ prefs });
  },

  setCodeFontSize: (size) => {
    const prefs = { ...get().prefs, codeFontSize: normalizeCodeFontSize(size) };
    savePreferences(prefs);
    applyTypography(prefs);
    set({ prefs });
  },

  resetAppearance: () => {
    const prefs = { ...DEFAULT_PREFERENCES };
    savePreferences(prefs);
    applyTypography(prefs);
    const theme = resolveThemeFromPrefs(prefs);
    applyTheme(theme);
    localStorage.setItem('cofellow_theme', theme);
    set({ prefs, theme });
  },

  setSearchQuery: (searchQuery) => set({ searchQuery }),

  setComposerDraft: (composerDraft) => set({ composerDraft }),

  setActiveView: (activeView) => set({ activeView }),

  toggleTerminalDrawer: (open?: boolean) => {
    const next = typeof open === 'boolean' ? open : !get().terminalDrawerOpen;
    localStorage.setItem('cofellow_terminal_open', String(next));
    set({ terminalDrawerOpen: next });
  },

  setTerminalDrawerHeight: (height: number) => {
    const clamped = Math.max(140, Math.min(800, height));
    localStorage.setItem('cofellow_terminal_height', String(clamped));
    set({ terminalDrawerHeight: clamped });
  },

  toggleSidePane: (open?: boolean) => {
    const next = typeof open === 'boolean' ? open : !get().sidePaneOpen;
    localStorage.setItem('cofellow_sidepane_open', String(next));
    set({ sidePaneOpen: next });
  },

  setSidePaneTab: (sidePaneTab: SidePaneTab) => set({ sidePaneTab }),

  setSidePaneWidth: (width: number) => {
    const clamped = Math.max(320, Math.min(1200, width));
    localStorage.setItem('cofellow_sidepane_width', String(clamped));
    set({ sidePaneWidth: clamped });
  },

  startDraftSession: (project?: ProjectItem) => {
    if (activeEventUnsub) {
      activeEventUnsub();
      activeEventUnsub = null;
    }
    set({
      isDraft: true,
      draftProject: project || null,
      draftExecution: project?.execution ? { ...project.execution } : undefined,
      activeSessionId: null,
      activeSnapshot: null,
      stream: emptyStream(),
      queue: { items: [], paused: false },
      isGenerating: false,
      activeView: 'chat',
    });
  },

  setDraftExecution: (execution) => {
    const cur = get().draftExecution || {};
    set({
      draftExecution: {
        ...cur,
        ...execution,
      },
    });
  },

  init: async () => {
    const { theme, loadSessions, loadProjects, loadBuddies, loadModels, loadSkillsAndTools } = get();
    applyTheme(theme);

    try {
      const cfg = await api.getConfig();
      set({ config: cfg });
    } catch (e) {
      console.warn('Failed to fetch config', e);
    }

    await Promise.all([loadSessions(), loadProjects(), loadBuddies(), loadModels(), loadSkillsAndTools()]);

    // 主机名单独取、失败不影响主流程：它只是手机端顶部的一行展示文字。
    void api.getSystemHostname().then((hostname) => {
      if (hostname) set({ hostname });
    });

    const currentSessions = get().sessions;
    if (currentSessions.length > 0 && !get().activeSessionId) {
      await get().selectSession(currentSessions[0].id);
    }
  },

  loadSessions: async () => {
    set({ sessionsLoading: true, sessionsError: null });
    try {
      const sessions = await api.getSessions();
      set({ sessions, sessionsLoading: false });
    } catch (err: any) {
      set({ error: err.message, sessionsError: err.message, sessionsLoading: false });
    }
  },

  loadProjects: async () => {
    set({ projectsLoading: true, projectsError: null });
    try {
      const projects = await api.getProjects();
      set({ projects, projectsLoading: false });
    } catch (err: any) {
      set({
        error: err.message,
        projectsError: err.message,
        projectsLoading: false,
      });
    }
  },

  loadBuddies: async () => {
    set({ buddiesLoading: true, buddiesError: null });
    try {
      const buddies = await api.getBuddies();
      set({ buddies, buddiesLoading: false });
    } catch (err: any) {
      set({ buddiesError: err.message, buddiesLoading: false });
    }
  },

  createBuddy: async (name: string, description?: string) => {
    try {
      const buddy = await api.createBuddy(name, description);
      await Promise.all([get().loadBuddies(), get().loadSessions()]);
      return buddy;
    } catch (err: any) {
      set({ error: err.message });
      throw err;
    }
  },

  createProject: async (name: string, path?: string) => {
    try {
      const proj = await api.createProject(name, path);
      await get().loadProjects();
      return proj;
    } catch (err: any) {
      set({ error: err.message });
      throw err;
    }
  },

  updateProject: async (id, updates) => {
    try {
      const project = await api.updateProject(id, updates);
      await get().loadProjects();
      return project;
    } catch (err: any) {
      set({ error: err.message });
      throw err;
    }
  },

  deleteProject: async (id: string) => {
    try {
      await api.deleteProject(id);
      await Promise.all([get().loadProjects(), get().loadSessions()]);
    } catch (err: any) {
      set({ error: err.message });
      throw err;
    }
  },

  loadModels: async () => {
    try {
      const modelsData = await api.getModels();
      set({ modelsData });
    } catch (err: any) {
      console.warn('Failed to load models', err);
    }
  },

  loadSkillsAndTools: async () => {
    try {
      const [skills, tools] = await Promise.all([api.getSkills(), api.getTools()]);
      set({ skills, tools });
    } catch (err: any) {
      console.warn('Failed to load skills/tools', err);
    }
  },

  forkSession: async (id: string, messageIndex?: number) => {
    try {
      const forked = await api.forkSession(id, messageIndex);
      await get().loadSessions();
      await get().selectSession(forked.id);
      return forked.id;
    } catch (err: any) {
      set({ error: err.message });
      throw err;
    }
  },

  switchSessionModel: async (providerId, modelId, reasoningLevel) => {
    const { activeSessionId } = get();
    if (!activeSessionId) return;
    try {
      const updated = await api.switchSessionModel(activeSessionId, {
        providerId,
        modelId,
        reasoningLevel,
      });
      set({ activeSnapshot: updated });
      await get().loadSessions();
    } catch (err: any) {
      set({ error: err.message });
    }
  },

  startNotableEvents: () => {
    if (notableEventUnsub) return; // 幂等：只建一条关注流

    // 点击通知 → 切到对应会话。会话可能已被删除：selectSession 会自行报错，
    // 这里不额外处理（用户至少已被带回页面）。
    setNotificationClickHandler((sessionId) => {
      void get().selectSession(sessionId);
    });

    notableEventUnsub = api.subscribeNotableEvents(
      (event: TurnEvent) => {
        const { activeSessionId, sessions } = get();
        // 会话标题用于通知正文（「任务：{title}」）；列表里查不到就回落到兜底文案。
        const meta = sessions.find((s: SessionMeta) => s.id === event.sessionId);
        const decision = decideNotification(event, {
          activeSessionId,
          sessionTitle: meta?.title,
          enabled: isWebNotificationEnabled(),
        });
        if (decision) showWebNotification(decision);
      },
      (err) => {
        console.warn('notable events stream notice:', err);
      }
    );
  },

  stopNotableEvents: () => {
    if (notableEventUnsub) {
      notableEventUnsub();
      notableEventUnsub = null;
    }
  },

  selectSession: async (id: string) => {
    // 只清状态，不在这里解订阅：下面 subscribeActiveSession 会先解旧订阅再重订，
    // 两处都做一遍会让「解了又解」的意图变得含糊，后人容易删错一处。
    set({
      isDraft: false,
      draftProject: null,
      draftExecution: undefined,
      activeSessionId: id,
      isLoadingSession: true,
      stream: emptyStream(),
      queue: { items: [], paused: false },
      isGenerating: false,
      error: null,
    });
    try {
      const snapshot = await api.getSessionSnapshot(id);
      // 用快照里的真实状态校正：切后台再回来时事件可能已丢，
      // 只靠 turn.finished 收尾会让界面永远停在「生成中」。
      applySnapshot(set, get, snapshot);
      set({ isLoadingSession: false });
      void get().refreshQueue();
      // 与服务端订阅口径对齐（手机端 openStream 同款）：
      //   - 正在跑：fromSeq=0 + turnId，只要当前这一轮的完整重放，
      //     否则会连更早的已完成轮次一起重放，历史被画两遍；
      //   - 没在跑：从 lastSeq 起，只要新事件。
      subscribeActiveSession(
        id,
        snapshot.running === true ? 0 : snapshot.lastSeq || 0,
        set,
        get,
        snapshot.running === true ? snapshot.lastTurnId : undefined
      );
    } catch (err: any) {
      set({ error: err.message, isLoadingSession: false });
    }
  },

  // recoverSession 在页面重新可见/恢复联网后，把当前会话追平到服务端真实状态。
  //
  // 为什么必须有它（而不是靠 EventSource 自己重连）：
  //   - 手机切后台时系统会挂起网页，SSE 连接被杀，回到前台不会自动恢复；
  //   - 断连那段窗口里的 turn.finished 可能已经错过，
  //     界面会永久停在「生成中」，且没有任何机制能纠正；
  //   - 断线期间产生的消息（例如另一端在跑）也不会出现在屏幕上。
  //
  // 这里做三件事：重拉快照拿完整历史 → 按 running 校正生成态 → 从 lastSeq 重订 SSE。
  recoverSession: async () => {
    const { activeSessionId, isDraft } = get();
    // 草稿态没有后端会话，没有什么可恢复的。
    if (!activeSessionId || isDraft) return;

    // 记下请求发起时刻：快照在途期间新到的审批卡不能被「快照里没有」误删。
    const requestStartedAt = Date.now();
    try {
      const snapshot = await api.getSessionSnapshot(activeSessionId);
      // 期间用户可能已经切走了：别用旧会话的快照覆盖当前视图。
      if (get().activeSessionId !== activeSessionId) return;

      // 事件侧投影用快照对账：只丢「快照请求发出前就已收到、快照里却没有」
      // 的卡片（那说明它已在别处结算），在途新事件不误删。
      const prevStream = get().stream;
      const reconciled = reconcilePending(prevStream, snapshot.pendingInteractions, requestStartedAt);
      // 服务端说没在跑了，残留的活动行就是不会被落盘的半句话：结算成普通行
      // 留着看，而不是凭空消失（phase 的归约本该由 turn.finished 负责，
      // 走到这里说明那个事件已经丢了）。
      const stream =
        snapshot.running === true || prevStream.phase !== 'running'
          ? reconciled
          : { ...reconciled, phase: 'finished' as const };
      set({
        activeSnapshot: snapshot,
        isLoadingSession: false,
        stream,
        isGenerating: streamIsRunning(stream, snapshot.running === true, snapshot.lastTurnId),
        // 快照拿到就说明管道通了。
        connection: 'online',
      });

      // 订阅口径与 selectSession 相同：在跑就只要当前轮（fromSeq=0 + turnId），
      // 没在跑就只接新事件。
      subscribeActiveSession(
        activeSessionId,
        snapshot.running === true ? 0 : snapshot.lastSeq || 0,
        set,
        get,
        snapshot.running === true ? snapshot.lastTurnId : undefined
      );
      // 列表上的「N 个任务跑完了」也要跟上。
      void get().loadSessions();
    } catch (err) {
      // 恢复失败不弹错：多半是暂时没网，下一次可见性变化还会再试一次。
      // 但要把连接状态置为 offline——用户得知道现在看到的是旧数据。
      console.warn('recover session failed:', err);
      set({ connection: 'offline' });
    }
  },

  createSession: async (title?: string, workspacePath?: string, projectId?: string) => {
    try {
      const created = await api.createSession(title, workspacePath, projectId);
      await get().loadSessions();
      await get().selectSession(created.id);
      return created.id;
    } catch (err: any) {
      set({ error: err.message });
      throw err;
    }
  },

  deleteSession: async (id: string) => {
    try {
      await api.deleteSession(id);
      if (get().activeSessionId === id) {
        if (activeEventUnsub) {
          activeEventUnsub();
          activeEventUnsub = null;
        }
        set({ activeSessionId: null, activeSnapshot: null });
      }
      await get().loadSessions();
      const remain = get().sessions;
      if (remain.length > 0 && !get().activeSessionId) {
        await get().selectSession(remain[0].id);
      }
    } catch (err: any) {
      set({ error: err.message });
      throw err;
    }
  },

  updateSessionMeta: async (id, updates) => {
    try {
      await api.updateSession(id, updates);
      await get().loadSessions();
      if (get().activeSessionId === id && get().activeSnapshot) {
        const snap = get().activeSnapshot!;
        set({
          activeSnapshot: {
            ...snap,
            session: {
              ...snap.session,
              title: updates.title !== undefined ? updates.title : snap.session.title,
              projectId:
                updates.projectId !== undefined ? updates.projectId : snap.session.projectId,
              permissionMode:
                updates.permissionMode !== undefined
                  ? updates.permissionMode
                  : snap.session.permissionMode,
              planEnabled:
                updates.planEnabled !== undefined
                  ? updates.planEnabled
                  : snap.session.planEnabled,
            },
          },
        });
      }
    } catch (err: any) {
      set({ error: err.message });
      throw err;
    }
  },

  sendMessage: async (text: string, attachments?: AttachmentMeta[]) => {
    const { isDraft, draftProject, draftExecution, activeSessionId, activeSnapshot } = get();
    const trimmed = text.trim();
    if (!trimmed && (!attachments || attachments.length === 0)) return;

    const buildUserContent = () => {
      if (!attachments || attachments.length === 0) {
        return { text: trimmed, isText: true };
      }
      const blocks: any[] = [];
      if (trimmed) {
        blocks.push({ type: 'text', text: trimmed });
      }
      for (const a of attachments) {
        if (a.mimeType.startsWith('image/')) {
          blocks.push({ type: 'image', uri: a.url, name: a.name });
        } else {
          blocks.push({ type: 'file', uri: a.url, name: a.name });
        }
      }
      return blocks;
    };

    // 如果处于未落盘草稿态，先原子化创建后端会话，建立 SSE 订阅并发出首轮消息
    if (isDraft) {
      const firstLine = trimmed ? trimmed.split('\n')[0].replace(/^#+\s*/, '').slice(0, 30) : (attachments?.[0]?.name || '新任务');
      const title = firstLine || '新任务';
      const workspacePath = draftProject?.path || '';
      const projectId = draftProject?.id || undefined;

      set({ isGenerating: true });
      try {
        const created = await api.createSession(title, workspacePath, projectId);
        if (draftExecution) {
          try {
            await api.updateSession(created.id, draftExecution);
          } catch {
            // ignore
          }
        }
        await get().loadSessions();
        await get().selectSession(created.id);

        const snap = get().activeSnapshot;
        const userMsg: ModelMessage = {
          role: 'user',
          content: buildUserContent(),
          createdAt: new Date().toISOString(),
        };
        if (snap) {
          set({
            activeSnapshot: {
              ...snap,
              session: {
                ...snap.session,
                messages: [...(snap.session.messages || []), userMsg],
              },
            },
            isGenerating: true,
          });
        }
        await api.submitMessage(created.id, trimmed, undefined, attachments);
        // 若服务端判定为排队（已有轮次在跑），队列面板要立刻反映出来。
        void get().refreshQueue();
      } catch (err: any) {
        set({ error: err.message, isGenerating: false });
      }
      return;
    }

    if (!activeSessionId) return;

    // 乐观追加用户消息
    const userMsg: ModelMessage = {
      role: 'user',
      content: buildUserContent(),
      createdAt: new Date().toISOString(),
    };

    if (activeSnapshot) {
      set({
        activeSnapshot: {
          ...activeSnapshot,
          session: {
            ...activeSnapshot.session,
            // 后端空历史会序列化为 null（Go nil slice），展开前必须兜底
            messages: [...(activeSnapshot.session.messages || []), userMsg],
          },
        },
        isGenerating: true,
      });
    }

    try {
      const res = await api.submitMessage(activeSessionId, trimmed, undefined, attachments);
      if (res.queued) {
        // 服务端把它排进了队列（当前轮还在跑）。刚才的乐观气泡必须撤掉：
        // 它并不在对话历史里，等轮末真正发送时才该出现。留在界面上会让
        // 用户以为「已经发出去了」，而实际上它还排在后面。
        const snap = get().activeSnapshot;
        if (snap) {
          const messages = snap.session.messages || [];
          // 只撤掉最后一条，且必须是我们刚追加的那条（按正文比对），
          // 避免并发情况下撤错别人的消息。
          const last = messages[messages.length - 1];
          if (last && last.role === 'user' && contentTextOf(last) === trimmed) {
            set({
              activeSnapshot: {
                ...snap,
                session: { ...snap.session, messages: messages.slice(0, -1) },
              },
            });
          }
        }
      }
      void get().refreshQueue();
    } catch (err: any) {
      set({ error: err.message, isGenerating: false });
    }
  },

  // 编辑历史消息并重新发送：先由内核截断到该条用户消息（不含），再提交新文本。
  // 截断面语义由 service.TruncateAt 决定，前端不直接改 messages，避免与执行路径分叉。
  editAndResend: async (messageIndex: number, newText: string) => {
    const { activeSessionId } = get();
    if (!activeSessionId || !newText.trim()) return;
    if (get().isGenerating) return;

    try {
      const snapshot = await api.truncateSession(activeSessionId, messageIndex);
      // 截断后旧的流式行已经不存在了（它引用的消息被切掉），必须整体丢弃。
      set({ activeSnapshot: snapshot, stream: emptyStream() });
      await get().sendMessage(newText);
    } catch (err: any) {
      set({ error: err.message });
    }
  },

  refreshQueue: async () => {
    const { activeSessionId, isDraft } = get();
    // 草稿会话还没有后端 id，队列必然为空。
    if (!activeSessionId || isDraft) return;
    try {
      const queue = await api.getQueue(activeSessionId);
      // 期间用户可能切走了：别用旧会话的队列覆盖当前视图。
      if (get().activeSessionId !== activeSessionId) return;
      set({ queue });
    } catch {
      // 队列是辅助信息，拉取失败不该打断会话主流程。
    }
  },

  removeQueued: async (ref: string) => {
    const { activeSessionId } = get();
    if (!activeSessionId) return;
    try {
      const queue = await api.removeQueued(activeSessionId, ref);
      if (get().activeSessionId !== activeSessionId) return;
      set({ queue });
    } catch (err: any) {
      set({ error: err.message });
    }
  },

  sendQueuedNow: async (ref: string) => {
    const { activeSessionId } = get();
    if (!activeSessionId) return;
    try {
      const queue = await api.sendQueuedNow(activeSessionId, ref);
      if (get().activeSessionId !== activeSessionId) return;
      set({ queue, isGenerating: true });
    } catch (err: any) {
      set({ error: err.message });
    }
  },

  resumeQueue: async () => {
    const { activeSessionId } = get();
    if (!activeSessionId) return;
    try {
      const queue = await api.resumeQueue(activeSessionId);
      if (get().activeSessionId !== activeSessionId) return;
      set({ queue });
    } catch (err: any) {
      set({ error: err.message });
    }
  },

  steer: async (text: string) => {
    const { activeSessionId } = get();
    const trimmed = text.trim();
    if (!activeSessionId || !trimmed) return;
    try {
      await api.steerMessage(activeSessionId, trimmed);
      // 插话不改变队列，但要让用户立刻看到「已经插进去了」的反馈，
      // 所以由调用方负责清空输入框；这里只负责发出去。
    } catch (err: any) {
      set({ error: err.message });
    }
  },

  interrupt: async () => {
    const { activeSessionId } = get();
    if (!activeSessionId) return;
    try {
      await api.interrupt(activeSessionId);
    } catch (err: any) {
      set({ error: err.message });
    }
  },

  retry: async () => {
    const { activeSessionId } = get();
    if (!activeSessionId) return;
    set({ isGenerating: true });
    try {
      await api.retry(activeSessionId);
    } catch (err: any) {
      set({ error: err.message, isGenerating: false });
    }
  },

  respondPermission: async (requestId, kind, scope, reason) => {
    try {
      await api.respondPermission({ requestId, kind, scope, reason });
      removePendingInteraction(requestId, set, get);
    } catch (err: any) {
      set({ error: err.message });
    }
  },

  respondQuestions: async (requestId, answers) => {
    const { activeSessionId } = get();
    if (!activeSessionId) return;
    try {
      await api.respondQuestions({
        sessionId: activeSessionId,
        requestId,
        answers,
      });
      removePendingInteraction(requestId, set, get);
    } catch (err: any) {
      set({ error: err.message });
    }
  },

  respondPlanApproval: async (requestId, approved, reason, declined) => {
    const { activeSessionId } = get();
    if (!activeSessionId) return;
    try {
      await api.respondPlanApproval({
        sessionId: activeSessionId,
        requestId,
        approved,
        declined,
        reason,
      });
      removePendingInteraction(requestId, set, get);
    } catch (err: any) {
      set({ error: err.message });
    }
  },
}));

// removePendingInteraction 在「本页已经答复了」时立刻撤卡，不等 settled 事件
// 或快照刷新（桌面答复后 Web 停在页面上也必须马上消失）。
//
// 两处都要改：事件侧投影（stream.pending）与快照侧（activeSnapshot）。
// 渲染用 mergePending 把两者按 requestId 合并，漏改任一处卡片都会残留。
function removePendingInteraction(requestId: string, set: any, get: any) {
  const stream = get().stream;
  const answered = markAnswered(stream, requestId);
  if (answered !== stream) set({ stream: answered });

  const { activeSnapshot } = get();
  if (!activeSnapshot) return;
  const pending = activeSnapshot.pendingInteractions || [];
  if (!pending.some((item: PendingInteraction) => item.requestId === requestId)) return;
  set({
    activeSnapshot: {
      ...activeSnapshot,
      pendingInteractions: pending.filter(
        (item: PendingInteraction) => item.requestId !== requestId
      ),
    },
  });
}

// contentTextOf 取一条消息的纯文本（用于比对「刚追加的是哪条」）。
function contentTextOf(message: ModelMessage): string {
  const content: any = message.content;
  if (typeof content === 'string') return content.trim();
  if (content && typeof content === 'object') {
    if (typeof content.text === 'string') return content.text.trim();
    if (Array.isArray(content)) {
      return content
        .map((block: any) => (typeof block?.text === 'string' ? block.text : ''))
        .join('')
        .trim();
    }
  }
  return '';
}

// asSharedMessages 把 web 的消息数组交给 shared 的对账函数。
//
// 两者只在 toolCalls[].id 上不同形（web 可选、shared 必填），而 settledCovered
// 只读 role / content / toolCalls[].id，做一次显式转换即可，不为它改 shared 契约。
function asSharedMessages(messages: ModelMessage[] | null | undefined): SharedMessage[] {
  return (messages ?? []) as unknown as SharedMessage[];
}

// traceFrom 返回「本轮输出的起点」：最后一条用户消息的下标 + 1。
//
// 为什么不用「本轮开始前的消息条数」计数器：turn.finished 到达时快照可能已经
// 落盘了本轮输出，此时计数器会把它一起框进 base，对账窗口变空，结算行永远清
// 不掉（同一轮就画两遍）。按「最后一条用户消息之后」切则与落盘时机无关。
function traceFrom(messages: SharedMessage[]): number {
  for (let i = messages.length - 1; i >= 0; i--) {
    if (messages[i].role === 'user') return i + 1;
  }
  return 0;
}

function delay(ms: number): Promise<void> {
  return new Promise((resolve) => window.setTimeout(resolve, ms));
}

// refreshAfterFinish 在轮末等快照追平本轮输出。
//
// 为什么不能拉一次就算：turn.finished 到达时消息往往还没落盘，此时快照只比
// 本轮开始前多了用户消息。若据此清掉结算行，界面会闪一下空白，然后历史行才
// 姗姗来迟。这里按 350ms 起步、最多 5 次 × 500ms 轮询，直到快照真的包含本轮
// 的正文或工具调用（按内容比对，不按条数——条数会把「只有用户消息」误判成追平）。
async function refreshAfterFinish(set: any, get: () => any) {
  await delay(350);
  for (let attempt = 0; attempt < 5; attempt++) {
    const sessionId = get().activeSessionId;
    if (!sessionId) return;
    let snapshot: SnapshotResponse;
    try {
      snapshot = await api.getSessionSnapshot(sessionId);
    } catch {
      return;
    }
    // 期间用户可能切走了：别用旧会话的快照覆盖当前视图。
    if (get().activeSessionId !== sessionId) return;
    applySnapshot(set, get, snapshot);
    if (!get().stream.settled.length) return;
    await delay(500);
  }
}

// applySnapshot 写入快照，并顺手清掉已被快照覆盖的结算行。
//
// 不清会怎样：turn.finished 把活动行搬进 settled 等落盘，而快照随后也带了同一轮
// 的消息——历史行与结算行同时画，同一轮出现两遍。判据必须按内容（settledCovered），
// 不能按条数：快照可能只落了用户消息，条数对得上却内容没到。
function applySnapshot(set: any, get: () => any, snapshot: SnapshotResponse) {
  const messages = asSharedMessages(snapshot.session?.messages);
  const stream = get().stream;
  const covered = stream.settled.length > 0 &&
    settledCovered(messages, traceFrom(messages), stream.settled);
  set({
    activeSnapshot: snapshot,
    isGenerating: streamIsRunning(stream, snapshot.running === true, snapshot.lastTurnId),
    ...(covered ? { stream: { ...stream, settled: [] } } : {}),
  });
}

// handleIncomingEvent 把一条 SSE 事件折进当前会话状态。
//
// 归约本身交给 @shared/stream（与手机端同一份实现）：片段顺序、(turnId, seq)
// 幂等、断流后按码点倒摘半截正文、待办卡片增删都由它负责，web 不再自己拼
// 一条 assistant 消息。这里只保留 web 独有的四件事：
//   - 会话过滤；
//   - 压缩提示（web 用独立 notices 渲染分隔行）；
//   - 轮末落盘对账（防同一轮被画两遍）；
//   - 生成态派生。
function handleIncomingEvent(event: TurnEvent, set: any, get: any) {
  const { activeSessionId } = get();
  // sessionId 在 shared 契约里可选（跨会话关注流里有不带会话身份的终态事件）。
  // 本页只处理当前会话，缺失身份的一律丢弃。
  if (!event.sessionId || event.sessionId !== activeSessionId) return;

  const prevStream = get().stream;
  const stream = streamApplyEvent(prevStream, event);
  if (stream !== prevStream) {
    const snapshot = get().activeSnapshot;
    set({
      stream,
      // 生成态以归约为准，同时考虑「快照 running 可能已过期」：
      // phase=running → 在跑；本轮已 finished 且快照 lastTurnId 就是它 → 不在跑；
      // 其余回落快照 running（排队的下一轮）。
      isGenerating: streamIsRunning(stream, snapshot?.running === true, snapshot?.lastTurnId),
    });
  }

  if (event.kind === 'context.compacting') {
    // 压缩生命周期：started 记录「正在压缩」，completed/failed/skipped 落成提示。
    // 与 context.compacted 并存：后者是兼容事件，前者补齐 started 进度。
    const status = payloadString(event.payload, 'status') || 'started';
    const trigger = payloadString(event.payload, 'trigger') || 'auto';
    const operationId = payloadString(event.payload, 'operationId') || '';
    const key = event.sessionId;
    if (status === 'started' || status === 'retrying') {
      const prev = get().compacting || {};
      set({ compacting: { ...prev, [key]: { operationId, status, trigger } } });
      return;
    }
    const preTokens = positiveNumber(event.payload, 'preTokens');
    const postTokens = positiveNumber(event.payload, 'postTokens');
    const notice =
      status === 'failed'
        ? `上下文压缩失败：${payloadString(event.payload, 'error') || '未知错误'}`
        : status === 'skipped'
          ? '上下文无需压缩。'
          : compactionNoticeText(trigger, preTokens, postTokens);
    const prev = get().compactionNotices || {};
    set({ compactionNotices: { ...prev, [key]: [...(prev[key] || []), notice] } });
    const compacting = { ...(get().compacting || {}) };
    delete compacting[key];
    set({ compacting });
    return;
  }

  if (event.kind === 'context.compacted') {
    // 压缩提示只解释「历史为什么变短」，不是真实对话内容。
    // 这里记录到独立的 notices 列表，由会话区渲染成分隔行；
    // 绝不能塞进 user/assistant 消息，否则会被当成模型历史回放。
    const trigger = payloadString(event.payload, 'trigger') || 'auto';
    const preTokens = positiveNumber(event.payload, 'preTokens');
    const postTokens = positiveNumber(event.payload, 'postTokens');
    const notice = compactionNoticeText(trigger, preTokens, postTokens);
    const prev = get().compactionNotices || {};
    const key = event.sessionId;
    set({ compactionNotices: { ...prev, [key]: [...(prev[key] || []), notice] } });
    return;
  }

  if (event.kind !== 'turn.finished') return;
  // 列表上的「N 个任务跑完了」要跟上。
  void get().loadSessions();
  // 轮末对账：这是「同一轮画两遍」的修复点。旧实现无条件把拼好的 assistant
  // 消息 push 进快照 messages，于是快照里既有落盘的真消息、也有前端拼的仿制品。
  // 现在改成按内容判断快照是否已含本轮输出：已含就清掉结算行让历史行接管，
  // 未含就先留着（否则界面闪一下空白），轮询等落盘后自动接手。
  // 队列可能在轮末被消费掉（内核按序发送）：重新拉一次，
  // 否则「已排队」面板会一直显示已经发出去的消息。
  void get().refreshQueue();
  if (get().stream.settled.length) void refreshAfterFinish(set, get);
}

// positiveNumber 从事件 payload 读非负数字字段（缺失/畸形回落 0）。
function positiveNumber(payload: unknown, key: string): number {
  if (!isRecord(payload)) return 0;
  const value = (payload as Record<string, unknown>)[key];
  return typeof value === 'number' && Number.isFinite(value) && value > 0 ? value : 0;
}

// compactionNoticeText 生成用户可读的压缩说明。
// 与服务端 native UI 保持一致的口径：只说「发生了什么、历史仍完整」，
// 不把内部 token 预算细节当唯一信息。
export function compactionNoticeText(trigger: string, preTokens: number, postTokens: number): string {
  switch (trigger) {
    case 'local':
      return '上下文已压缩：较早的对话已折叠，最近内容仍完整保留。';
    case 'reactive':
      return '上下文超出模型窗口，已压缩并重试本轮。';
    case 'manual':
      return '上下文已手动压缩。';
    case 'blocked':
      return '上下文反复超出模型窗口，已停止自动压缩；建议分块读取大文件或新开会话。';
    default:
      if (preTokens > 0) {
        return `上下文已自动压缩（约 ${formatCompactTokens(preTokens)} → ${formatCompactTokens(postTokens)} token），最近内容仍完整保留。`;
      }
      return '上下文已自动压缩，最近内容仍完整保留。';
  }
}

function formatCompactTokens(n: number): string {
  if (n >= 10000) return `${(n / 10000).toFixed(1)}万`;
  if (n >= 1000) return `${(n / 1000).toFixed(1)}k`;
  return String(n);
}
