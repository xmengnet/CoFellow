// 桌面 HTTP API 客户端（RN 用原生网络栈，不经过浏览器，因此没有 CORS 问题）。
//
// 与 Go 版 internal/mobile/api/client.go 对齐：
//   - URL = base + /c/<cap> + path（直连时没有前缀）；
//   - 错误统一是 APIError，带 HTTP 状态与机器可读 code；
//   - 403 device-pending-approval 单独识别，用于「等待你允许」屏。

import type {
  AttachmentMeta,
  AttachmentsResponse,
  Automation,
  AutomationRun,
  AutomationRunsResponse,
  AutomationsResponse,
  AvatarPresetsResponse,
  BackgroundTask,
  BackgroundTaskOutputResponse,
  BackgroundTasksResponse,
  BuddiesResponse,
  BuddyCreateInput,
  BuddyFiles,
  BuddyProfile,
  BuddyUpdate,
  CompactContextResult,
  CompactStatus,
  GitDiffResponse,
  GitGraphResponse,
  KnowledgeBaseDetail,
  KnowledgeBaseEntry,
  KnowledgeChunk,
  KnowledgeHit,
  KnowledgeImportResult,
  KnowledgeItem,
  MCPServerView,
  MemoryEntry,
  MemoryItem,
  MemorySettings,
  ModelSelection,
  ModelsResponse,
  PendingInteraction,
  PluginCommandItem,
  PluginItem,
  PluginMarketplaceItem,
  PluginMarketplacesResponse,
  ProjectItem,
  ProjectsResponse,
  QueueResponse,
  Session,
  SessionMeta,
  SessionsResponse,
  SkillDetail,
  SkillItem,
  SkillsResponse,
  Snapshot,
  StopBackgroundTaskResponse,
  SubagentListItem,
  SubmitResult,
  SystemInfo,
  UploadFile,
  UsageRange,
  UserInstructions,
  UsageSnapshot,
  WorkspaceFileEntry,
  WorkspaceFileResponse,
  FsDirsResponse,
} from './types';
import { targetPrefix, type Target } from './link';
import {
  normalizeCommands,
  normalizeKnowledgeBaseDetail,
  normalizeKnowledgeBases,
  normalizeKnowledgeHits,
  normalizeKnowledgeImport,
  normalizeKnowledgeItems,
  normalizeMemoryEntry,
  normalizeMemoryItems,
  normalizeMemorySettings,
  normalizePlugins,
  normalizeUsageSnapshot,
  normalizeWorkspaceFiles,
  normalizeFsDirs,
} from './normalize';

export class APIError extends Error {
  constructor(
    readonly status: number,
    message: string,
    readonly code?: string,
    /**
     * offline=true 表示请求没到桌面（网络失败 / 网关在隧道断开时回的纯文本 404），
     * 而不是桌面自己拒绝了请求。页面据此把「断线」交给全局气泡，不弹红条。
     */
    readonly offline = false,
  ) {
    super(message);
    this.name = 'APIError';
  }
}

/** isOfflineError 判断错误是否代表「桌面不可达」。 */
export function isOfflineError(err: unknown): boolean {
  if (!(err instanceof APIError)) return false;
  if (err.offline || err.status === 0) return true;
  return err.status === 502 || err.status === 503 || err.status === 504;
}

const OFFLINE_MESSAGE = '连不上电脑：桌面端未运行或已断开连接';

/** ClientHooks 让 store 把每次请求的「到没到桌面」回写到在线态。 */
export interface ClientHooks {
  /** 拿到任何来自桌面的响应（含 4xx/5xx JSON）时调用。 */
  onReachable?: () => void;
  /** 确认到不了桌面（网络失败 / 网关离线 404 / 502-504）时调用。 */
  onUnreachable?: () => void;
}

/** 网关用 403 + 这个码表示「capability 有效，但设备还没被本机批准」。 */
export const PENDING_APPROVAL_CODE = 'device-pending-approval';

/**
 * 手机标识头：桌面端据此判断「手机是否在线」。
 *
 * 值不参与校验，只看存在（与 Go 侧 webapi.phoneClientHeader 保持一致）。
 * 为什么不用 UA：UA 可被任意客户端伪造，而这个头标记的是「请求来自
 * CoFellow 手机 App」；桌面侧栏的手机图标靠它变绿。
 */
export const PHONE_CLIENT_HEADER = 'X-CoFellow-Phone';
const PHONE_CLIENT_VALUE = 'rn';

/**
 * 设备身份头：一码多设备模型下，桌面按设备 ID 维护白名单（逐台批准）。
 *
 * 与 Go 侧 remote.DeviceIDHeader / DeviceNameHeader / DeviceKindHeader 一致。
 * Device ID 是这台安装首次启动时生成的稳定随机串（存 SecureStore），
 * 不随配对链接变化；桌面据此把「登录同一台桌面」的每台手机区分开。
 */
export const DEVICE_ID_HEADER = 'X-CoFellow-Device-Id';
export const DEVICE_NAME_HEADER = 'X-CoFellow-Device-Name';
export const DEVICE_KIND_HEADER = 'X-CoFellow-Device-Kind';
const DEVICE_KIND_VALUE = 'mobile';

let mobileDeviceId = '';
let mobileDeviceName = '';

/** setMobileDeviceIdentity 由 App 启动时注入安装 ID 与设备名。 */
export function setMobileDeviceIdentity(id: string, name: string): void {
  mobileDeviceId = id.trim();
  mobileDeviceName = name.trim();
}

/** currentDeviceId 返回当前设备 ID（空表示尚未注入）。 */
export function currentDeviceId(): string {
  return mobileDeviceId;
}

/** deviceIdentityHeaders 返回设备身份相关的请求头（未注入时缺省为空）。 */
export function deviceIdentityHeaders(): Record<string, string> {
  const headers: Record<string, string> = {};
  if (mobileDeviceId) headers[DEVICE_ID_HEADER] = mobileDeviceId;
  if (mobileDeviceName) headers[DEVICE_NAME_HEADER] = mobileDeviceName;
  headers[DEVICE_KIND_HEADER] = DEVICE_KIND_VALUE;
  return headers;
}

/**
 * 手机端 User-Agent，形如 `CoFellow-Mobile/0.1.2 (android)`。
 *
 * 沿用 Go 侧 config.UserAgent() 的 `<产品>/<版本>` 惯例，只在末尾补平台名。
 * 与 X-CoFellow-Phone 的分工：那个头只表示「请求来自手机」（值恒为 rn，
 * 不带版本），需要知道具体平台/版本时看 UA。
 *
 * 平台与版本由宿主在启动时注入（setMobileUserAgent）；这里不 import
 * react-native，因为 client.ts 要能在 vitest 的 node 环境里单测。
 * 注入前退回 `CoFellow-Mobile`，至少不会发 RN 默认的 OkHttp/CFNetwork。
 */
