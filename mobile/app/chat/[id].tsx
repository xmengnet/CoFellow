import * as Clipboard from 'expo-clipboard';
import * as DocumentPicker from 'expo-document-picker';
import * as Haptics from 'expo-haptics';
import { router, useLocalSearchParams } from 'expo-router';
import { memo, useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import {
  ActivityIndicator,
  Alert,
  AppState,
  FlatList,
  Image,
  Keyboard,
  KeyboardAvoidingView,
  Platform,
  Pressable,
  ScrollView,
  StyleSheet,
  Text,
  TextInput,
  View,
} from 'react-native';
import { SafeAreaView } from 'react-native-safe-area-context';
import {
  ArrowLeft,
  ChevronDown,
  Clock,
  Copy,
  Cpu,
  FileDiff,
  ArrowDown,
  BookOpen,
  FileText,
  Folder,
  FolderGit2,
  GitFork,
  GitGraph,
  Hand,
  Image as ImageIcon,
  Lightbulb,
  ListTodo,
  Pencil,
  Plus,
  RotateCcw,
  Send,
  Shield,
  ShieldAlert,
  Square,
  Terminal,
  Trash2,
  Users,
  X,
  Zap,
} from 'lucide-react-native';
import Svg, { Circle } from 'react-native-svg';
import { collapseUserText, userTextSizeLabel } from '../../src/chat/user-bubble-collapse';

import { APIError, isOfflineError, isPendingApproval } from '../../src/api/client';
import { isRecord, payloadString, type TurnEvent } from '@shared/events';
import { subscribeSessionEvents, type SessionStream } from '../../src/api/sse';
import {
  messageText,
  type AttachmentMeta,
  type BackgroundTask,
  type ContentImage,
  type KnowledgeBaseEntry,
  type MessageAttachment,
  type ModelsResponse,
  type PendingInteraction,
  type PluginCommandItem,
  type QueueResponse,
  type SkillItem,
  type Snapshot,
  type WorkspaceFileEntry,
  SubagentListItem,
} from '../../src/api/types';
import {
  filesToCandidates,
  filterAppCommands,
  filterPluginCommands,
  filterSessions,
  filterSessionsInWorkspace,
  filterSkills,
  parseAppCommand,
} from '../../src/chat/composer-candidates';
import {
  applyCandidate,
  scanTokens,
  tokenAt,
  type ComposerToken,
} from '../../src/chat/composer-trigger';
import {
  buildHistory,
  formatWorkDuration,
  originHint,
  originLabel,
  rowParts,
  type HistoryRow,
  type ToolView,
} from '@shared/history';
import { buddyProjectIds, canonicalIds } from '../../src/chat/buddies';
import { groupWorkParts } from '@shared/work-groups';
import { ReasoningRow, ToolSummaryRow, WorkGroup } from '../../src/chat/work-items';
import { FileViewer, type FileViewerTab } from '../../src/chat/file-viewer';
import { BackgroundTaskSheet } from '../../src/chat/background-task-sheet';
import { runningBackgroundTaskCount } from '../../src/chat/background-tasks';
import { localPathFromHref } from '../../src/chat/file-links';
import { ImageViewer } from '../../src/chat/image-viewer';
import { newestFirst } from '../../src/chat/list-order';
import { Markdown, MarkdownFileLinkContext } from '../../src/chat/markdown';
import { KnowledgeSources } from '../../src/chat/knowledge-sources';
import { KnowledgeSheet } from '../../src/chat/knowledge-sheet';
import { ModelSheet } from '../../src/chat/model-sheet';
import { GitGraphSheet } from '../../src/chat/git-graph-sheet';
import { ProjectSheet } from '../../src/chat/project-sheet';
import { deriveTitle } from '../../src/chat/session-title';
import { resolveWorkingStart, type WorkingStart } from '../../src/chat/working-start';
import { formatMessageTime, formatRelativeTime } from '../../src/chat/time';
import {
  breakdownRows,
  contextBreakdown,
  formatTokenCount,
  sessionContextUsage,
} from '../../src/chat/context-usage';
import { currentTurnFileChanges, latestTodos } from '@shared/status';
import {
  mergeSubagentDirectory,
  subagentCapsule,
  subagentChipText,
} from '@shared/subagents';
import {
  isRiskyPermissionMode,
  PERMISSION_MODES,
  permissionModeOption,
} from '../../src/chat/permissions';
import {
  flattenModels,
  levelsOf,
  nextReasoningLevel,
  reasoningLabel,
  type ModelListItem,
} from '../../src/chat/models';
import {
  emptyStream,
  failureText,
  liveActivityLabel,
  markAnswered,
  mergeLiveIntoHistory,
  mergePending,
  reconcilePending,
  settledCovered,
  streamApplyEvent,
  streamIsRunning,
  streamRows,
  streamText,
  type StreamState,
} from '@shared/stream';
import { useAppStore } from '../../src/store/app';
import { usePreferencesStore } from '../../src/settings/preferences';
import { snapshotIsFresh } from '../../src/chat/snapshot-freshness';
import { loadSnapshotCache, saveSnapshotCache } from '../../src/storage/cache';
import { draftsFor } from '../../src/storage/drafts';
import { draftSlot } from '@shared/composer-drafts';
import { useTheme, type Theme } from '../../src/ui/theme';
import { useSplitLayout } from '../../src/ui/adaptive-shell';
import { centeredPadding, LIST_PANE_WIDTH } from '../../src/ui/breakpoints';
import { useViewport } from '../../src/ui/use-viewport';
import { ErrorNote, PrimaryButton, SecondaryButton, Spinner } from '../../src/ui/components';
import {
  ComposerPanel,
  type ComposerRow,
  type ComposerSection,
} from '../../src/ui/composer-panel';
import { PromptSheet, InfoSheet, MenuSheet, type MenuAction } from '../../src/ui/sheets';
import {
  clearSessionNotification,
  notificationActivity,
  notificationAnswered,
  notificationTurnFinished,
  notificationTurnStarted,
  setActiveSession,
} from '../../src/notify/notifications';

const MONO = Platform.select({ ios: 'Menlo', android: 'monospace', default: 'monospace' });

/**
 * worktree 创建走同步 HTTP（桌面要跑完 git worktree add 才返回）。
 * 大仓库/慢磁盘远超默认 20s；给 5 分钟，仍远小于桌面的 10 分钟上限。
 * 网关/Nginx 的 proxy_read_timeout 若小于这个值，会在中间层先断——
 * 这是部署约束，不是客户端能绕开的。
 */
const WORKTREE_CREATE_TIMEOUT_MS = 5 * 60_000;

interface PendingUser {
  key: string;
  text: string;
}

// 聊天页（M3）：快照打底 + SSE 流式。
//
// 数据流：
//   - 历史消息由快照经 buildHistory 折成行；
//   - 正在跑的一轮由 stream.ts 的纯归约折成一行，和历史共用同一套渲染；
//   - turn.finished 后再拉一次快照，把流式行换成已落盘的正式消息。
//
// 续订语义见 shared/events.ts：去重键是 (turnId, seq)，换轮归零。
// 回前台先校准快照（running/lastSeq），再按 lastSeq 续订，避免「永远转圈」。

export default function ChatScreen() {
  // 草稿页不需要额外的 initialUser 参数：转正后就地挂乐观气泡，不再走 replace。
  const {
    id: routeId,
    projectId: initialProjectId,
    readOnly: readOnlyParam,
  } = useLocalSearchParams<{
    id: string;
    projectId?: string;
    /** '1' 表示只读详情（子智能体执行记录）：隐藏输入区与所有交互入口。 */
    readOnly?: string;
  }>();
  /**
   * 草稿页首次发送后「原地转正」得到的真实会话 id。
   *
   * 为什么不 replace 到 /chat/<真实 id>：那会换掉整个页面实例——标题闪成「会话」、
   * 重新拉一次快照、刚发出去的气泡消失一瞬，观感上就是「用户点了发送却新开了一页」。
   * 现在草稿页自己记住 id，订阅/发送/标题全部就地接上，与 PC「同一条输入框直接开跑」一致。
   */
  const [promotedId, setPromotedId] = useState('');
  /** 转正时先本地派生的标题：快照回来前标题栏也不闪。 */
  const [promotedTitle, setPromotedTitle] = useState('');
  const id = routeId === 'new' ? promotedId : routeId;
  // 「新建任务」进入时不创建会话：没有 id 即草稿态，首次发送才真正建会话。
  const isDraft = !id;
  /**
   * readOnly 只在「服务端确认是子会话」或「URL 显式带 readOnly=1」时生效。
   *
   * 两者都要：URL 参数让入口能立即以只读形态渲染（不必等快照），
   * 快照字段则保证用户手改 URL 打开普通会话时不会被误锁成只读。
   * 取或而不是取且：入口传了参数就按只读渲染，服务端字段负责兜底。
   */
  const [snapReadOnly, setSnapReadOnly] = useState(false);
  const readOnly = readOnlyParam === '1' || snapReadOnly;
  const theme = useTheme();
  // 平板双栏：右栏由左栏承担「返回列表」，因此不再重复画返回键；
  // 正文也限到可读宽度，避免一行文字横贯整个平板。
  const split = useSplitLayout();
  const viewport = useViewport();
  /**
   * 正文限宽：平板横屏时一行文字若横贯全屏会非常难读。
   *
   * 用「左右内边距」而不是固定宽度容器：气泡 maxWidth 是百分比，
   * 固定宽度容器会让百分比按新容器重算，观感突变；加内边距等价于
   * 「内容变窄、百分比仍相对内容宽度」，与手机上的排版一致。
   */
  const paneWidth = viewport.width - (split ? LIST_PANE_WIDTH : 0);
  const gutter = centeredPadding(paneWidth, 16);
  // 输入区在手机上本来只留 10：限宽逻辑不能把手机上的留白也放大。
  const composerGutter = centeredPadding(paneWidth, 10);
  const client = useAppStore((s) => s.client);
  const projects = useAppStore((s) => s.projects);
  const buddies = useAppStore((s) => s.buddies);
  const listSessions = useAppStore((s) => s.sessions);
  // system.features 决定新入口是否显示（旧桌面缺字段 → 隐藏，不静默降级）。
  const system = useAppStore((s) => s.system);
  // 草稿按配对目标分区（换桌面后旧草稿不串）。target 变化时重建 store。
  const target = useAppStore((s) => s.target);
  const draftStore = useMemo(() => draftsFor(target), [target]);

  const [snap, setSnap] = useState<Snapshot | null>(null);
  const [stream, setStream] = useState<StreamState>(emptyStream);
  // 乐观用户气泡：本地先挂、快照追上后按文字对账移除。
  const [pendingUsers, setPendingUsers] = useState<PendingUser[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [draft, setDraft] = useState('');
  // 输入框触发：光标位置只在 ref 里跟踪；selectionOverride 仅在应用候选后
  // 受控移动一次光标，平时不控制 selection，避免和原生光标打架。
  const [selectionOverride, setSelectionOverride] = useState<{ start: number; end: number } | null>(
    null,
  );
  const [composerToken, setComposerToken] = useState<ComposerToken | null>(null);
  const [composerDismissed, setComposerDismissed] = useState('');
  const [composerSkills, setComposerSkills] = useState<SkillItem[]>([]);
  const [composerCommands, setComposerCommands] = useState<PluginCommandItem[]>([]);
  const [composerCatalogLoaded, setComposerCatalogLoaded] = useState(false);
  const [composerCatalogError, setComposerCatalogError] = useState<string | null>(null);
  const [composerFiles, setComposerFiles] = useState<WorkspaceFileEntry[]>([]);
  const [composerFilesLoading, setComposerFilesLoading] = useState(false);
  const [composerFilesError, setComposerFilesError] = useState<string | null>(null);
  const [sending, setSending] = useState(false);
  // /clear 与 /compact 是会话级动作：请求期间禁用发送并显示一行状态。
  const [contextBusy, setContextBusy] = useState<'clear' | 'compact' | null>(null);
  // 运行中队列、插话、图片/文件查看器。
  const [queue, setQueue] = useState<QueueResponse | null>(null);
  const [queueOpen, setQueueOpen] = useState(false);
  const [queueBusy, setQueueBusy] = useState<string | null>(null);
  const [steerUsers, setSteerUsers] = useState<{ key: string; text: string }[]>([]);
  const [steering, setSteering] = useState(false);
  /**
   * 运行中发送方式：与桌面「设置 → 常规 → 运行中发送方式」一致。
   *
   * 主按钮在运行中且输入非空时，点下去是「排队」还是「插话」由它决定；
   * 手机不能自造语义，否则 PC 上选排队、手机上一点就插进当前轮次。
   */
  const [sendMode, setSendMode] = useState<'queue' | 'steer'>('queue');
  const [previewImage, setPreviewImage] = useState<{ uri: string; title: string } | null>(null);
  const [fileViewer, setFileViewer] = useState<{ path: string; tab: FileViewerTab } | null>(null);
  // 附件：先传 /api/attachments，拿到桌面返回的元数据，发送时整份带回 submit。
  const [attachments, setAttachments] = useState<AttachmentMeta[]>([]);
  const [uploading, setUploading] = useState(false);
  // 审批权限与上下文：权限草稿先存本地，建会话后再 PATCH；上下文只读展示。
  const [modeSheetOpen, setModeSheetOpen] = useState(false);
  // 知识库启用选择：与桌面输入框「＋ → 知识库」同一语义（写会话 KnowledgeBaseIDs）。
  const [knowledgeSheetOpen, setKnowledgeSheetOpen] = useState(false);
  const [knowledgeBases, setKnowledgeBases] = useState<KnowledgeBaseEntry[]>([]);
  const [knowledgeLoading, setKnowledgeLoading] = useState(false);
  const [knowledgeError, setKnowledgeError] = useState<string | null>(null);
  const [knowledgeBusy, setKnowledgeBusy] = useState(false);

  /** enabledKnowledgeIds 是本会话启用的库（快照是唯一事实来源）。 */
  const enabledKnowledgeIds = snap?.session?.knowledgeBaseIds ?? [];
  const [contextSheetOpen, setContextSheetOpen] = useState(false);
  const [statusSheet, setStatusSheet] = useState<'todos' | 'changes' | 'subagents' | null>(null);
  /**
   * 子智能体列表来自服务端接口，而不是从工具卡推导。
   *
   * 工具卡只能给出「叫什么、在跑没在跑」，拿不到 childSessionId，
   * 也就无法点开详情；服务端列表还覆盖了历史轮次（工具卡只在内存里
   * 保留最近 50 个子智能体）。
   *
   * 必须和其它 useState 一起放在「加载中提前 return」之前：首帧 loading
   * 走早退时这两个 Hook 不会执行，上面的拉取 effect 却在挂载后立刻调用
   * 尚未初始化的 setter（release 包表现为「undefined is not a function」闪退）；
   * 快照回来后的下一次渲染还会因 Hook 数量不一致再次抛错。
   */
  const [subagentItems, setSubagentItems] = useState<SubagentListItem[]>([]);
  const [subagentsLoading, setSubagentsLoading] = useState(false);
  // 后台 bash 任务（run_in_background / 前台超时转后台）：胶囊与输出面板共用。
  const [backgroundTasks, setBackgroundTasks] = useState<BackgroundTask[]>([]);
  const [backgroundTaskSheetOpen, setBackgroundTaskSheetOpen] = useState(false);
  // 打开面板那一刻决定直接看哪条任务；面板开着时轮询新增任务不能把用户踢回列表。
  const [backgroundTaskInitialId, setBackgroundTaskInitialId] = useState('');
  const [draftPermissionMode, setDraftPermissionMode] = useState<string | null>(null);
  const [defaultPermissionMode, setDefaultPermissionMode] = useState('');
  // 计划模式是独立布尔开关（不是权限档位）；缺省跟随桌面配置（默认开启）。
  const [draftPlanEnabled, setDraftPlanEnabled] = useState<boolean | null>(null);
  const [defaultPlanEnabled, setDefaultPlanEnabled] = useState(true);
  const [keyboardHeight, setKeyboardHeight] = useState(0);
  // 模型菜单：目录只读一次（打开时再刷），切换走会话级 API。
  const [models, setModels] = useState<ModelsResponse | null>(null);
  const [modelSheetOpen, setModelSheetOpen] = useState(false);
  const [modelLoading, setModelLoading] = useState(false);
  const [modelError, setModelError] = useState<string | null>(null);
  const [modelBusy, setModelBusy] = useState(false);
  // 草稿态：首次发送前只记在本地，不写桌面。
  const [draftProjectId, setDraftProjectId] = useState(
    typeof initialProjectId === 'string' ? initialProjectId : '',
  );
  const [projectSheetOpen, setProjectSheetOpen] = useState(false);
  // 草稿「在新 worktree 中运行」：只对 Git 项目开放，首条消息建会话时生效。
  // repoIsGit=null 表示还在探测/探测失败；只有 true 才显示开关。
  const [draftWorktree, setDraftWorktree] = useState(false);
  const [draftRepoIsGit, setDraftRepoIsGit] = useState<boolean | null>(null);
  /** 只覆盖「git 检出」这段同步等待，避免提交阶段也显示「正在创建 worktree」。 */
  const [creatingWorktree, setCreatingWorktree] = useState(false);
  // Git 图谱：数据来自 /api/git/graph，布局与桌面端等价。
  const [gitGraphOpen, setGitGraphOpen] = useState(false);
  const [draftSelection, setDraftSelection] = useState<{
    providerId: string;
    modelId: string;
    reasoningLevel: string;
  } | null>(null);
  /** 本轮实际使用的模型（turn.started 事件带来的），用于芯片对齐真实请求。 */
  const [liveModel, setLiveModel] = useState<{ providerId: string; modelId: string } | null>(null);
  const [editingRow, setEditingRow] = useState<HistoryRow | null>(null);
  const [elapsedMs, setElapsedMs] = useState(0);

  const snapRef = useRef<Snapshot | null>(null);
  const pendingUsersRef = useRef<PendingUser[]>(pendingUsers);
  const streamRef = useRef<SessionStream | null>(null);
  const openStreamRef = useRef<() => void>(() => {});
  const retryTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const retryDelay = useRef(1500);
  /** 本轮开始前的快照条数：只在「本轮新增消息」里找已结算行，避免同文混淆。 */
  const settleBase = useRef(0);
  const streamState = useRef<StreamState>(emptyStream());
  /**
   * 已收到 settled 的 RequestID（本次页面会话内）。
   *
   * 为什么界面之外还要单独记一份：applySnapshot 拿到的快照可能是「结算之前」
   * 取的（在途/缓存/另一个端点先答了），里面的 pendingInteractions 还带着
   * 这张卡。RequestID 每次请求新生成、不会复用，所以只要收过 settled，
   * 就说明这单已经结束——快照里的同 ID 项一律视为过期。
   */
  const settledRequests = useRef<Set<string>>(new Set());
  /** 已把哪个会话标成已读，避免 PATCH 循环。 */
  const readMarked = useRef<string | null>(null);
  /** 标题由服务端异步生成：收尾后再延迟拉一次快照，把新标题带回来。 */
  const titleTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const mounted = useRef(true);
  /**
   * 草稿异步恢复的序号。
   *
   * load() 是异步的：切会话时旧的读取可能晚于新的读取返回，若没有序号，
   * 上一个会话的草稿会把当前会话用户刚打的字覆盖掉。
   */
  const draftLoadSeq = useRef(0);
  /** 输入框文本/光标的最新值；onChangeText 与 onSelectionChange 各拿一半。 */
  const composerTextRef = useRef('');
  const composerCaretRef = useRef(0);
  /** 文本不变、光标仍在 token 内时复用 query，避免每次移动光标都重算。 */
  const composerSnapRef = useRef<{ text: string; token: ComposerToken } | null>(null);
  const listRef = useRef<FlatList<HistoryRow>>(null);
  /**
   * 是否显示「回到底部」浮钮。
   *
   * 列表是 inverted 的，offset 0 就是视觉底部（最新一条）。上翻历史后
   * offset 变大，此时新内容会不断长在看不见的底部——没有这个入口，
   * 用户只能靠反复下拉找回来。
   * 阈值取 320：小于一屏多的高度变化不值得弹按钮，避免轻微滚动就闪烁。
   */
  const [showJumpToLatest, setShowJumpToLatest] = useState(false);
  /**
   * turn.started 的服务端时间（事件 at）与它所属的轮次。
   *
   * 「工作中 N 秒」优先用它再回落快照 turnStartedAt：整轮重放保留原值，
   * 手机上打开 PC 早就在跑的任务时读数与桌面一致。
   * 连轮次身份一起记：事件流断了没收本轮 turn.started 时，不能把上一轮的
   * 时间当成这一轮的起点（那会让读数直接跳到上个任务的时长）。
   */
  const eventTurnStart = useRef<{ turnId: string | null; at?: string } | null>(null);
  /** 本端已定下的工时起点：同一轮内复用，快照刷新不让计时回跳。 */
  const workingStart = useRef<WorkingStart | null>(null);
  /** 本端最近一次确认轮次收尾的时刻：挡住上一轮残留的起点。 */
  const finishMark = useRef(0);
  /**
   * 草稿转正引起的那次 id 变化要跳过「换会话」清理。
   *
   * 清理逻辑是为切换会话准备的；本地转正不是换会话，清掉会把刚发出的
   * 乐观气泡一起抹掉，看起来就像消息丢了。
   */
  const selfPromotion = useRef(false);

  /** updateStream 同步维护 ref：SSE 事件连续到达，不能等 React 提交后再读状态。 */
  const updateStream = useCallback((update: (prev: StreamState) => StreamState) => {
    const next = update(streamState.current);
    streamState.current = next;
    setStream(next);
  }, []);

  const setPending = useCallback((next: PendingUser[]) => {
    pendingUsersRef.current = next;
    setPendingUsers(next);
  }, []);

  /**
   * dropPendingInteraction 从快照待办里摘掉一个 RequestID。
   *
   * 卡片渲染是 mergePending(快照, 流式事件) 合并出来的，手机打开会话时
   * 卡片通常来自先到的**快照**（pendingInteractions）而不是事件流。
   * 只删 stream.pending 会留下快照那份，表现为「PC 答完了，手机停在页面上
   * 卡片还在，只能重进/等下次快照」。所以结算时两边都要摘。
   */
  const dropPendingInteraction = useCallback((requestId: string) => {
    // 以 snapRef 为源而不是在 setSnap 的 updater 里改 ref：updater 必须是纯函数
    // （React 可能重复调用），副作用放到外面。
    const prev = snapRef.current;
    if (!prev) return;
    const list = prev.pendingInteractions ?? [];
    if (!list.some((p) => p.requestId === requestId)) return;
    const next = {
      ...prev,
      pendingInteractions: list.filter((p) => p.requestId !== requestId),
    };
    // 先写 ref 再写 state：openStream/load 读的是 ref，别让它把已撤的卡带回来。
    snapRef.current = next;
    setSnap(next);
  }, []);

  const applySnapshot = useCallback(
    (next: Snapshot, requestStartedAt = 0) => {
      const settled = settledRequests.current;
      // 已收过 settled 的请求永远不再是待办（RequestID 每次请求新生成，
      // 不会复用）：即使快照是在结算之前取的、里面还带着旧卡，也要滤掉。
      const pendingInteractions = (next.pendingInteractions ?? []).filter(
        (item) => !settled.has(item.requestId),
      );
      const merged: Snapshot = { ...next, pendingInteractions };
      snapRef.current = merged;
      setSnap(merged);
      // 服务端说这是子会话就锁成只读：即使入口没带参数（例如从通知打开），
      // 也不能让用户往一条执行记录里发消息。
      setSnapReadOnly(next.readOnly === true);
      // 乐观用户气泡：快照里已经出现对应条数就移除，避免和正式消息重复。
      // 按文字计数，连发两条相同内容也不会误删还没落盘的那条。
      const pending = pendingUsersRef.current;
      if (pending.length) {
        const msgs = merged.session?.messages ?? [];
        const need = new Map<string, number>();
        for (const p of pending) need.set(p.text, (need.get(p.text) ?? 0) + 1);
        const have = new Map<string, number>();
        for (const m of msgs) {
          if (m.role !== 'user') continue;
          const text = messageText(m);
          if (need.has(text)) have.set(text, (have.get(text) ?? 0) + 1);
        }
        const keep: PendingUser[] = [];
        const seen = new Map<string, number>();
        for (const p of pending) {
          const n = seen.get(p.text) ?? 0;
          seen.set(p.text, n + 1);
          if (n >= (have.get(p.text) ?? 0)) keep.push(p);
        }
        if (keep.length !== pending.length) setPending(keep);
      }
      // 已结算的流式行：只有快照里真的出现了这轮内容才移除，避免落盘延迟导致闪空。
      const msgs = merged.session?.messages ?? [];
      updateStream((prev) => {
        const settledRows =
          prev.settled.length && settledCovered(msgs, settleBase.current, prev.settled)
            ? { ...prev, settled: [] }
            : prev;
        // 待办对账：快照是权威事实，但只删「请求发出前就已收到、快照里却没有」
        // 的流式项——快照在途期间新到的事件不能被误删（否则卡片会闪一下消失）。
        return reconcilePending(settledRows, pendingInteractions, requestStartedAt);
      });
    },
    [setPending, updateStream],
  );

  /** refreshQueue 取当前会话排队项；失败静默（断线时保留上一次投影）。 */
  const refreshQueue = useCallback(async () => {
    if (!client || !id || isDraft) {
      setQueue(null);
      return;
    }
    try {
      setQueue(normalizeQueue(await client.getQueue(id)));
    } catch {
      // 离线/旧桌面没有队列接口：不打断聊天，排队区自然消失。
    }
  }, [client, id, isDraft]);

  /**
   * load 取会话快照；cacheFirst 时先用本地缓存渲染再联网。
   *
   * 长会话（500+ 条、1MB+）一次 GET 要经网关搬整份 JSON，首屏要么空白要么
   * 转菊花。缓存优先把「进入会话」变成两步：立刻有内容（哪怕是一分钟前的）、
   * 网络回来再原地替换。离线时这条路径同时承担了原有回落逻辑。
   */
  const load = useCallback(
    async (opts?: { cacheFirst?: boolean }): Promise<Snapshot | null> => {
      if (!client || !id) return null;
      const target = useAppStore.getState().target;
      // 记下请求发起时刻：应用快照时只对账「此刻之前就已收到」的流式待办，
      // 在途期间新到的事件不能被「快照里没有」误删。
      const requestStartedAt = Date.now();
      if (opts?.cacheFirst && !snapRef.current && target) {
        const cached = await loadSnapshotCache(target, id);
        if (cached && !snapRef.current) {
          applySnapshot(cached);
          setLoading(false);
        }
      }
      try {
        const next = await client.getSession(id);
        applySnapshot(next, requestStartedAt);
        setError(null);
        void refreshQueue();
        // 在线成功顺手落一份离线快照（图片 base64 在 cache 层剥离）。
        if (target) void saveSnapshotCache(target, id, next);
        return next;
      } catch (e) {
        if (isPendingApproval(e)) {
          setError('这台设备已被取消允许，请回列表页重新检查。');
        } else if (isOfflineError(e)) {
          // 断线：优先回落本地快照，离线也能翻看历史；没有缓存时交给全局气泡。
          const cached = snapRef.current ?? (target ? await loadSnapshotCache(target, id) : null);
          if (cached) {
            applySnapshot(cached);
            setError(null);
            return cached;
          }
        } else {
          setError(errText(e));
        }
        return null;
      } finally {
        setLoading(false);
      }
    },
    [applySnapshot, client, id, refreshQueue],
  );

  /** loadModels 拉模型目录；失败只记录在菜单里，不影响聊天主流程。 */
  const loadModels = useCallback(async () => {
    if (!client) return;
    setModelLoading(true);
    try {
      setModels(await client.listModels());
      setModelError(null);
    } catch (e) {
      setModelError(errText(e));
    } finally {
      setModelLoading(false);
    }
  }, [client]);

  useEffect(() => {
    void loadModels();
  }, [loadModels]);

  // 草稿没有会话的权限/计划值，用桌面 /api/config 的默认值兜底；
  // 运行中发送方式也一起读：主按钮点下去是排队还是插话必须与 PC 一致。
  useEffect(() => {
    if (!client) return;
    let alive = true;
    void client
      .getComposerDefaults()
      .then((defaults) => {
        if (!alive) return;
        if (defaults.mode) setDefaultPermissionMode(defaults.mode);
        setDefaultPlanEnabled(defaults.planEnabled);
        setSendMode(defaults.sendMode);
      })
      .catch(() => {
        /* 读不到就回落到文档默认值：build + 计划开启 + 排队 */
      });
    return () => {
      alive = false;
    };
  }, [client]);

  const closeStream = useCallback(() => {
    streamRef.current?.close();
    streamRef.current = null;
    if (retryTimer.current) {
      clearTimeout(retryTimer.current);
      retryTimer.current = null;
    }
  }, []);

  /**
   * turn.finished 只说明「内核跑完了」，消息落盘发生在同一调用栈的收尾阶段。
   * 先等一小段再拉快照；没追平就退避重试（落盘慢/网关抖动都不该让内容消失）。
   */
  const refreshAfterFinish = useCallback(async () => {
    await delay(350);
    for (let attempt = 0; attempt < 5; attempt++) {
      const next = await load();
      if (!next) return;
      const settled = streamState.current.settled;
      if (!settled.length) return; // 已被覆盖判定清掉，只剩对账
      if (settledCovered(next.session?.messages ?? [], settleBase.current, settled)) return;
      await delay(500);
    }
  }, [load]);

  /** 标题由服务端异步生成（首轮后），收尾再等一会拉快照；失败也不影响主流程。 */
  const scheduleTitleRefresh = useCallback(() => {
    if (!mounted.current) return;
    if (titleTimer.current) clearTimeout(titleTimer.current);
    titleTimer.current = setTimeout(() => {
      titleTimer.current = null;
      if (mounted.current) void load();
    }, 4000);
  }, [load]);

  // 通知：正在看的会话单独标记，避免完成时重复打扰；离开时清掉非运行态的常驻状态。
  useEffect(() => {
    if (isDraft) return;
    setActiveSession(id);
    return () => {
      setActiveSession(null);
      if (
        !streamIsRunning(
          streamState.current,
          Boolean(snapRef.current?.running),
          snapRef.current?.lastTurnId,
        )
      ) {
        clearSessionNotification(id);
      }
    };
  }, [id, isDraft]);

  /** 通知里的会话标题：优先快照，拿不到时回落应用名。 */
  const notifyTitle = useCallback(
    () => snapRef.current?.session?.title || 'CoFellow',
    [],
  );

  const handleEvent = useCallback(
    (ev: TurnEvent) => {
      // 状态通知：开始/工具/正文三个可见阶段；完成在下方统一结算。
      if (ev.kind === 'turn.started') {
        notificationTurnStarted(id, notifyTitle());
        // 队首可能已经开始跑，排队面板要立刻少一条。
        void refreshQueue();
      } else if (ev.kind === 'tool.start') {
        const name = payloadString(ev.payload, 'name');
        if (name) notificationActivity(id, `正在执行 ${name}`);
      } else if (ev.kind === 'tool.end') {
        const name = payloadString(ev.payload, 'name');
        const failed = payloadString(ev.payload, 'error') !== '';
        if (name) notificationActivity(id, failed ? `工具 ${name} 失败` : `工具 ${name} 完成`);
      } else if (
        ev.kind === 'permission.settled' ||
        ev.kind === 'question.settled' ||
        ev.kind === 'plan.approval.settled'
      ) {
        // 交互结算（可能来自 PC/Web/CLI 任一端）：撤卡 + 把常驻通知从
        // 「等待中」拉回运行中。快照与流式两份待办都要摘：卡片可能来自
        // 先到的那份快照，只删事件侧会留下它。
        // 记进 settledRequests，让之后到手的旧快照也不能把这张卡带回来。
        const requestId = payloadString(ev.payload, 'requestId');
        if (requestId) {
          settledRequests.current.add(requestId);
          dropPendingInteraction(requestId);
          if (!isDraft) notificationAnswered(id, requestId);
        }
      }

      // 上一轮的 turn.finished 漏收（断线/重放缺口）时，新轮开始也要按同样规则结算。
      if (ev.kind === 'turn.started' && ev.turnId && ev.turnId !== streamState.current.turnId) {
        if (streamState.current.phase === 'running') {
          settleBase.current = snapRef.current?.session?.messages?.length ?? 0;
        }
      }
      // 本轮实际用的模型可能与会话记录不同（桌面端热切换/旧 Runner）。
      // 芯片在运行中优先显示真实模型，避免「界面显示 A、请求发给 B」。
      if (ev.kind === 'turn.started') {
        // 记下服务端盖章的发射时刻（连同轮次身份），供「工作中 N 秒」取真实起点。
        eventTurnStart.current = { turnId: ev.turnId ?? null, at: ev.at };
        const payload = ev.payload;
        if (isRecord(payload)) {
          const providerId = typeof payload.providerId === 'string' ? payload.providerId : '';
          const modelId = typeof payload.modelId === 'string' ? payload.modelId : '';
          if (providerId && modelId) setLiveModel({ providerId, modelId });
        }
      }
      updateStream((prev) => streamApplyEvent(prev, ev));
      if (ev.kind === 'text.delta') {
        const preview = streamText(streamState.current).slice(-120);
        if (preview) notificationActivity(id, '正在生成回复…', preview);
      }
      if (ev.kind === 'turn.finished') {
        setLiveModel(null);
        // 插话气泡不落盘，轮次结束后移除；队列在收尾后可能续发下一条。
        setSteerUsers([]);
        void refreshQueue();
        scheduleTitleRefresh();
        const payload = isRecord(ev.payload) ? ev.payload : {};
        const ok = payload.status === 'completed';
        const message = ok ? '' : String(payload.errorTitle ?? payload.errorMessage ?? '');
        notificationTurnFinished({
          sessionId: id,
          sessionTitle: notifyTitle(),
          ok,
          message,
          turnId: ev.turnId,
          status: String(payload.status ?? ''),
          at: ev.at,
        });
        const key = `stream-${ev.turnId ?? streamState.current.turnId}`;
        const row = streamState.current.settled.find((r) => r.key === key);
        // 服务端会把重放范围内更早的完整轮次也发过来。这些内容已经存在于快照
        // 历史里，不能再画一遍（典型现象：末尾多出一行上一轮的「ok」）。
        if (row && settledCovered(snapRef.current?.session?.messages ?? [], 0, [row])) {
          updateStream((prev) => ({
            ...prev,
            settled: prev.settled.filter((r) => r.key !== key),
          }));
          // 仍做一次对账：若碰巧是新轮且正文与旧回答相同，快照会把它补回来。
          void refreshAfterFinish();
          return;
        }
        settleBase.current = snapRef.current?.session?.messages?.length ?? 0;
        void refreshAfterFinish();
      }
    },
    [
      id,
      isDraft,
      notifyTitle,
      dropPendingInteraction,
      refreshAfterFinish,
      refreshQueue,
      scheduleTitleRefresh,
      updateStream,
    ],
  );

  const scheduleReconnect = useCallback(() => {
    if (retryTimer.current || !mounted.current) return;
    const wait = retryDelay.current;
    retryDelay.current = Math.min(wait * 2, 15000);
    retryTimer.current = setTimeout(() => {
      retryTimer.current = null;
      if (!mounted.current) return;
      void (async () => {
        await load();
        if (mounted.current) openStreamRef.current();
      })();
    }, wait);
  }, [load]);

  /**
   * openStream 按快照续订：running 时传 fromSeq=0 让服务端整轮重放，
   * 补全已发出的流式增量；空闲时传 lastSeq，等价于不重放。
   * 同时带 turnId 把重放限定在最后一轮，不会把更早的历史重新画一遍。
   */
  const openStream = useCallback(() => {
    if (!client || !id || isDraft) return;
    const current = snapRef.current;
    const fromSeq = current?.running ? 0 : (current?.lastSeq ?? 0);
    streamRef.current?.close();
    streamRef.current = subscribeSessionEvents({
      client,
      sessionId: id,
      fromSeq,
      turnId: current?.lastTurnId,
      onEvent: handleEvent,
      onStatus: (status, err) => {
        if (status === 'open') {
          retryDelay.current = 1500;
          useAppStore.getState().setOnline(true);
          return;
        }
        // 403 是设备未获允许：重试不会变好，留给页面说明。
        if (err?.status === 403) {
          setError('设备未获允许，实时更新已停止。');
          streamRef.current?.close();
          streamRef.current = null;
          return;
        }
        // 连接中断不再往页面里插提示：全局气泡统一表达。
        // 网关在桌面离线时回纯文本 404，与网络错误一样退避重连；
        // 顺手探活一次，让列表绿点/常驻通知同步掉线。
        streamRef.current?.close();
        streamRef.current = null;
        void client.health(5000).catch(() => {});
        scheduleReconnect();
      },
    });
  }, [client, id, isDraft, handleEvent, scheduleReconnect]);
  openStreamRef.current = openStream;

  // 后台/前台与键盘高度：edge-to-edge 下 adjustResize 不缩窗口，聊天页要自己让位。
  useEffect(() => {
    const show = Keyboard.addListener('keyboardDidShow', (e) => {
      setKeyboardHeight(e.endCoordinates.height);
    });
    const hide = Keyboard.addListener('keyboardDidHide', () => setKeyboardHeight(0));
    return () => {
      show.remove();
      hide.remove();
    };
  }, []);

  /**
   * 旋转/分屏后清掉残留的键盘高度。
   *
   * 解锁方向后横竖切换会变宽高，但键盘早已收起、不会再发 keyboardDidHide；
   * 不清的话底部会留一整块「竖屏键盘高度」的空白，看起来像输入框悬空。
   */
  useEffect(() => {
    setKeyboardHeight(0);
  }, [viewport.width, viewport.height]);

  // 首屏：先画本地缓存（有就直接出内容）→ 网络快照替换 → 订阅；
  // 卸载时关闭连接。草稿态没有会话可订阅。
  useEffect(() => {
    mounted.current = true;
    if (isDraft) {
      setLoading(false);
      return () => {
        mounted.current = false;
        // 返回键离开草稿页：把去抖中的草稿立刻落盘，否则最后敲的字会丢。
        void draftStore.flush();
        closeStream();
      };
    }
    void (async () => {
      await load({ cacheFirst: true });
      if (mounted.current) openStream();
    })();
    return () => {
      mounted.current = false;
      if (titleTimer.current) {
        clearTimeout(titleTimer.current);
        titleTimer.current = null;
      }
      // 返回键离开会话页：同上，先落盘再断流。
      void draftStore.flush();
      closeStream();
    };
  }, [isDraft, load, openStream, closeStream, draftStore]);

  // 前后台：后台断开长连接省电；回前台先校准快照再续订。
  //
  // 回前台不再无条件拉整份快照：列表元数据（notable SSE 持续刷新）已经能
  // 说明「有没有新消息 / 是不是在跑 / 有没有待确认」，三项都对得上时只续订
  // 事件流。长会话每次回前台全量重拉 1MB JSON 是实打实的浪费。
  useEffect(() => {
    if (isDraft) return;
    const sub = AppState.addEventListener('change', (state) => {
      if (state === 'active') {
        void (async () => {
          const meta = useAppStore.getState().sessions.find((s) => s.id === id);
          if (!snapshotIsFresh(snapRef.current, meta)) {
            await load();
          }
          if (mounted.current) openStream();
        })();
      } else if (
        // 有前台服务兜底时，运行中的会话保持 SSE 不关：
        // 后台也能收到工具/正文/终态，通知与进度才是实时的。
        !streamIsRunning(
          streamState.current,
          Boolean(snapRef.current?.running),
          snapRef.current?.lastTurnId,
        )
      ) {
        closeStream();
      }
    });
    return () => sub.remove();
  }, [isDraft, load, openStream, closeStream]);

  /** 选文件 → 上传到桌面附件目录。上传失败不动输入框，只提示。 */
  const pickAttachments = async () => {
    if (!client || uploading || sending || contextBusy) return;
    try {
      const picked = await DocumentPicker.getDocumentAsync({
        copyToCacheDirectory: true,
      });
      if (picked.canceled || !picked.assets?.length) return;
      setUploading(true);
      const uploaded = await client.uploadAttachments(
        picked.assets.map((a) => ({
          uri: a.uri,
          name: a.name || '附件',
          mimeType: a.mimeType || 'application/octet-stream',
        })),
      );
      setAttachments((prev) => [...prev, ...uploaded]);
    } catch (e) {
      if (!isOfflineError(e)) setError(errText(e));
    } finally {
      setUploading(false);
    }
  };

  const removeAttachment = (id: string) => {
    setAttachments((prev) => prev.filter((a) => a.id !== id));
  };

  /**
   * promoteDraft 把草稿页原地转成真实会话页。
   *
   * 只换本页持有的 id，不 router.replace：换路由会销毁本实例，标题回到
   * 「会话」、重新拉快照、乐观气泡消失再出现，用户看到的就是「点了发送却跳页」。
   * 这里的顺序很讲究——先落 bubble，再切 id，避免 id 变化触发的清理把气泡抹掉。
   */
  const promoteDraft = (sessionId: string, firstUserText: string) => {
    selfPromotion.current = true;
    setPending([{ key: 'initial', text: firstUserText }]);
    // 转正后的首屏不该再走「正在加载会话」：本地已有气泡，快照随后补齐。
    setLoading(false);
    setPromotedId(sessionId);
    // 路由参数也改成真实 id：页面被系统恢复/重建时仍然是这个会话，而不是一张草稿。
    // setParams 只更新参数、不重建实例，所以不会闪 loading。
    try {
      router.setParams({ id: sessionId });
    } catch {
      /* 路由尚未挂载时忽略：本地 state 已经接管 */
    }
  };

  /** 同步 TextInput 的受控值、光标与触发状态；发送/回滚都走这里。 */
  const setDraftText = (text: string) => {
    setDraft(text);
    // 与 onChangeDraft 同一出口：发送后清空、发送失败回填都要落到草稿槽，
    // 否则「清空了但存储里还留着旧草稿」或「回填了但重启就丢」。
    draftStore.save(draftSlot(id), text);
    composerTextRef.current = text;
    composerCaretRef.current = text.length;
    composerSnapRef.current = null;
    setComposerToken(null);
    setComposerDismissed('');
    setSelectionOverride(null);
  };

  const send = async () => {
    const text = draft.trim();
    const files = attachments;
    // 草稿态还没有会话 id（id 为空串），不能用 !id 判死；只看客户端是否就绪。
    if ((!text && files.length === 0) || sending || uploading || contextBusy || !client) return;

    // 手输的本地命令也走本地动作：服务端会把 /clear、/compact 当成 app command
    // 直接 400，不能把原文提交出去。未知名称仍按普通文本/插件命令发送。
    const appCommand = parseAppCommand(text);
    if (appCommand) {
      if (appCommand.name === 'new' && buddyCanonical) {
        Alert.alert(
          '伙伴对话不能直接新建任务',
          '让伙伴在对应项目里开任务，或回到任务列表新建。',
        );
        return;
      }
      setDraftText('');
      executeAppCommand(appCommand.name, appCommand.args);
      return;
    }

    // 附件-only 时服务端的 displayText 是「[附件] a, b」；乐观气泡用同一格式，
    // 快照回来才能按文字对上、不会闪出重复的一条。
    const display = text || `[附件] ${files.map((a) => a.name).join(', ')}`;
    setSending(true);
    setDraftText('');
    setAttachments([]);
    // 用户主动发消息：无论之前翻到哪段历史，都回到最新一条。
    // 倒序列表里最新内容在 offset 0，滚回顶部就是贴底。
    requestAnimationFrame(() => listRef.current?.scrollToOffset({ offset: 0, animated: false }));
    void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light);

    // 草稿态：首次发送才真正创建会话（取消/返回不会在桌面留下空会话）。
    if (isDraft) {
      try {
        const title = deriveTitle(text || files[0]?.name || '新任务');
        const useWorktree = isDraft && draftWorktree && draftRepoIsGit === true;
        if (useWorktree) setCreatingWorktree(true);
        const sess = await client.createSession(
          title,
          undefined,
          draftProjectId || undefined,
          {
            worktree: useWorktree,
            timeoutMs: useWorktree ? WORKTREE_CREATE_TIMEOUT_MS : undefined,
          },
        );
        setCreatingWorktree(false);
        if (draftSelection) {
          // 草稿里选过模型就先落到新会话，再提交本轮。
          await client.setSessionModel(sess.id, draftSelection);
        }
        // 草稿里选过（或读到了默认）审批档位/计划开关：新会话显式落一次，
        // 保证与芯片显示一致；不选就沿用桌面默认时这里写的就是同一个值。
        await client.updateSession(sess.id, { permissionMode, planEnabled });
        await client.submit(sess.id, text, undefined, files);
        // 原地转正：先落下标题与 id，再把刚发的内容作为乐观气泡接管，
        // 不 replace 页面——不做替换就不会闪 loading、不会重置滚动位置。
        setPromotedTitle(title);
        setSending(false);
        promoteDraft(sess.id, display);
      } catch (e) {
        setCreatingWorktree(false);
        setDraftText(text);
        setAttachments(files);
        setError(errText(e));
        setSending(false);
      }
      return;
    }

    const optimistic: PendingUser = {
      key: `pending-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`,
      text: display,
    };
    setPending([...pendingUsersRef.current, optimistic]);
    try {
      // 订阅在首屏就开着，turn.started 不会漏；这里只提交与补一次快照。
      await client.submit(id, text, undefined, files);
      void refreshQueue();
      await loadIfStreamClosed();
    } catch (e) {
      setPending(pendingUsersRef.current.filter((p) => p.key !== optimistic.key));
      setDraftText(text);
      setAttachments(files);
      setError(errText(e));
    } finally {
      setSending(false);
    }
  };

  /** 流若因后台/断网关掉了，发送后重新打开（从当前快照续订）。 */
  const loadIfStreamClosed = async () => {
    if (!streamRef.current) {
      await load();
      if (mounted.current) openStream();
    }
  };

  const interrupt = async () => {
    if (!client || !id) return;
    try {
      await client.interrupt(id, true);
      void refreshQueue();
    } catch (e) {
      setError(errText(e));
    }
  };

  const removeQueued = async (ref: string) => {
    if (!client || !id || queueBusy) return;
    setQueueBusy(ref);
    try {
      setQueue(normalizeQueue(await client.removeQueued(id, ref)));
    } catch (e) {
      Alert.alert('删除排队消息失败', errText(e));
    } finally {
      setQueueBusy(null);
    }
  };

  const sendQueuedNow = async (ref: string) => {
    if (!client || !id || queueBusy) return;
    setQueueBusy(ref);
    try {
      setQueue(normalizeQueue(await client.sendQueuedNow(id, ref)));
      void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Medium);
    } catch (e) {
      Alert.alert('立即发送失败', errText(e));
    } finally {
      setQueueBusy(null);
    }
  };

  const resumeQueue = async () => {
    if (!client || !id || queueBusy) return;
    setQueueBusy('resume');
    try {
      setQueue(normalizeQueue(await client.resumeQueue(id)));
    } catch (e) {
      Alert.alert('恢复队列失败', errText(e));
    } finally {
      setQueueBusy(null);
    }
  };

  /** 运行中「插话」：注入当前轮次；轮次刚好结束则回落为普通排队。 */
  const steerNow = async () => {
    const text = draft.trim();
    if (!text || !client || !id || isDraft || !running || steering) return;
    // 插话接口只收文本；有附件时按普通发送排队，避免附件丢失。
    if (attachments.length) {
      void send();
      return;
    }
    setSteering(true);
    try {
      await client.steerSession(id, text);
      setDraftText('');
      setSteerUsers((prev) => [
        ...prev,
        { key: `steer-${Date.now().toString(36)}`, text },
      ]);
      setError(null);
      void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light);
    } catch (e) {
      if (e instanceof APIError && e.status === 400) {
        // 轮次刚好收尾：插话窗口关闭，按排队发送。
        void send();
      } else {
        setError(errText(e));
      }
    } finally {
      setSteering(false);
    }
  };

  const onAnswered = (requestId: string) => {
    settledRequests.current.add(requestId);
    updateStream((prev) => markAnswered(prev, requestId));
    if (!isDraft) notificationAnswered(id, requestId);
    // 与远端结算事件同一条撤卡路径：快照那份也要摘，否则本端答复后
    // 只要还没拉到新快照，卡片会继续挂在 mergePending 的结果里。
    dropPendingInteraction(requestId);
    void load();
  };

  const historyRows = useMemo(
    () => buildHistory(snap?.session?.messages ?? []),
    [snap?.session?.messages],
  );

  const running = streamIsRunning(stream, Boolean(snap?.running), snap?.lastTurnId);

  // 「工作中 N 秒」的起点取服务端的真实轮次起跑时刻，不是本端进入页面的时刻：
  // PC 上已经跑了两分钟，手机点进来不该从 0 重新数。
  useEffect(() => {
    if (!running) {
      // 收尾要记住「本端确认到这一轮结束」，下一轮的起点不能早于它。
      finishMark.current = Date.now();
      workingStart.current = null;
      setElapsedMs(0);
      return;
    }
    const event = eventTurnStart.current;
    const start = resolveWorkingStart({
      turnId: stream.turnId,
      // 只有轮次身份对得上才是这一轮的起点；对不上（事件流断了）就当没收过。
      eventStartedAt:
        event && (event.turnId === null || event.turnId === stream.turnId) ? event.at : undefined,
      snapshotStartedAt: snap?.turnStartedAt,
      previous: workingStart.current,
      lastFinished: finishMark.current,
      now: Date.now(),
    });
    workingStart.current = start;
    setElapsedMs(Math.max(0, Date.now() - start.at));
    const timer = setInterval(() => {
      setElapsedMs(Math.max(0, Date.now() - start.at));
    }, 1000);
    return () => clearInterval(timer);
  }, [running, stream.turnId, snap?.turnStartedAt, snap?.running, snap?.lastTurnId]);

  // 流式跟底不需要定时器：列表是倒序的，最新内容长在 offset 0 处，
  // 用户正贴着底时它天然可见；用户上翻后 offset > 0，新增内容不会把人拽走。

  /**
   * 拉取子智能体列表：只读页不需要（子会话里不会再派生子智能体），
   * 其余情况在进入会话、本轮开始/结束时刷新。
   *
   * 刷新时机跟 running 与最后一条消息数挂钩：子智能体在轮次中途派发，
   * 只有轮次结束时才必然发生变化；用 running 的下降沿覆盖「刚跑完」这一刻。
   */
  useEffect(() => {
    if (!client || !id || isDraft || readOnly) {
      setSubagentItems([]);
      return;
    }
    let cancelled = false;
    setSubagentsLoading(true);
    client
      .listSubagents(id)
      .then((items) => {
        if (!cancelled) setSubagentItems(items);
      })
      .catch(() => {
        // 列表是旁路能力：拉不到就保持上一次结果，不打断对话。
      })
      .finally(() => {
        if (!cancelled) setSubagentsLoading(false);
      });
    return () => {
      cancelled = true;
    };
    // 依赖用「快照里的消息条数」而不是 rows：rows 在本组件里声明得更晚，
    // 在依赖数组里读它会触发 TDZ（Cannot access 'rows' before initialization）。
  }, [client, id, isDraft, readOnly, running, snap?.session?.messages?.length]);

  /**
   * 后台 bash 任务走轮询而不是事件流：后台进程不产生 SessionEvent，
   * 桌面也是直接读 BackgroundManager。轮次运行中同样要轮询——命令可能
   * 刚被转后台，列表里得先出现，胶囊才有东西可点。
   */
  const refreshBackgroundTasks = useCallback(async () => {
    if (!client || !id || isDraft) return;
    try {
      setBackgroundTasks(await client.listBackgroundTasks(id));
    } catch {
      // 旁路能力：拉不到保持上一次结果，不打断对话。
    }
  }, [client, id, isDraft]);

  useEffect(() => {
    if (!client || !id || isDraft || readOnly) {
      setBackgroundTasks([]);
      return;
    }
    void refreshBackgroundTasks();
  }, [client, id, isDraft, readOnly, refreshBackgroundTasks, running]);

  const backgroundRunningCount = runningBackgroundTaskCount(backgroundTasks);
  useEffect(() => {
    if (!client || !id || isDraft || readOnly) return;
    // 没有运行中的轮次、也没有运行中的任务时停止轮询；任务结束后
    // 上面那个 effect 会再拉一次，把最终状态与退出码落下来。
    if (!running && backgroundRunningCount === 0) return;
    const timer = setInterval(() => void refreshBackgroundTasks(), 2000);
    return () => clearInterval(timer);
  }, [client, id, isDraft, readOnly, running, backgroundRunningCount, refreshBackgroundTasks]);

  // 打开会话即标记已读：桌面端一直在本机读，手机/Web 需要显式 PATCH。
  useEffect(() => {
    // 只读详情不改未读态：子会话是附属记录，不该影响主任务列表的角标。
    if (readOnly || isDraft || !client || !id || !snap?.session?.unread || readMarked.current === id) {
      return;
    }
    readMarked.current = id;
    setSnap((prev) =>
      prev?.session ? { ...prev, session: { ...prev.session, unread: false } } : prev,
    );
    void client.updateSession(id, { unread: false }).catch(() => {
      readMarked.current = null;
    });
  }, [client, id, isDraft, readOnly, snap?.session?.unread]);

  // 当前模型：会话级覆盖优先，其次全局选择；草稿态只认本地选择。
  // 目录没加载出来时也要能显示原始 modelId（不能因为一次请求失败把状态藏起来）。
  const modelItems = useMemo(() => flattenModels(models?.providers), [models]);
  const baseProviderId = isDraft
    ? draftSelection?.providerId || models?.selection?.providerId || ''
    : snap?.session?.providerId || models?.selection?.providerId || '';
  const baseModelId = isDraft
    ? draftSelection?.modelId || models?.selection?.modelId || ''
    : snap?.session?.modelId || models?.selection?.modelId || '';
  const baseLevel = isDraft
    ? draftSelection?.reasoningLevel || ''
    : snap?.session?.reasoningLevel || models?.selection?.reasoningLevel || '';
  // 运行中优先显示 turn.started 带来的真实模型，避免「界面显示 A、请求发 B」。
  const currentProviderId = running && liveModel ? liveModel.providerId : baseProviderId;
  const currentModelId = running && liveModel ? liveModel.modelId : baseModelId;
  const currentLevel = baseLevel;
  const currentModel = useMemo(
    () =>
      modelItems.find(
        (m) => m.providerId === currentProviderId && m.id === currentModelId,
      ) ?? modelItems.find((m) => m.id === currentModelId),
    [modelItems, currentProviderId, currentModelId],
  );
  const chipLabel = currentModel?.name || currentModelId || '选择模型';
  const chipReasoning =
    levelsOf(currentModel).length && currentLevel ? reasoningLabel(currentLevel) : '';
  const draftProject = projects.find((p) => p.id === draftProjectId);
  const draftProjectName = draftProject?.name || draftProjectId || '任务';
  // 伙伴工作区不是普通项目：草稿页不提供「把新任务放进伙伴项目」，
  // 伙伴对话只从列表页的「伙伴」区进入。
  const projectOptions = useMemo(() => {
    const hidden = buddyProjectIds(buddies, listSessions);
    return projects.filter((p) => !hidden.has(p.id));
  }, [projects, buddies, listSessions]);

  // 伙伴主会话：/new 会绕开 send_to_session 的任务归属与 ReportToBuddy，
  // 菜单里直接隐藏，发送侧再兜一层（手输命令也拦住）。
  const buddyCanonical = useMemo(
    () => !isDraft && canonicalIds(buddies).has(id),
    [buddies, id, isDraft],
  );

  // 审批权限：草稿本地选择优先，会话读快照；都没有时跟随桌面默认配置
  // （再兜底到 config.DefaultPermissionMode = build）。
  const permissionMode =
    (isDraft ? draftPermissionMode : snap?.session?.permissionMode) ||
    defaultPermissionMode ||
    'build';
  const permissionOption = permissionModeOption(permissionMode);
  const permissionColor =
    permissionMode === 'yolo'
      ? theme.warning
      : permissionMode === 'guarded'
        ? theme.primary
        : theme.textSecondary;

  // 计划模式：独立开关，与权限档位互不兼职；缺省跟随桌面配置（默认 true）。
  const planEnabled =
    (isDraft ? draftPlanEnabled : snap?.session?.planEnabled) ?? defaultPlanEnabled;

  // 上下文占用：运行中随 model.step 实时更新，空闲时回落快照的最近一轮。
  const contextUsage = sessionContextUsage(
    snap?.session,
    currentModel?.contextWindow ?? 0,
    stream.liveUsage,
  );
  const contextRows = breakdownRows(contextBreakdown(snap?.session, stream.liveUsage));
  const contextBreakdownTotal = contextRows.reduce((sum, row) => sum + row.value, 0);
  const permissionActions: MenuAction[] = [
    {
      key: 'plan',
      label: '计划模式',
      description: '编辑前先出计划。',
      selected: planEnabled,
    },
    ...PERMISSION_MODES.map((m) => ({
      key: m.key,
      label: m.label,
      description: m.description,
      selected: m.key === permissionMode,
      // 计划是独立开关；分隔线之后才是三档权限单选。
      dividerBefore: m.key === PERMISSION_MODES[0].key,
    })),
  ];

  const applyPermissionMode = async (mode: string) => {
    if (!client || !id) return;
    try {
      applySnapshot(await client.updateSession(id, { permissionMode: mode }));
    } catch (e) {
      if (!isOfflineError(e)) setError(errText(e));
    }
  };

  const applyPlanEnabled = async (enabled: boolean) => {
    if (!client || !id) return;
    try {
      applySnapshot(await client.updateSession(id, { planEnabled: enabled }));
    } catch (e) {
      if (!isOfflineError(e)) setError(errText(e));
    }
  };

  const togglePlan = () => {
    if (isDraft) {
      setDraftPlanEnabled(!planEnabled);
      return;
    }
    void applyPlanEnabled(!planEnabled);
  };

  const selectPermissionMode = (mode: string) => {
    setModeSheetOpen(false);
    if (isDraft) {
      setDraftPermissionMode(mode);
      return;
    }
    if (mode === permissionMode) return;
    // 完全访问会显著减少确认次数，切换前二次确认（与桌面一致）。
    if (isRiskyPermissionMode(mode)) {
      Alert.alert('完全访问', 'Agent 将减少确认次数，可能直接修改文件。确定切换？', [
        { text: '取消', style: 'cancel' },
        { text: '切换', style: 'destructive', onPress: () => void applyPermissionMode(mode) },
      ]);
      return;
    }
    void applyPermissionMode(mode);
  };

  /** 模式菜单：首行计划开关，分隔线后是三档权限。 */
  const selectModeAction = (key: string) => {
    setModeSheetOpen(false);
    if (key === 'plan') {
      togglePlan();
      return;
    }
    selectPermissionMode(key);
  };

  // ── 知识库启用 ────────────────────────────────────────────────────────
  /** openKnowledgeSheet 打开前先拉库列表：用户刚在设置里建过库也要能立刻勾选。 */
  const openKnowledgeSheet = () => {
    setKnowledgeSheetOpen(true);
    if (!client) return;
    setKnowledgeLoading(true);
    setKnowledgeError(null);
    void client
      .listKnowledgeBases()
      .then(setKnowledgeBases)
      .catch((e: unknown) => setKnowledgeError(errText(e)))
      .finally(() => setKnowledgeLoading(false));
  };

  /**
   * toggleKnowledgeBase 勾选/取消一个库并立即落盘。
   *
   * 不做乐观更新：服务端返回的 snapshot 就是唯一事实来源（含 knowledgeBaseIds），
   * 本地猜一份再被快照覆盖只会闪一下。手机与桌面同时在选时也以回包为准。
   */
  const toggleKnowledgeBase = async (baseId: string) => {
    if (!client || !id || isDraft || knowledgeBusy) return;
    const current = snap?.session?.knowledgeBaseIds ?? [];
    const next = current.includes(baseId)
      ? current.filter((v) => v !== baseId)
      : [...current, baseId];
    setKnowledgeBusy(true);
    try {
      applySnapshot(await client.updateSession(id, { knowledgeBaseIds: next }));
    } catch (e) {
      if (!isOfflineError(e)) setError(errText(e));
    } finally {
      setKnowledgeBusy(false);
    }
  };

  const selectModel = async (item: ModelListItem) => {
    if (modelBusy) return;
    // 目标模型的档位只取它自己声明的；没有声明就留空，表示不指定强度。
    const nextLevel = nextReasoningLevel(item, currentLevel);
    if (isDraft) {
      setDraftSelection({
        providerId: item.providerId,
        modelId: item.id,
        reasoningLevel: nextLevel,
      });
      return;
    }
    if (!client || !id) return;
    setModelBusy(true);
    setModelError(null);
    try {
      const next = await client.setSessionModel(id, {
        providerId: item.providerId,
        modelId: item.id,
        reasoningLevel: nextLevel,
      });
      applySnapshot(next);
      setModels((prev) =>
        prev
          ? {
              ...prev,
              selection: {
                providerId: item.providerId,
                modelId: item.id,
                reasoningLevel: nextLevel,
              },
            }
          : prev,
      );
    } catch (e) {
      setModelError(errText(e));
    } finally {
      setModelBusy(false);
    }
  };

  const selectLevel = async (level: string) => {
    if (modelBusy) return;
    if (isDraft) {
      setDraftSelection({
        providerId: currentModel?.providerId || currentProviderId,
        modelId: currentModelId,
        reasoningLevel: level,
      });
      return;
    }
    if (!client || !id || !currentModelId) return;
    setModelBusy(true);
    setModelError(null);
    try {
      const providerId = currentModel?.providerId || currentProviderId;
      const next = await client.setSessionModel(id, {
        providerId,
        modelId: currentModelId,
        reasoningLevel: level,
      });
      applySnapshot(next);
      setModels((prev) =>
        prev ? { ...prev, selection: { providerId, modelId: currentModelId, reasoningLevel: level } } : prev,
      );
    } catch (e) {
      setModelError(errText(e));
    } finally {
      setModelBusy(false);
    }
  };

  /** 清空流式行（截断/重试后旧事件已失效）。 */
  const resetStreamState = useCallback(() => {
    const next = emptyStream();
    streamState.current = next;
    setStream(next);
    settleBase.current = 0;
    // 旧事件已失效：工时起点与事件时间一并作废，否则重试后会被旧起点撑大读数。
    eventTurnStart.current = null;
    workingStart.current = null;
  }, []);

  const copyRow = useCallback((row: HistoryRow) => {
    void Clipboard.setStringAsync(row.text);
    void Haptics.selectionAsync();
  }, []);

  /** Markdown 本地文件链接：交给工作区文件预览；外链仍走系统浏览器。 */
  const openFileLink = useCallback((href: string) => {
    const path = localPathFromHref(href);
    if (!path) return false;
    setFileViewer({ path, tab: 'file' });
    return true;
  }, []);

  const previewImageAt = useCallback((uri: string, title: string) => {
    setPreviewImage({ uri, title });
  }, []);

  const openFileAt = useCallback((path: string, tab: FileViewerTab = 'file') => {
    setFileViewer({ path, tab });
  }, []);

  /**
   * 分支到新聊天：复制该轮（含）之前的历史到新会话，并直接切过去。
   *
   * 与桌面 BranchFromMessage 同语义：只看已落盘的回合，流式中/运行中禁用；
   * throughMessage 用回合末尾（endIndex），否则会切在工具调用中间。
   *
   * toWorktree 为真时把子会话放到新的受管 worktree（对齐桌面「在新 worktree
   * 中分叉」）：服务端从父任务执行目录检出并带入未提交改动。
   */
  const forkRow = useCallback(
    async (row: HistoryRow, toWorktree = false) => {
      if (!client || !id || running || row.kind !== 'assistant' || row.endIndex == null) return;
      try {
        const branch = await client.forkSession(
          id,
          row.endIndex,
          toWorktree ? { worktree: true } : undefined,
        );
        void Haptics.notificationAsync(Haptics.NotificationFeedbackType.Success);
        resetStreamState();
        setPending([]);
        router.replace({ pathname: '/chat/[id]', params: { id: branch.id } });
      } catch (e) {
        setError(errText(e));
      }
    },
    [client, id, running, resetStreamState, setPending],
  );

  const startEdit = useCallback(
    (row: HistoryRow) => {
      if (running || row.kind !== 'user' || row.sourceIndex == null) return;
      setEditingRow(row);
    },
    [running],
  );

  /** 编辑重发：先截断到该条用户消息之前，再提交新文本。 */
  const submitEdit = async (text: string) => {
    const row = editingRow;
    setEditingRow(null);
    if (!row || row.sourceIndex == null || !client || !id || running) return;
    try {
      const next = await client.truncateSession(id, row.sourceIndex);
      applySnapshot(next);
      resetStreamState();
      await client.submit(id, text);
      setPending([
        ...pendingUsersRef.current,
        { key: `edit-${Date.now().toString(36)}`, text },
      ]);
    } catch (e) {
      setError(errText(e));
    }
  };

  const deleteRow = (row: HistoryRow) => {
    if (!client || !id || running || row.sourceIndex == null) return;
    // 删掉后会话不再有任何真实用户轮次时，截断只会留下一个空壳任务
    // （列表仍占一行、点进去什么都没有）：与桌面端一致，直接删除整个会话。
    // buildHistory 已跳过 synthetic 公告，所以「第一条用户行」就是第一条真实提问。
    const firstUser = historyRows.find((r) => r.kind === 'user');
    if (firstUser && firstUser.key === row.key) {
      Alert.alert(
        '删除任务',
        '这是会话的第一条消息，删除后整个任务及全部对话都会被永久删除，无法恢复。',
        [
          { text: '取消', style: 'cancel' },
          {
            text: '永久删除',
            style: 'destructive',
            onPress: () => {
              void (async () => {
                try {
                  await client.deleteSession(id);
                  router.back();
                } catch (e) {
                  setError(errText(e));
                }
              })();
            },
          },
        ],
      );
      return;
    }
    Alert.alert('删除消息', '将删除这条及其后的对话，且不可恢复。', [
      { text: '取消', style: 'cancel' },
      {
        text: '删除',
        style: 'destructive',
        onPress: () => {
          void (async () => {
            try {
              const next = await client.truncateSession(id, row.sourceIndex!);
              applySnapshot(next);
              resetStreamState();
              setPending([]);
            } catch (e) {
              setError(errText(e));
            }
          })();
        },
      },
    ]);
  };

  const retryTurn = async () => {
    if (!client || !id || running) return;
    try {
      resetStreamState();
      await client.retrySession(id);
      await load();
    } catch (e) {
      setError(errText(e));
    }
  };

  // ---------------------------------------------------------------
  // Composer 触发：/ 命令、$ 技能、@ 文件、# 会话
  // ---------------------------------------------------------------

  const refreshComposerToken = useCallback((text: string, caret: number) => {
    composerTextRef.current = text;
    const snap = composerSnapRef.current;
    if (snap && snap.text === text && caret > snap.token.start && caret <= snap.token.caret) {
      setComposerToken(snap.token);
      return;
    }
    const token = tokenAt(text, caret);
    composerSnapRef.current = token ? { text, token } : null;
    setComposerToken((prev) => (sameComposerToken(prev, token) ? prev : token));
  }, []);

  const onChangeDraft = useCallback(
    (text: string) => {
      setDraft(text);
      // 每次输入都记进草稿槽（去抖落盘）；返回/切走再进来能恢复。
      draftStore.save(draftSlot(id), text);
      refreshComposerToken(text, composerCaretRef.current);
    },
    [draftStore, id, refreshComposerToken],
  );

  const onSelectionChange = useCallback(
    (event: { nativeEvent: { selection: { start: number; end: number } } }) => {
      const caret = event.nativeEvent.selection.end;
      composerCaretRef.current = caret;
      if (selectionOverride && caret === selectionOverride.start) {
        setSelectionOverride(null);
      }
      refreshComposerToken(composerTextRef.current, caret);
    },
    [refreshComposerToken, selectionOverride],
  );

  // 草稿 worktree 开关：桌面必须声明 features 含 worktree；否则旧桌面会把
  // worktree 参数静默忽略、建出普通会话，看起来「隔离了」其实没有。
  const worktreeSupported = system?.features?.includes('worktree') ?? false;
  useEffect(() => {
    setDraftRepoIsGit(null);
    if (!isDraft || !client || !draftProjectId || !worktreeSupported) {
      setDraftWorktree(false);
      return;
    }
    let cancelled = false;
    void client
      .gitRepoStatus(draftProjectId)
      .then((res) => {
        if (cancelled) return;
        setDraftRepoIsGit(Boolean(res.isRepo));
        if (!res.isRepo) setDraftWorktree(false);
      })
      .catch(() => {
        // 探测失败（旧桌面/网络抖动）就不提供入口，绝不假装可用。
        if (!cancelled) setDraftRepoIsGit(null);
      });
    return () => {
      cancelled = true;
    };
  }, [client, isDraft, draftProjectId, worktreeSupported]);

  /**
   * 分支入口：归属 Git 项目时让用户选「当前目录 / 新 worktree」。
   *
   * 与桌面分支下拉同语义；旧桌面没有 worktree 能力（features 不含）或
   * 项目不是 Git 仓库时直接在当前目录分叉，不弹选择。
   */
  const onForkPress = useCallback(
    (row: HistoryRow) => {
      const projectId = snap?.session?.projectId;
      if (!client || !projectId || !worktreeSupported) {
        void forkRow(row);
        return;
      }
      void client
        .gitRepoStatus(projectId)
        .then((res) => {
          if (!res.isRepo) {
            void forkRow(row);
            return;
          }
          Alert.alert('分支到新聊天', '选择分叉位置', [
            { text: '取消', style: 'cancel' },
            { text: '在当前目录分叉', onPress: () => void forkRow(row) },
            { text: '在新 worktree 中分叉', onPress: () => void forkRow(row, true) },
          ]);
        })
        .catch(() => void forkRow(row));
    },
    [client, forkRow, snap?.session?.projectId, worktreeSupported],
  );

  // 技能与插件命令目录：首次打开 / 或 $ 面板时加载一次。
  useEffect(() => {
    if (!client) return;
    if (!composerToken || (composerToken.kind !== 'slash' && composerToken.kind !== 'skill')) return;
    if (composerCatalogLoaded) return;

    let cancelled = false;
    void (async () => {
      try {
        const skills = await client.listSkills();
        if (!cancelled) setComposerSkills(skills);
      } catch (e) {
        if (!cancelled) setComposerCatalogError(errText(e));
      }
      try {
        // 旧桌面没有 /api/commands；没有插件命令不影响技能面板。
        const commands = await client.listCommands();
        if (!cancelled) setComposerCommands(commands);
      } catch {
        if (!cancelled) setComposerCommands([]);
      } finally {
        if (!cancelled) setComposerCatalogLoaded(true);
      }
    })();

    return () => {
      cancelled = true;
    };
  }, [client, composerToken?.kind, composerCatalogLoaded]);

  // @ 文件索引：按 query 防抖查询服务端扁平索引（服务端自带 3 秒缓存）。
  useEffect(() => {
    if (!client || !composerToken || composerToken.kind !== 'mention') return;

    let cancelled = false;
    setComposerFiles([]);
    setComposerFilesError(null);
    setComposerFilesLoading(true);
    const timer = setTimeout(() => {
      void (async () => {
        try {
          const files = await client.listWorkspaceFiles({
            sessionId: isDraft ? undefined : id,
            projectId: isDraft
              ? draftProjectId || undefined
              : snap?.session?.projectId || undefined,
            query: composerToken.query,
            limit: 50,
          });
          if (!cancelled) setComposerFiles(files);
        } catch (e) {
          if (!cancelled) setComposerFilesError(errText(e));
        } finally {
          if (!cancelled) setComposerFilesLoading(false);
        }
      })();
    }, 140);

    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [client, composerToken?.kind, composerToken?.query, isDraft, id, draftProjectId, snap?.session?.projectId]);

  // 换会话时清空触发状态，别把上一个任务的 token 带过去。
  useEffect(() => {
    if (selfPromotion.current) {
      // 草稿 → 真实会话是同一页内的延续：输入框已清空、气泡刚挂上，
      // 这里再清一遍会把乐观气泡抹掉。只重置触发/查看器状态。
      selfPromotion.current = false;
      composerSnapRef.current = null;
      composerTextRef.current = '';
      composerCaretRef.current = 0;
      setComposerToken(null);
      setComposerDismissed('');
      setSelectionOverride(null);
      return;
    }
    composerSnapRef.current = null;
    composerTextRef.current = '';
    composerCaretRef.current = 0;
    setComposerToken(null);
    setComposerDismissed('');
    setSelectionOverride(null);
    setQueue(null);
    setSteerUsers([]);
    setFileViewer(null);
    setPreviewImage(null);
    // 先把上一个槽里去抖中的写落盘，再清空输入框。
    void draftStore.flush();
    // router.replace 复用同一个页面实例时，草稿/附件/乐观气泡属于上一个会话，
    // 必须清掉；随后从本会话的草稿槽恢复（返回/切走再进来内容还在）。
    setDraft('');
    setAttachments([]);
    setPending([]);
    // 草稿恢复是异步的：用序号挡住「读到旧会话草稿后覆盖用户新打字」。
    const seq = ++draftLoadSeq.current;
    const slot = draftSlot(id);
    void draftStore.load(slot).then((saved) => {
      if (!mounted.current || seq !== draftLoadSeq.current) return;
      if (!saved) return;
      // 用户可能已经在这几毫秒里开始打字：只在输入框还空着时回填，
      // 否则会把刚敲的字盖掉。
      if (composerTextRef.current !== '') return;
      setDraft(saved);
      composerTextRef.current = saved;
      composerCaretRef.current = saved.length;
    });
    // 流式行与实时水位都属于旧会话：router.replace 复用页面实例时
    // 不清会把上一个会话的圆环读数带过来。
    resetStreamState();
    // 工时起点属于旧会话的轮次，换会话必须一并作废。
    eventTurnStart.current = null;
    workingStart.current = null;
    finishMark.current = 0;
  }, [id, resetStreamState, draftStore]);

  const composerDismissedSignature =
    composerToken != null ? composerSignature(composerToken) : '';
  const composerPanelVisible =
    composerToken != null && composerDismissed !== composerDismissedSignature;
  const composerPanelLoading =
    composerToken?.kind === 'mention'
      ? composerFilesLoading
      : composerToken?.kind === 'slash' || composerToken?.kind === 'skill'
        ? !composerCatalogLoaded
        : false;
  const composerPanelError =
    composerToken?.kind === 'mention' ? composerFilesError : composerCatalogError;

  const composerSections = useMemo<ComposerSection[]>(() => {    const token = composerToken;
    if (!token) return [];
    const query = token.query;

    if (token.kind === 'slash') {
      const commands: ComposerRow[] = [
        ...filterAppCommands(query, { hideNew: buddyCanonical }).map((command) => ({
          key: `app:${command.name}`,
          kind: 'app' as const,
          label: `/${command.name}`,
          description: command.description,
          tag: command.tag,
          value: command.name,
        })),
        ...filterPluginCommands(composerCommands, query).map((command) => ({
          key: `command:${command.name}`,
          kind: 'command' as const,
          label: `/${command.name}`,
          description: command.description,
          tag: command.tag,
          value: command.name,
        })),
      ];
      const skills: ComposerRow[] = filterSkills(composerSkills, query).map((skill) => ({
        key: `slash-skill:${skill.name}`,
        kind: 'skill' as const,
        label: `/${skill.name}`,
        description: skill.description,
        tag: '技能',
        value: skill.name,
      }));
      return [
        { title: '命令', rows: commands },
        { title: '技能', rows: skills },
      ];
    }

    if (token.kind === 'skill') {
      return [
        {
          title: '技能',
          rows: filterSkills(composerSkills, query).map((skill) => ({
            key: `skill:${skill.name}`,
            kind: 'skill' as const,
            label: `$${skill.name}`,
            description: skill.description,
            tag: '技能',
            value: skill.name,
          })),
        },
      ];
    }

    if (token.kind === 'mention') {
      // @ 只列当前工作区的会话（对齐原版 current-workspace 口径）；# 面板不设范围。
      const mentionSessions = filterSessionsInWorkspace(
        listSessions,
        snap?.session?.workspacePath,
      );
      return [
        {
          title: '文件与文件夹',
          rows: filesToCandidates(composerFiles).map((file) => ({
            key: `file:${file.path}`,
            kind: file.isDir ? ('folder' as const) : ('file' as const),
            label: file.isDir ? `${file.path}/` : file.path,
            tag: file.isDir ? '文件夹' : undefined,
            value: file.path,
          })),
        },
        {
          title: '对话',
          rows: filterSessions(mentionSessions, query, isDraft ? undefined : id).map((session) => ({
            key: `session:${session.id}`,
            kind: 'session' as const,
            label: `#${session.title}`,
            description: session.description,
            tag: '对话',
            value: session.id,
          })),
        },
      ];
    }

    return [
      {
        title: '对话',
        rows: filterSessions(listSessions, query, isDraft ? undefined : id).map((session) => ({
          key: `session:${session.id}`,
          kind: 'session' as const,
          label: `#${session.title}`,
          description: session.description,
          tag: '对话',
          value: session.id,
        })),
      },
    ];
  }, [
    composerToken,
    composerCommands,
    composerSkills,
    composerFiles,
    listSessions,
    snap?.session?.workspacePath,
    isDraft,
    id,
    buddyCanonical,
  ]);

  // 输入框不支持下划线/多色（RN TextInput 无富文本），面板关闭后在输入卡上方
  // 用彩色 token 胶囊提示已插入的 @文件 / /命令 / $技能 / #会话。
  const draftTokenSpans = useMemo(() => scanTokens(draft), [draft]);

  const applyComposerResult = (text: string, caret: number) => {
    setDraft(text);
    draftStore.save(draftSlot(id), text);
    composerTextRef.current = text;
    composerCaretRef.current = caret;
    composerSnapRef.current = null;
    setComposerToken(null);
    setComposerDismissed('');
    setSelectionOverride({ start: caret, end: caret });
  };

  /** 真正执行 /clear：清空后用接口返回的快照整份替换本地投影。 */
  const runClearContext = async () => {
    if (!client || !id || contextBusy) return;
    setContextBusy('clear');
    try {
      const next = await client.clearSession(id);
      setPending([]);
      resetStreamState();
      applySnapshot(next);
    } catch (e) {
      Alert.alert('清空失败', errText(e));
    } finally {
      setContextBusy(null);
    }
  };

  /** /clear 不可撤销，先确认；运行中由内核与这里双重拒绝。 */
  const clearContext = () => {
    if (!client || !id || contextBusy) return;
    if (isDraft || !snap?.session) {
      Alert.alert('当前没有会话', '先发送一条消息创建任务，再清空上下文。');
      return;
    }
    if (running) {
      Alert.alert('请先停止当前响应', '当前轮次还在执行，结束后再清空上下文。');
      return;
    }
    Alert.alert(
      '清空当前会话？',
      '会清除消息、用量与上下文统计；任务本身、标题和工作区保留。',
      [
        { text: '取消', style: 'cancel' },
        { text: '清空', style: 'destructive', onPress: () => void runClearContext() },
      ],
    );
  };

  /** /compact [instructions]：摘要调用可能几十秒，期间显示进度并禁用发送。 */
  const compactContext = async (instructions?: string) => {
    if (!client || !id || contextBusy) return;
    if (isDraft || !snap?.session) {
      Alert.alert('当前没有会话', '先发送一条消息创建任务，再压缩上下文。');
      return;
    }
    if (running) {
      Alert.alert('请先停止当前响应', '当前轮次还在执行，结束后再压缩上下文。');
      return;
    }
    setContextBusy('compact');
    try {
      const res = await client.compactSession(id, instructions);
      resetStreamState();
      // 压缩后的水位立即生效：快照的 turnUsages 仍是压缩前的记录，
      // 不写这一笔，圆环会一直显示压缩前的旧占用。
      if (res.postTokens > 0) {
        updateStream((prev) => ({
          ...prev,
          liveUsage: { contextTokens: res.postTokens, breakdown: null },
        }));
      }
      applySnapshot(res.snapshot);
      Alert.alert(
        '上下文已压缩',
        `${formatTokenCount(res.preTokens)} → ${formatTokenCount(res.postTokens)} tokens`,
      );
    } catch (e) {
      Alert.alert('压缩失败', errText(e));
    } finally {
      setContextBusy(null);
    }
  };

  const executeAppCommand = (name: string, args = '') => {
    switch (name) {
      case 'new':
        if (buddyCanonical) {
          Alert.alert(
            '伙伴对话不能直接新建任务',
            '让伙伴在对应项目里开任务，或回到任务列表新建。',
          );
          return;
        }
        if (isDraft) {
          setDraftText('');
          setAttachments([]);
        } else {
          router.replace({
            pathname: '/chat/[id]',
            params: {
              id: 'new',
              ...(snap?.session?.projectId ? { projectId: snap.session.projectId } : {}),
            },
          });
        }
        break;
      case 'model':
        setModelSheetOpen(true);
        if (!isDraft) void load();
        void loadModels();
        break;
      case 'settings':
        router.push('/settings');
        break;
      case 'skills':
        router.push('/settings/skills');
        break;
      case 'stop':
        void interrupt();
        break;
      case 'clear':
        clearContext();
        break;
      case 'compact':
        // /compact 后面的文字透传给摘要模型（原版 customInstructions）。
        void compactContext(args);
        break;
    }
  };

  const selectComposerRow = (row: ComposerRow) => {
    const token = composerToken;
    if (!token) return;

    if (row.kind === 'app') {
      const result = applyCandidate(draft, token, '', row.value);
      applyComposerResult(result.text, result.caret);
      executeAppCommand(row.value);
      return;
    }

    let replacement = '';
    switch (row.kind) {
      case 'command':
        replacement = `/${row.value} `;
        break;
      case 'skill':
        replacement = `${token.kind === 'skill' ? '$' : '/'}${row.value} `;
        break;
      case 'file':
        replacement = `@${row.value} `;
        break;
      case 'folder':
        replacement = `@${row.value}/ `;
        break;
      case 'session':
        replacement = `#${row.value} `;
        break;
    }
    const result = applyCandidate(draft, token, replacement, row.value);
    applyComposerResult(result.text, result.caret);
  };

  // 草稿（id 为空）同样要渲染：整页是「新任务」输入框，不能因为没会话就直接 return。

  if (loading && !snap && !isDraft) {
    return (
      <SafeAreaView style={[styles.root, { backgroundColor: theme.layout }]} edges={['top']}>
        <Spinner label="正在加载会话…" color={theme.textTertiary} />
      </SafeAreaView>
    );
  }

  // 快照可能已经包含当前轮的部分消息（10s 检查点落盘）：最后一条历史助手行
  // 与流式活动行是同一轮，必须合并，否则同一轮会出现「已工作 N 秒」+ 操作按钮
  // + 「工作中 M 秒」两段。合成轮刚起跑、快照还停在上一轮收尾时不合并。
  const liveRows = streamRows(stream);
  const liveRow = liveRows.find((row) => row.streaming) ?? null;
  const sameTurn = Boolean(
    liveRow && snap?.running && stream.turnId && snap.lastTurnId === stream.turnId,
  );
  const merged = sameTurn
    ? mergeLiveIntoHistory(historyRows, liveRow, snap?.session?.messages ?? [])
    : { history: historyRows, live: liveRow };
  const rows: HistoryRow[] = [
    ...merged.history,
    ...pendingUsers.map((p) => ({ kind: 'user' as const, key: p.key, text: p.text })),
    ...liveRows.filter((row) => row !== liveRow),
    ...(merged.live ? [merged.live] : []),
    // 插话发生在当前轮次进行中：气泡放在正在生成的回复之后，才符合时间顺序。
    ...steerUsers.map((s) => ({ kind: 'user' as const, key: s.key, text: s.text, steered: true })),
    // 压缩提示不是对话内容：只解释「历史为什么变短」，放在最新位置。
    ...stream.compactionNotices.map((n) => ({
      kind: 'notice' as const,
      key: `notice:${n.id}`,
      text: n.text,
      status: n.status,
    })),
  ];
  const pendings = mergePending(snap?.pendingInteractions, stream.pending);
  /**
   * 列表按「最新在前」喂给 inverted FlatList：offset 0 就是最新一条，
   * 进入会话天然落在底部，新内容也长在手指停留的位置。
   *
   * 派生逻辑（待办/变更/子智能体）必须继续用正序的 rows：它们按
   * 「本轮第一个 user 之后」切片，倒序会让「本轮」永远匹配不上。
   */
  const listRows = newestFirst(rows);
  // 与桌面一致：权限审批 → 提问 → 方案审批；同一时刻只展示一张。
  const orderedPendings = [...pendings].sort((a, b) => pendingRank(a) - pendingRank(b));
  const currentPending = orderedPendings[0];
  const lastAssistantKey = [...rows].reverse().find((row) => row.kind === 'assistant')?.key;
  // 输入框上方状态胶囊：计划 / 待办 / 本轮文件变更 / 子智能体。
  // 数据都从渲染行里的工具卡推导，不新增接口字段。
  const statusTodos = latestTodos(rows);
  const statusChanges = currentTurnFileChanges(rows);
  // 子智能体：本轮工具行 + 持久化目录合并。运行中始终保留、已结束留到下次发送，
  // 与 Web/桌面同一份 shared/subagents 规则。
  const subagentCapsuleView = subagentCapsule(mergeSubagentDirectory(rows, subagentItems));
  const hasPendingPlan = pendings.some((p) => p.kind === 'plan.approval');
  const showStatusRow = Boolean(
    planEnabled ||
      hasPendingPlan ||
      statusTodos ||
      statusChanges ||
      subagentCapsuleView ||
      backgroundTasks.length ||
      queue?.items.length ||
      queue?.paused,
  );

  // 输入区主按钮的语义（与桌面「运行中发送方式」同口径）：
  //   空闲                → 发送
  //   运行中且输入为空     → 停止
  //   运行中且有输入      → 排队 vs 插话由桌面配置决定（sendMode）
  // 带附件时不走插话：插话接口只收文本，附件会丢（steerNow 内部也按排队兜底）。
  // 顶栏不再放停止键：停止只留在这一个主按钮上，窄屏也不会把发送键挤出屏幕。
  const hasComposerInput = Boolean(draft.trim()) || attachments.length > 0;
  const canSendNow = hasComposerInput && !sending && !uploading && contextBusy === null;
  const primaryAction: 'send' | 'stop' | 'steer' =
    running && !hasComposerInput
      ? 'stop'
      : running && sendMode === 'steer' && attachments.length === 0
        ? 'steer'
        : 'send';
  const primaryActionLabel =
    primaryAction === 'stop'
      ? '停止'
      : primaryAction === 'steer'
        ? '插话（立即注入当前轮次）'
        : running
          ? '发送（本轮结束后自动发送）'
          : '发送';
  // 运行中用「发送/插话」主按钮时，长按仍可停止：极简单按钮不能牺牲「边跑边能停」。
  const canStopByLongPress = primaryAction !== 'stop' && running;
  // 主按钮何时不可点：发送看输入与在途请求；插话额外看 steering；停止只看会话级忙碌。
  const primaryDisabled =
    primaryAction === 'send'
      ? !canSendNow
      : primaryAction === 'steer'
        ? steering || contextBusy !== null
        : contextBusy !== null;

  return (
    <SafeAreaView style={[styles.root, { backgroundColor: theme.layout }]} edges={['top', 'bottom']}>
      <View style={[styles.header, { borderBottomColor: theme.border }]}>
        {split && !readOnly ? (
          // 双栏下的会话页：左栏常驻列表，返回键没有去处（切换会话用 replace），
          // 画出来反而点不动，留白保持标题左侧对齐。
          // 只读详情（子智能体记录）是 push 进来的独立一层，必须保留返回。
          <View style={styles.iconButton} />
        ) : (
          <Pressable accessibilityLabel="返回" onPress={() => router.back()} style={styles.iconButton}>
            <ArrowLeft color={theme.text} size={22} />
          </Pressable>
        )}
        <Text numberOfLines={1} style={[styles.title, { color: theme.text }]}>
          {/* 转正后标题用本地派生的首条输入兜底：快照回来前标题栏也不闪成「会话」。 */}
          {displayTitle(
            snap?.session?.title || promotedTitle || (isDraft ? '新任务' : '会话'),
            snap?.session?.projectId ?? (draftProjectId || undefined),
          )}
        </Text>
        {!isDraft ? (
          <Pressable
            accessibilityLabel="Git 图谱"
            onPress={() => setGitGraphOpen(true)}
            style={styles.iconButton}
          >
            <GitGraph color={theme.textSecondary} size={19} />
          </Pressable>
        ) : (
          <View style={{ width: 44 }} />
        )}
      </View>

      <KeyboardAvoidingView
        style={[styles.flex, Platform.OS === 'android' ? { paddingBottom: keyboardHeight } : null]}
        // iOS 走 KeyboardAvoidingView；Android 的 edge-to-edge 靠自己量键盘高度补 padding。
        behavior={Platform.OS === 'ios' ? 'padding' : undefined}
        keyboardVerticalOffset={0}
      >
        {error ? (
          <View style={{ paddingHorizontal: 16, paddingTop: 8 }}>
            <ErrorNote text={error} theme={theme} />
          </View>
        ) : null}

        {stream.failure ? (
          <View style={{ paddingHorizontal: 16, paddingTop: 8 }}>
            {stream.failure.status === 'cancelled' ? (
              <Text style={{ color: theme.textTertiary, fontSize: 13 }}>
                {failureText(stream.failure)}
              </Text>
            ) : (
              <ErrorNote text={failureText(stream.failure)} theme={theme} />
            )}
          </View>
        ) : null}

        <MarkdownFileLinkContext.Provider value={openFileLink}>
          {/*
            倒序 + inverted：offset 0 就是视觉底部 = 最新一条。
            进入会话天然停在最新消息；新内容长在 offset 0，用户贴着底时直接可见，
            上翻历史（offset > 0）后也不会被拽回——不需要首屏补滚、不需要贴底定时器。
            这里刻意不挂 maintainVisibleContentPosition：本页不做「加载更早」分页，
            而它会把新消息插入也当成锚点位移，反而压掉贴底时的自动跟随。
          */}
          {listRows.length === 0 ? (
            // 空态不能走 ListEmptyComponent：inverted 会把它的内容翻过来。
            // 外层撑满剩余高度，输入区仍然贴底。
            <View style={styles.flex}>
              <Text style={{ color: theme.textSecondary, textAlign: 'center', marginTop: 40 }}>
                说点什么开始吧
              </Text>
            </View>
          ) : (
            <FlatList
              ref={listRef}
              data={listRows}
              inverted
              keyExtractor={(row) => row.key}
              keyboardShouldPersistTaps="handled"
              contentContainerStyle={[
                styles.listContent,
                { paddingLeft: gutter, paddingRight: gutter },
              ]}
              onScroll={(e) => {
                // offset 0 = 贴底（最新）。阈值内视为「仍贴着底」，不弹按钮。
                const nearBottom = e.nativeEvent.contentOffset.y <= 320;
                setShowJumpToLatest((prev) => (prev === !nearBottom ? prev : !nearBottom));
              }}
              scrollEventThrottle={64}
              renderItem={({ item }) => (
                <HistoryRowView
                  row={item}
                  theme={theme}
                  busy={running}
                  liveElapsedMs={elapsedMs}
                  sessionId={snap?.session?.id ?? id}
                  isLastAssistant={item.kind === 'assistant' && item.key === lastAssistantKey}
                  onCopy={copyRow}
                  onEdit={startEdit}
                  onDelete={deleteRow}
                  onFork={onForkPress}
                  onRetry={() => void retryTurn()}
                  onPreviewImage={previewImageAt}
                  onOpenFile={openFileAt}
                />
              )}
            />
          )}
          {/* PendingCard 放进 Provider：计划正文里的本地文件链接交给工作区预览。 */}
          {currentPending ? (
            <PendingCard
              key={currentPending.requestId}
              pending={currentPending}
              sessionId={snap?.session?.id ?? id}
              theme={theme}
              position={1}
              total={orderedPendings.length}
              onAnswered={() => onAnswered(currentPending.requestId)}
            />
          ) : null}
        </MarkdownFileLinkContext.Provider>

        {showJumpToLatest ? (
          <View pointerEvents="box-none" style={styles.jumpToLatest}>
            <Pressable
              accessibilityLabel="回到底部"
              accessibilityRole="button"
              onPress={() =>
                listRef.current?.scrollToOffset({ offset: 0, animated: true })
              }
              style={({ pressed }) => [
                styles.jumpToLatestButton,
                {
                  backgroundColor: theme.fillSecondary,
                  borderColor: theme.border,
                  opacity: pressed ? 0.7 : 1,
                },
              ]}
            >
              <ArrowDown color={theme.textSecondary} size={18} />
            </Pressable>
          </View>
        ) : null}

        {running ? (
          <View style={[styles.runningBar, { borderTopColor: theme.border }]}>
            <ActivityIndicator size="small" color={theme.textTertiary} />
            <Text style={{ color: theme.textTertiary, fontSize: 12 }}>
              {/* 工时由消息折叠头承担（「工作中 N 秒」），这里只说明「现在在跑什么」，
                  否则同一个数字会在屏幕上出现两次。重试期间仍优先显示重试文案：
                  429 退避最长 60s、断流恢复也可能等很久，只显示活动会让用户以为卡死。 */}
              {stream.retrying ?? liveActivityLabel(stream.parts) ?? '工作中'}
            </Text>
          </View>
        ) : null}

        {isDraft ? (
          <View style={styles.modelBar}>
            <Pressable
              accessibilityLabel="选择项目"
              onPress={() => setProjectSheetOpen(true)}
              style={({ pressed }) => [
                styles.modelChip,
                {
                  borderColor: theme.border,
                  backgroundColor: theme.fillSecondary,
                  opacity: pressed ? 0.7 : 1,
                },
              ]}
            >
              <Folder color={theme.textSecondary} size={12} />
              <Text
                numberOfLines={1}
                style={{ color: theme.textSecondary, fontSize: 12, flexShrink: 1 }}
              >
                项目：{draftProjectName}
              </Text>
              <ChevronDown color={theme.textTertiary} size={12} />
            </Pressable>
            {draftRepoIsGit ? (
              <Pressable
                accessibilityRole="switch"
                accessibilityState={{ checked: draftWorktree }}
                accessibilityLabel={
                  draftWorktree ? '取消在新 worktree 中运行' : '在新 worktree 中运行'
                }
                onPress={() => setDraftWorktree((value) => !value)}
                disabled={sending}
                style={({ pressed }) => [
                  styles.modelChip,
                  {
                    borderColor: draftWorktree ? theme.primary : theme.border,
                    backgroundColor: theme.fillSecondary,
                    opacity: sending ? 0.5 : pressed ? 0.7 : 1,
                  },
                ]}
              >
                <FolderGit2
                  color={draftWorktree ? theme.primary : theme.textSecondary}
                  size={12}
                />
                <Text
                  style={{
                    color: draftWorktree ? theme.primary : theme.textSecondary,
                    fontSize: 12,
                  }}
                >
                  worktree
                </Text>
              </Pressable>
            ) : null}
            {creatingWorktree ? (
              <View style={{ flexDirection: 'row', alignItems: 'center', gap: 6 }}>
                <ActivityIndicator size="small" color={theme.textTertiary} />
                <Text style={{ color: theme.textTertiary, fontSize: 12 }}>
                  正在创建 worktree…
                </Text>
              </View>
            ) : null}
          </View>
        ) : null}

        {readOnly ? (
          // 只读详情（子智能体执行记录）：隐藏整个输入区，换成一句说明。
          // 不渲染禁用态输入框——那会让用户反复尝试点击，以为是自己点错了。
          <View style={[styles.readOnlyBar, { borderTopColor: theme.border }]}>
            <Users color={theme.textTertiary} size={14} />
            <Text style={{ color: theme.textSecondary, fontSize: 12, flex: 1 }}>
              这是子智能体的执行记录，仅供回看。
            </Text>
          </View>
        ) : (
        <View
          style={[
            styles.composer,
            { paddingLeft: composerGutter, paddingRight: composerGutter },
          ]}
        >
          {showStatusRow ? (
            <ScrollView
              horizontal
              showsHorizontalScrollIndicator={false}
              // ScrollView 默认 flexGrow:1，这里只占一行胶囊的高度。
              style={styles.statusScroll}
              contentContainerStyle={styles.statusRow}
            >
              {queue?.items.length || queue?.paused ? (
                <ComposerStatusChip
                  label="排队消息"
                  theme={theme}
                  onPress={() => setQueueOpen(true)}
                >
                  <Clock color={queue?.paused ? theme.warning : theme.textTertiary} size={13} />
                  <Text
                    style={{
                      color: queue?.paused ? theme.warning : theme.textSecondary,
                      fontSize: 12,
                    }}
                  >
                    {queue?.paused
                      ? `队列已暂停 · ${queue?.items.length ?? 0} 条`
                      : `已排队 ${queue?.items.length ?? 0} 条`}
                  </Text>
                </ComposerStatusChip>
              ) : null}

              {planEnabled || hasPendingPlan ? (
                <ComposerStatusChip
                  label={hasPendingPlan ? '计划待确认' : '取消计划模式'}
                  theme={theme}
                  onPress={() => {
                    // 待审批时保留计划态，由下方方案卡处理；非待审时点胶囊即取消。
                    if (!hasPendingPlan) togglePlan();
                  }}
                >
                  <Lightbulb
                    color={hasPendingPlan ? theme.warning : theme.textSecondary}
                    size={13}
                  />
                  <Text
                    style={{
                      color: hasPendingPlan ? theme.warning : theme.textSecondary,
                      fontSize: 12,
                    }}
                  >
                    {hasPendingPlan ? '计划待确认' : '计划'}
                  </Text>
                </ComposerStatusChip>
              ) : null}

              {statusTodos ? (
                <ComposerStatusChip
                  label="待办事项"
                  theme={theme}
                  onPress={() => setStatusSheet('todos')}
                >
                  <ListTodo color={theme.textTertiary} size={13} />
                  <Text style={{ color: theme.textSecondary, fontSize: 12 }}>
                    处理中 {statusTodos.done}/{statusTodos.total}
                  </Text>
                </ComposerStatusChip>
              ) : null}

              {statusChanges ? (
                <ComposerStatusChip
                  label="本轮文件变更"
                  theme={theme}
                  onPress={() => setStatusSheet('changes')}
                >
                  <FileDiff color={theme.textTertiary} size={13} />
                  <Text style={{ color: theme.textSecondary, fontSize: 12 }}>
                    {statusChanges.count} 个文件变更
                  </Text>
                  <Text style={{ color: theme.success, fontSize: 12 }}>+{statusChanges.added}</Text>
                  <Text style={{ color: theme.error, fontSize: 12 }}>-{statusChanges.removed}</Text>
                </ComposerStatusChip>
              ) : null}

              {subagentCapsuleView ? (
                <ComposerStatusChip
                  label="子智能体"
                  theme={theme}
                  onPress={() => setStatusSheet('subagents')}
                >
                  <Users color={theme.textTertiary} size={13} />
                  <Text style={{ color: theme.textSecondary, fontSize: 12 }}>
                    {subagentChipText(subagentCapsuleView)}
                  </Text>
                </ComposerStatusChip>
              ) : null}

              {!readOnly && backgroundTasks.length ? (
                <ComposerStatusChip
                  label="后台任务"
                  theme={theme}
                  onPress={() => {
                    // 只有一条任务时直接进详情：桌面上点胶囊也是直接看输出。
                    setBackgroundTaskInitialId(
                      backgroundTasks.length === 1 ? backgroundTasks[0].id : '',
                    );
                    setBackgroundTaskSheetOpen(true);
                  }}
                >
                  <Terminal color={theme.textTertiary} size={13} />
                  <Text style={{ color: theme.textSecondary, fontSize: 12 }}>
                    {backgroundRunningCount > 0
                      ? `${backgroundRunningCount} 个后台任务运行中`
                      : `后台任务 ${backgroundTasks.length}`}
                  </Text>
                </ComposerStatusChip>
              ) : null}
            </ScrollView>
          ) : null}

          {!composerPanelVisible && draftTokenSpans.length ? (
            <ScrollView
              horizontal
              showsHorizontalScrollIndicator={false}
              style={styles.tokenScroll}
              contentContainerStyle={styles.tokenRow}
            >
              {draftTokenSpans.map((span, index) => {
                const color = composerTokenColor(span.kind, theme);
                return (
                  <View
                    key={`${span.start}:${span.end}:${index}`}
                    style={[styles.tokenChip, { borderColor: color }]}
                  >
                    <Text style={{ color, fontSize: 11 }}>
                      {draft.slice(span.start, span.end)}
                    </Text>
                  </View>
                );
              })}
            </ScrollView>
          ) : null}

          {composerPanelVisible && composerToken ? (
            <ComposerPanel
              kind={composerToken.kind}
              query={composerToken.query}
              sections={composerSections}
              theme={theme}
              loading={composerPanelLoading}
              error={composerPanelError}
              onSelect={selectComposerRow}
              onDismiss={() => setComposerDismissed(composerDismissedSignature)}
            />
          ) : null}

          {contextBusy ? (
            <View style={styles.contextBusyRow}>
              <ActivityIndicator size="small" color={theme.textTertiary} />
              <Text style={{ color: theme.textTertiary, fontSize: 12 }}>
                {contextBusy === 'compact' ? '正在压缩上下文…' : '正在清空上下文…'}
              </Text>
            </View>
          ) : null}

          <View style={[styles.composerCard, { backgroundColor: theme.container, borderColor: theme.border }]}>
            {attachments.length || uploading ? (
              <ScrollView
                horizontal
                showsHorizontalScrollIndicator={false}
                // ScrollView 默认 flexGrow:1，会把卡片内部撑开；附件行按内容收缩。
                style={styles.attachmentScroll}
                contentContainerStyle={styles.attachmentRow}
              >
                {attachments.map((a) => (
                  <View
                    key={a.id}
                    style={[
                      styles.attachmentChip,
                      { backgroundColor: theme.fillSecondary, borderColor: theme.border },
                    ]}
                  >
                    {a.mimeType.startsWith('image/') ? (
                      <ImageIcon color={theme.textTertiary} size={13} />
                    ) : (
                      <FileText color={theme.textTertiary} size={13} />
                    )}
                    <Text numberOfLines={1} style={{ color: theme.textSecondary, fontSize: 12, maxWidth: 180 }}>
                      {a.name}
                    </Text>
                    <Pressable accessibilityLabel="移除附件" onPress={() => removeAttachment(a.id)} hitSlop={8}>
                      <X color={theme.textTertiary} size={13} />
                    </Pressable>
                  </View>
                ))}
                {uploading ? (
                  <View
                    style={[
                      styles.attachmentChip,
                      { backgroundColor: theme.fillSecondary, borderColor: theme.border },
                    ]}
                  >
                    <ActivityIndicator size="small" color={theme.textTertiary} />
                    <Text style={{ color: theme.textTertiary, fontSize: 12 }}>上传中…</Text>
                  </View>
                ) : null}
              </ScrollView>
            ) : null}

            <TextInput
              value={draft}
              onChangeText={onChangeDraft}
              onSelectionChange={onSelectionChange}
              selection={selectionOverride ?? undefined}
              selectionColor={theme.link}
              cursorColor={theme.text}
              placeholder="发消息给 CoFellow…"
              placeholderTextColor={theme.textTertiary}
              multiline
              style={[styles.composerInput, { color: theme.text }]}
            />

            {/* 底部工具栏：左侧 ＋/审批权限，右侧 上下文/模型/主按钮（桌面同款） */}
            <View style={styles.composerToolbar}>
              <Pressable
                accessibilityLabel="添加附件"
                onPress={() => void pickAttachments()}
                disabled={uploading || sending || contextBusy !== null}
                style={({ pressed }) => [
                  styles.toolButton,
                  {
                    opacity: uploading || sending || contextBusy ? 0.4 : pressed ? 0.6 : 1,
                  },
                ]}
              >
                {uploading ? (
                  <ActivityIndicator size="small" color={theme.textTertiary} />
                ) : (
                  <Plus color={theme.textSecondary} size={19} />
                )}
              </Pressable>

              {/* 草稿会话还没有 ID，知识库启用是会话级设置、无处可写，故不显示入口。 */}
              {isDraft ? null : (
                <Pressable
                  accessibilityLabel={
                    enabledKnowledgeIds.length > 0
                      ? `知识库：已启用 ${enabledKnowledgeIds.length} 个`
                      : '知识库'
                  }
                  onPress={openKnowledgeSheet}
                  style={({ pressed }) => [
                    styles.toolButton,
                    pressed && { backgroundColor: theme.fillSecondary },
                  ]}
                >
                  <BookOpen
                    color={enabledKnowledgeIds.length > 0 ? theme.link : theme.textSecondary}
                    size={18}
                  />
                </Pressable>
              )}

              <Pressable
                accessibilityLabel={`审批权限：${permissionOption.label}`}
                onPress={() => setModeSheetOpen(true)}
                style={({ pressed }) => [
                  styles.toolButton,
                  pressed && { backgroundColor: theme.fillSecondary },
                ]}
              >
                <PermissionIcon mode={permissionMode} color={permissionColor} size={18} />
              </Pressable>

              <View style={styles.flex} />

              <Pressable
                accessibilityLabel="上下文容量"
                onPress={() => setContextSheetOpen(true)}
                style={({ pressed }) => [
                  styles.toolButton,
                  pressed && { backgroundColor: theme.fillSecondary },
                ]}
              >
                <ContextRing pct={contextUsage.pct} used={contextUsage.used} theme={theme} />
              </Pressable>

              <Pressable
                accessibilityLabel="选择模型"
                onPress={() => {
                  setModelSheetOpen(true);
                  // 会话模型可能被桌面改过：打开面板时同时校准快照与目录。
                  if (!isDraft) void load();
                  void loadModels();
                }}
                style={({ pressed }) => [
                  styles.toolChip,
                  {
                    borderColor: theme.border,
                    backgroundColor: theme.fillSecondary,
                    opacity: pressed ? 0.7 : 1,
                  },
                ]}
              >
                <Cpu color={theme.textSecondary} size={12} />
                <Text
                  numberOfLines={1}
                  style={{ color: theme.text, fontSize: 12, flexShrink: 1 }}
                >
                  {chipLabel}
                  {chipReasoning ? ` · ${chipReasoning}` : ''}
                </Text>
                <ChevronDown color={theme.textTertiary} size={12} />
              </Pressable>

              {/* 主按钮：空闲=发送，运行中=停止，运行中有输入=按「运行中发送方式」发送/插话 */}
              <Pressable
                accessibilityLabel={primaryActionLabel}
                accessibilityHint={canStopByLongPress ? '长按可停止当前轮次' : undefined}
                onPress={() => {
                  if (primaryAction === 'stop') void interrupt();
                  else if (primaryAction === 'steer') void steerNow();
                  else void send();
                }}
                onLongPress={canStopByLongPress ? () => void interrupt() : undefined}
                disabled={primaryDisabled}
                style={({ pressed }) => [
                  styles.primaryButton,
                  {
                    backgroundColor: primaryAction === 'stop' ? theme.error : theme.primary,
                    opacity: primaryDisabled ? 0.35 : pressed ? 0.8 : 1,
                  },
                ]}
              >
                {primaryAction === 'stop' ? (
                  <Square color={theme.onPrimary} size={14} />
                ) : primaryAction === 'steer' ? (
                  <Zap color={theme.onPrimary} size={17} />
                ) : (
                  <Send color={theme.onPrimary} size={17} />
                )}
              </Pressable>
            </View>
          </View>
        </View>
        )}
      </KeyboardAvoidingView>

      <ModelSheet
        visible={modelSheetOpen}
        onClose={() => setModelSheetOpen(false)}
        theme={theme}
        models={models}
        loading={modelLoading}
        error={modelError}
        current={{
          providerId: currentProviderId,
          modelId: currentModelId,
          reasoningLevel: currentLevel,
        }}
        running={running}
        busy={modelBusy}
        onSelectModel={(item) => void selectModel(item)}
        onSelectLevel={(level) => void selectLevel(level)}
      />

      <KnowledgeSheet
        visible={knowledgeSheetOpen}
        theme={theme}
        bases={knowledgeBases}
        loading={knowledgeLoading}
        error={knowledgeError}
        enabled={enabledKnowledgeIds}
        busy={knowledgeBusy || isDraft}
        onToggle={(baseId) => void toggleKnowledgeBase(baseId)}
        onClose={() => setKnowledgeSheetOpen(false)}
        onManage={() => {
          setKnowledgeSheetOpen(false);
          router.push('/settings/knowledge');
        }}
      />

      <MenuSheet
        visible={modeSheetOpen}
        title="审批权限"
        actions={permissionActions}
        theme={theme}
        onClose={() => setModeSheetOpen(false)}
        onSelect={(key) => selectModeAction(key)}
      />

      <BackgroundTaskSheet
        visible={backgroundTaskSheetOpen}
        sessionId={id ?? ''}
        tasks={backgroundTasks}
        initialTaskId={backgroundTaskInitialId}
        theme={theme}
        onClose={() => setBackgroundTaskSheetOpen(false)}
        onRefresh={() => void refreshBackgroundTasks()}
      />

      <InfoSheet
        visible={contextSheetOpen}
        title="上下文容量"
        theme={theme}
        onClose={() => setContextSheetOpen(false)}
      >
        <View style={{ gap: 12 }}>
          <View style={styles.contextHead}>
            <Text style={{ color: theme.textSecondary, fontSize: 13, flex: 1 }}>已用</Text>
            <Text style={{ color: theme.text, fontSize: 15, fontWeight: '600' }}>
              {formatTokenCount(contextUsage.used)}
              {contextUsage.window > 0 ? ` / ${formatTokenCount(contextUsage.window)}` : ''}
            </Text>
            {contextUsage.window > 0 ? (
              <Text style={{ color: theme.textTertiary, fontSize: 12, marginLeft: 8 }}>
                {contextUsage.pct.toFixed(1)}%
              </Text>
            ) : null}
          </View>

          {contextUsage.window > 0 ? (
            <View style={[styles.contextTrack, { backgroundColor: theme.fillSecondary }]}>
              <View
                style={{
                  width: `${Math.min(100, contextUsage.pct)}%`,
                  height: 6,
                  borderRadius: 3,
                  backgroundColor: contextUsage.pct >= 80 ? theme.warning : theme.primary,
                }}
              />
            </View>
          ) : null}

          {contextUsage.used <= 0 ? (
            <Text style={{ color: theme.textTertiary, fontSize: 12, lineHeight: 18 }}>
              当前会话还没有上下文用量。窗口来自当前模型目录，不做估算。
            </Text>
          ) : null}

          {contextRows.length ? (
            <View style={{ gap: 6 }}>
              {contextRows.map((row) => {
                const pct =
                  contextBreakdownTotal > 0 ? (row.value / contextBreakdownTotal) * 100 : 0;
                return (
                  <View key={row.key} style={styles.contextRow}>
                    <View style={[styles.contextDot, { backgroundColor: theme.textTertiary }]} />
                    <Text style={{ color: theme.textSecondary, fontSize: 13, flex: 1 }}>
                      {row.label}
                    </Text>
                    <Text style={{ color: theme.textTertiary, fontSize: 12 }}>
                      {formatTokenCount(row.value)} · {pct.toFixed(0)}%
                    </Text>
                  </View>
                );
              })}
            </View>
          ) : null}

          <Text style={{ color: theme.textTertiary, fontSize: 11, lineHeight: 16 }}>
            「已用」随每次模型调用实时更新（取该步真实发送的输入 token）；来源拆分是字符估算，用于判断谁在吃上下文。
          </Text>
        </View>
      </InfoSheet>

      <InfoSheet
        visible={statusSheet != null}
        title={
          statusSheet === 'todos'
            ? '待办事项'
            : statusSheet === 'changes'
              ? '本轮文件变更'
              : '子智能体'
        }
        theme={theme}
        onClose={() => setStatusSheet(null)}
      >
        {statusSheet === 'todos' && statusTodos ? (
          <View style={{ gap: 10 }}>
            <Text style={{ color: theme.textSecondary, fontSize: 12 }}>
              已完成 {statusTodos.done}/{statusTodos.total}
            </Text>
            {statusTodos.items.map((item, index) => {
              const done = item.status === 'completed';
              const active = item.status === 'in_progress' || item.status === 'inProgress';
              return (
                <View key={`${index}-${item.content}`} style={styles.contextRow}>
                  <View
                    style={[
                      styles.todoDot,
                      {
                        borderColor: done ? theme.success : active ? theme.primary : theme.border,
                        backgroundColor: done ? theme.success : 'transparent',
                      },
                    ]}
                  />
                  <Text
                    style={{
                      color: done ? theme.textTertiary : theme.text,
                      fontSize: 13,
                      flex: 1,
                    }}
                  >
                    {item.content}
                  </Text>
                  <Text
                    style={{
                      color: active ? theme.primary : theme.textTertiary,
                      fontSize: 11,
                    }}
                  >
                    {done ? '完成' : active ? '进行中' : '待办'}
                  </Text>
                </View>
              );
            })}
          </View>
        ) : null}

        {statusSheet === 'changes' && statusChanges ? (
          <View style={{ gap: 10 }}>
            <View style={styles.contextHead}>
              <Text style={{ color: theme.textSecondary, fontSize: 12, flex: 1 }}>
                {statusChanges.count} 个文件
              </Text>
              <Text style={{ color: theme.success, fontSize: 12 }}>+{statusChanges.added}</Text>
              <Text style={{ color: theme.error, fontSize: 12, marginLeft: 8 }}>
                -{statusChanges.removed}
              </Text>
            </View>
            {statusChanges.files.map((file) => (
              <Pressable
                key={file.path}
                accessibilityLabel={`查看 ${file.path} 的 diff`}
                onPress={() => {
                  setStatusSheet(null);
                  setFileViewer({ path: file.path, tab: 'diff' });
                }}
                style={({ pressed }) => [
                  styles.contextRow,
                  { opacity: pressed ? 0.7 : 1 },
                ]}
              >
                <FileDiff color={theme.textTertiary} size={13} />
                <Text
                  numberOfLines={1}
                  style={{ color: theme.text, fontSize: 12, flex: 1 }}
                >
                  {file.path}
                </Text>
                <Text style={{ color: theme.success, fontSize: 12 }}>+{file.added}</Text>
                <Text style={{ color: theme.error, fontSize: 12 }}>-{file.removed}</Text>
                <Text style={{ color: theme.link, fontSize: 11 }}>Diff</Text>
              </Pressable>
            ))}
          </View>
        ) : null}

        {statusSheet === 'subagents' ? (
          <View style={{ gap: 10 }}>
            {subagentCapsuleView ? (
              <>
                {/* 摘要行与待办/文件变更面板同款：总数在左，运行中状态在右。 */}
                <View style={styles.contextHead}>
                  <Text style={{ color: theme.textSecondary, fontSize: 12, flex: 1 }}>
                    {subagentCapsuleView.total} 个子智能体
                  </Text>
                  {subagentCapsuleView.running > 0 ? (
                    <Text style={{ color: theme.primary, fontSize: 12 }}>
                      {subagentCapsuleView.running} 运行中
                    </Text>
                  ) : null}
                </View>
                {subagentCapsuleView.items.map((item) => (
                  <Pressable
                    key={item.key}
                    accessibilityLabel={`查看子智能体 ${item.title}`}
                    disabled={!item.childSessionId}
                    onPress={() => {
                      if (!item.childSessionId) return;
                      setStatusSheet(null);
                      // 全屏只读详情：复用聊天页的渲染（Markdown/工具卡/折叠思考），
                      // 只是隐藏输入区并跳过所有交互入口。
                      router.push(
                        `/chat/${encodeURIComponent(item.childSessionId)}?readOnly=1` as never,
                      );
                    }}
                    style={({ pressed }) => [
                      styles.contextRow,
                      { opacity: pressed ? 0.7 : 1 },
                    ]}
                  >
                    <Users color={theme.textTertiary} size={13} />
                    <View style={{ flex: 1, minWidth: 0 }}>
                      <Text numberOfLines={1} style={{ color: theme.text, fontSize: 12 }}>
                        {item.title}
                      </Text>
                      {item.summary ? (
                        <Text
                          numberOfLines={1}
                          style={{ color: theme.textTertiary, fontSize: 11 }}
                        >
                          {item.summary}
                        </Text>
                      ) : null}
                    </View>
                    <Text
                      style={{
                        color: item.running ? theme.primary : theme.textTertiary,
                        fontSize: 11,
                      }}
                    >
                      {item.statusText}
                    </Text>
                    {item.childSessionId ? (
                      <Text style={{ color: theme.link, fontSize: 11 }}>查看</Text>
                    ) : null}
                  </Pressable>
                ))}
              </>
            ) : (
              <Text style={{ color: theme.textSecondary, fontSize: 12 }}>
                本轮还没有子智能体。
              </Text>
            )}
          </View>
        ) : null}
      </InfoSheet>

      <InfoSheet
        visible={queueOpen}
        title={`排队消息${queue?.items.length ? ` · ${queue.items.length}` : ''}`}
        theme={theme}
        onClose={() => setQueueOpen(false)}
      >
        <View style={{ gap: 12, paddingHorizontal: 16, paddingBottom: 8 }}>
          {queue?.paused ? (
            <View
              style={{
                gap: 8,
                padding: 10,
                borderRadius: 10,
                borderWidth: StyleSheet.hairlineWidth,
                borderColor: theme.warning,
                backgroundColor: theme.fillSecondary,
              }}
            >
              <Text style={{ color: theme.warning, fontSize: 12 }}>
                队列已暂停：点过停止后，排队的消息不会自动发送。
              </Text>
              <SecondaryButton
                label={queueBusy === 'resume' ? '恢复中…' : '继续队列'}
                disabled={queueBusy != null}
                theme={theme}
                onPress={() => void resumeQueue()}
              />
            </View>
          ) : null}

          {queue?.items.length ? (
            queue.items.map((item, index) => (
              <View
                key={item.ref}
                style={{
                  gap: 6,
                  paddingBottom: 10,
                  borderBottomWidth: StyleSheet.hairlineWidth,
                  borderBottomColor: theme.border,
                }}
              >
                <Text style={{ color: theme.text, fontSize: 13, lineHeight: 19 }}>
                  {index + 1}. {item.displayText || '[附件]'}
                </Text>
                {item.attachments?.length ? (
                  <Text numberOfLines={1} style={{ color: theme.textTertiary, fontSize: 11 }}>
                    附件：{item.attachments.join(', ')}
                  </Text>
                ) : null}
                {item.held ? (
                  <Text style={{ color: theme.warning, fontSize: 11 }}>
                    另一端正编辑这条消息，暂不可操作
                  </Text>
                ) : null}
                <View style={{ flexDirection: 'row', gap: 16 }}>
                  <Pressable
                    accessibilityLabel="立即发送"
                    disabled={queueBusy != null || item.held}
                    onPress={() => void sendQueuedNow(item.ref)}
                    hitSlop={6}
                  >
                    <Text
                      style={{
                        color: queueBusy != null || item.held ? theme.textTertiary : theme.primary,
                        fontSize: 12,
                      }}
                    >
                      立即发送
                    </Text>
                  </Pressable>
                  <Pressable
                    accessibilityLabel="删除排队消息"
                    disabled={queueBusy != null || item.held}
                    onPress={() => void removeQueued(item.ref)}
                    hitSlop={6}
                  >
                    <Text
                      style={{
                        color: queueBusy != null || item.held ? theme.textTertiary : theme.error,
                        fontSize: 12,
                      }}
                    >
                      删除
                    </Text>
                  </Pressable>
                </View>
              </View>
            ))
          ) : (
            <Text style={{ color: theme.textTertiary, fontSize: 13 }}>没有排队消息</Text>
          )}
        </View>
      </InfoSheet>

      <GitGraphSheet
        visible={gitGraphOpen}
        client={client}
        workspacePath={snap?.session?.workspacePath}
        theme={theme}
        onClose={() => setGitGraphOpen(false)}
      />

      <ProjectSheet
        visible={projectSheetOpen}
        onClose={() => setProjectSheetOpen(false)}
        theme={theme}
        projects={projectOptions}
        selectedId={draftProjectId}
        onSelect={(projectId) => {
          setDraftProjectId(projectId);
          setProjectSheetOpen(false);
        }}
      />

      <PromptSheet
        visible={editingRow != null}
        title="编辑消息"
        initial={editingRow?.text ?? ''}
        theme={theme}
        onCancel={() => setEditingRow(null)}
        onSubmit={(text) => void submitEdit(text)}
      />

      <FileViewer
        visible={fileViewer != null}
        sessionId={snap?.session?.id ?? id}
        path={fileViewer?.path ?? ''}
        initialTab={fileViewer?.tab ?? 'file'}
        theme={theme}
        onClose={() => setFileViewer(null)}
      />

      <ImageViewer
        visible={previewImage != null}
        uri={previewImage?.uri ?? ''}
        title={previewImage?.title}
        theme={theme}
        onClose={() => setPreviewImage(null)}
      />
    </SafeAreaView>
  );
}

