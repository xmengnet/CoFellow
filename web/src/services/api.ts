import {
  AttachmentMeta,
  AutomationCreateOptions,
  AutomationItem,
  AutomationRun,
  AutomationStatus,
  AutomationUpdateOptions,
  BuddyProfile,
  EffectivePlugin,
  FileNode,
  GitDiffResponse,
  GitStatusResponse,
  MCPServerView,
  MemoryDetail,
  MemoryFileInfo,
  ModelsResponse,
  OffPeakCreateOptions,
  OffPeakStatus,
  OffPeakTask,
  PluginDiagnosticItem,
  PluginMarketplacesResponse,
  ProjectItem,
  SessionMeta,
  SessionSearchHit,
  SkillDetail,
  SkillInfo,
  SnapshotResponse,
  SubmitResponse,
  ToolInfo,
  TurnEvent,
  UsageSnapshot,
  UserInstructions,
} from '../types';
import { BASE_PATH } from '../lib/basePath';

/**
 * API 基址。
 *
 * 与图片等静态资源共用同一个前缀来源（见 lib/basePath.ts）：远程模式下
 * 二者都必须带 `/c/<cap>/`，否则同样 404。分开维护会漂移。
 */
const BASE_URL = BASE_PATH;

async function request<T>(path: string, options?: RequestInit): Promise<T> {
  const res = await fetch(`${BASE_URL}${path}`, {
    ...options,
    headers: {
      'Content-Type': 'application/json',
      ...(options?.headers || {}),
    },
  });

  if (!res.ok) {
    let errMsg = `Request failed: ${res.status} ${res.statusText}`;
    try {
      const errJson = await res.json();
      if (errJson.error) errMsg = errJson.error;
    } catch {
      // ignore
    }
    throw new Error(errMsg);
  }

  return res.json();
}

