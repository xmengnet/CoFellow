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

import { deltaText, isRecord, payloadString, type TurnEvent } from '../api/events';
import {
  messageText,
  type Message,
  type PendingInteraction,
  type PendingKind,
  type ToolArtifact,
} from '../api/types';
import type { HistoryRow, RowPart, ToolView } from './history';
import { deriveRowBuckets } from './history';

export type StreamPhase = 'idle' | 'running' | 'finished';

/** 一轮失败/停止的可见原因（turn.finished.payload 的分类信息）。 */
export interface TurnFailure {
  /** error | cancelled（completed 不产生 failure）。 */
  status: string;
  title?: string;
  message?: string;
  retryable?: boolean;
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
  /** 最近一轮的失败原因；新一轮开始时清空。 */
  failure: TurnFailure | null;
}

export function emptyStream(): StreamState {
  return {
    turnId: null,
    lastSeq: 0,
    phase: 'idle',
    parts: [],
    settled: [],
    pending: [],
    failure: null,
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
 * streamApplyEvent 应用一条事件。
 *
 * 交互请求（permission/question/plan）先处理：它们可能不属于任何一轮，
 * 被 turnId 过滤掉就会让用户永远看不到审批卡。
 */
export function streamApplyEvent(state: StreamState, ev: TurnEvent): StreamState {
  if (ev.kind === 'permission.asked' || ev.kind === 'question.asked' || ev.kind === 'plan.approval.asked') {
    const pending = pendingFromEvent(ev);
    if (!pending) return state;
    if (state.pending.some((p) => p.requestId === pending.requestId)) return state;
    return { ...state, pending: [...state.pending, pending] };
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
      return { ...base, turnId, lastSeq, phase: 'running', failure: null };
    case 'text.delta': {
      const text = deltaText(ev.payload);
      if (!text) return { ...base, turnId, lastSeq };
      return {
        ...base,
        turnId,
        lastSeq,
        phase: 'running',
        parts: appendDelta(base.parts, { kind: 'text', text }),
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
        parts: appendDelta(base.parts, { kind: 'reasoning', text }),
      };
    }
    case 'tool.start':
      return {
        ...base,
        turnId,
        lastSeq,
        phase: 'running',
        parts: [...base.parts, { kind: 'tool', tool: toolStart(ev) }],
      };
    case 'tool.end':
      return { ...base, turnId, lastSeq, phase: 'running', parts: toolEnd(base.parts, ev) };
    case 'turn.finished':
      return finishTurn({ ...base, turnId, lastSeq }, failureOf(ev));
    default:
      // 其余事件（context.compacted / memory.recalled / subagent / model.step …）
      // 只推进序号，不进入行模型。
      return { ...base, turnId, lastSeq };
  }
}

/**
 * appendDelta 把增量拼到最后一个同类片段上；类型切换（正文 ↔ 思考 ↔ 工具）
 * 就开新片段。与历史行不同，增量之间是**直接相连**的，不能插分隔符。
 */
function appendDelta(parts: RowPart[], part: RowPart): RowPart[] {
  const last = parts[parts.length - 1];
  if (last?.kind === 'reasoning' && part.kind === 'reasoning') {
    return [...parts.slice(0, -1), { kind: 'reasoning', text: last.text + part.text }];
  }
  if (last?.kind === 'text' && part.kind === 'text') {
    return [...parts.slice(0, -1), { kind: 'text', text: last.text + part.text }];
  }
  return [...parts, part];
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
    failure: null,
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
  return { ...state, pending: state.pending.filter((p) => p.requestId !== requestId) };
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