/** normalizeQueue 兼容旧桌面没有队列接口时返回的快照（没有 items 字段）。 */
function normalizeQueue(next: QueueResponse | null | undefined): QueueResponse {
  return {
    items: Array.isArray(next?.items) ? next.items : [],
    paused: Boolean(next?.paused),
  };
}

function sameComposerToken(a: ComposerToken | null, b: ComposerToken | null): boolean {  if (a === b) return true;
  if (!a || !b) return false;
  return a.kind === b.kind && a.query === b.query && a.start === b.start && a.caret === b.caret;
}

function composerSignature(token: ComposerToken): string {
  return `${token.kind}:${token.query}`;
}

function composerTokenColor(kind: ComposerToken['kind'], theme: Theme): string {
  switch (kind) {
    case 'slash':
    case 'skill':
      return theme.purple;
    case 'session':
      return theme.cyan;
    default:
      return theme.link;
  }
}

/** 用户气泡里的 @/ / $ / # 高亮；输入框受 TextInput 限制，用胶囊代替。 */
function HighlightedPromptText({
  text,
  theme,
  fontSize,
}: {
  text: string;
  theme: Theme;
  fontSize: number;
}) {
  const spans = useMemo(() => scanTokens(text), [text]);
  const style = {
    color: theme.text,
    fontSize,
    lineHeight: Math.round(fontSize * 1.47),
  };
  if (spans.length === 0) {
    return (
      <Text selectable style={style}>
        {text}
      </Text>
    );
  }

  const parts: ReactNode[] = [];
  let cursor = 0;
  spans.forEach((span, index) => {
    if (span.start > cursor) parts.push(text.slice(cursor, span.start));
    parts.push(
      <Text
        key={`token-${index}`}
        style={{ color: composerTokenColor(span.kind, theme), fontWeight: '600' }}
      >
        {text.slice(span.start, span.end)}
      </Text>,
    );
    cursor = span.end;
  });
  if (cursor < text.length) parts.push(text.slice(cursor));
  // selectable：长按用户自己的提问也能选中复制（与助手正文一致）。
  return (
    <Text selectable style={style}>
      {parts}
    </Text>
  );
}

