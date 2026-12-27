// 流式归约：把 TurnEvent 折成「一行正在生成的助手消息」。
//
// 设计取舍：历史消息仍由 buildHistory（history.ts）从快照生成，这里只管
// 正在跑的那一轮。两者最终交给同一套渲染组件，避免流式与历史两套显示逻辑漂移。
//
// 三条不变量（对应 web/src/store/useAppStore.ts 的流式分支）：
//   - 同一轮内：正文/思考/工具都追加到同一行，顺序是真实到达顺序；
//   - 换轮：开新行；上一轮若漏了 turn.finished（断线），也先结算进 settled；
//   - 去重键是 (turnId, seq)：重连会重放同一批事件，重复应用必须幂等。
//
// 纯函数：不碰 React、不碰网络，所有边界都能用 vitest 钉住。

import { deltaText, isRecord, payloadString, type TurnEvent } from './events';
import {
  messageText,
  type ContextBreakdown,
  type Message,
  type PendingInteraction,
  type PendingKind,
  type Citation,
  type ToolArtifact,
} from './contract';
import type { HistoryRow, RowPart, ToolView } from './history';
import { deriveRowBuckets } from './history';
import { toolTitle } from './work-groups';

export type StreamPhase = 'idle' | 'running' | 'finished';

/** 一轮失败/停止的可见原因（turn.finished.payload 的分类信息）。 */
export interface TurnFailure {
  /** error | cancelled（completed 不产生 failure）。 */
  status: string;
  title?: string;
  message?: string;
  retryable?: boolean;
}

/**
 * 运行中的上下文水位（model.step / context.compacted 事件）。
 *
 * 为什么放在流式归约里：容量面板要随每次模型调用刷新，而快照只在
 * turn.finished 后更新。事件归约天然带 (turnId, seq) 去重与重放幂等，
 * 比页面自己挂一个「最近一条 model.step」的 ref 更不容易在重连后错位。
 *
 * 口径与桌面 internal/ui/context_usage_live.go 一致：
 *   - contextTokens 取该步真实发送的输入 token（= 当前上下文占用）；
 *   - breakdown 是该步输入分类；压缩后置 null（作废，等下一步重估）。
 */
export interface LiveContextUsage {
  contextTokens: number;
  /**
   * 该步输入分类。
   *   - undefined：尚未收到拆解（旧版桌面的 model.step 不带该字段），
   *     展示层可回落快照的 lastBreakdown；
   *   - null：压缩后已作废，不能回落快照（那是压缩前的旧投影）；
   *   - 对象：该步的真实拆解。
   */
  breakdown?: ContextBreakdown | null;
}

export interface CompactionNotice {
  /** operationId；同一操作的多条事件原地替换。 */
  id: string;
  text: string;
  status: 'started' | 'completed' | 'failed' | 'skipped';
}

export interface StreamState {
  turnId: string | null;
  /** 当前轮已应用的最大 seq；换轮归零。 */
  lastSeq: number;
  phase: StreamPhase;
  /** 正在生成的助手行：片段按真实到达顺序（思考 / 正文 / 工具卡交错）。 */
  parts: RowPart[];
  /** 已结束、但快照还没追上的行：等下一次快照确认后由页面清空。 */
  settled: HistoryRow[];
  /** 事件里出现的待处理交互，与快照合并去重。 */
  pending: PendingInteraction[];
  /**
   * 压缩生命周期提示（context.compacting / context.compacted）。
   *
   * 与 parts 分开：压缩不是对话内容，不能进入模型历史；它只解释
   * 「历史为什么变短」。started 时渲染 spinner，completed/failed 原地替换。
   */
  compactionNotices: CompactionNotice[];
  /**
   * 每个 requestId 进入 pending 的**接收时刻**（毫秒，单调递增的本地时钟）。
   *
   * 用途只有一处：快照对账。快照的 pendingInteractions 是服务端实时状态，
   * 但它是在「请求发出那一刻」取到的——快照在途期间新到的事件不能因为
   * 「快照里没有」就被删掉，否则卡片会闪一下消失、随后又要等事件重放才回来。
   * 对账时只丢「快照请求发起前就已经收到」的项。
   */
  pendingSeenAt: Record<string, number>;
  /**
   * 当前这段思考的起始时刻（本地毫秒）。思考结束（正文/工具/轮末）时
   * 结算到对应 reasoning 片段的 durationMs，渲染层据此显示「思考 持续了 N 秒」。
   * 历史消息没有这个字段，降级为「思考 持续了几秒」。
   */
  reasoningStartedAt: number | null;
  /** 最近一轮的失败原因；新一轮开始时清空。 */
  failure: TurnFailure | null;
  /**
   * 当前正在重试的说明（如「正在重试模型请求…（2/10）」）。
   *
   * 为什么需要：429/5xx 退避对齐原版后最长可等 60 秒，流空闲超时更是 600 秒。
   * 没有这个提示，用户看到的是「正在思考」长时间不动，会以为卡死。
   * 收到正文/工具增量或轮末时清空。
   */
  retrying: string | null;
  /**
   * 运行中的上下文水位；跨轮保留（新一轮第一步 model.step 到来前，
   * 圆环继续显示上一轮最后一步的值，与桌面 LastPromptTokens 语义一致）。
   * 换会话 / /clear / /compact 时由页面重置。
   */
  liveUsage: LiveContextUsage | null;
}

