import { create } from 'zustand';
import { api } from '../services/api';
import {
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

export type AppView = 'chat' | 'usage' | 'automations' | 'memory' | 'settings';

interface AppState {
  theme: 'dark' | 'light';
  activeView: AppView;
  sessions: SessionMeta[];
  projects: ProjectItem[];
  activeSessionId: string | null;
  activeSnapshot: SnapshotResponse | null;
  streamingMessage: ModelMessage | null;
  isGenerating: boolean;
  isLoadingSession: boolean;
  searchQuery: string;
  config: any;
  modelsData: ModelsResponse | null;
  skills: SkillInfo[];
  tools: ToolInfo[];
  error: string | null;

  // Actions
  setTheme: (theme: 'dark' | 'light') => void;
  setActiveView: (view: AppView) => void;
  setSearchQuery: (query: string) => void;
  init: () => Promise<void>;
  loadSessions: () => Promise<void>;
  loadProjects: () => Promise<void>;
  createProject: (name: string, path?: string) => Promise<ProjectItem>;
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
      providerId?: string;
      modelId?: string;
      reasoningLevel?: string;
      permissionMode?: string;
    }
  ) => Promise<void>;
  sendMessage: (text: string) => Promise<void>;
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

export const useAppStore = create<AppState>((set, get) => ({
  theme: (localStorage.getItem('cofellow_theme') as 'dark' | 'light') || 'dark',
  activeView: 'chat',
  sessions: [],
  projects: [],
  activeSessionId: null,
  activeSnapshot: null,
  streamingMessage: null,
  isGenerating: false,
  isLoadingSession: false,
  searchQuery: '',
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

  setActiveView: (activeView) => set({ activeView }),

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
    try {
      const sessions = await api.getSessions();
      set({ sessions });
    } catch (err: any) {
      set({ error: err.message });
    }
  },

  loadProjects: async () => {
    try {
      const projects = await api.getProjects();
      set({ projects });
    } catch (err: any) {
      console.warn('Failed to load projects', err);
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

  deleteProject: async (id: string) => {
    try {
      await api.deleteProject(id);
      await get().loadProjects();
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
            },
          },
        });
      }
    } catch (err: any) {
      set({ error: err.message });
    }
  },

  sendMessage: async (text: string) => {
    const { activeSessionId, activeSnapshot } = get();
    if (!activeSessionId || !text.trim()) return;

    // 乐观追加用户消息
    const userMsg: ModelMessage = {
      role: 'user',
      content: { text: text.trim(), isText: true },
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
      await api.submitMessage(activeSessionId, text.trim());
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
      // 刷新会话消息数等元信息
      get().loadSessions();
      break;
    }
  }
}