/**
 * 用户气泡正文：超长内容默认折叠，底部给「展开全部」。
 *
 * 为什么用户气泡要折叠：用户常把整段日志/堆栈粘进来发送，一条消息就能
 * 占满整屏，往回翻上下文时无从下手。阈值见 collapseUserText（12 逻辑行）——
 * 低于它的普通提问完全不受影响。
 *
 * 折叠态用行数截断而非 maxHeight：后者会在视觉行中间切开，底部露出半行字的
 * 残影。展开态不记忆，切走再回来恢复默认折叠（与桌面一致）。
 */
function CollapsibleUserText({
  text,
  theme,
  fontSize,
}: {
  text: string;
  theme: Theme;
  fontSize: number;
}) {
  const [open, setOpen] = useState(false);
  const collapsed = useMemo(() => collapseUserText(text), [text]);
  if (!collapsed) {
    return <HighlightedPromptText text={text} theme={theme} fontSize={fontSize} />;
  }
  return (
    <View>
      <HighlightedPromptText
        text={open ? text : collapsed.preview}
        theme={theme}
        fontSize={fontSize}
      />
      <Pressable
        accessibilityRole="button"
        accessibilityLabel={open ? '收起' : '展开全部'}
        onPress={() => setOpen((v) => !v)}
        style={({ pressed }) => [
          styles.userTextToggle,
          { opacity: pressed ? 0.6 : 1 },
        ]}
      >
        <Text style={{ color: theme.textSecondary, fontSize: 12 }}>
          {open ? '收起' : `展开全部（共 ${userTextSizeLabel(text.length)}）`}
        </Text>
      </Pressable>
    </View>
  );
}