export function emptyStream(): StreamState {
  return {
    turnId: null,
    lastSeq: 0,
    phase: 'idle',
    parts: [],
    settled: [],
    pending: [],
    compactionNotices: [],
    pendingSeenAt: {},
    reasoningStartedAt: null,
    failure: null,
    retrying: null,
    liveUsage: null,
  };
}

function activeRow(state: StreamState): HistoryRow | null {
  if (!state.turnId) return null;
  if (state.parts.length === 0) return null;
  const row: HistoryRow = {
    kind: 'assistant',
    key: `stream-${state.turnId}`,
    text: '',
    parts: state.parts,
    streaming: true,
  };
  // 与历史行走同一套派生：最后一段正文是常驻答案，其余进折叠区。
  deriveRowBuckets(row);
  return row;
}

/** streamRows 返回「已结算的流式行 + 当前活动行」，历史行由调用方拼在前面。 */
export function streamRows(state: StreamState): HistoryRow[] {
  const row = activeRow(state);
  return row ? [...state.settled, row] : state.settled;
}

/** streamText 返回当前轮流式正文全文（含旁白），通知预览等场景用。 */
export function streamText(state: StreamState): string {
  let out = '';
  for (const part of state.parts) {
    if (part.kind === 'text') out += part.text;
  }
  return out;
}

/**
 * liveActivityLabel 把当前轮的最后一个片段折成一句「现在在跑什么」。
 *
 * 只给输入框上方的运行条用：工时已经由消息折叠头承担（「工作中 N 秒」），
 * 运行条再显示同一个数字就是重复。返回 null 表示还没有可描述的活动
 * （轮次刚起跑、事件流未重放、模型正在写正文），调用方回退到「工作中」。
 */
export function liveActivityLabel(parts: RowPart[]): string | null {
  const last = parts[parts.length - 1];
  if (!last) return null;
  if (last.kind === 'reasoning') return '正在思考';
  if (last.kind === 'tool' && last.tool.status === 'running') {
    return `正在执行 ${toolTitle(last.tool)}`;
  }
  return null;
}

/**
 * mergeLiveIntoHistory 把快照里「当前轮的部分消息」与流式活动行合并。
 *
 * 为什么需要：轮次进行中每 10 秒检查点落盘，手机端拉到的快照可能已经包含
 * 当前轮的前几步（assistant 消息）。buildHistory 会把它画成一条历史行，
 * 而事件流还在生成同一条轮次的活动行——不合并就会出现「已工作 N 秒」+
 * 操作按钮 + 「工作中 M 秒」两段，看起来像同一轮被拆开。
 *
 * 只合并「最后一条助手行落在最后一条用户消息之后」的情况：合成轮刚起跑、
 * 快照还停在上一轮收尾时，最后一条助手行属于上一轮，不能并进来。
 *
 * 合并后的行沿用活动行的 streaming 标记与实时工时；操作按钮等轮末快照
 * 追平后再出现。片段按工具 callId 与文本内容去重（事件环可能重放过同一批）。
 */
export function mergeLiveIntoHistory(
  history: HistoryRow[],
  live: HistoryRow | null,
  messages: Message[],
): { history: HistoryRow[]; live: HistoryRow | null } {
  if (!live) return { history, live: null };

  let lastUser = -1;
  for (let i = messages.length - 1; i >= 0; i--) {
    if (messages[i].role === 'user') {
      lastUser = i;
      break;
    }
  }
  let index = -1;
  for (let i = history.length - 1; i >= 0; i--) {
    if (history[i].kind === 'assistant') {
      index = i;
      break;
    }
  }
  if (index < 0) return { history, live };
  const base = history[index];
  if (base.sourceIndex == null || base.sourceIndex <= lastUser) {
    return { history, live };
  }

  const merged: HistoryRow = {
    ...live,
    // 轮末操作（编辑/分支/删除）仍要定位到快照里的真实消息。
    sourceIndex: base.sourceIndex,
    endIndex: base.endIndex,
    createdAt: base.createdAt ?? live.createdAt,
    parts: mergeParts(base.parts ?? [], live.parts ?? []),
  };
  deriveRowBuckets(merged);
  return {
    history: [...history.slice(0, index), merged, ...history.slice(index + 1)],
    live: null,
  };
}

