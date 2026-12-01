import { create } from 'zustand';
import { api } from '../services/api';
import {
  AttachmentMeta,
  BuddyProfile,
  ModelsResponse,
  ModelMessage,
  PendingInteraction,
  ProjectItem,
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

export type AppView = 'chat' | 'usage' | 'automations' | 'memory' | 'settings' | 'plugins';
export type SidePaneTab = 'files' | 'changes';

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
    providerId?: string;
    modelId?: string;
    reasoningLevel?: string;
  };
  streamingMessage: ModelMessage | null;
  // compactionNotices 按会话保存上下文压缩提示。
  // 与 messages 分开：提示不是对话内容，不能进入模型历史或消息快照。
  compactionNotices: Record<string, string[]>;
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
    reason?: string
  ) => Promise<void>;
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
  get: () => any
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
    }
  );
}

// applyTheme 把主题应用到文档，并同步浏览器/系统状态栏的配色。
//
// 三处需要一致：data-theme 属性（CSS）、theme-color meta（手机状态栏）、
// localStorage（index.html 的首帧脚本读取）。集中在这里，
// 避免「切了主题但状态栏还是旧颜色」这类只在手机上可见的偏差。
function applyTheme(theme: 'dark' | 'light') {
  document.documentElement.setAttribute('data-theme', theme);
  const meta = document.querySelector('meta[name="theme-color"]');
  if (meta) {
    // 与 tokens.css 的 --color-bg-layout 同值：状态栏与页面连成一片。
    meta.setAttribute('content', theme === 'dark' ? '#000000' : '#f8f8f8');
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
  streamingMessage: null,
  compactionNotices: {},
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
      streamingMessage: null,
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
      streamingMessage: null,
      isGenerating: false,
      error: null,
    });

    try {
      const snapshot = await api.getSessionSnapshot(id);
      set({
        activeSnapshot: snapshot,
        isLoadingSession: false,
        // 用快照里的真实状态校正：切后台再回来时事件可能已丢，
        // 只靠 turn.finished 收尾会让界面永远停在「生成中」。
        isGenerating: snapshot.running === true,
      });
      subscribeActiveSession(id, snapshot.lastSeq || 0, set, get);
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

    try {
      const snapshot = await api.getSessionSnapshot(activeSessionId);
      // 期间用户可能已经切走了：别用旧会话的快照覆盖当前视图。
      if (get().activeSessionId !== activeSessionId) return;

      const streaming = get().streamingMessage;
      set({
        activeSnapshot: snapshot,
        isLoadingSession: false,
        isGenerating: snapshot.running === true,
        // 服务端说没在跑了，残留的半截流式消息就该丢掉：
        // 它不会被落盘，留着只会让用户看到永久不动的半句话。
        streamingMessage: snapshot.running === true ? streaming : null,
        // 快照拿到就说明管道通了。
        connection: 'online',
      });

      subscribeActiveSession(activeSessionId, snapshot.lastSeq || 0, set, get);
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
      await api.submitMessage(activeSessionId, trimmed, undefined, attachments);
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
      set({ activeSnapshot: snapshot, streamingMessage: null });
      await get().sendMessage(newText);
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

  respondPlanApproval: async (requestId, approved, reason) => {
    const { activeSessionId } = get();
    if (!activeSessionId) return;
    try {
      await api.respondPlanApproval({
        sessionId: activeSessionId,
        requestId,
        approved,
        reason,
      });
      removePendingInteraction(requestId, set, get);
    } catch (err: any) {
      set({ error: err.message });
    }
  },
}));

function removePendingInteraction(requestId: string, set: any, get: any) {
  const { activeSnapshot } = get();
  if (!activeSnapshot) return;
  set({
    activeSnapshot: {
      ...activeSnapshot,
      pendingInteractions: (activeSnapshot.pendingInteractions || []).filter(
        (item: PendingInteraction) => item.requestId !== requestId
      ),
    },
  });
}