/** 单行渲染：历史行与流式行共用。React.memo 让流式增量只重画活动行。 */const HistoryRowView = memo(function HistoryRowView({
  row,
  theme,
  busy,
  liveElapsedMs,
  sessionId,
  isLastAssistant,
  onCopy,
  onEdit,
  onDelete,
  onFork,
  onRetry,
  onPreviewImage,
  onOpenFile,
}: {
  row: HistoryRow;
  theme: Theme;
  busy: boolean;
  liveElapsedMs: number;
  sessionId: string;
  isLastAssistant: boolean;
  onCopy: (row: HistoryRow) => void;
  onEdit: (row: HistoryRow) => void;
  onDelete: (row: HistoryRow) => void;
  onFork: (row: HistoryRow) => void;
  onRetry: () => void;
  onPreviewImage: (uri: string, title: string) => void;
  onOpenFile: (path: string, tab?: FileViewerTab) => void;
}) {
  // 用户气泡与助手正文用同一档字号：阅读时两者不该一大一小。
  const chatFontSize = usePreferencesStore((s) => s.chatFontSize);

  // 压缩提示：不占气泡，一行细线 + 居中说明；started 时带 spinner。
  if (row.kind === 'notice') {
    return (
      <View style={styles.noticeRow}>
        <View style={[styles.noticeLine, { backgroundColor: theme.border }]} />
        {row.status === 'started' ? (
          <ActivityIndicator size="small" color={theme.textTertiary} />
        ) : null}
        <Text style={[styles.noticeText, { color: theme.textTertiary }]}>{row.text}</Text>
        <View style={[styles.noticeLine, { backgroundColor: theme.border }]} />
      </View>
    );
  }

  if (row.kind === 'user') {
    // 跨会话消息（伙伴派活 / 委派回报）左对齐并加一行来源标签：
    // 右对齐在本页面的语义就是「这是我说的话」，伙伴派来的任务沿用它会被误认
    // （docs/kernel/cross-session-message-origin-spec.md §5.3 的降级要求）。
    const fromElsewhere = Boolean(row.origin);
    return (
      <View style={[styles.userRow, fromElsewhere ? styles.userRowOrigin : null]}>
        {fromElsewhere ? (
          <View style={styles.originHead}>
            <Text
              style={[styles.originName, { color: theme.text }]}
              numberOfLines={1}
            >
              {originLabel(row.origin)}
            </Text>
            <Text style={[styles.originHint, { color: theme.textTertiary }]} numberOfLines={1}>
              {originHint(row.origin)}
            </Text>
          </View>
        ) : null}
        <View style={[styles.userBubble, { backgroundColor: theme.fillSecondary }]}>
          {row.attachments?.length ? (
            <AttachmentGrid
              attachments={row.attachments}
              theme={theme}
              onPreview={onPreviewImage}
            />
          ) : null}
          {row.text ? (
            <CollapsibleUserText
              text={row.text}
              theme={theme}
              fontSize={chatFontSize}
            />
          ) : null}
          {row.steered ? (
            <Text style={{ color: theme.warning, fontSize: 11 }}>插话 · 当前轮次内生效</Text>
          ) : null}
        </View>
        {row.sourceIndex != null ? (
          <View style={[styles.actions, fromElsewhere ? styles.actionsLeft : styles.actionsRight]}>
            <MessageTime theme={theme} iso={row.createdAt} />
            <ActionButton label="复制" theme={theme} onPress={() => onCopy(row)}>
              <Copy color={theme.textTertiary} size={15} />
            </ActionButton>
            {/* 别人的话不能改也不能删：编辑/删除针对的是用户自己的请求。 */}
            {fromElsewhere ? null : (
              <>
                <ActionButton label="编辑" theme={theme} disabled={busy} onPress={() => onEdit(row)}>
                  <Pencil color={theme.textTertiary} size={15} />
                </ActionButton>
                <ActionButton label="删除" theme={theme} disabled={busy} onPress={() => onDelete(row)}>
                  <Trash2 color={theme.textTertiary} size={15} />
                </ActionButton>
              </>
            )}
          </View>
        ) : null}
      </View>
    );
  }

  // 流式活动行默认展开过程；落盘后自动收起（与桌面「已工作」折叠一致）。
  const [foldOpen, setFoldOpen] = useState(Boolean(row.streaming));
  useEffect(() => {
    if (!row.streaming) setFoldOpen(false);
  }, [row.streaming]);

  // 片段按真实到达顺序（思考 / 旁白 / 工具卡交错）；最后一段正文是常驻答案，
  // 画在折叠区外，其余片段留在折叠区里，顺序不再被重排成「思考在上工具在下」。
  const parts = rowParts(row);
  let answerIndex = -1;
  parts.forEach((part, index) => {
    if (part.kind === 'text') answerIndex = index;
  });
  const processParts = answerIndex >= 0 ? parts.filter((_, index) => index !== answerIndex) : parts;
  const answerPart = answerIndex >= 0 ? parts[answerIndex] : null;
  const answer = answerPart && answerPart.kind === 'text' ? answerPart.text : '';
  const answerCitations = answerPart && answerPart.kind === 'text' ? answerPart.citations : undefined;

  const hasProcess = processParts.length > 0;
  // 三级结构：连续思考/工具合并成「已执行 N 命令」组，正文与子智能体是边界。
  // 分组是纯函数派生，渲染层只按结果画，不再自己判断哪些工具能合并。
  const workItems = groupWorkParts(processParts);
  const duration = formatWorkDuration(row.durationMs);
  const liveDuration = formatWorkDuration(liveElapsedMs) || '不到 1 秒';
  const label = row.streaming
    ? `工作中 ${liveDuration}`
    : duration
      ? `已工作 ${duration}`
      : '过程';

  return (
    <View style={styles.assistantRow}>
      {hasProcess ? (
        <Pressable style={styles.foldHead} onPress={() => setFoldOpen((v) => !v)}>
          <Clock color={theme.textTertiary} size={13} />
          <Text style={{ color: theme.textTertiary, fontSize: 12 }}>{label}</Text>
          <ChevronDown
            color={theme.textTertiary}
            size={14}
            style={{ transform: [{ rotate: foldOpen ? '180deg' : '0deg' }] }}
          />
        </Pressable>
      ) : null}

      {hasProcess && foldOpen ? (
        <View style={styles.foldBody}>
          {workItems.map((item, itemIndex) =>
            item.kind === 'group' ? (
              <WorkGroup
                key={item.key}
                entries={item.entries}
                theme={theme}
                sessionId={sessionId}
                onPreviewImage={onPreviewImage}
                onOpenFile={onOpenFile}
                // 只有整轮尾组在运行中才显示实时摘要；前面的组已经闭合。
                running={Boolean(row.streaming) && itemIndex === workItems.length - 1}
              />
            ) : item.entry.part.kind === 'reasoning' ? (
              <ReasoningRow
                key={item.key}
                text={item.entry.part.text}
                theme={theme}
                // 只有「流式中且是最后一段」才是正在思考；思考后面出现工具/正文即已结束。
                streaming={Boolean(row.streaming) && item.entry.index === processParts.length - 1}
                durationMs={item.entry.part.durationMs}
              />
            ) : item.entry.part.kind === 'text' ? (
              <Markdown
                key={item.key}
                text={item.entry.part.text}
                citations={item.entry.part.citations}
                theme={theme}
              />
            ) : (
              <ToolSummaryRow
                key={item.key}
                tool={item.entry.part.tool}
                theme={theme}
                sessionId={sessionId}
                onPreviewImage={onPreviewImage}
                onOpenFile={onOpenFile}
              />
            ),
          )}
        </View>
      ) : null}

      {row.images?.length ? (
        <MessageImages images={row.images} theme={theme} onPreview={onPreviewImage} />
      ) : null}
      {answer ? <Markdown text={answer} citations={answerCitations} theme={theme} /> : null}
      {answer && !row.streaming ? <KnowledgeSources parts={parts} theme={theme} /> : null}

      {/* 合并行在流式期间不挂操作按钮：这一轮还没结束，按钮出现在中间会
          让人以为轮次已经收尾。轮末快照追平后 streaming 消失，按钮自然出现。 */}
      {row.sourceIndex != null && !row.streaming ? (
        <View style={[styles.actions, styles.actionsLeft]}>
          <ActionButton label="复制" theme={theme} onPress={() => onCopy(row)}>
            <Copy color={theme.textTertiary} size={15} />
          </ActionButton>
          {isLastAssistant && !busy ? (
            <ActionButton label="重试" theme={theme} onPress={onRetry}>
              <RotateCcw color={theme.textTertiary} size={15} />
            </ActionButton>
          ) : null}
          {row.endIndex != null ? (
            <ActionButton
              label="分支到新聊天"
              theme={theme}
              disabled={busy}
              onPress={() => onFork(row)}
            >
              <GitFork color={theme.textTertiary} size={15} />
            </ActionButton>
          ) : null}
          <ActionButton label="删除" theme={theme} disabled={busy} onPress={() => onDelete(row)}>
            <Trash2 color={theme.textTertiary} size={15} />
          </ActionButton>
          <MessageTime theme={theme} iso={row.createdAt} />
        </View>
      ) : null}
    </View>
  );
});