/** mergeParts 拼接两段片段，按工具 callId 与文本内容去重。 */
function mergeParts(earlier: RowPart[], later: RowPart[]): RowPart[] {
  const out = [...earlier];
  const callIds = new Set<string>();
  const texts = new Set<string>();
  for (const part of earlier) {
    if (part.kind === 'tool') callIds.add(part.tool.callId);
    else texts.add(part.text);
  }
  for (const part of later) {
    if (part.kind === 'tool') {
      if (callIds.has(part.tool.callId)) continue;
      callIds.add(part.tool.callId);
    } else {
      if (texts.has(part.text)) continue;
      texts.add(part.text);
    }
    out.push(part);
  }
  return out;
}

/**
 * streamApplyEvent 应用一条事件。
 *
 * 交互请求（permission/question/plan）先处理：它们可能不属于任何一轮，
 * 被 turnId 过滤掉就会让用户永远看不到审批卡。
 *
 * asked → settled 成对消费：settled 按 RequestID 移除卡片，不依赖「当前显示」。
 * 两者都在同一 (turnId, seq) 重放环里，重进页面重放整轮时
 * asked → settled 自然抵消，已结算的旧卡片不会被当成新请求复活。
 */
export function streamApplyEvent(state: StreamState, ev: TurnEvent): StreamState {
  if (ev.kind === 'permission.settled' || ev.kind === 'question.settled' || ev.kind === 'plan.approval.settled') {
    const requestId = payloadString(ev.payload, 'requestId');
    if (!requestId) return state;
    if (!state.pending.some((p) => p.requestId === requestId)) return state;
    const { [requestId]: _dropped, ...pendingSeenAt } = state.pendingSeenAt;
    return {
      ...state,
      pending: state.pending.filter((p) => p.requestId !== requestId),
      pendingSeenAt,
    };
  }

  if (ev.kind === 'permission.asked' || ev.kind === 'question.asked' || ev.kind === 'plan.approval.asked') {
    const pending = pendingFromEvent(ev);
    if (!pending) return state;
    if (state.pending.some((p) => p.requestId === pending.requestId)) return state;
    return {
      ...state,
      pending: [...state.pending, pending],
      pendingSeenAt: { ...state.pendingSeenAt, [pending.requestId]: nextPendingStamp() },
    };
  }

  const turnId = ev.turnId || state.turnId;
  if (!turnId) return state; // 没有轮次身份的事件无法归属，丢弃

  let base = state;
  if (turnId !== state.turnId) {
    base = beginTurn(state, turnId);
  } else if (ev.seq > 0 && ev.seq <= state.lastSeq) {
    return state; // 重连重放 / 乱序过期
  }
  const lastSeq = Math.max(base.lastSeq, ev.seq || 0);

  switch (ev.kind) {
    case 'turn.started':
      return { ...base, turnId, lastSeq, phase: 'running', failure: null, retrying: null };
    case 'text.delta': {
      const text = deltaText(ev.payload);
      if (!text) return { ...base, turnId, lastSeq };
      return {
        ...base,
        turnId,
        lastSeq,
        phase: 'running',
        retrying: null,
        // 正文开始意味着上一段思考结束：结算耗时，供「思考 持续了 N 秒」。
        parts: appendDelta(
          settleReasoning(base.parts, base.reasoningStartedAt, Date.now()),
          { kind: 'text', text },
        ),
        reasoningStartedAt: null,
      };
    }
    case 'reasoning.delta': {
      const text = deltaText(ev.payload);
      if (!text) return { ...base, turnId, lastSeq };
      return {
        ...base,
        turnId,
        lastSeq,
        phase: 'running',
        retrying: null,
        reasoningStartedAt: base.reasoningStartedAt ?? Date.now(),
        parts: appendDelta(base.parts, { kind: 'reasoning', text }),
      };
    }
    case 'tool.start':
      return {
        ...base,
        turnId,
        lastSeq,
        phase: 'running',
        retrying: null,
        parts: [
          ...settleReasoning(base.parts, base.reasoningStartedAt, Date.now()),
          { kind: 'tool', tool: toolStart(ev) },
        ],
        reasoningStartedAt: null,
      };
    case 'tool.end':
      return { ...base, turnId, lastSeq, phase: 'running', parts: toolEnd(base.parts, ev) };
    case 'citations': {
      const p = (ev.payload ?? {}) as Record<string, unknown>;
      const citations = Array.isArray(p.citations) ? (p.citations as Citation[]) : [];
      if (!citations.length) return { ...base, turnId, lastSeq };
      return {
        ...base,
        turnId,
        lastSeq,
        parts: attachCitations(base.parts, citations),
      };
    }
    case 'model.step':
      // 每次模型调用结束即刷新水位：一轮跑几分钟时圆环不再全程不动。
      return { ...base, turnId, lastSeq, liveUsage: applyStepUsage(base.liveUsage, ev.payload) };
    case 'model.retrying': {
      const p = (ev.payload ?? {}) as Record<string, unknown>;
      const kind = typeof p.kind === 'string' ? p.kind : '';
      const attempt = typeof p.attempt === 'number' ? p.attempt : 0;
      const maxAttempts = typeof p.maxAttempts === 'number' ? p.maxAttempts : 0;
      const waitMs = typeof p.waitMs === 'number' ? p.waitMs : 0;
      let msg = kind === 'stream_recovery' ? '正在恢复中断的模型流…' : '正在重试模型请求…';
      if (attempt > 0 && maxAttempts > 0) msg += `（${attempt}/${maxAttempts}）`;
      if (waitMs >= 1000) msg += `，${Math.round(waitMs / 1000)} 秒后重试`;
      return { ...base, turnId, lastSeq, phase: 'running', retrying: msg };
    }
    case 'stream.discarded': {
      // 断流恢复：内核即将从安全锚点重发同一请求，新流会从头开始吐。
      // 先按内核统计的字符数倒摘掉已画出的半截正文/思考，否则两段会拼在一起。
      const p = (ev.payload ?? {}) as Record<string, unknown>;
      const textChars = typeof p.discardedTextChars === 'number' ? p.discardedTextChars : 0;
      const reasoningChars =
        typeof p.discardedReasoningChars === 'number' ? p.discardedReasoningChars : 0;
      if (textChars <= 0 && reasoningChars <= 0) {
        return { ...base, turnId, lastSeq };
      }
      return {
        ...base,
        turnId,
        lastSeq,
        phase: 'running',
        // 思考已被摘下，本段计时随之作废：重来的思考是新的段。
        reasoningStartedAt: reasoningChars > 0 ? null : base.reasoningStartedAt,
        parts: discardTail(base.parts, textChars, reasoningChars),
      };
    }
    case 'context.compacting': {
      // 压缩生命周期：started 立即出现，completed/failed/skipped 原地替换。
      const p = isRecord(ev.payload) ? ev.payload : {};
      const status = typeof p.status === 'string' ? p.status : 'started';
      const trigger = typeof p.trigger === 'string' ? p.trigger : 'auto';
      const id =
        typeof p.operationId === 'string' && p.operationId
          ? p.operationId
          : `compact_${lastSeq}`;
      const pre = positiveNumber(p, 'preTokens');
      const post = positiveNumber(p, 'postTokens');
      const error = typeof p.error === 'string' ? p.error : '';
      const notice: CompactionNotice = {
        id,
        text: compactionNoticeText(status, trigger, pre, post, error),
        status:
          status === 'completed' || status === 'failed' || status === 'skipped'
            ? status
            : 'started',
      };
      return {
        ...base,
        turnId,
        lastSeq,
        compactionNotices: upsertCompactionNotice(base.compactionNotices, notice),
      };
    }
    case 'context.compacted': {
      // 压缩成功立即回落；blocked（postTokens<=0）表示压缩被拒绝，不动水位。
      // 兼容旧服务端：没有 context.compacting 时也要补一条提示。
      const p = isRecord(ev.payload) ? ev.payload : {};
      const trigger = typeof p.trigger === 'string' ? p.trigger : 'auto';
      const pre = positiveNumber(p, 'preTokens');
      const post = positiveNumber(p, 'postTokens');
      const text = compactionNoticeText('completed', trigger, pre, post, '');
      const exists = base.compactionNotices.some(
        (n) => n.text === text && n.status === 'completed',
      );
      return {
        ...base,
        turnId,
        lastSeq,
        liveUsage: applyCompactionUsage(base.liveUsage, ev.payload),
        compactionNotices: exists
          ? base.compactionNotices
          : upsertCompactionNotice(base.compactionNotices, {
              id: `compact_${lastSeq}`,
              text,
              status: 'completed',
            }),
      };
    }
    case 'turn.finished':
      return finishTurn(
        {
          ...base,
          turnId,
          lastSeq,
          parts: settleReasoning(base.parts, base.reasoningStartedAt, Date.now()),
          reasoningStartedAt: null,
          // 轮末不再有「重试中」语义：留着会让失败轮显示一个矛盾的提示。
          retrying: null,
        },
        failureOf(ev),
      );
    default:
      // 其余事件（memory.recalled / subagent …）只推进序号，不进入行模型。
      return { ...base, turnId, lastSeq };
  }
}

