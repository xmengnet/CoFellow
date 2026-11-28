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
  Brain,
  ChevronDown,
  Clock,
  Copy,
  Cpu,
  FileDiff,
  FileText,
  Folder,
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
  Trash2,
  Users,
  Wrench,
  X,
} from 'lucide-react-native';
import Svg, { Circle } from 'react-native-svg';

import { APIError, isOfflineError, isPendingApproval } from '../../src/api/client';
import { isRecord, payloadString, type TurnEvent } from '../../src/api/events';
import { subscribeSessionEvents, type SessionStream } from '../../src/api/sse';
import {
  messageText,
  type AttachmentMeta,
  type ModelsResponse,
  type PendingInteraction,
  type Snapshot,
} from '../../src/api/types';
import { buildHistory, formatWorkDuration, type HistoryRow, type ToolView } from '../../src/chat/history';
import { buddyProjectIds } from '../../src/chat/buddies';
import { Markdown } from '../../src/chat/markdown';
import { ModelSheet } from '../../src/chat/model-sheet';
import { GitGraphSheet } from '../../src/chat/git-graph-sheet';
import { ProjectSheet } from '../../src/chat/project-sheet';
import { deriveTitle } from '../../src/chat/session-title';
import { formatMessageTime } from '../../src/chat/time';
import { breakdownRows, formatTokenCount, sessionContextUsage } from '../../src/chat/context-usage';
import {
  currentTurnFileChanges,
  currentTurnSubagents,
  latestTodos,
} from '../../src/chat/status';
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
  markAnswered,
  mergePending,
  settledCovered,
  streamApplyEvent,
  streamIsRunning,
  streamRows,
  type StreamState,
} from '../../src/chat/stream';
import { useAppStore } from '../../src/store/app';
import { loadSnapshotCache, saveSnapshotCache } from '../../src/storage/cache';
import { useTheme, type Theme } from '../../src/ui/theme';
import { ErrorNote, PrimaryButton, SecondaryButton, Spinner } from '../../src/ui/components';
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
// 续订语义见 src/api/events.ts：去重键是 (turnId, seq)，换轮归零。
// 回前台先校准快照（running/lastSeq），再按 lastSeq 续订，避免「永远转圈」。