function ActionButton({
  label,
  theme,
  disabled,
  onPress,
  children,
}: {
  label: string;
  theme: Theme;
  disabled?: boolean;
  onPress: () => void;
  children: ReactNode;
}) {
  return (
    <Pressable
      accessibilityLabel={label}
      onPress={onPress}
      disabled={disabled}
      hitSlop={8}
      style={({ pressed }) => [
        styles.actionButton,
        { opacity: disabled ? 0.35 : pressed ? 0.6 : 1 },
      ]}
    >
      {children}
    </Pressable>
  );
}

/** 气泡下方的消息时间：格式对齐桌面，弱化到第三级文字色。 */
function MessageTime({ iso, theme }: { iso?: string; theme: Theme }) {
  const label = formatMessageTime(iso);
  if (!label) return null;
  return <Text style={[styles.actionTime, { color: theme.textTertiary }]}>{label}</Text>;
}

/** 审批权限图标：与桌面 availableModes 的图标一一对应。 */
function PermissionIcon({ mode, size, color }: { mode: string; size: number; color: string }) {
  if (mode === 'guarded') return <Shield color={color} size={size} />;
  if (mode === 'yolo') return <ShieldAlert color={color} size={size} />;
  return <Hand color={color} size={size} />;
}

/** 上下文占用圆环：used=0 时只剩底环，不伪造占用。 */
function ContextRing({ pct, used, theme }: { pct: number; used: number; theme: Theme }) {
  const size = 18;
  const stroke = 2;
  const r = (size - stroke) / 2;
  const c = 2 * Math.PI * r;
  const color = pct >= 80 ? theme.warning : theme.textSecondary;
  const clamped = Math.min(100, Math.max(0, pct));
  return (
    <Svg width={size} height={size}>
      <Circle cx={size / 2} cy={size / 2} r={r} stroke={theme.border} strokeWidth={stroke} fill="none" />
      <Circle
        cx={size / 2}
        cy={size / 2}
        r={r}
        stroke={used > 0 ? color : theme.border}
        strokeWidth={stroke}
        fill="none"
        strokeDasharray={`${c} ${c}`}
        strokeDashoffset={c * (1 - clamped / 100)}
        strokeLinecap="round"
        transform={`rotate(-90 ${size / 2} ${size / 2})`}
      />
    </Svg>
  );
}