/**
 * appendDelta 把增量拼到最后一个同类片段上；类型切换（正文 ↔ 思考 ↔ 工具）
 * 就开新片段。与历史行不同，增量之间是**直接相连**的，不能插分隔符。
 */
/**
 * attachCitations 把角标挂到末尾那段正文上。
 *
 * 只认末尾正文段：事件在「这一步的正文已经流完」时到达，目标就是它。
 * 末尾是思考/工具（该步只有调用没有正文）时丢弃——没有正文可标注。
 */
function attachCitations(parts: RowPart[], citations: Citation[]): RowPart[] {
  const last = parts[parts.length - 1];
  if (last?.kind !== 'text') return parts;
  return [...parts.slice(0, -1), { ...last, citations }];
}

function appendDelta(parts: RowPart[], part: RowPart): RowPart[] {
  const last = parts[parts.length - 1];
  if (last?.kind === 'reasoning' && part.kind === 'reasoning') {
    // 展开保留 durationMs：思考结束后仍可能收到迟到的增量。
    return [...parts.slice(0, -1), { ...last, text: last.text + part.text }];
  }
  if (last?.kind === 'text' && part.kind === 'text') {
    // 保留 citations：角标事件可能先于同一段的后续增量到达。
    return [...parts.slice(0, -1), { ...last, text: last.text + part.text }];
  }
  return [...parts, part];
}