export const api = {
  // 1. 会话管理
  async getSessions(projectId?: string): Promise<SessionMeta[]> {
    const q = projectId ? `?projectId=${encodeURIComponent(projectId)}` : '';
    const res = await request<{ sessions: SessionMeta[] }>(`/api/sessions${q}`);
    return res.sessions || [];
  },

  async createSession(title?: string, workspacePath?: string, projectId?: string): Promise<SessionMeta> {
    return request<SessionMeta>('/api/sessions', {
      method: 'POST',
      body: JSON.stringify({
        title: title || '新对话',
        workspacePath: workspacePath || '',
        projectId: projectId || undefined,
      }),
    });
  },

  // 1.5 项目管理
  async getProjects(): Promise<ProjectItem[]> {
    const res = await request<{ projects: ProjectItem[] }>('/api/projects');
    return res.projects || [];
  },

  async createProject(name: string, path?: string): Promise<ProjectItem> {
    return request<ProjectItem>('/api/projects', {
      method: 'POST',
      body: JSON.stringify({ name, path }),
    });
  },

  async updateProject(id: string, updates: Partial<ProjectItem>): Promise<ProjectItem> {
    return request<ProjectItem>(`/api/projects/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(updates),
    });
  },

  async deleteProject(id: string): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>(`/api/projects/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  },

  // 伙伴（主助手）
  async getBuddies(): Promise<BuddyProfile[]> {
    const res = await request<{ buddies: BuddyProfile[] }>('/api/buddies');
    return res.buddies || [];
  },

  async createBuddy(name: string, description?: string): Promise<BuddyProfile> {
    return request<BuddyProfile>('/api/buddies', {
      method: 'POST',
      body: JSON.stringify({ name, description: description || '' }),
    });
  },

  async getSessionSnapshot(id: string): Promise<SnapshotResponse> {
    return request<SnapshotResponse>(`/api/sessions/${encodeURIComponent(id)}`);
  },

  async updateSession(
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
  ): Promise<SnapshotResponse> {
    return request<SnapshotResponse>(`/api/sessions/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(updates),
    });
  },

  async forkSession(id: string, messageIndex?: number): Promise<SessionMeta> {
    return request<SessionMeta>(`/api/sessions/${encodeURIComponent(id)}/fork`, {
      method: 'POST',
      body: JSON.stringify({ messageIndex }),
    });
  },

  async deleteSession(id: string): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>(`/api/sessions/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  },

  // 2. 轮次提交与控制
  async submitMessage(
    id: string,
    text: string,
    clientRef?: string,
    attachments?: AttachmentMeta[]
  ): Promise<SubmitResponse> {
    return request<SubmitResponse>(`/api/sessions/${encodeURIComponent(id)}/submit`, {
      method: 'POST',
      body: JSON.stringify({
        text,
        clientRef,
        attachments,
      }),
    });
  },

  async interrupt(id: string): Promise<{ interrupted: boolean }> {
    return request<{ interrupted: boolean }>(
      `/api/sessions/${encodeURIComponent(id)}/interrupt`,
      { method: 'POST', body: '{}' }
    );
  },

  /**
   * 手动压缩会话上下文（/compact）。
   *
   * 摘要是一次模型调用，可能几十秒：接口是 POST 启动 + GET 轮询
   *（与手机端同一协议），避免网关/浏览器把长请求当成超时。
   * instructions 是 /compact 后面的自定义摘要要求，可为空。
   */
  async compactSession(
    id: string,
    instructions?: string
  ): Promise<{ running: boolean }> {
    return request<{ running: boolean }>(
      `/api/sessions/${encodeURIComponent(id)}/compact`,
      { method: 'POST', body: JSON.stringify({ instructions: instructions || '' }) }
    );
  },

  async getCompactStatus(id: string): Promise<{
    running: boolean;
    error?: string;
    preTokens?: number;
    postTokens?: number;
  }> {
    return request(`/api/sessions/${encodeURIComponent(id)}/compact`);
  },

  async clearSessionContext(id: string): Promise<{ ok: boolean }> {
    // 服务端路由是 /clear（internal/webapi/routes.go），它不是 DELETE 语义，
    // 而是「原地清空并返回快照」的 POST。
    return request<{ ok: boolean }>(
      `/api/sessions/${encodeURIComponent(id)}/clear`,
      { method: 'POST', body: '{}' }
    );
  },

  async retry(id: string): Promise<SubmitResponse> {
    return request<SubmitResponse>(`/api/sessions/${encodeURIComponent(id)}/retry`, {
      method: 'POST',
      body: '{}',
    });
  },

  // 3. 交互决断卡片
  async respondPermission(params: {
    requestId: string;
    kind: 'allow' | 'deny';
    scope: 'once' | 'session';
    reason?: string;
  }): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>('/api/interactions/permission', {
      method: 'POST',
      body: JSON.stringify(params),
    });
  },

  async respondQuestions(params: {
    sessionId: string;
    requestId: string;
    answers: Record<string, string>;
  }): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>('/api/interactions/questions', {
      method: 'POST',
      body: JSON.stringify(params),
    });
  },

  async respondPlanApproval(params: {
    sessionId: string;
    requestId: string;
    approved: boolean;
    reason?: string;
  }): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>('/api/interactions/plan-approval', {
      method: 'POST',
      body: JSON.stringify(params),
    });
  },

  // 4. 模型与供应商 (v1.1)
  async getModels(): Promise<ModelsResponse> {
    return request<ModelsResponse>('/api/models');
  },

  async switchGlobalModel(params: {
    providerId: string;
    modelId: string;
    reasoningLevel?: string;
  }): Promise<{ ok: boolean; selection: any }> {
    return request<{ ok: boolean; selection: any }>('/api/models', {
      method: 'POST',
      body: JSON.stringify(params),
    });
  },

  async switchSessionModel(
    id: string,
    params: {
      providerId?: string;
      modelId?: string;
      reasoningLevel?: string;
    }
  ): Promise<SnapshotResponse> {
    return request<SnapshotResponse>(`/api/sessions/${encodeURIComponent(id)}/model`, {
      method: 'POST',
      body: JSON.stringify(params),
    });
  },

  // 5. 技能与工具 (v1.1)
  async getSkills(): Promise<SkillInfo[]> {
    const res = await request<{ skills: SkillInfo[] }>('/api/skills');
    return res.skills || [];
  },

  async getTools(): Promise<ToolInfo[]> {
    const res = await request<{ tools: ToolInfo[] }>('/api/tools');
    return res.tools || [];
  },

  // 6. 工作区文件树 (v1.1)
  async getWorkspaceTree(maxDepth = 3): Promise<FileNode> {
    return request<FileNode>(`/api/workspace/tree?depth=${maxDepth}`);
  },

  async getWorkspaceFile(filePath: string): Promise<{ path: string; content: string; size: number }> {
    return request<{ path: string; content: string; size: number }>(
      `/api/workspace/file?path=${encodeURIComponent(filePath)}`
    );
  },

  // 7. 全局配置
  async getConfig(): Promise<any> {
    return request<any>('/api/config');
  },

  // 7.5 系统信息：手机端靠 hostname 显示「连的是哪台电脑」。
  //
  // 只取需要的字段而不是整份 /api/system：响应里有内存/协程数这类
  // 诊断数据，界面不用，也不必让它们进缓存。
  async getSystemHostname(): Promise<string> {
    try {
      const info = await request<{ hostname?: string }>('/api/system');
      return info.hostname || '';
    } catch {
      // 取不到主机名不该让界面报错：它是展示信息，不是功能依赖。
      return '';
    }
  },

  // 8. 使用量聚合统计 (v1.4)
  async getUsage(range: '7d' | '30d' | 'all' = '7d'): Promise<UsageSnapshot> {
    return request<UsageSnapshot>(`/api/usage?range=${range}`);
  },

  // 9. 计划与自动化任务 (v1.4)
  async getAutomations(workspacePath?: string): Promise<AutomationItem[]> {
    const qs = workspacePath ? `?workspace_path=${encodeURIComponent(workspacePath)}` : '';
    const res = await request<{ automations: AutomationItem[] }>(`/api/automations${qs}`);
    return res.automations || [];
  },

  async createAutomation(opts: AutomationCreateOptions): Promise<AutomationItem> {
    return request<AutomationItem>('/api/automations', {
      method: 'POST',
      body: JSON.stringify(opts),
    });
  },

  async updateAutomation(id: string, opts: AutomationUpdateOptions): Promise<AutomationItem> {
    return request<AutomationItem>(`/api/automations/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(opts),
    });
  },

  async toggleAutomation(id: string): Promise<{ id: string; status: AutomationStatus }> {
    return request<{ id: string; status: AutomationStatus }>(
      `/api/automations/${encodeURIComponent(id)}/toggle`,
      { method: 'POST', body: '{}' }
    );
  },

  /** 立即运行：独立 manual run，不改变原定时计划、不消耗有限次数额度。 */
  async runAutomationNow(id: string): Promise<{ ok: boolean; id: string }> {
    return request<{ ok: boolean; id: string }>(
      `/api/automations/${encodeURIComponent(id)}/run`,
      { method: 'POST', body: '{}' }
    );
  },

  /** 失败任务重排（仅 failed 允许；completed 是有限计划的自然终态）。 */
  async restartAutomation(id: string): Promise<AutomationItem> {
    return request<AutomationItem>(`/api/automations/${encodeURIComponent(id)}/restart`, {
      method: 'POST',
      body: '{}',
    });
  },

  async getAutomationRuns(id: string): Promise<AutomationRun[]> {
    const res = await request<{ runs: AutomationRun[] }>(
      `/api/automations/${encodeURIComponent(id)}/runs`
    );
    return res.runs || [];
  },

  async deleteAutomation(id: string): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>(`/api/automations/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  },

  // ---- 闲时任务（独立领域，不占定时任务的 20 条名额） ----

  async getOffPeakTasks(workspacePath?: string): Promise<OffPeakTask[]> {
    const qs = workspacePath ? `?workspace_path=${encodeURIComponent(workspacePath)}` : '';
    const res = await request<{ tasks: OffPeakTask[] }>(`/api/offpeak/tasks${qs}`);
    return res.tasks || [];
  },

  async createOffPeakTask(
    opts: OffPeakCreateOptions
  ): Promise<{ task: OffPeakTask; queuePosition: number }> {
    return request<{ task: OffPeakTask; queuePosition: number }>('/api/offpeak/tasks', {
      method: 'POST',
      body: JSON.stringify(opts),
    });
  },

  /** 手动消费队首闲时任务（自动消费只在没有用户轮次时进行）。 */
  async runNextOffPeak(): Promise<{ ok: boolean; task: OffPeakTask | null; message?: string }> {
    return request<{ ok: boolean; task: OffPeakTask | null; message?: string }>(
      '/api/offpeak/tasks/run-next',
      { method: 'POST', body: '{}' }
    );
  },

  async cancelOffPeakTask(id: string): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>(`/api/offpeak/tasks/${encodeURIComponent(id)}/cancel`, {
      method: 'POST',
      body: '{}',
    });
  },

  async toggleOffPeakTask(id: string): Promise<{ id: string; status: OffPeakStatus }> {
    return request<{ id: string; status: OffPeakStatus }>(
      `/api/offpeak/tasks/${encodeURIComponent(id)}/toggle`,
      { method: 'POST', body: '{}' }
    );
  },

  async deleteOffPeakTask(id: string): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>(`/api/offpeak/tasks/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  },

  // 10. 长期记忆与经验库 (v1.4)
  async getMemories(query?: string): Promise<MemoryFileInfo[]> {
    const q = query && query.trim() ? `?query=${encodeURIComponent(query.trim())}` : '';
    const res = await request<{ memories: MemoryFileInfo[] }>(`/api/memory${q}`);
    return res.memories || [];
  },

  async getMemoryDetail(name: string): Promise<MemoryDetail> {
    return request<MemoryDetail>(`/api/memory/${encodeURIComponent(name)}`);
  },

  async deleteMemory(name: string): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>(`/api/memory/${encodeURIComponent(name)}`, {
      method: 'DELETE',
    });
  },

  // 11. 跨会话检索与历史截断 (v1.5)
  async searchSessions(query: string, limit = 30): Promise<SessionSearchHit[]> {
    const res = await request<{ hits: SessionSearchHit[] }>(
      `/api/sessions/search?q=${encodeURIComponent(query)}&limit=${limit}`
    );
    return res.hits || [];
  },

  async truncateSession(id: string, index: number): Promise<SnapshotResponse> {
    return request<SnapshotResponse>(`/api/sessions/${encodeURIComponent(id)}/truncate`, {
      method: 'POST',
      body: JSON.stringify({ index }),
    });
  },

  // 12. 技能详情与设置项 (v1.5)
  async getSkillDetail(name: string): Promise<SkillDetail> {
    return request<SkillDetail>(`/api/skills/${encodeURIComponent(name)}`);
  },

  async setSkillEnabled(name: string, enabled: boolean): Promise<{ ok: boolean; enabled: boolean }> {
    return request<{ ok: boolean; enabled: boolean }>(`/api/skills/${encodeURIComponent(name)}`, {
      method: 'PATCH',
      body: JSON.stringify({ enabled }),
    });
  },

  async deleteSkill(name: string): Promise<{ ok: boolean; name: string }> {
    return request<{ ok: boolean; name: string }>(`/api/skills/${encodeURIComponent(name)}`, {
      method: 'DELETE',
    });
  },

  async getUserInstructions(): Promise<UserInstructions> {
    return request<UserInstructions>('/api/settings/user-instructions');
  },

  async saveUserInstructions(content: string): Promise<{ ok: boolean; content: string; filePath: string }> {
    return request<{ ok: boolean; content: string; filePath: string }>(
      '/api/settings/user-instructions',
      {
        method: 'PUT',
        body: JSON.stringify({ content }),
      }
    );
  },

  async getMcpServers(): Promise<MCPServerView[]> {
    const res = await request<{ servers: MCPServerView[] }>('/api/mcp/servers');
    return res.servers || [];
  },

  async saveMcpServer(name: string, server: Record<string, unknown>): Promise<{ ok: boolean; name: string }> {
    return request<{ ok: boolean; name: string }>('/api/mcp/servers', {
      method: 'PUT',
      body: JSON.stringify({ name, server }),
    });
  },

  async deleteMcpServer(name: string): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>(`/api/mcp/servers?name=${encodeURIComponent(name)}`, {
      method: 'DELETE',
    });
  },

  async testMcpServer(server: Record<string, unknown>): Promise<{ ok: boolean; tools?: string[]; error?: string }> {
    return request<{ ok: boolean; tools?: string[]; error?: string }>('/api/mcp/servers/test', {
      method: 'POST',
      body: JSON.stringify({ server }),
    });
  },

  async reconnectMcpServer(name: string): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>('/api/mcp/servers/reconnect', {
      method: 'POST',
      body: JSON.stringify({ name }),
    });
  },

  // 13. 多模态附件上传 (v1.2)
  async uploadAttachments(files: File[]): Promise<AttachmentMeta[]> {
    const formData = new FormData();
    for (const file of files) {
      formData.append('file', file);
    }
    const res = await fetch(`${BASE_URL}/api/attachments`, {
      method: 'POST',
      body: formData,
    });
    if (!res.ok) {
      let errMsg = `Upload failed: ${res.status}`;
      try {
        const errJson = await res.json();
        if (errJson.error) errMsg = errJson.error;
      } catch {
        // ignore
      }
      throw new Error(errMsg);
    }
    const data = await res.json();
    return data.attachments || [];
  },

  // 14. 插件市场与生命周期 (v1.6)
  async getPluginMarketplaces(params?: {
    query?: string;
    category?: string;
    marketplace?: string;
    installed?: boolean;
  }): Promise<PluginMarketplacesResponse> {
    const sp = new URLSearchParams();
    if (params?.query) sp.set('q', params.query);
    if (params?.category) sp.set('category', params.category);
    if (params?.marketplace) sp.set('marketplace', params.marketplace);
    if (params?.installed !== undefined) sp.set('installed', String(params.installed));
    const qs = sp.toString() ? `?${sp.toString()}` : '';
    return request<PluginMarketplacesResponse>(`/api/plugins/marketplaces${qs}`);
  },

  async refreshPluginMarketplaces(): Promise<{ ok: boolean; refreshed: number }> {
    return request<{ ok: boolean; refreshed: number }>('/api/plugins/marketplaces/refresh', {
      method: 'POST',
      body: '{}',
    });
  },

  async getInstalledPlugins(): Promise<EffectivePlugin[]> {
    const res = await request<{ count: number; plugins: EffectivePlugin[] }>('/api/plugins/installed');
    return res.plugins || [];
  },

  async installPlugin(params: {
    id?: string;
    name: string;
    marketplace?: string;
  }): Promise<{ ok: boolean; message: string; plugin: any }> {
    return request<{ ok: boolean; message: string; plugin: any }>('/api/plugins/install', {
      method: 'POST',
      body: JSON.stringify(params),
    });
  },

  async togglePlugin(id: string): Promise<{ ok: boolean; enabled: boolean; id: string }> {
    return request<{ ok: boolean; enabled: boolean; id: string }>(
      `/api/plugins/${encodeURIComponent(id)}/toggle`,
      { method: 'POST', body: '{}' }
    );
  },

  async deletePlugin(id: string): Promise<{ ok: boolean; id: string }> {
    return request<{ ok: boolean; id: string }>(
      `/api/plugins/${encodeURIComponent(id)}`,
      { method: 'DELETE' }
    );
  },

  async getPluginDiagnostics(): Promise<{ diagnostics: PluginDiagnosticItem[] }> {
    return request<{ diagnostics: PluginDiagnosticItem[] }>('/api/plugins/diagnostics');
  },

  // 15. Git 状态与差异 (v1.2)
  async getGitStatus(workspacePath?: string): Promise<GitStatusResponse> {
    const q = workspacePath ? `?workspace=${encodeURIComponent(workspacePath)}` : '';
    return request<GitStatusResponse>(`/api/git/status${q}`);
  },

  async getGitDiff(file?: string, workspacePath?: string): Promise<GitDiffResponse> {
    const sp = new URLSearchParams();
    if (file) sp.set('file', file);
    if (workspacePath) sp.set('workspace', workspacePath);
    const qs = sp.toString() ? `?${sp.toString()}` : '';
    return request<GitDiffResponse>(`/api/git/diff${qs}`);
  },

  // 16. SSE 实时事件订阅器
  subscribeEvents(
    sessionId: string,
    fromSeq: number,
    onEvent: (event: TurnEvent) => void,
    onError?: (err: any) => void
  ): () => void {
    const url = `${BASE_URL}/api/sessions/${encodeURIComponent(sessionId)}/events?fromSeq=${fromSeq}`;
    const eventSource = new EventSource(url);

    const handleMessage = (e: MessageEvent) => {
      try {
        const data: TurnEvent = JSON.parse(e.data);
        onEvent(data);
      } catch (err) {
        console.error('Failed to parse SSE event data', err, e.data);
      }
    };

    // 默认 message 事件
    eventSource.onmessage = handleMessage;

    // 关键修复：当服务端推送带有 event: %s 自定义事件类型时，W3C 标准规范不会触发 onmessage，
    // 必须为具体事件类型注册 addEventListener，否则浏览器将静默丢弃所有流式增量事件！
    const KNOWN_EVENT_TYPES = [
      'turn.started',
      'step.started',
      'reasoning.delta',
      'text.delta',
      'tool.start',
      'tool.end',
      'permission.asked',
      'question.asked',
      'plan.approval.asked',
      // 交互结算：漏注册 = 已答复的卡片在页面上永远撤不掉。
      'permission.settled',
      'question.settled',
      'plan.approval.settled',
      'subagent',
      'turn.finished',
      // 压缩提示：服务端以 context.compacted 作为自定义 SSE 事件名推送。
      // 不加进白名单会被浏览器静默丢弃，用户就看不到「这里压缩过」。
      'context.compacted',
      // 记忆召回：服务端在每轮开头推一条，说明这一轮带上了哪些记忆。
      // 属于纯提示事件，漏掉不影响对话，但手机上看不到「它想起了什么」。
      'memory.recalled',
    ];

    for (const evType of KNOWN_EVENT_TYPES) {
      eventSource.addEventListener(evType, handleMessage as EventListener);
    }

    eventSource.onerror = (e) => {
      if (onError) onError(e);
    };

    return () => {
      for (const evType of KNOWN_EVENT_TYPES) {
        eventSource.removeEventListener(evType, handleMessage as EventListener);
      }
      eventSource.close();
    };
  },

  // 17. 跨会话关注事件订阅（浏览器通知的事实来源）
  //
  // 与会话级 subscribeEvents 的区别：那条只覆盖当前显示会话，
  // 收不到「别的会话跑完了」；这条推所有会话的终态与三类交互请求。
  // 不传 fromSeq：跨会话事件没有统一序号基准，重连后需要的状态从会话列表取。
  subscribeNotableEvents(
    onEvent: (event: TurnEvent) => void,
    onError?: (err: any) => void
  ): () => void {
    const eventSource = new EventSource(`${BASE_URL}/api/notable-events`);

    const handleMessage = (e: MessageEvent) => {
      try {
        onEvent(JSON.parse(e.data) as TurnEvent);
      } catch (err) {
        console.error('Failed to parse notable event data', err, e.data);
      }
    };

    eventSource.onmessage = handleMessage;
    // 与服务端 keep-alive 心跳区分：真实事件都带自定义 event 名，
    // 必须逐个注册监听，否则浏览器会静默丢弃（同 subscribeEvents 的坑）。
    const NOTABLE_EVENT_TYPES = [
      'turn.finished',
      'permission.asked',
      'question.asked',
      'plan.approval.asked',
    ];
    for (const evType of NOTABLE_EVENT_TYPES) {
      eventSource.addEventListener(evType, handleMessage as EventListener);
    }

    eventSource.onerror = (e) => {
      if (onError) onError(e);
    };

    return () => {
      for (const evType of NOTABLE_EVENT_TYPES) {
        eventSource.removeEventListener(evType, handleMessage as EventListener);
      }
      eventSource.close();
    };
  },
};
