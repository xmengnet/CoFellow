import {
  AttachmentMeta,
  AutomationCreateOptions,
  AutomationItem,
  AutomationStatus,
  EffectivePlugin,
  FileNode,
  GitDiffResponse,
  GitStatusResponse,
  MCPServerView,
  MemoryDetail,
  MemoryFileInfo,
  ModelsResponse,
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

const BASE_URL = '';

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

  // 8. 使用量聚合统计 (v1.4)
  async getUsage(range: '7d' | '30d' | 'all' = '7d'): Promise<UsageSnapshot> {
    return request<UsageSnapshot>(`/api/usage?range=${range}`);
  },

  // 9. 计划与自动化任务 (v1.4)
  async getAutomations(): Promise<AutomationItem[]> {
    const res = await request<{ automations: AutomationItem[] }>('/api/automations');
    return res.automations || [];
  },

  async createAutomation(opts: AutomationCreateOptions): Promise<AutomationItem> {
    return request<AutomationItem>('/api/automations', {
      method: 'POST',
      body: JSON.stringify(opts),
    });
  },

  async toggleAutomation(id: string): Promise<{ id: string; status: AutomationStatus }> {
    return request<{ id: string; status: AutomationStatus }>(
      `/api/automations/${encodeURIComponent(id)}/toggle`,
      { method: 'POST', body: '{}' }
    );
  },

  async deleteAutomation(id: string): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>(`/api/automations/${encodeURIComponent(id)}`, {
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
    const url = `/api/sessions/${encodeURIComponent(sessionId)}/events?fromSeq=${fromSeq}`;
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
      'subagent',
      'turn.finished',
      // 压缩提示：服务端以 context.compacted 作为自定义 SSE 事件名推送。
      // 不加进白名单会被浏览器静默丢弃，用户就看不到「这里压缩过」。
      'context.compacted',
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
};