/**
 * settleReasoning 给最后一段未结算的思考补上耗时。
 *
 * 只在「思考 → 正文/工具/轮末」的边界调用；没有起始时刻（历史行或
 * 思考还没开始）时原样返回，渲染层降级为「思考 持续了几秒」。
 */
function settleReasoning(
  parts: RowPart[],
  startedAt: number | null,
  now: number,
): RowPart[] {
  if (startedAt == null) return parts;
  const last = parts[parts.length - 1];
  if (last?.kind !== 'reasoning' || last.durationMs != null) return parts;
  return [...parts.slice(0, -1), { ...last, durationMs: Math.max(0, now - startedAt) }];
}

/**
 * discardTail 从末尾按字符数摘掉未提交的流式输出（断流恢复专用）。
 *
 * 与内核 model.DiscardTail 同一语义：正文与思考各按自己的字符数倒摘，
 * 摘不满就继续往前一段摘；工具卡不在范围内（半截工具调用从未结算）。
 * JS 的 string.length 是 UTF-16 码元，而内核按 Go 的 rune（码点）计数——
 * 含 emoji 时两者会差 1~2 个字符，因此这里显式按码点切，避免把代理对切坏。
 */
function discardTail(parts: RowPart[], textChars: number, reasoningChars: number): RowPart[] {
  let textLeft = textChars;
  let reasoningLeft = reasoningChars;
  const out = parts.slice();
  for (let i = out.length - 1; i >= 0 && (textLeft > 0 || reasoningLeft > 0); i--) {
    const p = out[i];
    if (p.kind === 'text' && textLeft > 0) {
      const kept = trimTailCodePoints(p.text, textLeft);
      textLeft -= codePointLength(p.text) - codePointLength(kept);
      out[i] = { ...p, text: kept };
    } else if (p.kind === 'reasoning' && reasoningLeft > 0) {
      const kept = trimTailCodePoints(p.text, reasoningLeft);
      reasoningLeft -= codePointLength(p.text) - codePointLength(kept);
      out[i] = { ...p, text: kept };
    }
  }
  // 摘空的片段直接移除：留下空段会让 appendDelta 误判「末尾仍是同类」。
  return out.filter(
    (p) => !((p.kind === 'text' || p.kind === 'reasoning') && p.text === ''),
  );
}

/** codePointLength 按 Unicode 码点计数，与内核 Go 的 rune 口径一致。 */
function codePointLength(s: string): number {
  return Array.from(s).length;
}

/** trimTailCodePoints 从末尾摘掉最多 n 个码点。 */
function trimTailCodePoints(s: string, n: number): string {
  if (n <= 0) return s;
  const runes = Array.from(s);
  if (n >= runes.length) return '';
  return runes.slice(0, runes.length - n).join('');
}

/** beginTurn 处理换轮：上一轮漏收 turn.finished 时先把它结算，避免内容混进新行。 */
function beginTurn(state: StreamState, turnId: string): StreamState {
  const carry = state.phase === 'running' ? settledRow(state) : null;
  return {
    turnId,
    lastSeq: 0,
    phase: 'running',
    parts: [],
    settled: carry ? [...state.settled, carry] : state.settled,
    pending: state.pending,
    pendingSeenAt: state.pendingSeenAt,
    reasoningStartedAt: null,
    failure: null,
    // 换轮即作废：上一轮的「重试中」不能带到新一轮。
    retrying: null,
    // 水位跨轮保留：新一轮第一步 model.step 到来前，圆环继续显示上一轮
    // 最后一步的值，而不是闪回更早的快照记录。
    liveUsage: state.liveUsage,
    // 压缩提示跨轮保留：它解释的是「历史为什么变短」，属于会话级事实。
    compactionNotices: state.compactionNotices,
  };
}

/** settledRow 把活动行转成已结算行：去掉 streaming 标记，折叠标题回到「已工作」。 */
function settledRow(state: StreamState): HistoryRow | null {
  const row = activeRow(state);
  if (!row) return null;
  return { ...row, streaming: undefined };
}