/** 输入框上方的状态胶囊外壳（计划/待办/文件变更/子智能体共用）。 */
function ComposerStatusChip({
  label,
  theme,
  onPress,
  children,
}: {
  label: string;
  theme: Theme;
  onPress: () => void;
  children: ReactNode;
}) {
  return (
    <Pressable
      accessibilityLabel={label}
      onPress={onPress}
      style={({ pressed }) => [
        styles.statusChip,
        {
          backgroundColor: theme.fillSecondary,
          borderColor: theme.border,
          opacity: pressed ? 0.7 : 1,
        },
      ]}
    >
      {children}
    </Pressable>
  );
}

/** MessageImages 是消息里的图片缩略图；点击进入全屏预览。 */
function MessageImages({
  images,
  theme,
  onPreview,
}: {
  images: ContentImage[];
  theme: Theme;
  onPreview: (uri: string, title: string) => void;
}) {
  return (
    <View style={styles.messageImages}>
      {images.map((image, index) => (
        <Pressable
          key={`${index}:${image.uri.slice(0, 24)}`}
          accessibilityLabel={`预览图片 ${image.name ?? index + 1}`}
          onPress={() => onPreview(image.uri, image.name ?? `图片 ${index + 1}`)}
          style={[styles.messageImage, { borderColor: theme.border }]}
        >
          <Image source={{ uri: image.uri }} style={styles.messageImageInner} resizeMode="cover" />
        </Pressable>
      ))}
    </View>
  );
}

