// TurnEvent 线格式（与 Go internal/core/types/events.go 对齐）。
//
// SSE 的 data: 是整条 TurnEvent JSON，id: 是 seq，event: 是 kind。kind 与 data
// 里的 kind 重复，以 data 为准——event: 那行只用来让客户端注册监听器。
//
// seq 语义（最容易写错）：只在同一 (sessionId, turnId) 内从 1 递增，**换轮归零**。
// 续订/去重键必须是 (turnId, seq)，不能当会话级序号用。

export interface TurnEvent {
  sessionId?: string;
  turnId?: string;
  seq: number;
  at?: string;
  kind: string;
  payload?: unknown;
}

/**
 * 服务端会以自定义 event: 名推送；浏览器 EventSource 语义下不显式注册就会
 * 静默丢事件，react-native-sse 同理。这里集中列出，供 sse.ts 注册。
 *
 * context.compacted / memory.recalled / subagent / model.step 目前手机端
 * 不渲染，但照样注册：漏注册会让日志里完全看不到服务端发了什么。
 */
export const SESSION_EVENT_KINDS = [
  'turn.started',
  'step.started',
  'reasoning.delta',
  'text.delta',
  'tool.start',
  'tool.end',
  'turn.finished',
  'permission.asked',
  'question.asked',
  'plan.approval.asked',
  // 交互结算：与 asked 成对，漏注册会让「已答复的卡片」永远收不到撤卡信号。
  'permission.settled',
  'question.settled',
  'plan.approval.settled',
  'context.compacted',
  'memory.recalled',
  'subagent',
  'model.step',
] as const;

export type SessionEventKind = (typeof SESSION_EVENT_KINDS)[number];

function isRecord(v: unknown): v is Record<string, unknown> {
  return typeof v === 'object' && v !== null && !Array.isArray(v);
}

/**
 * parseTurnEvent 解析 SSE data。任何不合规输入都返回 null：
 * 事件是旁路能力，一条坏数据不能打断整条流。
 */
export function parseTurnEvent(data: string | null | undefined): TurnEvent | null {
  if (!data) return null;
  let raw: unknown;
  try {
    raw = JSON.parse(data);
  } catch {
    return null;
  }
  if (!isRecord(raw)) return null;
  const kind = raw.kind;
  if (typeof kind !== 'string' || kind === '') return null;
  const seq = typeof raw.seq === 'number' && Number.isFinite(raw.seq) && raw.seq > 0 ? raw.seq : 0;
  const out: TurnEvent = { kind, seq };
  if (typeof raw.sessionId === 'string' && raw.sessionId !== '') out.sessionId = raw.sessionId;
  if (typeof raw.turnId === 'string' && raw.turnId !== '') out.turnId = raw.turnId;
  if (typeof raw.at === 'string' && raw.at !== '') out.at = raw.at;
  if ('payload' in raw) out.payload = raw.payload;
  return out;
}

/** payload 里的字符串字段（缺省给空串）。 */
export function payloadString(payload: unknown, key: string): string {
  if (!isRecord(payload)) return '';
  const v = payload[key];
  return typeof v === 'string' ? v : '';
}

/** payload 里的文本增量。 */
export function deltaText(payload: unknown): string {
  return payloadString(payload, 'text');
}

export { isRecord };