function finishTurn(state: StreamState, failure: TurnFailure | null): StreamState {
  const row = settledRow(state);
  return {
    ...state,
    phase: 'finished',
    parts: [],
    settled: row ? [...state.settled, row] : state.settled,
    failure,
  };
}

/** failureOf 从 turn.finished payload 读分类信息；completed 返回 null。 */
function failureOf(ev: TurnEvent): TurnFailure | null {
  const status = payloadString(ev.payload, 'status');
  if (!status || status === 'completed') return null;
  const title = payloadString(ev.payload, 'errorTitle');
  const message = payloadString(ev.payload, 'errorMessage');
  const retryable = isRecord(ev.payload) && ev.payload.retryable === true;
  return {
    status,
    title: title || undefined,
    message: message || undefined,
    retryable,
  };
}

/** failureText 给 UI 用的失败文案；取消单独表述，不显示成红色错误。 */
export function failureText(failure?: TurnFailure | null): string {
  if (!failure) return '';
  if (failure.status === 'cancelled') return '已停止';
  return failure.message || failure.title || '本轮失败';
}

/** positiveNumber 读 payload 里的正数字段；缺失/畸形/非正数一律给 0。 */
function positiveNumber(payload: unknown, key: string): number {
  if (!isRecord(payload)) return 0;
  const value = payload[key];
  return typeof value === 'number' && Number.isFinite(value) && value > 0 ? value : 0;
}

/**
 * breakdownOf 解析 model.step 里的输入分类。
 *
 * 全零视为「没有可展示的分类」（与 Go 侧 ContextBreakdown.IsZero 一致）：
 * 返回 null 让调用方保留旧值，避免一帧空拆解把占比条清空。
 */
function breakdownOf(payload: unknown): ContextBreakdown | null {
  if (!isRecord(payload)) return null;
  const out: ContextBreakdown = {};
  let sum = 0;
  for (const key of ['messages', 'systemTools', 'mcpTools', 'skills', 'systemPrompt', 'other'] as const) {
    const value = positiveNumber(payload, key);
    if (value <= 0) continue;
    out[key] = value;
    sum += value;
  }
  if (sum <= 0) return null;
  const total = positiveNumber(payload, 'total');
  if (total > 0) out.total = total;
  return out;
}

/**
 * applyStepUsage 把一次模型调用的用量折进水位。
 *
 * 与桌面 applyModelStepUsageLocked 同口径：contextTokens<=0（畸形事件）
 * 不覆盖现有水位；breakdown 缺失/全零时保留旧值（分类是慢变量）。
 */
function applyStepUsage(prev: LiveContextUsage | null, payload: unknown): LiveContextUsage | null {
  if (!isRecord(payload)) return prev;
  const contextTokens = positiveNumber(payload, 'contextTokens');
  const breakdown = breakdownOf(payload.breakdown);
  if (contextTokens <= 0 && !breakdown) return prev;
  return {
    contextTokens: contextTokens > 0 ? contextTokens : (prev?.contextTokens ?? 0),
    // 缺拆解时保留旧值（含 undefined / 压缩后的 null），不凭空造分类。
    breakdown: breakdown ?? prev?.breakdown,
  };
}

/**
 * applyCompactionUsage 在压缩完成后立即回落水位。
 *
 * postTokens<=0 的通知（如 rapid-refill 熔断的 blocked 提示）不动水位：
 * 那类事件表示「压缩被拒绝」，上下文没有变小。压缩后的分类按压缩前算，
 * 立即作废，等下一步 model.step 带来新投影。
 */
function applyCompactionUsage(
  prev: LiveContextUsage | null,
  payload: unknown,
): LiveContextUsage | null {
  const postTokens = positiveNumber(payload, 'postTokens');
  if (postTokens <= 0) return prev;
  return { contextTokens: postTokens, breakdown: null };
}

/** upsertCompactionNotice 按 operationId 原地替换，避免同一操作堆出多行。 */
function upsertCompactionNotice(
  notices: CompactionNotice[],
  next: CompactionNotice,
): CompactionNotice[] {
  const idx = notices.findIndex((n) => n.id === next.id);
  const merged = idx < 0 ? [...notices, next] : notices.slice();
  if (idx >= 0) merged[idx] = next;
  // 只保留最近 5 条：长会话反复压缩时，提示不能无限堆在对话流里。
  return merged.length > 5 ? merged.slice(merged.length - 5) : merged;
}