function handleIncomingEvent(event: TurnEvent, set: any, get: any) {
  const { activeSessionId, activeSnapshot, streamingMessage } = get();
  if (event.sessionId !== activeSessionId) return;

  switch (event.kind) {
    case 'turn.started': {
      set({
        isGenerating: true,
        streamingMessage: {
          role: 'assistant',
          content: { text: '', isText: true },
          reasoning: '',
          toolCalls: [],
          createdAt: event.at,
        },
      });
      break;
    }

    case 'reasoning.delta': {
      const cur = streamingMessage || {
        role: 'assistant',
        content: { text: '', isText: true },
        reasoning: '',
        toolCalls: [],
        createdAt: event.at,
      };
      set({
        streamingMessage: {
          ...cur,
          reasoning: (cur.reasoning || '') + (event.payload?.text || ''),
        },
      });
      break;
    }

    case 'text.delta': {
      const cur = streamingMessage || {
        role: 'assistant',
        content: { text: '', isText: true },
        reasoning: '',
        toolCalls: [],
        createdAt: event.at,
      };
      set({
        streamingMessage: {
          ...cur,
          content: {
            ...cur.content,
            text: cur.content.text + (event.payload?.text || ''),
          },
        },
      });
      break;
    }

    case 'tool.start': {
      const cur = streamingMessage || {
        role: 'assistant',
        content: { text: '', isText: true },
        reasoning: '',
        toolCalls: [],
        createdAt: event.at,
      };
      const toolCalls = [...(cur.toolCalls || [])];
      toolCalls.push({
        step: event.payload.step,
        callId: event.payload.callId,
        name: event.payload.name,
        input: event.payload.input,
        status: 'running',
      });
      set({
        streamingMessage: {
          ...cur,
          toolCalls,
        },
      });
      break;
    }

    case 'tool.end': {
      if (!streamingMessage) return;
      const toolCalls = ((streamingMessage as any).toolCalls || []).map((t: any) => {
        if (t.callId === event.payload.callId || t.id === event.payload.callId) {
          return {
            ...t,
            output: event.payload.output,
            err: event.payload.err,
            durationMs: event.payload.durationMs,
            status: event.payload.err ? 'error' : 'success',
          };
        }
        return t;
      });
      set({
        streamingMessage: {
          ...streamingMessage,
          toolCalls,
        },
      });
      break;
    }

    case 'permission.asked': {
      if (!activeSnapshot) return;
      const exists = (activeSnapshot.pendingInteractions || []).some(
        (p: PendingInteraction) => p.requestId === event.payload.requestId
      );
      if (!exists) {
        const item: PendingInteraction = {
          type: 'permission',
          requestId: event.payload.requestId,
          sessionId: event.sessionId,
          toolName: event.payload.toolName,
          risk: event.payload.risk,
          reason: event.payload.reason,
          input: event.payload.input,
        };
        set({
          activeSnapshot: {
            ...activeSnapshot,
            pendingInteractions: [...(activeSnapshot.pendingInteractions || []), item],
          },
        });
      }
      break;
    }

    case 'question.asked': {
      if (!activeSnapshot) return;
      const exists = (activeSnapshot.pendingInteractions || []).some(
        (p: PendingInteraction) => p.requestId === event.payload.requestId
      );
      if (!exists) {
        const item: PendingInteraction = {
          type: 'question',
          requestId: event.payload.requestId,
          sessionId: event.sessionId,
          questions: event.payload.questions,
        };
        set({
          activeSnapshot: {
            ...activeSnapshot,
            pendingInteractions: [...(activeSnapshot.pendingInteractions || []), item],
          },
        });
      }
      break;
    }

    case 'plan.approval.asked': {
      if (!activeSnapshot) return;
      const exists = (activeSnapshot.pendingInteractions || []).some(
        (p: PendingInteraction) => p.requestId === event.payload.requestId
      );
      if (!exists) {
        const item: PendingInteraction = {
          type: 'plan-approval',
          requestId: event.payload.requestId,
          sessionId: event.sessionId,
          plan: event.payload.plan,
          allowedPrompts: event.payload.allowedPrompts,
        };
        set({
          activeSnapshot: {
            ...activeSnapshot,
            pendingInteractions: [...(activeSnapshot.pendingInteractions || []), item],
          },
        });
      }
      break;
    }

    case 'permission.settled':
    case 'question.settled':
    case 'plan.approval.settled': {
      // 交互结算：按 RequestID 撤卡，与答复来自哪一端无关
      // （桌面答复后 Web 停在页面上也必须立刻消失，不能等重进页面）。
      // 快照里若还带着这张卡（结算前取的），这次结算事件就是权威事实。
      removePendingInteraction(event.payload.requestId, set, get);
      break;
    }

    case 'turn.finished': {
      // 结束本轮
      const finalMsg = get().streamingMessage;
      if (finalMsg && activeSnapshot) {
        set({
          activeSnapshot: {
            ...activeSnapshot,
            session: {
              ...activeSnapshot.session,
              messages: [...(activeSnapshot.session.messages || []), finalMsg],
            },
          },
        });
      }
      set({
        isGenerating: false,
        streamingMessage: null,
      });
      // 刷新会话消息数等元信息，并拉取最新快照以同步真实账单和状态
      get().loadSessions();
      if (activeSessionId) {
        api.getSessionSnapshot(activeSessionId).then((latestSnap) => {
          if (get().activeSessionId === activeSessionId) {
            set({ activeSnapshot: latestSnap });
          }
        }).catch(() => {});
      }
      break;
    }

    case 'context.compacted': {
      // 压缩提示只解释「历史为什么变短」，不是真实对话内容。
      // 这里记录到独立的 notices 列表，由会话区渲染成分隔行；
      // 绝不能塞进 user/assistant 消息，否则会被当成模型历史回放。
      const payload = event.payload || {};
      const notice = compactionNoticeText(
        String(payload.trigger || 'auto'),
        Number(payload.preTokens || 0),
        Number(payload.postTokens || 0)
      );
      const prev = get().compactionNotices || {};
      set({
        compactionNotices: {
          ...prev,
          [event.sessionId]: [...(prev[event.sessionId] || []), notice],
        },
      });
      break;
    }
  }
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