const MOBILE_UA_PREFIX = 'CoFellow-Mobile';
let mobileUserAgent = MOBILE_UA_PREFIX;

/** setMobileUserAgent 由 App 启动时注入完整 UA。 */
export function setMobileUserAgent(ua: string): void {
  mobileUserAgent = ua.trim() || MOBILE_UA_PREFIX;
}

/** mobileUserAgentFor 拼出 UA；platform/version 为空时逐段省略。 */
export function mobileUserAgentFor(platform: string, version: string): string {
  let ua = MOBILE_UA_PREFIX;
  if (version) ua += `/${version}`;
  if (platform) ua += ` (${platform})`;
  return ua;
}

/** currentUserAgent 返回当前生效的 UA。 */
export function currentUserAgent(): string {
  return mobileUserAgent;
}

export function isPendingApproval(err: unknown): boolean {
  if (!(err instanceof APIError)) return false;
  return err.code === PENDING_APPROVAL_CODE || err.status === 403;
}

/** nonce 生成幂等键（同一轮重复提交只产生一轮）。 */
export function newIdempotencyKey(): string {
  return `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;
}

export class Client {
  constructor(
    readonly target: Target,
    private readonly timeoutMs = 20000,
    private readonly hooks: ClientHooks = {},
  ) {}

  /** url 拼出完整请求地址。 */
  url(path: string): string {
    if (!path.startsWith('/')) path = '/' + path;
    return this.target.base + targetPrefix(this.target) + path;
  }

  private async request<T>(
    path: string,
    init?: RequestInit,
    timeoutMs = this.timeoutMs,
  ): Promise<T> {
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), timeoutMs);
    try {
      const headers: Record<string, string> = {
        Accept: 'application/json',
        'User-Agent': mobileUserAgent,
        [PHONE_CLIENT_HEADER]: PHONE_CLIENT_VALUE,
        ...deviceIdentityHeaders(),
        ...(init?.headers as Record<string, string> | undefined),
      };
      if (init?.body) headers['Content-Type'] = 'application/json';

      let res: Response;
      try {
        res = await fetch(this.url(path), { ...init, headers, signal: controller.signal });
      } catch (e) {
        const msg = e instanceof Error ? e.message : String(e);
        this.hooks.onUnreachable?.();
        throw new APIError(0, `连不上电脑：${msg}`, undefined, true);
      }

      const text = await res.text();
      if (!res.ok) {
        throw this.errorFor(res.status, text);
      }
      this.hooks.onReachable?.();
      if (!text) return undefined as T;
      return JSON.parse(text) as T;
    } finally {
      clearTimeout(timer);
    }
  }

  /**
   * errorFor 把非 2xx 响应折成 APIError，并回写「到没到桌面」。
   *
   * 桌面自己的 404 是 JSON（writeError）；非 JSON 的 404 来自网关——
   * 隧道断开时它用标准库 http.NotFound 回纯文本 "404 page not found"。
   * 别把「电脑不在」显示成一条像 Bug 的 404。
   */
  private errorFor(status: number, text: string): APIError {
    let message = `请求失败：${status}`;
    let code: string | undefined;
    // 默认认为桌面可达（拿到的是 HTTP 响应）；纯文本 404 与 502-504
    // 说明中间层就打不开了，统一按「桌面不可达」处理。
    let offline = status === 502 || status === 503 || status === 504;
    try {
      const body = JSON.parse(text) as { error?: string; code?: string };
      if (body.error) message = body.error;
      if (body.code) code = body.code;
    } catch {
      const raw = text.trim();
      if (status === 404) {
        offline = true;
        message = OFFLINE_MESSAGE;
      } else if (raw) {
        message = raw.slice(0, 200);
      }
    }
    if (offline) this.hooks.onUnreachable?.();
    else this.hooks.onReachable?.();
    return new APIError(status, message, code, offline);
  }

  /** health 探活：配对页用它确认「这台桌面真的在」，心跳用短超时。 */
  async health(timeoutMs?: number): Promise<void> {
    await this.request<unknown>('/api/health', undefined, timeoutMs);
  }

  /** listSessions 取会话列表（默认排除归档）。 */
  async listSessions(): Promise<SessionMeta[]> {
    const res = await this.request<SessionsResponse>('/api/sessions?archived=false');
    return res.sessions ?? [];
  }

  /** listProjects 取项目列表（分组用；信封 {projects, count}）。 */
  async listProjects(): Promise<ProjectItem[]> {
    const res = await this.request<ProjectsResponse>('/api/projects');
    return res.projects ?? [];
  }

  /**
   * createProject 新建项目。
   *
   * path 是**桌面本机**的绝对路径：留空时服务端使用桌面当前工作区，
   * 填了则按该路径创建（不存在会建目录）。手机无法浏览桌面文件系统，
   * 因此 UI 只能让用户手填，并明确提示这是电脑上的路径。
   */
  async createProject(input: {
    name: string;
    path?: string;
    pinned?: boolean;
  }): Promise<ProjectItem> {
    const path = input.path?.trim();
    return this.request<ProjectItem>('/api/projects', {
      method: 'POST',
      body: JSON.stringify({
        name: input.name.trim(),
        ...(path ? { path } : {}),
        ...(input.pinned ? { pinned: true } : {}),
      }),
    });
  }

  /** listBuddies 取伙伴列表（信封 {buddies, count}）。 */
  async listBuddies(): Promise<BuddyProfile[]> {
    const res = await this.request<BuddiesResponse>('/api/buddies');
    return res.buddies ?? [];
  }

  /**
   * listBuddyAvatarPresets 取创建页的预设头像清单。
   *
   * 由桌面下发而不是手机端自己拼：预设是 avatar.go 里「12 造型 + 颜色循环」
   * 的计算结果，手机端复制一份就会与桌面漂移。
   */
  async listBuddyAvatarPresets(): Promise<AvatarPresetsResponse> {
    return this.request<AvatarPresetsResponse>('/api/buddies/avatar-presets');
  }

  /** createBuddy 新建伙伴；桌面同时创建它的项目与主会话。 */
  async createBuddy(input: BuddyCreateInput): Promise<BuddyProfile> {
    const name = input.name.trim();
    // 空串一律不发送：桌面按 omitempty 处理，显式空串会把「跟随全局模型」
    // 表达成「指定了空模型」，与 PATCH 的语义不一致。
    const body: Record<string, unknown> = { name };
    if (input.description?.trim()) body.description = input.description.trim();
    if (input.avatar?.trim()) body.avatar = input.avatar.trim();
    if (input.avatarImagePath?.trim()) body.avatarImagePath = input.avatarImagePath.trim();
    if (input.avatarCrop) body.avatarCrop = input.avatarCrop;
    if (input.providerId?.trim()) body.providerId = input.providerId.trim();
    if (input.modelId?.trim()) body.modelId = input.modelId.trim();
    if (input.reasoningLevel?.trim()) body.reasoningLevel = input.reasoningLevel.trim();
    return this.request<BuddyProfile>('/api/buddies', {
      method: 'POST',
      body: JSON.stringify(body),
    });
  }

  /** updateBuddy 改资料或状态（暂停/恢复）；只传需要改的字段。 */
  async updateBuddy(id: string, patch: BuddyUpdate): Promise<BuddyProfile> {
    return this.request<BuddyProfile>(`/api/buddies/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(patch),
    });
  }

  /** deleteBuddy 删除伙伴：桌面会停用并归档主会话，Home 与工作区保留。 */
  async deleteBuddy(id: string): Promise<void> {
    await this.request<unknown>(`/api/buddies/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  }

  /** getBuddyFiles 读身份（SOUL）、用户画像与补充说明。 */
  async getBuddyFiles(id: string): Promise<BuddyFiles> {
    return this.request<BuddyFiles>(`/api/buddies/${encodeURIComponent(id)}/files`);
  }

  /** updateBuddyFiles 写身份槽位（下一轮生效），返回写入后的完整内容。 */
  async updateBuddyFiles(id: string, patch: Partial<BuddyFiles>): Promise<BuddyFiles> {
    return this.request<BuddyFiles>(`/api/buddies/${encodeURIComponent(id)}/files`, {
      method: 'PUT',
      body: JSON.stringify(patch),
    });
  }

  /** listModels 取供应商与模型目录（含每个模型自己的思考档位声明）。 */
  async listModels(): Promise<ModelsResponse> {
    return this.request<ModelsResponse>('/api/models');
  }

  /** listSkills 取桌面端当前已加载的技能清单。 */
  async listSkills(): Promise<SkillItem[]> {
    const res = await this.request<SkillsResponse>('/api/skills');
    return res.skills ?? [];
  }

  /** getSkill 取单个技能详情（含 SKILL.md 正文）。 */
  async getSkill(name: string): Promise<SkillDetail> {
    return this.request<SkillDetail>(`/api/skills/${encodeURIComponent(name)}`);
  }

  /**
   * listWorkspaceFiles 取 @ 提及用的扁平工作区索引。
   *
   * sessionId 让服务端按会话绑定的 workspace 解析；draft 新任务可传 projectId
   * 或留空走服务默认工作区。query 由服务端过滤并排序。
   */
  async listWorkspaceFiles(
    opts: { sessionId?: string; projectId?: string; query?: string; limit?: number } = {},
  ): Promise<WorkspaceFileEntry[]> {
    const sp = new URLSearchParams();
    if (opts.sessionId) sp.set('sessionId', opts.sessionId);
    if (opts.projectId) sp.set('projectId', opts.projectId);
    if (opts.query?.trim()) sp.set('query', opts.query.trim());
    if (opts.limit) sp.set('limit', String(opts.limit));
    const qs = sp.toString();
    const raw = await this.request<unknown>(`/api/workspace/files${qs ? `?${qs}` : ''}`);
    return normalizeWorkspaceFiles(raw);
  }

  /**
   * listDirectories 浏览**电脑本机**目录（新建项目选文件夹用）。
   *
   * 与 listWorkspaceFiles 的分工：那个锁死在工作区内、返回文件+目录；这里
   * 能走到工作区之外、只返回子目录。path 留空时桌面从家目录起步，支持 `~`。
   * hidden=true 时带出以 . 开头的目录（如 ~/.config）。
   */
  async listDirectories(
    opts: { path?: string; hidden?: boolean } = {},
  ): Promise<FsDirsResponse> {
    const sp = new URLSearchParams();
    if (opts.path?.trim()) sp.set('path', opts.path.trim());
    if (opts.hidden) sp.set('hidden', '1');
    const qs = sp.toString();
    const raw = await this.request<unknown>(`/api/fs/dirs${qs ? `?${qs}` : ''}`);
    return normalizeFsDirs(raw);
  }

  /** listCommands 取已启用插件提供的斜杠命令（app 命令由客户端本地维护）。 */
  async listCommands(): Promise<PluginCommandItem[]> {
    const raw = await this.request<unknown>('/api/commands');
    return normalizeCommands(raw);
  }

  /**
   * setSkillEnabled 启停一个用户技能。
   *
   * 插件技能由 API 直接拒绝（随插件启停），调用方应先按 pluginName 禁用开关。
   */
  async setSkillEnabled(name: string, enabled: boolean): Promise<void> {
    await this.request<unknown>(`/api/skills/${encodeURIComponent(name)}`, {
      method: 'PATCH',
      body: JSON.stringify({ enabled }),
    });
  }

  /** getUsage 取使用量聚合快照；range 缺省为最近 7 天。 */
  async getUsage(range: UsageRange = '7d'): Promise<UsageSnapshot> {
    const raw = await this.request<unknown>(`/api/usage?range=${range}`);
    return normalizeUsageSnapshot(raw);
  }

  /** listAutomations 取全部定时任务（手机看全局，不按工作区过滤）。 */
  async listAutomations(): Promise<Automation[]> {
    const res = await this.request<AutomationsResponse>('/api/automations');
    return res.automations ?? [];
  }

  /** toggleAutomation 暂停/恢复；已完成/失败的终态任务由服务端拒绝。 */
  async toggleAutomation(id: string): Promise<string> {
    const res = await this.request<{ status?: string }>(
      `/api/automations/${encodeURIComponent(id)}/toggle`,
      { method: 'POST' },
    );
    return res.status ?? '';
  }

  /** runAutomation 立即执行一次（独立 manual run，不消耗定时配额）。 */
  async runAutomation(id: string): Promise<void> {
    await this.request<unknown>(`/api/automations/${encodeURIComponent(id)}/run`, {
      method: 'POST',
    });
  }

  /** listAutomationRuns 取运行历史（服务端最多 50 条）。 */
  async listAutomationRuns(id: string): Promise<AutomationRun[]> {
    const res = await this.request<AutomationRunsResponse>(
      `/api/automations/${encodeURIComponent(id)}/runs`,
    );
    return res.runs ?? [];
  }

  /** getMemorySettings 读记忆总开关与自动语义召回。 */
  async getMemorySettings(): Promise<MemorySettings> {
    const raw = await this.request<unknown>('/api/settings/memory');
    return normalizeMemorySettings(raw);
  }

  /** updateMemorySettings 只改 memory 段；服务端保存后立即热应用。 */
  async updateMemorySettings(patch: Partial<MemorySettings>): Promise<MemorySettings> {
    const raw = await this.request<unknown>('/api/settings/memory', {
      method: 'PATCH',
      body: JSON.stringify(patch),
    });
    return normalizeMemorySettings(raw);
  }

  /** listMemories 列出当前工作区的记忆文件（可按关键词过滤）。 */
  async listMemories(query = ''): Promise<MemoryItem[]> {
    const q = query.trim();
    const raw = await this.request<unknown>(
      `/api/memory${q ? `?query=${encodeURIComponent(q)}` : ''}`,
    );
    return normalizeMemoryItems(raw);
  }

  /** getMemory 取单条记忆正文。 */
  async getMemory(filename: string): Promise<MemoryEntry> {
    const raw = await this.request<unknown>(`/api/memory/${encodeURIComponent(filename)}`);
    return normalizeMemoryEntry(raw);
  }

  /** deleteMemory 忘记一条记忆（桌面端会删除对应 Markdown 文件）。 */
  async deleteMemory(filename: string): Promise<void> {
    await this.request<unknown>(`/api/memory/${encodeURIComponent(filename)}`, {
      method: 'DELETE',
    });
  }

  // ── 知识库 ──────────────────────────────────────────────────────────────

  /** listKnowledgeBases 列出全部知识库（含条目统计）。 */
  async listKnowledgeBases(): Promise<KnowledgeBaseEntry[]> {
    const raw = await this.request<unknown>('/api/knowledge/bases');
    return normalizeKnowledgeBases(raw);
  }

  /** createKnowledgeBase 新建一个知识库；分块与检索参数取桌面设置里的默认值。 */
  async createKnowledgeBase(name: string, description = ''): Promise<KnowledgeBaseDetail | null> {
    const raw = await this.request<unknown>('/api/knowledge/bases', {
      method: 'POST',
      body: JSON.stringify({ name, description }),
    });
    return normalizeKnowledgeBaseDetail({ base: raw });
  }

  /** getKnowledgeBase 取单个库的详情（含嵌入索引状态）。 */
  async getKnowledgeBase(id: string): Promise<KnowledgeBaseDetail | null> {
    const raw = await this.request<unknown>(
      `/api/knowledge/bases/${encodeURIComponent(id)}`,
    );
    return normalizeKnowledgeBaseDetail(raw);
  }

  /** updateKnowledgeBase 只提交传进来的字段（后端用指针区分「未传」与「传空」）。 */
  async updateKnowledgeBase(
    id: string,
    patch: {
      name?: string;
      description?: string;
      top_k?: number;
      chunk_size?: number;
      chunk_overlap?: number;
      threshold?: number;
    },
  ): Promise<KnowledgeBaseDetail | null> {
    const raw = await this.request<unknown>(
      `/api/knowledge/bases/${encodeURIComponent(id)}`,
      { method: 'PATCH', body: JSON.stringify(patch) },
    );
    return normalizeKnowledgeBaseDetail({ base: raw });
  }

  /** deleteKnowledgeBase 删除库及其全部条目与索引。 */
  async deleteKnowledgeBase(id: string): Promise<void> {
    await this.request<unknown>(`/api/knowledge/bases/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  }

  /** listKnowledgeItems 列出库内条目（不含全文，正文用 getKnowledgeItem 取）。 */
  async listKnowledgeItems(id: string): Promise<KnowledgeItem[]> {
    const raw = await this.request<unknown>(
      `/api/knowledge/bases/${encodeURIComponent(id)}/items`,
    );
    return normalizeKnowledgeItems(raw);
  }

  /** importKnowledgeText 手写笔记：标题 + 正文。 */
  async importKnowledgeText(
    baseId: string,
    title: string,
    content: string,
  ): Promise<KnowledgeItem | null> {
    const raw = await this.request<unknown>(
      `/api/knowledge/bases/${encodeURIComponent(baseId)}/items`,
      { method: 'POST', body: JSON.stringify({ title, content }) },
    );
    const items = normalizeKnowledgeItems([raw]);
    return items[0] ?? null;
  }

  /**
   * importKnowledgeFile 上传本地文件到指定知识库。
   *
   * 走 multipart 与附件上传同一条路（RN 原生 XHR 才支持 content:// 文件 URI），
   * 服务端落临时文件后按路径导入，原文进库、临时文件即删。
   */
  importKnowledgeFile(baseId: string, file: UploadFile): Promise<KnowledgeImportResult> {
    const form = new FormData();
    form.append('file', { uri: file.uri, name: file.name, type: file.mimeType } as unknown as Blob);

    return new Promise<KnowledgeImportResult>((resolve, reject) => {
      const xhr = new XMLHttpRequest();
      xhr.open(
        'POST',
        this.url(`/api/knowledge/bases/${encodeURIComponent(baseId)}/items`),
      );
      xhr.setRequestHeader('Accept', 'application/json');
      xhr.setRequestHeader('User-Agent', mobileUserAgent);
      xhr.setRequestHeader(PHONE_CLIENT_HEADER, PHONE_CLIENT_VALUE);
      for (const [k, v] of Object.entries(deviceIdentityHeaders())) {
        xhr.setRequestHeader(k, v);
      }
      xhr.onload = () => {
        const text = xhr.responseText ?? '';
        if (xhr.status >= 200 && xhr.status < 300) {
          this.hooks.onReachable?.();
          try {
            resolve(normalizeKnowledgeImport(JSON.parse(text)));
          } catch {
            reject(new APIError(xhr.status, '知识库导入响应无法解析'));
          }
          return;
        }
        reject(this.errorFor(xhr.status, text));
      };
      xhr.onerror = () => {
        this.hooks.onUnreachable?.();
        reject(new APIError(0, '连不上电脑：知识库导入失败', undefined, true));
      };
      xhr.ontimeout = () => {
        this.hooks.onUnreachable?.();
        reject(new APIError(0, '连不上电脑：知识库导入超时', undefined, true));
      };
      xhr.send(form);
    });
  }

  /** getKnowledgeItem 取条目全文（含正文）。 */
  async getKnowledgeItem(id: string): Promise<KnowledgeItem | null> {
    const raw = await this.request<unknown>(`/api/knowledge/items/${encodeURIComponent(id)}`);
    const items = normalizeKnowledgeItems([raw]);
    return items[0] ?? null;
  }

  /** getKnowledgeChunk 取单个分块（引用来源点击后看片段原文）。 */
  async getKnowledgeChunk(id: string): Promise<KnowledgeChunk | null> {
    const raw = await this.request<unknown>(`/api/knowledge/chunks/${encodeURIComponent(id)}`);
    return (raw as KnowledgeChunk) ?? null;
  }

  /** deleteKnowledgeItem 删除一条资料（同时清掉它的分块与向量）。 */
  async deleteKnowledgeItem(id: string): Promise<void> {
    await this.request<unknown>(`/api/knowledge/items/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  }

  /** searchKnowledgeBase 召回测试；lexical=true 时强制纯 BM25 做对照。 */
  async searchKnowledgeBase(
    baseId: string,
    query: string,
    opts: { topK?: number; lexical?: boolean } = {},
  ): Promise<KnowledgeHit[]> {
    const raw = await this.request<unknown>(
      `/api/knowledge/bases/${encodeURIComponent(baseId)}/search`,
      {
        method: 'POST',
        body: JSON.stringify({
          query,
          top_k: opts.topK ?? 0,
          lexical: opts.lexical === true,
        }),
      },
    );
    return normalizeKnowledgeHits(raw);
  }

  /** reindexKnowledgeBase 重建向量索引；未配置嵌入模型时服务端返回 skipped。 */
  async reindexKnowledgeBase(
    baseId: string,
  ): Promise<{ ok: boolean; skipped?: boolean; message?: string }> {
    const raw = await this.request<unknown>(
      `/api/knowledge/bases/${encodeURIComponent(baseId)}/reindex`,
      { method: 'POST' },
    );
    const rec = (raw ?? {}) as Record<string, unknown>;
    return {
      ok: rec.ok === true,
      skipped: rec.skipped === true,
      message: typeof rec.message === 'string' ? rec.message : undefined,
    };
  }

  /** listPlugins 取用户级已安装插件（内置插件也会列出）。 */
  async listPlugins(): Promise<PluginItem[]> {
    const raw = await this.request<unknown>('/api/plugins/installed?scope=user');
    return normalizePlugins(raw);
  }

  /** togglePlugin 全局启停一个插件；服务端会同步重新投影技能/MCP。 */
  async togglePlugin(id: string, enabled: boolean): Promise<void> {
    await this.request<unknown>(`/api/plugins/${encodeURIComponent(id)}/toggle`, {
      method: 'POST',
      body: JSON.stringify({ enabled, scope: 'user' }),
    });
  }

  /** getUserInstructions 读个性化指令（AGENTS.md）。 */
  async getUserInstructions(): Promise<UserInstructions> {
    return this.request<UserInstructions>('/api/settings/user-instructions');
  }

  /** saveUserInstructions 写个性化指令；返回服务端规范化后的正文与路径。 */
  async saveUserInstructions(
    content: string,
  ): Promise<{ ok: boolean; content: string; filePath: string }> {
    return this.request<{ ok: boolean; content: string; filePath: string }>(
      '/api/settings/user-instructions',
      { method: 'PUT', body: JSON.stringify({ content }) },
    );
  }

  /** getMcpServers 取 MCP 服务器列表（含运行态）。 */
  async getMcpServers(): Promise<MCPServerView[]> {
    const res = await this.request<{ servers?: MCPServerView[] }>('/api/mcp/servers');
    return res.servers ?? [];
  }

  /** saveMcpServer 新增或更新一条 MCP 服务器配置。 */
  async saveMcpServer(
    name: string,
    server: Record<string, unknown>,
  ): Promise<{ ok: boolean; name: string }> {
    return this.request<{ ok: boolean; name: string }>('/api/mcp/servers', {
      method: 'PUT',
      body: JSON.stringify({ name, server }),
    });
  }

  /** deleteMcpServer 删除一条 MCP 服务器配置。 */
  async deleteMcpServer(name: string): Promise<{ ok: boolean }> {
    return this.request<{ ok: boolean }>(
      `/api/mcp/servers?name=${encodeURIComponent(name)}`,
      { method: 'DELETE' },
    );
  }

  /** reconnectMcpServer 让服务端重新握手一条 MCP 服务器。 */
  async reconnectMcpServer(name: string): Promise<{ ok: boolean }> {
    return this.request<{ ok: boolean }>('/api/mcp/servers/reconnect', {
      method: 'POST',
      body: JSON.stringify({ name }),
    });
  }

  /** testMcpServer 在保存前试连一条 MCP 配置。 */
  async testMcpServer(
    server: Record<string, unknown>,
  ): Promise<{ ok: boolean; tools?: string[]; error?: string }> {
    return this.request<{ ok: boolean; tools?: string[]; error?: string }>(
      '/api/mcp/servers/test',
      { method: 'POST', body: JSON.stringify({ server }) },
    );
  }

  /** getPluginMarketplaces 取市场源与市场插件清单。 */
  async getPluginMarketplaces(): Promise<PluginMarketplacesResponse> {
    return this.request<PluginMarketplacesResponse>('/api/plugins/marketplaces');
  }

  /** refreshPluginMarketplaces 强制刷新市场源。 */
  async refreshPluginMarketplaces(): Promise<{ ok: boolean; refreshed: number }> {
    return this.request<{ ok: boolean; refreshed: number }>(
      '/api/plugins/marketplaces/refresh',
      { method: 'POST', body: '{}' },
    );
  }

  /** installPlugin 从市场安装一个插件。 */
  async installPlugin(params: {
    id?: string;
    name: string;
    marketplace?: string;
  }): Promise<{ ok: boolean; message: string; plugin?: PluginMarketplaceItem }> {
    return this.request<{ ok: boolean; message: string; plugin?: PluginMarketplaceItem }>(
      '/api/plugins/install',
      { method: 'POST', body: JSON.stringify(params) },
    );
  }

  /** deletePlugin 卸载一个用户安装的插件。 */
  async deletePlugin(id: string): Promise<{ ok: boolean; id: string }> {
    return this.request<{ ok: boolean; id: string }>(
      `/api/plugins/${encodeURIComponent(id)}`,
      { method: 'DELETE' },
    );
  }

  /** listArchivedSessions 取归档会话列表。 */
  async listArchivedSessions(): Promise<SessionMeta[]> {
    const res = await this.request<SessionsResponse>('/api/sessions?archived=true');
    return res.sessions ?? [];
  }

  /** setGlobalModel 改桌面全局默认模型（影响新建会话）。 */
  async setGlobalModel(next: {
    providerId?: string;
    modelId?: string;
    reasoningLevel?: string;
  }): Promise<ModelSelection> {
    const res = await this.request<{ selection?: ModelSelection }>('/api/models', {
      method: 'POST',
      body: JSON.stringify(next),
    });
    return res.selection ?? {};
  }

  /**
   * setSessionModel 切换当前会话的模型/思考档位。
   *
   * 服务端返回切换后的完整快照，直接替换页面里的 snap 即可；
   * 只传需要改的字段，避免把未提供的项写成空串。
   */
  async setSessionModel(
    sessionId: string,
    next: { providerId?: string; modelId?: string; reasoningLevel?: string },
  ): Promise<Snapshot> {
    return this.request<Snapshot>(`/api/sessions/${encodeURIComponent(sessionId)}/model`, {
      method: 'POST',
      body: JSON.stringify(next),
    });
  }

  /** systemInfo 取本机信息：手机端用 hostname 区分「连的是哪台电脑」。 */
  async systemInfo(): Promise<SystemInfo> {
    return this.request<SystemInfo>('/api/system');
  }

  /**
   * getComposerDefaults 读桌面的输入区默认值（/api/config）。
   *
   * mode：会话没有显式 permissionMode 时的全局档位。
   * planEnabled：计划模式开关；config 缺省时与 internal/config.DefaultPlanEnabled
   * 一致（默认开启），只有显式 false 才关闭。
   * sendMode：任务运行中发送的语义（queue 排队 / steer 插话）。手机主按钮
   * 必须与它一致，否则 PC 上选「排队」、手机点了却插进当前轮次，行为对不上。
   */
  async getComposerDefaults(): Promise<{
    mode: string;
    planEnabled: boolean;
    sendMode: 'queue' | 'steer';
  }> {
    const res = await this.request<{
      config?: {
        permission?: { mode?: string; planEnabled?: boolean };
        behavior?: { sendMode?: string };
      };
    }>('/api/config');
    return {
      mode: res.config?.permission?.mode || '',
      planEnabled: res.config?.permission?.planEnabled !== false,
      sendMode: res.config?.behavior?.sendMode === 'steer' ? 'steer' : 'queue',
    };
  }

  /**
   * getGitGraph 取一页提交图谱。
   *
   * 泳道布局不在这里算：服务端只回提交序列，客户端按自己的行高调
   * ../chat/graph 的布局算法（与桌面端 pkg/gitgraph 等价）。
   */
  async getGitGraph(
    opts: { workspacePath?: string; skip?: number; max?: number } = {},
  ): Promise<GitGraphResponse> {
    const sp = new URLSearchParams();
    if (opts.workspacePath) sp.set('workspace', opts.workspacePath);
    if (opts.skip !== undefined) sp.set('skip', String(opts.skip));
    if (opts.max !== undefined) sp.set('max', String(opts.max));
    const qs = sp.toString();
    return this.request<GitGraphResponse>(`/api/git/graph${qs ? `?${qs}` : ''}`);
  }

  /** archiveSession 归档（从列表移除，不删数据）。 */
  async archiveSession(id: string): Promise<void> {
    await this.request<unknown>(`/api/sessions/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify({ archived: true }),
    });
  }

  /** getSession 取会话快照：完整历史 + 待处理交互 + 续订点。 */
  async getSession(id: string): Promise<Snapshot> {
    return this.request<Snapshot>(`/api/sessions/${encodeURIComponent(id)}`);
  }

  /**
   * listSubagents 取某个会话派生的全部子智能体。
   *
   * 每项带 childSessionId：手机端用它打开只读详情页
   * （/chat/{id}?readOnly=1），不需要子智能体专用事件协议。
   */
  async listSubagents(sessionId: string): Promise<SubagentListItem[]> {
    const res = await this.request<{ items?: SubagentListItem[] | null }>(
      `/api/sessions/${encodeURIComponent(sessionId)}/subagents`,
    );
    return res?.items ?? [];
  }

  /**
   * submit 提交一轮；idempotencyKey 让网络抖动时的重试只产生一轮。
   *
   * attachments 必须是 /api/attachments 返回的整份对象：服务端用 path 读取
   * 图片并内嵌 DataURL，用 name/mimeType 构造多模态内容块。
   */
  async submit(
    sessionId: string,
    text: string,
    idempotencyKey = newIdempotencyKey(),
    attachments?: AttachmentMeta[],
  ): Promise<SubmitResult> {
    return this.request<SubmitResult>(`/api/sessions/${encodeURIComponent(sessionId)}/submit`, {
      method: 'POST',
      body: JSON.stringify({
        text,
        idempotencyKey,
        ...(attachments?.length ? { attachments } : {}),
      }),
    });
  }

  /**
   * uploadAttachments 上传本地文件（multipart 字段名 file）。
   *
   * 用 XMLHttpRequest 而不是 fetch：Expo SDK 58 的全局 fetch 是 expo/fetch，
   * 它只接受 Blob/File 形式的 FormData 段，RN 的 {uri, name, type} 会直接报
   * 「Unsupported FormDataPart implementation」；RN 原生 XHR 则完整支持
   * 文件 URI（content:// / file://），也不需要手写 boundary。
   */
  uploadAttachments(files: UploadFile[]): Promise<AttachmentMeta[]> {
    if (!files.length) return Promise.resolve([]);
    const form = new FormData();
    for (const f of files) {
      form.append('file', { uri: f.uri, name: f.name, type: f.mimeType } as unknown as Blob);
    }

    return new Promise<AttachmentMeta[]>((resolve, reject) => {
      const xhr = new XMLHttpRequest();
      xhr.open('POST', this.url('/api/attachments'));
      xhr.setRequestHeader('Accept', 'application/json');
      xhr.setRequestHeader('User-Agent', mobileUserAgent);
      xhr.setRequestHeader(PHONE_CLIENT_HEADER, PHONE_CLIENT_VALUE);
      for (const [k, v] of Object.entries(deviceIdentityHeaders())) {
        xhr.setRequestHeader(k, v);
      }
      xhr.onload = () => {
        const text = xhr.responseText ?? '';
        if (xhr.status >= 200 && xhr.status < 300) {
          this.hooks.onReachable?.();
          try {
            const data = JSON.parse(text) as AttachmentsResponse;
            resolve(data.attachments ?? []);
          } catch {
            reject(new APIError(xhr.status, '附件上传响应无法解析'));
          }
          return;
        }
        reject(this.errorFor(xhr.status, text));
      };
      xhr.onerror = () => {
        this.hooks.onUnreachable?.();
        reject(new APIError(0, '连不上电脑：附件上传失败', undefined, true));
      };
      xhr.ontimeout = () => {
        this.hooks.onUnreachable?.();
        reject(new APIError(0, '连不上电脑：附件上传超时', undefined, true));
      };
      xhr.send(form);
    });
  }

  /** interrupt 打断当前轮次；pauseQueue=true 时同时暂停队列（新客户端）。 */
  async interrupt(sessionId: string, pauseQueue = false): Promise<void> {
    await this.request<unknown>(`/api/sessions/${encodeURIComponent(sessionId)}/interrupt`, {
      method: 'POST',
      body: JSON.stringify({ pauseQueue }),
    });
  }

  /** steerSession 向正在运行的轮次注入一条实时引导（下一步推理生效）。 */
  async steerSession(sessionId: string, prompt: string): Promise<void> {
    await this.request<unknown>(`/api/sessions/${encodeURIComponent(sessionId)}/steer`, {
      method: 'POST',
      body: JSON.stringify({ prompt }),
    });
  }

  /** getQueue 取当前会话的排队项与暂停态。 */
  async getQueue(sessionId: string): Promise<QueueResponse> {
    return this.request<QueueResponse>(`/api/sessions/${encodeURIComponent(sessionId)}/queue`);
  }

  /** listBackgroundTasks 取会话内后台 bash 任务（运行中 + 最近结束的）。 */
  async listBackgroundTasks(sessionId: string): Promise<BackgroundTask[]> {
    const res = await this.request<BackgroundTasksResponse>(
      `/api/sessions/${encodeURIComponent(sessionId)}/background-tasks`,
    );
    return res.items ?? [];
  }

  /** getBackgroundTaskOutput 读任务输出尾部（服务端最多回 32 KiB）。 */
  async getBackgroundTaskOutput(
    sessionId: string,
    taskId: string,
  ): Promise<BackgroundTaskOutputResponse> {
    return this.request<BackgroundTaskOutputResponse>(
      `/api/sessions/${encodeURIComponent(sessionId)}/background-tasks/${encodeURIComponent(
        taskId,
      )}/output`,
    );
  }

  /**
   * stopBackgroundTask 终止运行中的后台任务。
   * 任务在点击前已结束时返回 stopped=false（幂等），不抛错。
   */
  async stopBackgroundTask(
    sessionId: string,
    taskId: string,
  ): Promise<StopBackgroundTaskResponse> {
    return this.request<StopBackgroundTaskResponse>(
      `/api/sessions/${encodeURIComponent(sessionId)}/background-tasks/${encodeURIComponent(
        taskId,
      )}/stop`,
      { method: 'POST', body: '{}' },
    );
  }

  /** removeQueued 删除一条排队消息（按 getQueue 返回的 ref）。 */
  async removeQueued(sessionId: string, ref: string): Promise<QueueResponse> {
    return this.request<QueueResponse>(
      `/api/sessions/${encodeURIComponent(sessionId)}/queue/remove`,
      { method: 'POST', body: JSON.stringify({ ref }) },
    );
  }

  /** sendQueuedNow 把一条排队消息提到队首并立即打断当前轮。 */
  async sendQueuedNow(sessionId: string, ref: string): Promise<QueueResponse> {
    return this.request<QueueResponse>(
      `/api/sessions/${encodeURIComponent(sessionId)}/queue/send`,
      { method: 'POST', body: JSON.stringify({ ref }) },
    );
  }

  /** resumeQueue 恢复被 Stop 暂停的队列并立即续发队首。 */
  async resumeQueue(sessionId: string): Promise<QueueResponse> {
    return this.request<QueueResponse>(
      `/api/sessions/${encodeURIComponent(sessionId)}/queue/resume`,
      { method: 'POST', body: '{}' },
    );
  }

  /** getGitDiff 读取某文件在工作区的 diff；path 为空表示全量。 */
  async getGitDiff(sessionId: string, path = ''): Promise<GitDiffResponse> {
    const qs = new URLSearchParams({ sessionId });
    if (path) qs.set('path', path);
    return this.request<GitDiffResponse>(`/api/git/diff?${qs.toString()}`);
  }

  /** getWorkspaceFile 读取工作区文件正文（最多 2MB）。 */
  async getWorkspaceFile(sessionId: string, path: string): Promise<WorkspaceFileResponse> {
    const qs = new URLSearchParams({ sessionId, path });
    return this.request<WorkspaceFileResponse>(`/api/workspace/file?${qs.toString()}`);
  }

  /** artifactUrl 拼工具产物的可访问 URL（capability 已在 target 前缀里）。 */
  artifactUrl(sessionId: string, callId: string, artifactId: string): string {
    return this.url(
      `/api/artifacts/${encodeURIComponent(sessionId)}/${encodeURIComponent(callId)}/${encodeURIComponent(artifactId)}`,
    );
  }

  /** retrySession 重新生成最后一轮（保留原用户提问）。 */
  async retrySession(sessionId: string): Promise<void> {
    await this.request<unknown>(`/api/sessions/${encodeURIComponent(sessionId)}/retry`, {
      method: 'POST',
      body: '{}',
    });
  }

  /**
   * forkSession 从指定会话分叉出新会话：复制 fork 点（含）之前的全部历史。
   *
   * throughMessage 是 session.messages 的下标；传最后一轮末尾等价于复制
   * 整个会话。返回的是新会话实体（带 id/title），不是快照。
   *
   * options.worktree 为真时把子会话放到一个新的受管 worktree 中
   * （对齐桌面「在新 worktree 中分叉」）；旧桌面会静默忽略该参数，
   * 所以入口必须先确认 system.features 含 worktree。
   */
  async forkSession(
    sessionId: string,
    throughMessage: number,
    options?: { worktree?: boolean },
  ): Promise<Session> {
    return this.request<Session>(`/api/sessions/${encodeURIComponent(sessionId)}/fork`, {
      method: 'POST',
      body: JSON.stringify({ throughMessage, ...(options?.worktree ? { worktree: true } : {}) }),
    });
  }

  /** truncateSession 截断到 index（不含）：编辑重发与删除消息共用。 */
  async truncateSession(sessionId: string, index: number): Promise<Snapshot> {
    return this.request<Snapshot>(`/api/sessions/${encodeURIComponent(sessionId)}/truncate`, {
      method: 'POST',
      body: JSON.stringify({ index }),
    });
  }

  /** clearSession 原地清空上下文（/clear）：保留会话、标题与工作区。 */
  async clearSession(sessionId: string): Promise<Snapshot> {
    return this.request<Snapshot>(`/api/sessions/${encodeURIComponent(sessionId)}/clear`, {
      method: 'POST',
    });
  }

  /**
   * compactSession 手动压缩上下文（/compact）。
   *
   * 摘要是一次模型调用，可能几十秒；网关还有 15s 响应头超时，
   * 所以 POST 只启动任务，之后每秒轮询 GET 直到出结果或超时。
   */
  async compactSession(
    sessionId: string,
    instructions?: string,
  ): Promise<CompactContextResult> {
    const path = `/api/sessions/${encodeURIComponent(sessionId)}/compact`;
    // instructions 是 /compact 后面的自定义摘要要求（原版 customInstructions），
    // 空串等价于没有。
    await this.request<{ running: boolean }>(path, {
      method: 'POST',
      body: JSON.stringify({ instructions: instructions || '' }),
    });

    const deadline = Date.now() + 180_000;
    while (Date.now() < deadline) {
      await new Promise((resolve) => setTimeout(resolve, 1000));
      const status = await this.request<CompactStatus>(path);
      if (status.running) continue;
      if (status.error) throw new APIError(400, status.error);
      if (!status.snapshot) throw new APIError(500, '压缩结果缺失');
      return {
        snapshot: status.snapshot,
        preTokens: status.preTokens ?? 0,
        postTokens: status.postTokens ?? 0,
      };
    }
    throw new APIError(504, '压缩超时，请稍后重试');
  }

  /** updateSession 改会话元信息：标题/置顶/归档/未读/项目归属/知识库启用。 */
  async updateSession(
    sessionId: string,
    updates: {
      title?: string;
      pinned?: boolean;
      archived?: boolean;
      unread?: boolean;
      projectId?: string;
      permissionMode?: string;
      planEnabled?: boolean;
      /** 空数组表示「本会话不启用任何知识库」；不传表示不改。 */
      knowledgeBaseIds?: string[];
    },
  ): Promise<Snapshot> {
    return this.request<Snapshot>(`/api/sessions/${encodeURIComponent(sessionId)}`, {
      method: 'PATCH',
      body: JSON.stringify(updates),
    });
  }

  /** deleteSession 永久删除会话。 */
  async deleteSession(sessionId: string): Promise<void> {
    await this.request<unknown>(`/api/sessions/${encodeURIComponent(sessionId)}`, {
      method: 'DELETE',
    });
  }

  /** updateProject 改项目元信息（重命名/置顶）。 */
  async updateProject(
    projectId: string,
    updates: { name?: string; pinned?: boolean },
  ): Promise<ProjectItem> {
    return this.request<ProjectItem>(`/api/projects/${encodeURIComponent(projectId)}`, {
      method: 'PATCH',
      body: JSON.stringify(updates),
    });
  }

  /** deleteProject 移除项目（会话数据保留，回到未归类）。 */
  async deleteProject(projectId: string): Promise<void> {
    await this.request<unknown>(`/api/projects/${encodeURIComponent(projectId)}`, {
      method: 'DELETE',
    });
  }

  /**
   * createSession 新建会话，返回完整会话实体（不是快照）。
   *
   * opts.worktree 为真时桌面先在项目仓库上创建受管 worktree，再把会话 cwd
   * 指过去；git 检出可能较慢，调用方应传更长的 timeoutMs（默认 20s 不够）。
   */
  async createSession(
    title?: string,
    workspacePath?: string,
    projectId?: string,
    opts: { worktree?: boolean; worktreeRef?: string; timeoutMs?: number } = {},
  ): Promise<Session> {
    return this.request<Session>(
      '/api/sessions',
      {
        method: 'POST',
        body: JSON.stringify({
          ...(title ? { title } : {}),
          ...(workspacePath ? { workspacePath } : {}),
          ...(projectId ? { projectId } : {}),
          ...(opts.worktree ? { worktree: true } : {}),
          ...(opts.worktreeRef ? { worktreeRef: opts.worktreeRef } : {}),
        }),
      },
      opts.timeoutMs,
    );
  }

  /**
   * gitRepoStatus 判断某个项目目录是否 Git 仓库。
   *
   * 草稿的 worktree 开关只在 Git 项目上出现；用短超时，失败就隐藏开关，
   * 不阻塞输入。旧桌面也支持这个接口（只是不支持 worktree 参数），
   * 是否显示还要结合 /api/system 的 features。
   */
  async gitRepoStatus(projectId: string): Promise<{ isRepo: boolean }> {
    const qs = new URLSearchParams({ projectId }).toString();
    return this.request<{ isRepo: boolean }>(`/api/git/status?${qs}`, undefined, 10_000);
  }

  /** respondPermission 答复审批。服务端字段是 kind + scope，不是布尔值。 */
  async respondPermission(requestId: string, allow: boolean, remember = false): Promise<void> {
    await this.request<unknown>('/api/interactions/permission', {
      method: 'POST',
      body: JSON.stringify({
        requestId,
        kind: allow ? 'allow' : 'deny',
        scope: remember ? 'session' : 'once',
      }),
    });
  }

  /** respondQuestion 答复澄清提问：answers 是「题号下标 → 答案」。 */
  async respondQuestion(sessionId: string, requestId: string, answers: Record<string, string>): Promise<void> {
    await this.request<unknown>('/api/interactions/questions', {
      method: 'POST',
      body: JSON.stringify({ sessionId, requestId, answers }),
    });
  }

  /** respondPlanApproval 答复方案审批。 */
  async respondPlanApproval(
    sessionId: string,
    requestId: string,
    approved: boolean,
    reason?: string,
    declined?: boolean,
  ): Promise<void> {
    await this.request<unknown>('/api/interactions/plan-approval', {
      method: 'POST',
      body: JSON.stringify({
        sessionId,
        requestId,
        approved,
        ...(declined ? { declined } : {}),
        ...(reason ? { reason } : {}),
      }),
    });
  }
}

/** pendingOf 取快照里的待处理交互（服务端可能发 null）。 */
export function pendingOf(snap: Snapshot): PendingInteraction[] {
  return snap.pendingInteractions ?? [];
}