/** compactionNoticeText 把压缩生命周期翻译成对话流分隔行文案。 */
function compactionNoticeText(
  status: string,
  trigger: string,
  pre: number,
  post: number,
  error: string,
): string {
  if (status === 'started' || status === 'retrying') return '正在压缩上下文…';
  if (status === 'failed') return `上下文压缩失败：${error || '未知错误'}`;
  if (status === 'skipped') return '上下文无需压缩。';
  switch (trigger) {
    case 'manual':
      return '上下文已手动压缩。';
    case 'reactive':
      return '上下文超出模型窗口，已压缩并重试本轮。';
    case 'local':
      return '上下文已压缩：较早的对话已折叠，最近内容仍完整保留。';
    case 'micro':
      return '已清理较早的工具输出以节省上下文。';
    case 'blocked':
      return '上下文反复超出模型窗口，已停止自动压缩。';
    default:
      return pre > 0
        ? `上下文已自动压缩（约 ${pre} → ${post} token）。`
        : '上下文已自动压缩。';
  }
}

function toolStart(ev: TurnEvent): ToolView {
  const input = isRecord(ev.payload) ? ev.payload.input : undefined;
  return {
    callId: payloadString(ev.payload, 'callId'),
    name: payloadString(ev.payload, 'name'),
    input: typeof input === 'string' ? input : input == null ? '' : JSON.stringify(input),
    output: '',
    isError: false,
    status: 'running',
  };
}

function toolEnd(parts: RowPart[], ev: TurnEvent): RowPart[] {
  const callId = payloadString(ev.payload, 'callId');
  if (!callId) return parts;
  const output = payloadString(ev.payload, 'output');
  const err = payloadString(ev.payload, 'error');
  const artifacts = toolArtifacts(ev.payload);
  const durationMs = positiveNumber(ev.payload, 'durationMs');
  let matched = false;
  const next = parts.map((part) => {
    if (part.kind !== 'tool' || part.tool.callId !== callId) return part;
    matched = true;
    const tool: ToolView = {
      ...part.tool,
      output: err ? output || err : output,
      isError: Boolean(err),
      status: err ? 'error' : 'done',
      ...(artifacts ? { artifacts } : {}),
      ...(durationMs > 0 ? { durationMs } : {}),
    };
    return { kind: 'tool' as const, tool };
  });
  // 结果先于调用到达（历史被截断/事件丢失）：丢弃，不凭空造卡。
  return matched ? next : parts;
}

/** toolArtifacts 解析 tool.end 里的产物清单；畸形项逐条丢弃。 */
function toolArtifacts(payload: unknown): ToolArtifact[] | undefined {
  if (!isRecord(payload) || !Array.isArray(payload.artifacts)) return undefined;
  const out: ToolArtifact[] = [];
  for (const value of payload.artifacts) {
    if (!isRecord(value)) continue;
    const id = payloadString(value, 'id');
    if (!id) continue;
    out.push({
      id,
      kind: payloadString(value, 'kind') || 'file',
      path: payloadString(value, 'path') || undefined,
      name: payloadString(value, 'name') || undefined,
      mime: payloadString(value, 'mime') || undefined,
      bytes: typeof value.bytes === 'number' ? value.bytes : undefined,
      width: typeof value.width === 'number' ? value.width : undefined,
      height: typeof value.height === 'number' ? value.height : undefined,
      label: payloadString(value, 'label') || undefined,
    });
  }
  return out.length ? out : undefined;
}

function pendingFromEvent(ev: TurnEvent): PendingInteraction | null {
  const requestId = payloadString(ev.payload, 'requestId');
  if (!requestId) return null;
  const kind: PendingKind =
    ev.kind === 'permission.asked'
      ? 'permission'
      : ev.kind === 'question.asked'
        ? 'question'
        : 'plan.approval';
  const sessionId = payloadString(ev.payload, 'sessionId');
  return { kind, requestId, sessionId: sessionId || undefined, payload: ev.payload };
}

/** mergePending 合并快照与事件里的待处理交互：快照在前，requestId 去重。 */
export function mergePending(
  snapshot: PendingInteraction[] | null | undefined,
  extra: PendingInteraction[],
): PendingInteraction[] {
  const out: PendingInteraction[] = [];
  const seen = new Set<string>();
  for (const item of [...(snapshot ?? []), ...extra]) {
    if (seen.has(item.requestId)) continue;
    seen.add(item.requestId);
    out.push(item);
  }
  return out;
}

/** markAnswered 答复成功后本地移除卡片，不等快照刷新。 */
export function markAnswered(state: StreamState, requestId: string): StreamState {
  if (!state.pending.some((p) => p.requestId === requestId)) return state;
  const { [requestId]: _dropped, ...pendingSeenAt } = state.pendingSeenAt;
  return {
    ...state,
    pending: state.pending.filter((p) => p.requestId !== requestId),
    pendingSeenAt,
  };
}

/**
 * nextPendingStamp 返回当前时刻作为「pending 项接收时间」的标记。
 *
 * 用单调递增的本地读数而不是数组下标/序号：对账要回答的是
 * 「它是在快照请求之前还是之后到的」，必须能和 Date.now() 直接比较。
 * 同毫秒内连续收到两条事件时自增 1，保证严格递增（不会出现两项同刻、
 * 对账时被一起误判）。
 */
