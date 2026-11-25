import { create } from 'zustand';
import { api } from '../services/api';
import {
  AttachmentMeta,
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

export type AppView = 'chat' | 'usage' | 'automations' | 'memory' | 'settings' | 'plugins';
export type SidePaneTab = 'files' | 'changes';

interface AppState {
  theme: 'dark' | 'light';
  activeView: AppView;
  sessions: SessionMeta[];
  projects: ProjectItem[];
  sessionsLoading: boolean;
  projectsLoading: boolean;
  sessionsError: string | null;
  projectsError: string | null;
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
  createProject: (name: string, path?: string) => Promise<ProjectItem>;
  updateProject: (id: string, updates: Partial<ProjectItem>) => Promise<ProjectItem>;
  deleteProject: (id: string) => Promise<void>;
  loadModels: () => Promise<void>;
  loadSkillsAndTools: () => Promise<void>;
  selectSession: (id: string) => Promise<void>;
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
  sessionsLoading: false,
  projectsLoading: false,
  sessionsError: null,
  projectsError: null,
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
  modelsData: null,
  skills: [],
  tools: [],
  error: null,

  setTheme: (theme) => {
    localStorage.setItem('cofellow_theme', theme);
    document.documentElement.setAttribute('data-theme', theme);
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
    const { theme, loadSessions, loadProjects, loadModels, loadSkillsAndTools } = get();
    document.documentElement.setAttribute('data-theme', theme);

    try {
      const cfg = await api.getConfig();
      set({ config: cfg });
    } catch (e) {
      console.warn('Failed to fetch config', e);
    }

    await Promise.all([loadSessions(), loadProjects(), loadModels(), loadSkillsAndTools()]);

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

  selectSession: async (id: string) => {
    if (activeEventUnsub) {
      activeEventUnsub();
      activeEventUnsub = null;
    }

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
      set({ activeSnapshot: snapshot, isLoadingSession: false });

      // 订阅 SSE 事件流
      activeEventUnsub = api.subscribeEvents(
        id,
        snapshot.lastSeq || 0,
        (event: TurnEvent) => {
          handleIncomingEvent(event, set, get);
        },
        (err) => {
          console.warn('SSE stream notice:', err);
        }
      );
    } catch (err: any) {
      set({ error: err.message, isLoadingSession: false });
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