export default function ChatScreen() {
  const {
    id,
    projectId: initialProjectId,
    initialUser,
  } = useLocalSearchParams<{ id: string; projectId?: string; initialUser?: string }>();
  // 「新建任务」进入时不创建会话：id='new' 是草稿态，首次发送才真正建会话。
  const isDraft = id === 'new';
  const theme = useTheme();
  const client = useAppStore((s) => s.client);
  const projects = useAppStore((s) => s.projects);
  const buddies = useAppStore((s) => s.buddies);
  const listSessions = useAppStore((s) => s.sessions);

  const [snap, setSnap] = useState<Snapshot | null>(null);
  const [stream, setStream] = useState<StreamState>(emptyStream);
  const [pendingUsers, setPendingUsers] = useState<PendingUser[]>(() =>
    typeof initialUser === 'string' && initialUser
      ? [{ key: 'initial', text: initialUser }]
      : [],
  );
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [draft, setDraft] = useState('');
  const [sending, setSending] = useState(false);
  // 附件：先传 /api/attachments，拿到桌面返回的元数据，发送时整份带回 submit。
  const [attachments, setAttachments] = useState<AttachmentMeta[]>([]);
  const [uploading, setUploading] = useState(false);
  // 审批权限与上下文：权限草稿先存本地，建会话后再 PATCH；上下文只读展示。
  const [modeSheetOpen, setModeSheetOpen] = useState(false);
  const [contextSheetOpen, setContextSheetOpen] = useState(false);
  const [statusSheet, setStatusSheet] = useState<'todos' | 'changes' | 'subagents' | null>(null);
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
  /** 用户是否贴在底部：只有贴底时才随增量自动滚动（否则会抢用户滚动）。 */
  const stick = useRef(true);
  /**
   * 用户是否正在手动滚动（拖拽/惯性）。
   * 程序触发的 scrollToEnd 也会产生 onScroll；若不加区分，大段内容下
   * 一次没滚到底的距离就会把 stick 误判成 false，之后再也不跟随。
   */
  const userScrolling = useRef(false);
  /** 流式跟随的节流定时器（内容布局变化不一定触发 onContentSizeChange）。 */
  const followTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  /** 首次进入会话要直接落到最新消息，不能停在顶部。 */
  const didInitialScroll = useRef(false);
  /** 虚拟列表首帧只测到部分高度：进入后 1s 内继续贴底，直到行都渲染出来。 */
  const initialScrollUntil = useRef(0);
  /** 已把哪个会话标成已读，避免 PATCH 循环。 */
  const readMarked = useRef<string | null>(null);
  /** 标题由服务端异步生成：收尾后再延迟拉一次快照，把新标题带回来。 */
  const titleTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const mounted = useRef(true);
  const listRef = useRef<FlatList<HistoryRow>>(null);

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

  const applySnapshot = useCallback(
    (next: Snapshot) => {
      snapRef.current = next;
      setSnap(next);
      // 乐观用户气泡：快照里已经出现对应条数就移除，避免和正式消息重复。
      // 按文字计数，连发两条相同内容也不会误删还没落盘的那条。
      const pending = pendingUsersRef.current;
      if (pending.length) {
        const msgs = next.session?.messages ?? [];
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
      const msgs = next.session?.messages ?? [];
      updateStream((prev) =>
        prev.settled.length && settledCovered(msgs, settleBase.current, prev.settled)
          ? { ...prev, settled: [] }
          : prev,
      );
    },
    [setPending, updateStream],
  );

  const load = useCallback(async (): Promise<Snapshot | null> => {
    if (!client || !id) return null;
    const target = useAppStore.getState().target;
    try {
      const next = await client.getSession(id);
      applySnapshot(next);
      setError(null);
      // 在线成功顺手落一份离线快照（图片 base64 在 cache 层剥离）。
      if (target) void saveSnapshotCache(target, id, next);
      return next;
    } catch (e) {
      if (isPendingApproval(e)) {
        setError('这台设备已被取消允许，请回列表页重新检查。');
      } else if (isOfflineError(e)) {
        // 断线：优先回落本地快照，离线也能翻看历史；没有缓存时交给全局气泡。
        const cached = target ? await loadSnapshotCache(target, id) : null;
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
  }, [applySnapshot, client, id]);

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

  // 草稿没有会话的权限/计划值，用桌面 /api/config 的默认值兜底。
  useEffect(() => {
    if (!client) return;
    let alive = true;
    void client
      .getPermissionDefaults()
      .then((defaults) => {
        if (!alive) return;
        if (defaults.mode) setDefaultPermissionMode(defaults.mode);
        setDefaultPlanEnabled(defaults.planEnabled);
      })
      .catch(() => {
        /* 读不到就回落到文档默认值：build + 计划开启 */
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
      } else if (ev.kind === 'tool.start') {
        const name = payloadString(ev.payload, 'name');
        if (name) notificationActivity(id, `正在执行 ${name}`);
      } else if (ev.kind === 'tool.end') {
        const name = payloadString(ev.payload, 'name');
        const failed = payloadString(ev.payload, 'error') !== '';
        if (name) notificationActivity(id, failed ? `工具 ${name} 失败` : `工具 ${name} 完成`);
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
        const payload = ev.payload;
        if (isRecord(payload)) {
          const providerId = typeof payload.providerId === 'string' ? payload.providerId : '';
          const modelId = typeof payload.modelId === 'string' ? payload.modelId : '';
          if (providerId && modelId) setLiveModel({ providerId, modelId });
        }
      }
      updateStream((prev) => streamApplyEvent(prev, ev));
      if (ev.kind === 'text.delta') {
        const preview = streamState.current.text.slice(-120);
        if (preview) notificationActivity(id, '正在生成回复…', preview);
      }
      if (ev.kind === 'turn.finished') {
        setLiveModel(null);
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
    [id, notifyTitle, refreshAfterFinish, scheduleTitleRefresh, updateStream],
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

  // 首屏：快照打底 → 订阅；卸载时关闭连接。草稿态没有会话可订阅。
  useEffect(() => {
    mounted.current = true;
    if (isDraft) {
      setLoading(false);
      return () => {
        mounted.current = false;
        closeStream();
      };
    }
    void (async () => {
      await load();
      if (mounted.current) openStream();
    })();
    return () => {
      mounted.current = false;
      if (titleTimer.current) {
        clearTimeout(titleTimer.current);
        titleTimer.current = null;
      }
      closeStream();
    };
  }, [isDraft, load, openStream, closeStream]);

  // 前后台：后台断开长连接省电；回前台先校准快照再续订。
  useEffect(() => {
    if (isDraft) return;
    const sub = AppState.addEventListener('change', (state) => {
      if (state === 'active') {
        void (async () => {
          await load();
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
    if (!client || uploading || sending) return;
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

  const send = async () => {
    const text = draft.trim();
    const files = attachments;
    if ((!text && files.length === 0) || sending || uploading || !client || !id) return;
    // 附件-only 时服务端的 displayText 是「[附件] a, b」；乐观气泡用同一格式，
    // 快照回来才能按文字对上、不会闪出重复的一条。
    const display = text || `[附件] ${files.map((a) => a.name).join(', ')}`;
    setSending(true);
    setDraft('');
    setAttachments([]);
    // 用户主动发消息：无论之前翻到哪里，都回到贴底跟随。
    stick.current = true;
    requestAnimationFrame(() => listRef.current?.scrollToEnd({ animated: false }));
    void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light);

    // 草稿态：首次发送才真正创建会话（取消/返回不会在桌面留下空会话）。
    if (isDraft) {
      try {
        const sess = await client.createSession(
          deriveTitle(text || files[0]?.name || '新任务'),
          undefined,
          draftProjectId || undefined,
        );
        if (draftSelection) {
          // 草稿里选过模型就先落到新会话，再提交本轮。
          await client.setSessionModel(sess.id, draftSelection);
        }
        // 草稿里选过（或读到了默认）审批档位/计划开关：新会话显式落一次，
        // 保证与芯片显示一致；不选就沿用桌面默认时这里写的就是同一个值。
        await client.updateSession(sess.id, { permissionMode, planEnabled });
        await client.submit(sess.id, text, undefined, files);
        router.replace({
          pathname: '/chat/[id]',
          params: { id: sess.id, initialUser: display },
        });
      } catch (e) {
        setDraft(text);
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
      await loadIfStreamClosed();
    } catch (e) {
      setPending(pendingUsersRef.current.filter((p) => p.key !== optimistic.key));
      setDraft(text);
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
      await client.interrupt(id);
    } catch (e) {
      setError(errText(e));
    }
  };

  const onAnswered = (requestId: string) => {
    updateStream((prev) => markAnswered(prev, requestId));
    if (!isDraft) notificationAnswered(id);
    setSnap((prev) =>
      prev
        ? {
            ...prev,
            pendingInteractions: (prev.pendingInteractions ?? []).filter(
              (p) => p.requestId !== requestId,
            ),
          }
        : prev,
    );
    void load();
  };

  const historyRows = useMemo(
    () => buildHistory(snap?.session?.messages ?? []),
    [snap?.session?.messages],
  );

  const running = streamIsRunning(stream, Boolean(snap?.running), snap?.lastTurnId);

  // 运行中每秒钟更新一次「工作中 N 秒」。
  useEffect(() => {
    if (!running) {
      setElapsedMs(0);
      return;
    }
    const started = Date.now();
    setElapsedMs(0);
    const timer = setInterval(() => setElapsedMs(Date.now() - started), 1000);
    return () => clearInterval(timer);
  }, [running, stream.turnId]);

  // 流式跟底：Markdown/表格/代码块的高度变化不一定让 FlatList 触发
  // onContentSizeChange；用户贴底时每 80ms 补一次 scrollToEnd。
  // 定时器不复位（节流而非防抖），否则连续 delta 会让它永远不触发。
  useEffect(() => {
    if (!running || !stick.current || followTimer.current) return;
    followTimer.current = setTimeout(() => {
      followTimer.current = null;
      if (stick.current) listRef.current?.scrollToEnd({ animated: false });
    }, 80);
  }, [running, stream.text, stream.reasoning, stream.tools]);

  useEffect(
    () => () => {
      if (followTimer.current) clearTimeout(followTimer.current);
    },
    [],
  );

  // 打开会话即标记已读：桌面端一直在本机读，手机/Web 需要显式 PATCH。
  useEffect(() => {
    if (isDraft || !client || !id || !snap?.session?.unread || readMarked.current === id) {
      return;
    }
    readMarked.current = id;
    setSnap((prev) =>
      prev?.session ? { ...prev, session: { ...prev.session, unread: false } } : prev,
    );
    void client.updateSession(id, { unread: false }).catch(() => {
      readMarked.current = null;
    });
  }, [client, id, isDraft, snap?.session?.unread]);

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

  // 上下文占用：最近一轮最后一步的输入 token / 当前模型窗口。
  const contextUsage = sessionContextUsage(snap?.session, currentModel?.contextWindow ?? 0);
  const contextRows = breakdownRows(snap?.session?.lastBreakdown);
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
  }, []);

  const copyRow = useCallback((row: HistoryRow) => {
    void Clipboard.setStringAsync(row.text);
    void Haptics.selectionAsync();
  }, []);

  /**
   * 分支到新聊天：复制该轮（含）之前的历史到新会话，并直接切过去。
   *
   * 与桌面 BranchFromMessage 同语义：只看已落盘的回合，流式中/运行中禁用；
   * throughMessage 用回合末尾（endIndex），否则会切在工具调用中间。
   */
  const forkRow = useCallback(
    async (row: HistoryRow) => {
      if (!client || !id || running || row.kind !== 'assistant' || row.endIndex == null) return;
      try {
        const branch = await client.forkSession(id, row.endIndex);
        void Haptics.notificationAsync(Haptics.NotificationFeedbackType.Success);
        resetStreamState();
        setPending([]);
        didInitialScroll.current = false;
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

  if (!id) return null;

  if (loading && !snap && !isDraft) {
    return (
      <SafeAreaView style={[styles.root, { backgroundColor: theme.layout }]} edges={['top']}>
        <Spinner label="正在加载会话…" color={theme.textTertiary} />
      </SafeAreaView>
    );
  }

  const rows: HistoryRow[] = [
    ...historyRows,
    ...pendingUsers.map((p) => ({ kind: 'user' as const, key: p.key, text: p.text })),
    ...streamRows(stream),
  ];
  const pendings = mergePending(snap?.pendingInteractions, stream.pending);
  const lastAssistantKey = [...rows].reverse().find((row) => row.kind === 'assistant')?.key;
  // 输入框上方状态胶囊：计划 / 待办 / 本轮文件变更 / 子智能体。
  // 数据都从渲染行里的工具卡推导，不新增接口字段。
  const statusTodos = latestTodos(rows);
  const statusChanges = currentTurnFileChanges(rows);
  const statusSubagents = currentTurnSubagents(rows);
  const hasPendingPlan = pendings.some((p) => p.kind === 'plan.approval');
  const showStatusRow = Boolean(
    planEnabled || hasPendingPlan || statusTodos || statusChanges || statusSubagents,
  );

  return (
    <SafeAreaView style={[styles.root, { backgroundColor: theme.layout }]} edges={['top', 'bottom']}>
      <View style={[styles.header, { borderBottomColor: theme.border }]}>
        <Pressable accessibilityLabel="返回" onPress={() => router.back()} style={styles.iconButton}>
          <ArrowLeft color={theme.text} size={22} />
        </Pressable>
        <Text numberOfLines={1} style={[styles.title, { color: theme.text }]}>
          {isDraft
            ? '新任务'
            : displayTitle(snap?.session?.title ?? '会话', snap?.session?.projectId)}
        </Text>
        {!isDraft ? (
          <Pressable
            accessibilityLabel="Git 图谱"
            onPress={() => setGitGraphOpen(true)}
            style={styles.iconButton}
          >
            <GitGraph color={theme.textSecondary} size={19} />
          </Pressable>
        ) : null}
        {running ? (
          <Pressable accessibilityLabel="停止" onPress={() => void interrupt()} style={styles.iconButton}>
            <Square color={theme.text} size={18} />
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

        <FlatList
          ref={listRef}
          data={rows}
          keyExtractor={(row) => row.key}
          keyboardShouldPersistTaps="handled"
          contentContainerStyle={styles.listContent}
          onScrollBeginDrag={() => {
            userScrolling.current = true;
          }}
          onScrollEndDrag={() => {
            userScrolling.current = false;
          }}
          onMomentumScrollBegin={() => {
            userScrolling.current = true;
          }}
          onMomentumScrollEnd={() => {
            userScrolling.current = false;
          }}
          onScroll={(e) => {
            // 只有用户自己拖动时才更新「贴底」意图；程序 scrollToEnd 的
            // onScroll 不参与判断，否则大段内容滚不到底时会误关跟随。
            if (!userScrolling.current) return;
            const { contentOffset, contentSize, layoutMeasurement } = e.nativeEvent;
            const distance = contentSize.height - layoutMeasurement.height - contentOffset.y;
            stick.current = distance < 80;
          }}
          scrollEventThrottle={100}
          onContentSizeChange={() => {
            // 首次进入直接落到最新消息：虚拟列表是分批测量的，单次 scrollToEnd
            // 只能到当时的底部；进入后 2s 内每次尺寸变化都继续贴底。
            if (Date.now() < initialScrollUntil.current) {
              stick.current = true;
              listRef.current?.scrollToEnd({ animated: false });
              return;
            }
            if (!didInitialScroll.current && rows.length > 0) {
              didInitialScroll.current = true;
              initialScrollUntil.current = Date.now() + 2000;
              stick.current = true;
              listRef.current?.scrollToEnd({ animated: false });
              return;
            }
            if (stick.current) listRef.current?.scrollToEnd({ animated: false });
          }}
          ListEmptyComponent={
            <Text style={{ color: theme.textSecondary, textAlign: 'center', marginTop: 40 }}>
              说点什么开始吧
            </Text>
          }
          renderItem={({ item }) => (
            <HistoryRowView
              row={item}
              theme={theme}
              busy={running}
              liveElapsedMs={elapsedMs}
              isLastAssistant={item.kind === 'assistant' && item.key === lastAssistantKey}
              onCopy={copyRow}
              onEdit={startEdit}
              onDelete={deleteRow}
              onFork={(row) => void forkRow(row)}
              onRetry={() => void retryTurn()}
            />
          )}
        />

        {pendings.length ? (
          <PendingCard
            key={pendings[0].requestId}
            pending={pendings[0]}
            sessionId={snap?.session?.id ?? id}
            theme={theme}
            onAnswered={() => onAnswered(pendings[0].requestId)}
          />
        ) : null}

        {running ? (
          <View style={[styles.runningBar, { borderTopColor: theme.border }]}>
            <ActivityIndicator size="small" color={theme.textTertiary} />
            <Text style={{ color: theme.textTertiary, fontSize: 12 }}>
              工作中 {formatWorkDuration(elapsedMs) || '不到 1 秒'}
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
          </View>
        ) : null}

        <View style={styles.composer}>
          {showStatusRow ? (
            <ScrollView
              horizontal
              showsHorizontalScrollIndicator={false}
              // ScrollView 默认 flexGrow:1，这里只占一行胶囊的高度。
              style={styles.statusScroll}
              contentContainerStyle={styles.statusRow}
            >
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

              {statusSubagents ? (
                <ComposerStatusChip
                  label="子智能体"
                  theme={theme}
                  onPress={() => setStatusSheet('subagents')}
                >
                  <Users color={theme.textTertiary} size={13} />
                  <Text style={{ color: theme.textSecondary, fontSize: 12 }}>
                    子智能体 {statusSubagents.total}
                    {statusSubagents.running ? ` · ${statusSubagents.running} 运行中` : ''}
                  </Text>
                </ComposerStatusChip>
              ) : null}
            </ScrollView>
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
              onChangeText={setDraft}
              placeholder="发消息给 CoFellow…"
              placeholderTextColor={theme.textTertiary}
              multiline
              style={[styles.composerInput, { color: theme.text }]}
            />

            {/* 底部工具栏：左侧 ＋/审批权限，右侧 上下文/模型/发送（桌面同款） */}
            <View style={styles.composerToolbar}>
              <Pressable
                accessibilityLabel="添加附件"
                onPress={() => void pickAttachments()}
                disabled={uploading || sending}
                style={({ pressed }) => [
                  styles.toolButton,
                  { opacity: uploading || sending ? 0.4 : pressed ? 0.6 : 1 },
                ]}
              >
                {uploading ? (
                  <ActivityIndicator size="small" color={theme.textTertiary} />
                ) : (
                  <Plus color={theme.textSecondary} size={19} />
                )}
              </Pressable>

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

              <Pressable
                accessibilityLabel="发送"
                onPress={() => void send()}
                disabled={(!draft.trim() && attachments.length === 0) || sending || uploading}
                style={({ pressed }) => [
                  styles.sendButton,
                  {
                    backgroundColor: theme.primary,
                    opacity:
                      (!draft.trim() && attachments.length === 0) || sending || uploading
                        ? 0.35
                        : pressed
                          ? 0.8
                          : 1,
                  },
                ]}
              >
                <Send color={theme.onPrimary} size={17} />
              </Pressable>
            </View>
          </View>
        </View>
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

      <MenuSheet
        visible={modeSheetOpen}
        title="审批权限"
        actions={permissionActions}
        theme={theme}
        onClose={() => setModeSheetOpen(false)}
        onSelect={(key) => selectModeAction(key)}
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
            「已用」取最近一轮最后一步的输入 token；来源拆分是字符估算，用于判断谁在吃上下文。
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
              <View key={file.path} style={styles.contextRow}>
                <FileDiff color={theme.textTertiary} size={13} />
                <Text
                  numberOfLines={1}
                  style={{ color: theme.text, fontSize: 12, flex: 1 }}
                >
                  {file.path}
                </Text>
                <Text style={{ color: theme.success, fontSize: 12 }}>+{file.added}</Text>
                <Text style={{ color: theme.error, fontSize: 12 }}>-{file.removed}</Text>
              </View>
            ))}
          </View>
        ) : null}

        {statusSheet === 'subagents' && statusSubagents ? (
          <View style={{ gap: 10 }}>
            {statusSubagents.items.map((item, index) => (
              <View key={`${index}-${item.name}`} style={styles.contextRow}>
                <Users color={theme.textTertiary} size={13} />
                <Text style={{ color: theme.text, fontSize: 13, flex: 1 }}>{item.name}</Text>
                <Text
                  style={{
                    color: item.status === 'running' ? theme.primary : theme.textTertiary,
                    fontSize: 12,
                  }}
                >
                  {item.status === 'running' ? '运行中' : '已结束'}
                </Text>
              </View>
            ))}
          </View>
        ) : null}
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
    </SafeAreaView>
  );
}

/** 单行渲染：历史行与流式行共用。React.memo 让流式增量只重画活动行。 */
const HistoryRowView = memo(function HistoryRowView({
  row,
  theme,
  busy,
  liveElapsedMs,
  isLastAssistant,
  onCopy,
  onEdit,
  onDelete,
  onFork,
  onRetry,
}: {
  row: HistoryRow;
  theme: Theme;
  busy: boolean;
  liveElapsedMs: number;
  isLastAssistant: boolean;
  onCopy: (row: HistoryRow) => void;
  onEdit: (row: HistoryRow) => void;
  onDelete: (row: HistoryRow) => void;
  onFork: (row: HistoryRow) => void;
  onRetry: () => void;
}) {
  if (row.kind === 'user') {
    return (
      <View style={styles.userRow}>
        <View style={[styles.userBubble, { backgroundColor: theme.fillSecondary }]}>
          <Text style={{ color: theme.text, fontSize: 15, lineHeight: 22 }}>{row.text}</Text>
        </View>
        {row.sourceIndex != null ? (
          <View style={[styles.actions, styles.actionsRight]}>
            <MessageTime theme={theme} iso={row.createdAt} />
            <ActionButton label="复制" theme={theme} onPress={() => onCopy(row)}>
              <Copy color={theme.textTertiary} size={15} />
            </ActionButton>
            <ActionButton label="编辑" theme={theme} disabled={busy} onPress={() => onEdit(row)}>
              <Pencil color={theme.textTertiary} size={15} />
            </ActionButton>
            <ActionButton label="删除" theme={theme} disabled={busy} onPress={() => onDelete(row)}>
              <Trash2 color={theme.textTertiary} size={15} />
            </ActionButton>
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

  const hasProcess = Boolean(row.reasoning || row.processText || row.tools?.length);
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
        <View style={[styles.foldBody, { borderLeftColor: theme.border }]}>
          {row.reasoning ? <ReasoningBlock text={row.reasoning} theme={theme} /> : null}
          {row.processText ? <Markdown text={row.processText} theme={theme} /> : null}
          {(row.tools ?? []).map((tool) => (
            <ToolCard key={tool.callId} tool={tool} theme={theme} />
          ))}
        </View>
      ) : null}

      {row.text ? <Markdown text={row.text} theme={theme} /> : null}

      {row.sourceIndex != null ? (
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

/** 思考过程：放在「已工作」折叠区里，不再单独折叠一层。 */
function ReasoningBlock({ text, theme }: { text: string; theme: Theme }) {
  return (
    <View style={{ gap: 4 }}>
      <View style={styles.reasoningHead}>
        <Brain color={theme.textTertiary} size={13} />
        <Text style={{ color: theme.textTertiary, fontSize: 12 }}>思考过程</Text>
      </View>
      <Text style={{ color: theme.textSecondary, fontSize: 13, lineHeight: 20 }}>{text}</Text>
    </View>
  );
}

/** 工具卡：名字 + 状态，展开看参数与输出。 */
const ToolCard = memo(function ToolCard({ tool, theme }: { tool: ToolView; theme: Theme }) {
  const [open, setOpen] = useState(false);
  // 历史消息没有结构化状态，只能按「有没有输出」推断；流式行用事件里的真实状态。
  const label =
    tool.status === 'running'
      ? '运行中'
      : tool.status === 'error' || tool.isError
        ? '失败'
        : tool.status === 'done' || tool.output
          ? '完成'
          : '运行中';
  const statusColor =
    label === '失败' ? theme.error : label === '完成' ? theme.success : theme.textTertiary;

  return (
    <View style={[styles.toolCard, { backgroundColor: theme.fillSecondary, borderColor: theme.border }]}>
      <Pressable style={styles.toolHead} onPress={() => setOpen((v) => !v)}>
        <Wrench color={theme.textSecondary} size={13} />
        <Text numberOfLines={1} style={{ color: theme.text, fontSize: 13, fontFamily: MONO, flex: 1 }}>
          {tool.name}
        </Text>
        <Text style={{ color: statusColor, fontSize: 12 }}>{label}</Text>
        <ChevronDown
          color={theme.textTertiary}
          size={14}
          style={{ transform: [{ rotate: open ? '180deg' : '0deg' }] }}
        />
      </Pressable>
      {open ? (
        <View style={[styles.toolBody, { borderTopColor: theme.border }]}>
          {tool.input ? (
            <>
              <Text style={styles.toolLabel}>参数</Text>
              <ScrollView horizontal showsHorizontalScrollIndicator={false}>
                <Text selectable style={[styles.toolText, { color: theme.textSecondary }]}>
                  {tool.input}
                </Text>
              </ScrollView>
            </>
          ) : null}
          {tool.output ? (
            <>
              <Text style={styles.toolLabel}>输出</Text>
              <ScrollView horizontal showsHorizontalScrollIndicator={false}>
                <Text
                  selectable
                  style={[styles.toolText, { color: tool.isError ? theme.error : theme.textSecondary }]}
                >
                  {tool.output}
                </Text>
              </ScrollView>
            </>
          ) : null}
          {!tool.input && !tool.output ? (
            <Text style={[styles.toolText, { color: theme.textTertiary }]}>没有输出</Text>
          ) : null}
        </View>
      ) : null}
    </View>
  );
});

// ── 待处理交互卡（事件或快照提供，答复后立即移除） ───────────────────────────

function PendingCard({
  pending,
  sessionId,
  theme,
  onAnswered,
}: {
  pending: PendingInteraction;
  sessionId: string;
  theme: Theme;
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
      <View style={{ gap: 10 }}>
        <Text style={{ color: theme.text, fontSize: 14, fontWeight: '600' }}>方案待批准</Text>
        {plan ? (
          <ScrollView style={{ maxHeight: 180 }}>
            <Text style={{ color: theme.textSecondary, fontSize: 13, lineHeight: 19 }}>{plan}</Text>
          </ScrollView>
        ) : null}
        <View style={styles.cardButtons}>
          <View style={styles.flex}>
            <PrimaryButton
              label="批准"
              disabled={busy}
              theme={theme}
              onPress={() =>
                void run(() => client.respondPlanApproval(sessionId, pending.requestId, true))
              }
            />
          </View>
          <View style={styles.flex}>
            <SecondaryButton
              label="拒绝"
              disabled={busy}
              theme={theme}
              onPress={() =>
                void run(() => client.respondPlanApproval(sessionId, pending.requestId, false))
              }
            />
          </View>
        </View>
      </View>
    );
  } else {
    const toolName = payloadStringOf(pending.payload, 'toolName');
    const reason = payloadStringOf(pending.payload, 'reason');
    const risk = payloadStringOf(pending.payload, 'risk');
    body = (
      <View style={{ gap: 10 }}>
        <Text style={{ color: theme.text, fontSize: 14, fontWeight: '600' }}>
          需要授权{risk === 'dangerous' || risk === 'destructive' ? '（高风险）' : ''}
        </Text>
        {toolName ? (
          <Text style={{ color: theme.textSecondary, fontSize: 13, fontFamily: MONO }}>
            {toolName}
          </Text>
        ) : null}
        {reason ? (
          <Text style={{ color: theme.textSecondary, fontSize: 13, lineHeight: 19 }}>{reason}</Text>
        ) : null}
        <View style={styles.cardButtons}>
          <View style={styles.flex}>
            <PrimaryButton
              label="允许"
              disabled={busy}
              theme={theme}
              onPress={() => void run(() => client.respondPermission(pending.requestId, true))}
            />
          </View>
          <View style={styles.flex}>
            <SecondaryButton
              label="拒绝"
              disabled={busy}
              theme={theme}
              onPress={() => void run(() => client.respondPermission(pending.requestId, false))}
            />
          </View>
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
  listContent: { padding: 16, gap: 14, paddingBottom: 24 },
  userRow: { alignItems: 'flex-end' },
  userBubble: { maxWidth: '82%', borderRadius: 16, paddingHorizontal: 14, paddingVertical: 10 },
  assistantRow: { gap: 8 },
  reasoningHead: { flexDirection: 'row', alignItems: 'center', gap: 6 },
  foldHead: { flexDirection: 'row', alignItems: 'center', gap: 6 },
  foldBody: {
    gap: 8,
    borderLeftWidth: 2,
    paddingLeft: 10,
    marginLeft: 2,
  },
  // 操作图标贴紧排列（桌面消息栏 Gap 2–4）：间距过大时一排小图标会显得散。
  actions: { flexDirection: 'row', alignItems: 'center', gap: 4, marginTop: 2 },
  actionsLeft: { justifyContent: 'flex-start' },
  actionsRight: { justifyContent: 'flex-end' },
  actionButton: { width: 24, height: 24, alignItems: 'center', justifyContent: 'center' },
  actionTime: { fontSize: 12, paddingHorizontal: 4 },
  toolCard: { borderRadius: 10, borderWidth: StyleSheet.hairlineWidth, overflow: 'hidden' },
  toolHead: { flexDirection: 'row', alignItems: 'center', gap: 6, paddingHorizontal: 10, paddingVertical: 8 },
  toolBody: { borderTopWidth: StyleSheet.hairlineWidth, padding: 10, gap: 4 },
  toolLabel: { color: '#8a8a92', fontSize: 11 },
  toolText: { fontFamily: MONO, fontSize: 12, lineHeight: 17 },
  runningBar: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
    paddingHorizontal: 16,
    paddingVertical: 8,
    borderTopWidth: StyleSheet.hairlineWidth,
  },
  modelBar: { paddingHorizontal: 12, paddingTop: 6 },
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
  composer: {
    paddingHorizontal: 10,
    paddingTop: 6,
    paddingBottom: 8,
  },
  statusScroll: { flexGrow: 0, marginBottom: 6 },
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
    maxWidth: 150,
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
  sendButton: { width: 34, height: 34, borderRadius: 17, alignItems: 'center', justifyContent: 'center' },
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
