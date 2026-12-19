import {
  AttachmentMeta,
  AutomationCreateOptions,
  AutomationItem,
  AutomationRun,
  AutomationStatus,
  AutomationUpdateOptions,
  BuddyProfile,
  EffectivePlugin,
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
  SubagentListItem,
  SubmitResponse,
  ToolInfo,
  TurnEvent,
  UsageSnapshot,
  UserInstructions,
  GitGraphResponse,
  WorkspaceFileEntry,
  WorkspaceFileResponse,
  PluginCommandItem,
  QueueResponse,
  KnowledgeBase,
  KnowledgeBaseEntry,
  KnowledgeChunk,
  KnowledgeHit,
  KnowledgeImportResult,
  KnowledgeItem,
  WorkspaceTreeResponse,
} from '../types';
import { SESSION_EVENT_KINDS } from '@shared/events';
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

  /**
   * listArchivedSessions 取归档会话。
   *
   * 与 getSessions 分开而不是加个参数：归档是「另一个列表」的心智，
   * 混在一个方法里会让调用方每次都要记得传 archived=false 才是正常列表。
   */
  async listArchivedSessions(): Promise<SessionMeta[]> {
    const res = await request<{ sessions: SessionMeta[] }>('/api/sessions?archived=true');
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

  /**
   * listSubagents 取某个会话派生的全部子智能体（running + ended）。
   *
   * 与手机端同一接口；返回 null 字段时归一成空数组，调用方不必再判空。
   */
  async listSubagents(sessionId: string): Promise<SubagentListItem[]> {
    const res = await request<{ items?: SubagentListItem[] | null }>(
      `/api/sessions/${encodeURIComponent(sessionId)}/subagents`,
    );
    return Array.isArray(res.items) ? res.items : [];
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
      /** 计划模式独立开关：与 permissionMode 分开提交（桌面/手机同语义）。 */
      planEnabled?: boolean;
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
    /** 显式忽略审批：与 approved=false + reason 的“驳回并反馈”不同，直接结束本轮。 */
    declined?: boolean;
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

  /**
   * getCommands 返回内置命令、用户自定义命令与插件命令。
   *
   * 输入框提词器的 / 面板靠它列出可执行命令：内置命令的权威目录在服务端
   * （internal/command），客户端自己维护一份名单迟早与内核漂移。
   */
  async getCommands(): Promise<PluginCommandItem[]> {
    const res = await request<{ commands: PluginCommandItem[] }>('/api/commands');
    return res.commands || [];
  },

  /**
   * getGitGraph 取一页提交图谱。
   *
   * 服务端只返回提交序列，不含泳道布局：排布取决于整段序列与展示行高，
   * 由客户端按自己的尺寸调 shared/git-graph 现算（与手机端同一套算法）。
   */
  async getGitGraph(opts: {
    workspace?: string;
    skip?: number;
    max?: number;
  } = {}): Promise<GitGraphResponse> {
    const sp = new URLSearchParams();
    if (opts.workspace) sp.set('workspace', opts.workspace);
    if (opts.skip) sp.set('skip', String(opts.skip));
    if (opts.max) sp.set('max', String(opts.max));
    return request<GitGraphResponse>(`/api/git/graph?${sp.toString()}`);
  },

  /**
   * searchWorkspaceFiles 按名字模糊搜索工作区文件，供 @ 提词器使用。
   *
   * 与 getWorkspaceTree 分开：tree 用于侧栏浏览（按目录展开），这里只按
   * query 拿扁平候选，服务端已按匹配度排序。
   */
  async searchWorkspaceFiles(
    query: string,
    opts: { workspace?: string; limit?: number } = {}
  ): Promise<WorkspaceFileEntry[]> {
    const sp = new URLSearchParams({ query });
    if (opts.workspace) sp.set('workspace', opts.workspace);
    if (opts.limit) sp.set('limit', String(opts.limit));
    const res = await request<{ files: WorkspaceFileEntry[] }>(
      `/api/workspace/files?${sp.toString()}`
    );
    return res.files || [];
  },

  // 6. 工作区文件树 (v1.1)
  //
  // 服务端响应是 { root, workspacePath } 而不是裸 FileNode；path 用于按需
  // 展开深层目录（tree 一次最多 6 层，默认 3 层），workspace 显式指定工作区
  // 时草稿会话（还没有 sessionId）也能浏览。
  async getWorkspaceTree(
    opts: { depth?: number; path?: string; workspace?: string } = {}
  ): Promise<WorkspaceTreeResponse> {
    const sp = new URLSearchParams({ depth: String(opts.depth ?? 3) });
    if (opts.path) sp.set('path', opts.path);
    if (opts.workspace) sp.set('workspace', opts.workspace);
    return request<WorkspaceTreeResponse>(`/api/workspace/tree?${sp.toString()}`);
  },

  async getWorkspaceFile(filePath: string, workspacePath?: string): Promise<WorkspaceFileResponse> {
    const sp = new URLSearchParams({ path: filePath });
    if (workspacePath) sp.set('workspace', workspacePath);
    return request<WorkspaceFileResponse>(`/api/workspace/file?${sp.toString()}`);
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

  /** getSystemInfo 取设置首页设备卡需要的展示字段（与手机端同一接口）。 */
  async getSystemInfo(): Promise<{
    hostname?: string;
    version?: string;
    os?: string;
    osId?: string;
    osName?: string;
    arch?: string;
    workspacePath?: string;
  }> {
    return request('/api/system');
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

  // ── 排队消息 ───────────────────────────────────────────────────────────
  //
  // 轮次运行中提交的消息会进队列（SubmitResponse.queued=true），
  // 由内核在轮末按序发送。这四条是「已排队」面板的全部操作。

  /** getQueue 取当前会话的排队项与暂停态。 */
  async getQueue(id: string): Promise<QueueResponse> {
    return request<QueueResponse>(`/api/sessions/${encodeURIComponent(id)}/queue`);
  },

  /** removeQueued 删除一条排队消息。 */
  async removeQueued(id: string, ref: string): Promise<QueueResponse> {
    return request<QueueResponse>(`/api/sessions/${encodeURIComponent(id)}/queue/remove`, {
      method: 'POST',
      body: JSON.stringify({ ref }),
    });
  },

  /** sendQueuedNow 立刻发送一条（会打断当前轮），不再等轮末。 */
  async sendQueuedNow(id: string, ref: string): Promise<QueueResponse> {
    return request<QueueResponse>(`/api/sessions/${encodeURIComponent(id)}/queue/send`, {
      method: 'POST',
      body: JSON.stringify({ ref }),
    });
  },

  /**
   * steerMessage 把一段文本注入**正在运行**的轮次（步边界插入）。
   *
   * 与 submit 的区别：submit 在运行中会进队列等轮末；steer 立刻让模型
   * 看到这句话，用于「跑偏了，拉回来」这类即时纠正。
   * 只收文本——有附件时调用方应改走普通提交。
   */
  async steerMessage(id: string, prompt: string): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>(`/api/sessions/${encodeURIComponent(id)}/steer`, {
      method: 'POST',
      body: JSON.stringify({ prompt }),
    });
  },

  /** resumeQueue 恢复被「停止」暂停的队列。 */
  async resumeQueue(id: string): Promise<QueueResponse> {
    return request<QueueResponse>(`/api/sessions/${encodeURIComponent(id)}/queue/resume`, {
      method: 'POST',
      body: '{}',
    });
  },

  // ── 知识库 ─────────────────────────────────────────────────────────────
  //
  // 与手机端调用同一批接口（internal/webapi/handlers_knowledge.go）。
  // 参数优先在这里归一：服务端对「未传」与「传零」用指针区分，
  // 前端只要记住「undefined 表示不改」即可。

  /** listKnowledgeBases 列出全部知识库（含条目统计）。 */
  async listKnowledgeBases(): Promise<KnowledgeBaseEntry[]> {
    const res = await request<{ bases: KnowledgeBaseEntry[] }>('/api/knowledge/bases');
    return res.bases || [];
  },

  /** createKnowledgeBase 新建库；分块与检索参数由服务端取设置里的默认值。 */
  async createKnowledgeBase(name: string, description = ''): Promise<KnowledgeBase> {
    const res = await request<{ base: KnowledgeBase }>('/api/knowledge/bases', {
      method: 'POST',
      body: JSON.stringify({ name, description }),
    });
    return res.base;
  },

  /** getKnowledgeBase 取单个库的详情。 */
  async getKnowledgeBase(id: string): Promise<KnowledgeBase> {
    const res = await request<{ base: KnowledgeBase }>(
      `/api/knowledge/bases/${encodeURIComponent(id)}`
    );
    return res.base;
  },

  /** updateKnowledgeBase 只提交传进来的字段。 */
  async updateKnowledgeBase(
    id: string,
    patch: {
      name?: string;
      description?: string;
      top_k?: number;
      chunk_size?: number;
      chunk_overlap?: number;
      threshold?: number;
    }
  ): Promise<KnowledgeBase> {
    const res = await request<{ base: KnowledgeBase }>(
      `/api/knowledge/bases/${encodeURIComponent(id)}`,
      { method: 'PATCH', body: JSON.stringify(patch) }
    );
    return res.base;
  },

  /** deleteKnowledgeBase 删除库及其全部条目与索引。 */
  async deleteKnowledgeBase(id: string): Promise<void> {
    await request<{ ok: boolean }>(`/api/knowledge/bases/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  },

  /** listKnowledgeItems 列出库内条目（不含全文）。 */
  async listKnowledgeItems(baseId: string): Promise<KnowledgeItem[]> {
    const res = await request<{ items: KnowledgeItem[] }>(
      `/api/knowledge/bases/${encodeURIComponent(baseId)}/items`
    );
    return res.items || [];
  },

  /** getKnowledgeItem 取条目全文。 */
  async getKnowledgeItem(id: string): Promise<KnowledgeItem> {
    return request<KnowledgeItem>(`/api/knowledge/items/${encodeURIComponent(id)}`);
  },

  /** getKnowledgeChunk 取单个分块（引用角标/来源点击后看片段原文）。 */
  async getKnowledgeChunk(id: string): Promise<KnowledgeChunk> {
    return request<KnowledgeChunk>(`/api/knowledge/chunks/${encodeURIComponent(id)}`);
  },

  /** deleteKnowledgeItem 删除一条资料（连同分块与向量）。 */
  async deleteKnowledgeItem(id: string): Promise<void> {
    await request<{ ok: boolean }>(`/api/knowledge/items/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  },

  /** importKnowledgeText 手写笔记：标题 + 正文。 */
  async importKnowledgeText(
    baseId: string,
    title: string,
    content: string
  ): Promise<KnowledgeItem> {
    return request<KnowledgeItem>(
      `/api/knowledge/bases/${encodeURIComponent(baseId)}/items`,
      { method: 'POST', body: JSON.stringify({ title, content }) }
    );
  },

  /**
   * importKnowledgeFile 上传本地文件到知识库。
   *
   * 与 uploadAttachments 同一模式：multipart 不能走 request()，
   * 那个辅助函数会硬加 Content-Type: application/json 把边界弄丢。
   */
  async importKnowledgeFile(baseId: string, file: File): Promise<KnowledgeImportResult> {
    const form = new FormData();
    form.append('file', file);
    const res = await fetch(
      `${BASE_URL}/api/knowledge/bases/${encodeURIComponent(baseId)}/items`,
      { method: 'POST', body: form }
    );
    if (!res.ok) {
      let errMsg = `导入失败：${res.status}`;
      try {
        const errJson = await res.json();
        if (errJson.error) errMsg = errJson.error;
      } catch {
        // ignore
      }
      throw new Error(errMsg);
    }
    return res.json();
  },

  /** searchKnowledgeBase 召回测试；lexical=true 强制纯 BM25 做对照。 */
  async searchKnowledgeBase(
    baseId: string,
    query: string,
    opts: { topK?: number; lexical?: boolean } = {}
  ): Promise<KnowledgeHit[]> {
    const res = await request<{ hits: KnowledgeHit[] }>(
      `/api/knowledge/bases/${encodeURIComponent(baseId)}/search`,
      {
        method: 'POST',
        body: JSON.stringify({
          query,
          top_k: opts.topK ?? 0,
          lexical: opts.lexical === true,
        }),
      }
    );
    return res.hits || [];
  },

  /** reindexKnowledgeBase 重建向量索引；未配置嵌入模型时服务端返回 skipped。 */
  async reindexKnowledgeBase(
    baseId: string
  ): Promise<{ ok: boolean; skipped?: boolean; message?: string }> {
    return request<{ ok: boolean; skipped?: boolean; message?: string }>(
      `/api/knowledge/bases/${encodeURIComponent(baseId)}/reindex`,
      { method: 'POST', body: '{}' }
    );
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

  // 服务端参数是 path（不是 file），且返回 { path, staged, diff }，
  // 不返回 isRepo —— 非 git 仓库由 /api/git/status 的 isRepo 判断。
  async getGitDiff(
    opts: { path?: string; staged?: boolean; workspace?: string } = {}
  ): Promise<GitDiffResponse> {
    const sp = new URLSearchParams();
    if (opts.path) sp.set('path', opts.path);
    if (opts.staged) sp.set('staged', 'true');
    if (opts.workspace) sp.set('workspace', opts.workspace);
    const qs = sp.toString() ? `?${sp.toString()}` : '';
    return request<GitDiffResponse>(`/api/git/diff${qs}`);
  },

  // 16. SSE 实时事件订阅器
  // turnId 只重放这一轮的事件（服务端按 turnId 过滤）。
  //
  // 不传时服务端会重放「更早的完整轮次」——那是给初次进入会话用的历史补全
  // 语义；但轮次进行中重连时用它会带回上一轮的增量，与本轮混在一起。
  // 传了它就能只拿当前轮：running 时 fromSeq=0 补全已发出的增量，
  // 空闲时 fromSeq=lastSeq 等价于不重放。
  subscribeEvents(
    sessionId: string,
    fromSeq: number,
    onEvent: (event: TurnEvent) => void,
    onError?: (err: any) => void,
    turnId?: string
  ): () => void {
    const params = [`fromSeq=${fromSeq}`];
    if (turnId) params.push(`turnId=${encodeURIComponent(turnId)}`);
    const url = `${BASE_URL}/api/sessions/${encodeURIComponent(sessionId)}/events?${params.join('&')}`;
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

    // 服务端用自定义 event: 名推送，W3C 规范下这些事件不会触发 onmessage，
    // 必须逐个 addEventListener，否则浏览器静默丢弃（流式增量全丢）。
    //
    // 白名单来自 shared/events.ts：桌面端与手机端共用同一份 kind 表。
    // 之前 web 自己维护的清单少了 model.step / stream.discarded /
    // model.retrying / session.viewed 四个，导致容量面板不刷新、断流恢复后
    // 出现重复尾巴——这正是两端各自抄一份清单的代价。
    for (const evType of SESSION_EVENT_KINDS) {
      eventSource.addEventListener(evType, handleMessage as EventListener);
    }

    eventSource.onerror = (e) => {
      if (onError) onError(e);
    };

    return () => {
      for (const evType of SESSION_EVENT_KINDS) {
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
    // 关注流只推终态与三类交互请求 + 桌面已查看；跨会话没有 fromSeq，
    // 重连后状态从会话列表取。
    const NOTABLE_EVENT_TYPES = [
      'turn.finished',
      'permission.asked',
      'question.asked',
      'plan.approval.asked',
      'session.viewed',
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