/** 用户气泡里的附件：图片直接显示缩略图，文件显示名称与类型。 */
function AttachmentGrid({
  attachments,
  theme,
  onPreview,
}: {
  attachments: MessageAttachment[];
  theme: Theme;
  onPreview: (uri: string, title: string) => void;
}) {
  return (
    <View style={styles.attachmentGrid}>
      {attachments.map((attachment, index) => {
        // 用户图片只认 dataUrl：uri 是桌面本地路径，手机无法读取；
        // 超过服务端内嵌上限的图片退化成文件卡，至少不显示破图。
        const uri = attachment.dataUrl;
        if (attachment.kind === 'image' && uri) {
          return (
            <Pressable
              key={`${index}-${attachment.name}`}
              accessibilityLabel={`查看图片 ${attachment.name}`}
              onPress={() => onPreview(uri, attachment.name)}
            >
              <Image source={{ uri }} style={styles.attachmentImage} resizeMode="cover" />
            </Pressable>
          );
        }
        return (
          <View
            key={`${index}-${attachment.name}`}
            style={[
              styles.attachmentFile,
              { borderColor: theme.border, backgroundColor: theme.container },
            ]}
          >
            <FileText color={theme.textTertiary} size={16} />
            <View style={{ flex: 1, minWidth: 0 }}>
              <Text numberOfLines={1} style={{ color: theme.text, fontSize: 12 }}>
                {attachment.name}
              </Text>
              {attachment.mimeType ? (
                <Text style={{ color: theme.textTertiary, fontSize: 10 }}>
                  {attachment.mimeType}
                </Text>
              ) : null}
            </View>
          </View>
        );
      })}
    </View>
  );
}


// ── 待处理交互卡（事件或快照提供，答复后立即移除） ───────────────────────────

/** pendingRank 对齐桌面的阻塞卡优先级：权限 → 提问 → 方案审批。 */
function pendingRank(pending: PendingInteraction): number {
  if (pending.kind === 'permission') return 0;
  if (pending.kind === 'question') return 1;
  return 2;
}