let lastPendingStamp = 0;
export function nextPendingStamp(): number {
  const now = Date.now();
  lastPendingStamp = now > lastPendingStamp ? now : lastPendingStamp + 1;
  return lastPendingStamp;
}

/**
 * reconcilePending 用快照做权威对账（手机端打开会话 / 前后台切换 / 轮末刷新）。
 *
 * 规则：
 *   - 快照返回的 pendingInteractions 是事实：快照里有的保留；
 *   - 快照里**没有**的流式项，只有当它是在 `requestStartedAt` 之前收到的才丢弃
 *     —— 快照在途期间新到的事件不能被误删（否则卡片会闪一下消失）；
 *   - `requestStartedAt` ≤ 0 表示调用方没给出请求发起时刻：此时不删不确定项
 *     （保守模式），结算交给 settled 事件与后续带时间戳的快照。
 *
 * 返回的 state.pending 仍是「事件侧」的投影；快照项由调用方在渲染时
 * 与 mergePending 合并（保持既有的「快照在前」展示顺序）。
 */
export function reconcilePending(
  state: StreamState,
  snapshot: PendingInteraction[] | null | undefined,
  requestStartedAt: number,
): StreamState {
  const known = new Set((snapshot ?? []).map((item) => item.requestId));
  const keep: PendingInteraction[] = [];
  const pendingSeenAt: Record<string, number> = {};
  let changed = false;
  for (const item of state.pending) {
    const seenAt = state.pendingSeenAt[item.requestId] ?? 0;
    const settleBeforeSnapshot = requestStartedAt > 0 && seenAt < requestStartedAt;
    // 已知项一律保留（快照已确认它还在等）；只有「请求发出前就已收到、
    // 快照里却没有」的项才判为已结算。
    if (known.has(item.requestId) || !settleBeforeSnapshot) {
      keep.push(item);
      pendingSeenAt[item.requestId] = seenAt;
    } else {
      changed = true;
    }
  }
  if (!changed) return state;
  return { ...state, pending: keep, pendingSeenAt };
}

/**
 * settledCovered 判断快照里是否已经包含这些已结算的流式行。
 *
 * 为什么要按内容判断而不是按「消息条数」：turn.finished 时消息可能还没落盘，
 * 而用户消息可能先落盘 —— 只数条数会把「只有用户消息的快照」误判成追平，
 * 于是清掉流式行、界面闪一下空白。
 *
 * `from` 是本轮开始前的快照条数，只在新增消息里找，避免与更早的同文回答混淆。
 */
export function settledCovered(messages: Message[], from: number, rows: HistoryRow[]): boolean {
  if (!rows.length) return false;
  const fresh = messages.slice(Math.max(0, from));
  const assistantTexts: string[] = [];
  const callIds = new Set<string>();
  for (const m of fresh) {
    if (m.role !== 'assistant') continue;
    const text = messageText(m).trim();
    if (text) assistantTexts.push(text);
    for (const call of m.toolCalls ?? []) callIds.add(call.id);
  }

  // 一轮正文可能被落盘拆成多条 assistant 消息（中间夹工具/旁白），
  // 而流式行把它们拼成了一整段；只逐条比对会永远判不中，结算行残留、
  // 与快照行重复显示。这里额外把本轮助手正文拼起来，按去空白后的
  // 全文/后缀比对一次。
  const joinedSquashed = assistantTexts.join('\n\n').replace(/\s+/g, '');
  const squash = (text: string) => text.replace(/\s+/g, '');

  return rows.every((row) => {
    const text = row.text.trim();
    if (text) {
      if (assistantTexts.some((t) => t === text || t.endsWith(text))) return true;
      const needle = squash(text);
      if (!needle || !joinedSquashed) return false;
      return (
        joinedSquashed === needle ||
        joinedSquashed.endsWith(needle) ||
        // 正文较长时允许是拼接全文的一部分（例如快照多了收尾提示）。
        (needle.length >= 16 && joinedSquashed.includes(needle))
      );
    }
    if (row.tools?.length) return row.tools.every((tool) => callIds.has(tool.callId));
    return false;
  });
}

/**
 * streamIsRunning 综合流式状态与快照判断是否在跑。
 *
 * 快照的 running 可能过期（轮刚结束），所以已结算的同一轮以流为准；
 * 但若快照的 lastTurnId 已经更新（排队续发的新轮），仍要显示生成中。
 */
export function streamIsRunning(state: StreamState, snapRunning: boolean, snapLastTurnId?: string): boolean {
  if (state.phase === 'running') return true;
  if (state.phase === 'finished' && state.turnId && (snapLastTurnId ?? '') === state.turnId) return false;
  return snapRunning;
}