function PendingCard({
  pending,
  sessionId,
  theme,
  position,
  total,
  onAnswered,
}: {
  pending: PendingInteraction;
  sessionId: string;
  theme: Theme;
  position: number;
  total: number;
  onAnswered: () => void;
}) {
  const client = useAppStore((s) => s.client);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);

  if (!client) return null;

  const run = async (fn: () => Promise<void>) => {
    setBusy(true);
    setFailure(null);
    try {
      await fn();
      onAnswered();
    } catch (e) {
      setFailure(errText(e));
    } finally {
      setBusy(false);
    }
  };

  let body: ReactNode;
  if (pending.kind === 'question') {
    body = (
      <QuestionBody
        pending={pending}
        theme={theme}
        busy={busy}
        onSubmit={(answers) =>
          run(() => client.respondQuestion(sessionId, pending.requestId, answers))
        }
      />
    );
  } else if (pending.kind === 'plan.approval') {
    const plan = payloadStringOf(pending.payload, 'plan');
    body = (
      <PlanApprovalBody
        plan={plan}
        theme={theme}
        busy={busy}
        onStop={() => void client.interrupt(sessionId)}
        onSubmit={(approved, reason) =>
          void run(() => client.respondPlanApproval(sessionId, pending.requestId, approved, reason))
        }
      />
    );
  } else {
    const toolName = payloadStringOf(pending.payload, 'toolName');
    const reason = payloadStringOf(pending.payload, 'reason');
    const risk = payloadStringOf(pending.payload, 'risk');
    const input = payloadStringOf(pending.payload, 'input');
    body = (
      <View style={{ gap: 10 }}>
        <View style={{ flexDirection: 'row', alignItems: 'center', gap: 8 }}>
          <Text style={{ color: theme.text, fontSize: 14, fontWeight: '600' }}>
            需要授权{risk === 'dangerous' || risk === 'destructive' ? '（高风险）' : ''}
          </Text>
          {total > 1 ? (
            <Text style={{ color: theme.textTertiary, fontSize: 11 }}>
              {position}/{total}
            </Text>
          ) : null}
        </View>
        {toolName ? (
          <Text style={{ color: theme.textSecondary, fontSize: 13, fontFamily: MONO }}>
            {toolName}
          </Text>
        ) : null}
        {reason ? (
          <Text style={{ color: theme.textSecondary, fontSize: 13, lineHeight: 19 }}>{reason}</Text>
        ) : null}
        {input ? (
          <ScrollView
            style={{ maxHeight: 140 }}
            nestedScrollEnabled
            showsVerticalScrollIndicator={false}
          >
            <Text
              selectable
              style={{
                color: theme.textSecondary,
                fontSize: 11,
                lineHeight: 16,
                fontFamily: MONO,
                backgroundColor: theme.fillSecondary,
                borderRadius: 8,
                padding: 8,
              }}
            >
              {input}
            </Text>
          </ScrollView>
        ) : null}
        <View style={{ gap: 8 }}>
          <PrimaryButton
            label="允许执行"
            disabled={busy}
            theme={theme}
            onPress={() => void run(() => client.respondPermission(pending.requestId, true))}
          />
          <SecondaryButton
            label="本会话始终允许"
            disabled={busy}
            theme={theme}
            onPress={() => void run(() => client.respondPermission(pending.requestId, true, true))}
          />
          <SecondaryButton
            label="拒绝"
            disabled={busy}
            theme={theme}
            onPress={() => void run(() => client.respondPermission(pending.requestId, false))}
          />
        </View>
      </View>
    );
  }

  return (
    <View style={[styles.pendingCard, { backgroundColor: theme.container, borderColor: theme.border }]}>
      {body}
      {failure ? (
        <Text style={{ color: theme.error, fontSize: 12, lineHeight: 18 }}>{failure}</Text>
      ) : null}
    </View>
  );
}

/**
 * PlanApprovalBody 对齐 Web 端 PlanApprovalCard 的结构：
 * 标题+说明 → Markdown 方案正文 → 底部「停止 / 提出修改意见 / 批准执行」。
 * 拒绝时先展开输入框填修改意见，随拒绝一起提交给模型。
 */
function PlanApprovalBody({
  plan,
  theme,
  busy,
  onStop,
  onSubmit,
}: {
  plan: string;
  theme: Theme;
  busy: boolean;
  onStop: () => void;
  onSubmit: (approved: boolean, reason?: string) => void;
}) {
  const [showReject, setShowReject] = useState(false);
  const [rejectReason, setRejectReason] = useState('');

  return (
    <View style={{ gap: 10 }}>
      <View style={{ gap: 4 }}>
        <Text style={{ color: theme.text, fontSize: 14, fontWeight: '600' }}>计划待确认</Text>
        <Text style={{ color: theme.textSecondary, fontSize: 12 }}>
          Agent 已制定执行步骤，请确认是否准许开始执行
        </Text>
      </View>

      {plan ? (
        <View style={[styles.planBody, { backgroundColor: theme.fillSecondary }]}>
          <ScrollView nestedScrollEnabled style={styles.planScroll}>
            <Markdown text={plan} theme={theme} />
          </ScrollView>
        </View>
      ) : null}

      {showReject ? (
        <View style={[styles.planRejectInput, { borderColor: theme.border }]}>
          <TextInput
            autoFocus
            value={rejectReason}
            onChangeText={setRejectReason}
            placeholder="说明需要调整的地方（提交继续）…"
            placeholderTextColor={theme.textTertiary}
            multiline
            style={{ color: theme.text, fontSize: 13, padding: 0 }}
          />
        </View>
      ) : null}

      <View style={[styles.planFooter, { borderTopColor: theme.border }]}>
        <View style={styles.planFooterLeft}>
          <Pressable
            accessibilityRole="button"
            disabled={busy}
            onPress={onStop}
            style={({ pressed }) => [styles.planGhostBtn, { opacity: pressed ? 0.7 : 1 }]}
          >
            <Square size={13} color={theme.textSecondary} />
            <Text style={{ color: theme.textSecondary, fontSize: 12 }}>停止</Text>
          </Pressable>
          {!showReject ? (
            <Pressable
              accessibilityRole="button"
              disabled={busy}
              onPress={() => setShowReject(true)}
              style={({ pressed }) => [styles.planGhostBtn, { opacity: pressed ? 0.7 : 1 }]}
            >
              <Text style={{ color: theme.textSecondary, fontSize: 12 }}>提出修改意见</Text>
            </Pressable>
          ) : null}
        </View>
        {showReject ? (
          <Pressable
            accessibilityRole="button"
            disabled={busy}
            onPress={() => onSubmit(false, rejectReason.trim() || undefined)}
            style={({ pressed }) => [
              styles.planSubmitBtn,
              { backgroundColor: theme.primary, opacity: disabledOpacity(busy, pressed) },
            ]}
          >
            <Text style={{ color: theme.onPrimary, fontSize: 13, fontWeight: '500' }}>
              提交修改意见
            </Text>
          </Pressable>
        ) : (
          <Pressable
            accessibilityRole="button"
            disabled={busy}
            onPress={() => onSubmit(true)}
            style={({ pressed }) => [
              styles.planSubmitBtn,
              { backgroundColor: theme.primary, opacity: disabledOpacity(busy, pressed) },
            ]}
          >
            <Text style={{ color: theme.onPrimary, fontSize: 13, fontWeight: '500' }}>
              批准执行
            </Text>
          </Pressable>
        )}
      </View>
    </View>
  );
}

/** disabledOpacity 统一主按钮的禁用/按压透明度。 */
function disabledOpacity(disabled: boolean, pressed: boolean): number {
  return disabled ? 0.4 : pressed ? 0.88 : 1;
}

interface QuestionItem {
  header: string;
  question: string;
  options: { label: string; description: string }[];
  multiSelect: boolean;
}

/** QuestionBody 支持选项点选 + 自由输入；answers 的键是题号下标字符串。 */
function QuestionBody({
  pending,
  theme,
  busy,
  onSubmit,
}: {
  pending: PendingInteraction;
  theme: Theme;
  busy: boolean;
  onSubmit: (answers: Record<string, string>) => void;
}) {
  const questions = parseQuestions(pending.payload);
  const [selected, setSelected] = useState<Record<number, string[]>>({});
  const [freeText, setFreeText] = useState<Record<number, string>>({});

  const answerOf = (index: number): string => {
    const picked = selected[index] ?? [];
    if (picked.length) return picked.join(', ');
    return (freeText[index] ?? '').trim();
  };
  const complete = questions.length > 0 && questions.every((_, i) => answerOf(i) !== '');

  const toggle = (index: number, label: string, multiSelect: boolean) => {
    setSelected((prev) => {
      const cur = prev[index] ?? [];
      if (!multiSelect) return { ...prev, [index]: [label] };
      return {
        ...prev,
        [index]: cur.includes(label) ? cur.filter((v) => v !== label) : [...cur, label],
      };
    });
    setFreeText((prev) => ({ ...prev, [index]: '' }));
  };

  return (
    <View style={{ gap: 10 }}>
      <Text style={{ color: theme.text, fontSize: 14, fontWeight: '600' }}>需要你确认</Text>
      {questions.map((q, i) => (
        <View key={`q${i}`} style={{ gap: 6 }}>
          <Text style={{ color: theme.text, fontSize: 13, lineHeight: 19 }}>
            {q.header ? `${q.header}　` : ''}
            {q.question}
          </Text>
          {q.options.length ? (
            <View style={{ gap: 6 }}>
              {q.options.map((opt) => {
                const active = (selected[i] ?? []).includes(opt.label);
                return (
                  <Pressable
                    key={opt.label}
                    onPress={() => toggle(i, opt.label, q.multiSelect)}
                    style={[
                      styles.optionRow,
                      {
                        borderColor: active ? theme.primary : theme.border,
                        backgroundColor: active ? theme.fillSecondary : 'transparent',
                      },
                    ]}
                  >
                    <Text style={{ color: theme.text, fontSize: 13 }}>{opt.label}</Text>
                    {opt.description ? (
                      <Text style={{ color: theme.textTertiary, fontSize: 12 }}>{opt.description}</Text>
                    ) : null}
                  </Pressable>
                );
              })}
            </View>
          ) : (
            <TextInput
              value={freeText[i] ?? ''}
              onChangeText={(v) => setFreeText((prev) => ({ ...prev, [i]: v }))}
              placeholder="输入回答"
              placeholderTextColor={theme.textTertiary}
              style={[styles.answerInput, { color: theme.text, backgroundColor: theme.fillSecondary }]}
            />
          )}
        </View>
      ))}
      <PrimaryButton
        label="提交"
        disabled={busy || !complete}
        theme={theme}
        onPress={() => {
          const answers: Record<string, string> = {};
          questions.forEach((_, i) => {
            answers[String(i)] = answerOf(i);
          });
          onSubmit(answers);
        }}
      />
    </View>
  );
}

function parseQuestions(payload: unknown): QuestionItem[] {
  if (!isRecord(payload) || !Array.isArray(payload.questions)) return [];
  return payload.questions.map((raw) => {
    const q = isRecord(raw) ? raw : {};
    const options = Array.isArray(q.options)
      ? q.options.map((opt) => {
          const o = isRecord(opt) ? opt : {};
          return {
            label: typeof o.label === 'string' ? o.label : '',
            description: typeof o.description === 'string' ? o.description : '',
          };
        })
      : [];
    return {
      header: typeof q.header === 'string' ? q.header : '',
      question: typeof q.question === 'string' ? q.question : '',
      options,
      multiSelect: q.multiSelect === true,
    };
  });
}

function payloadStringOf(payload: unknown, key: string): string {
  if (!isRecord(payload)) return '';
  const v = payload[key];
  return typeof v === 'string' ? v : '';
}

/** displayTitle 去掉「项目 · 」前缀。 */

/** formatClock 只显示时分：列表里子智能体通常是「今天的某个时刻」。 */
function formatClock(iso?: string): string {
  return formatRelativeTime(iso);
}

function displayTitle(title: string, projectId?: string): string {
  const prefix = projectId ? `${projectId} · ` : '';
  return prefix && title.startsWith(prefix) ? title.slice(prefix.length) : title;
}

function delay(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

function errText(e: unknown): string {
  if (e instanceof APIError) return e.message;
  if (e instanceof Error) return e.message;
  return String(e);
}

const styles = StyleSheet.create({
  /**
   * 「回到底部」浮钮容器。
   *
   * 绝对定位贴在列表右下角之上：用 pointerEvents="box-none" 让容器本身不拦截触摸，
   * 只有圆形按钮可点，避免它挡住列表的滚动与长按。
   * bottom 抬高一点，避免压住底部输入区上沿。
   */
  /** 用户气泡内「展开全部 / 收起」链接：贴着正文左下，不抢视觉重心。 */
  userTextToggle: {
    marginTop: 6,
    alignSelf: 'flex-start',
  },
  jumpToLatest: {
    position: 'absolute',
    right: 16,
    bottom: 84,
    zIndex: 10,
  },
  jumpToLatestButton: {
    width: 36,
    height: 36,
    borderRadius: 18,
    borderWidth: StyleSheet.hairlineWidth,
    alignItems: 'center',
    justifyContent: 'center',
    // 阴影让它在正文上「浮」起来；Android 只认 elevation。
    shadowColor: '#000',
    shadowOpacity: 0.18,
    shadowRadius: 8,
    shadowOffset: { width: 0, height: 2 },
    elevation: 4,
  },
  root: { flex: 1 },
  flex: { flex: 1 },
  header: {
    flexDirection: 'row',
    alignItems: 'center',
    paddingHorizontal: 4,
    height: 52,
    borderBottomWidth: StyleSheet.hairlineWidth,
  },
  iconButton: { width: 44, height: 44, alignItems: 'center', justifyContent: 'center' },
  title: { flex: 1, fontSize: 16, fontWeight: '600' },
  // inverted 列表用 scaleY 翻转内容，paddingTop/Bottom 的视觉位置也跟着互换：
  // paddingTop 落在视觉底部（最新消息与输入区之间），paddingBottom 落在顶部。
  listContent: { padding: 16, gap: 14, paddingTop: 24 },
  userRow: { alignItems: 'flex-end' },
  // 压缩提示：细线 + 居中说明，不占气泡。
  noticeRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
    paddingVertical: 8,
  },
  noticeLine: { flex: 1, height: StyleSheet.hairlineWidth },
  noticeText: { fontSize: 12, textAlign: 'center', flexShrink: 1 },
  // 来源行改左对齐：手机屏幕窄，左对齐 + 一行标签已经足够表达「不是我发的」。
  userRowOrigin: { alignItems: 'flex-start' },
  originHead: { flexDirection: 'row', alignItems: 'baseline', gap: 6, maxWidth: '86%' },
  originName: { fontSize: 12, flexShrink: 1 },
  originHint: { fontSize: 12 },
  userBubble: { maxWidth: '82%', borderRadius: 16, paddingHorizontal: 14, paddingVertical: 10 },
  messageImages: { flexDirection: 'row', flexWrap: 'wrap', gap: 6, marginBottom: 6 },
  attachmentGrid: { flexDirection: 'row', flexWrap: 'wrap', gap: 6, marginBottom: 6 },
  attachmentImage: { width: 148, height: 110, borderRadius: 8, backgroundColor: '#00000010' },
  attachmentFile: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
    maxWidth: 220,
    paddingHorizontal: 8,
    paddingVertical: 6,
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 8,
  },
  messageImage: {
    width: 120,
    height: 120,
    borderRadius: 10,
    borderWidth: StyleSheet.hairlineWidth,
    overflow: 'hidden',
  },
  messageImageInner: { width: '100%', height: '100%' },
  assistantRow: { gap: 8 },
  foldHead: { flexDirection: 'row', alignItems: 'center', gap: 6 },
  foldBody: { gap: 8 },
  // 操作图标贴紧排列（桌面消息栏 Gap 2–4）：间距过大时一排小图标会显得散。
  actions: { flexDirection: 'row', alignItems: 'center', gap: 4, marginTop: 2 },
  actionsLeft: { justifyContent: 'flex-start' },
  actionsRight: { justifyContent: 'flex-end' },
  actionButton: { width: 24, height: 24, alignItems: 'center', justifyContent: 'center' },
  actionTime: { fontSize: 12, paddingHorizontal: 4 },
  runningBar: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
    paddingHorizontal: 16,
    paddingVertical: 8,
    borderTopWidth: StyleSheet.hairlineWidth,
  },
  // 草稿头部：项目 chip + worktree 开关（+ 创建中的提示）同一行，
  // 项目名过长时换行而不是把开关挤出屏幕。
  modelBar: {
    paddingHorizontal: 12,
    paddingTop: 6,
    flexDirection: 'row',
    alignItems: 'center',
    flexWrap: 'wrap',
    gap: 8,
  },
  modelChip: {
    alignSelf: 'flex-start',
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 999,
    paddingHorizontal: 10,
    paddingVertical: 5,
    maxWidth: '100%',
  },
  // 只读详情底部的说明条：与输入区同高，避免内容区高度突变。
  readOnlyBar: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
    paddingHorizontal: 16,
    paddingVertical: 14,
    borderTopWidth: StyleSheet.hairlineWidth,
  },
  composer: {
    paddingHorizontal: 10,
    paddingTop: 6,
    paddingBottom: 8,
  },
  statusScroll: { flexGrow: 0, marginBottom: 6 },
  tokenScroll: { flexGrow: 0, marginBottom: 6 },
  tokenRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
    paddingHorizontal: 2,
  },
  tokenChip: {
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 999,
    paddingHorizontal: 8,
    paddingVertical: 3,
  },
  statusRow: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'flex-end',
    gap: 8,
    paddingHorizontal: 2,
  },
  statusChip: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 5,
    height: 28,
    paddingHorizontal: 10,
    borderRadius: 999,
    borderWidth: StyleSheet.hairlineWidth,
  },
  todoDot: { width: 8, height: 8, borderRadius: 4, borderWidth: 1 },
  composerCard: {
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 16,
    paddingHorizontal: 8,
    paddingTop: 8,
    paddingBottom: 4,
    gap: 4,
  },
  contextBusyRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
    paddingHorizontal: 4,
    paddingBottom: 6,
  },
  composerToolbar: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 4,
    minHeight: 36,
  },
  toolButton: {
    width: 32,
    height: 32,
    borderRadius: 8,
    alignItems: 'center',
    justifyContent: 'center',
  },
  toolChip: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 5,
    height: 30,
    paddingHorizontal: 8,
    borderRadius: 999,
    borderWidth: StyleSheet.hairlineWidth,
    // 模型名可长可短：窄屏上先压它，而不是把主按钮挤出屏幕。
    flexShrink: 1,
    maxWidth: 150,
  },
  // 主按钮是输入区唯一「不可被挤压」的元素：flexShrink:0 + 固定 34px。
  // 运行中它承载停止/发送/插话三种语义（见 primaryAction），所以不能再有
  // 旁边的独立「插话」胶囊——那个胶囊正是把发送键挤出屏幕的原因。
  primaryButton: {
    width: 34,
    height: 34,
    borderRadius: 17,
    alignItems: 'center',
    justifyContent: 'center',
    flexShrink: 0,
  },
  composerInput: {
    minHeight: 44,
    maxHeight: 140,
    paddingHorizontal: 6,
    paddingTop: 4,
    paddingBottom: 6,
    fontSize: 15,
  },
  attachmentScroll: { flexGrow: 0 },
  attachmentRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
    paddingHorizontal: 2,
    paddingTop: 2,
    paddingBottom: 2,
  },
  attachmentChip: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 999,
    paddingLeft: 10,
    paddingRight: 8,
    paddingVertical: 6,
  },
  contextHead: { flexDirection: 'row', alignItems: 'center' },
  contextTrack: { height: 6, borderRadius: 3, overflow: 'hidden' },
  contextRow: { flexDirection: 'row', alignItems: 'center', gap: 8 },
  contextDot: { width: 6, height: 6, borderRadius: 3 },
  pendingCard: {
    marginHorizontal: 12,
    marginBottom: 6,
    padding: 12,
    gap: 10,
    borderRadius: 12,
    borderWidth: StyleSheet.hairlineWidth,
  },
  cardButtons: { flexDirection: 'row', gap: 10 },
  planBody: {
    borderRadius: 8,
    paddingHorizontal: 14,
    paddingVertical: 10,
  },
  planScroll: { maxHeight: 280 },
  planRejectInput: {
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 8,
    paddingHorizontal: 12,
    paddingVertical: 8,
  },
  planFooter: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    gap: 12,
    marginTop: 2,
    paddingTop: 10,
    borderTopWidth: StyleSheet.hairlineWidth,
  },
  planFooterLeft: { flexDirection: 'row', alignItems: 'center', gap: 6 },
  planGhostBtn: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 5,
    height: 30,
    paddingHorizontal: 10,
    borderRadius: 8,
  },
  planSubmitBtn: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
    height: 32,
    paddingHorizontal: 16,
    borderRadius: 8,
  },
  optionRow: {
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 8,
    paddingHorizontal: 10,
    paddingVertical: 8,
    gap: 2,
  },
  answerInput: {
    minHeight: 40,
    borderRadius: 8,
    paddingHorizontal: 10,
    paddingVertical: 8,
    fontSize: 14,
  },
});
