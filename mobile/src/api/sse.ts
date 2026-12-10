// 会话事件流订阅（SSE）。
//
// react-native-sse 用 XMLHttpRequest 读增量，RN 的原生网络栈没有 CORS 概念，
// 因此网关不用改；直连与经网关只是 URL 前缀不同（client.url 已经处理）。
//
// 两个容易踩的点：
//  1. 服务端以自定义 event: 名推送，必须为每个 kind 显式 addEventListener，
//     否则事件被静默丢弃（浏览器 EventSource 的规范行为，这个库同样如此）。
//  2. 续订键是 (turnId, seq)：seq 换轮归零，重连会重放同一批事件。
//     这里不做去重，交给 shared/stream.ts 的纯归约处理。

import EventSource from 'react-native-sse';

import { currentUserAgent, deviceIdentityHeaders, PHONE_CLIENT_HEADER, type Client } from './client';
import { parseTurnEvent, SESSION_EVENT_KINDS, type SessionEventKind, type TurnEvent } from '@shared/events';

export interface StreamStatusError {
  /** HTTP 状态；0 表示网络层失败（断网/桌面没开）。 */
  status: number;
  message: string;
}

export interface SubscribeOptions {
  client: Client;
  sessionId: string;
  /** 从该序号之后开始接收；配合 turnId 可只重放该轮（0=整轮重放）。 */
  fromSeq: number;
  /**
   * 只重放这一轮的事件（服务端按 turnId 过滤），不会带回更早的完整轮次。
   * 快照 running 时传当前轮 + fromSeq=0，可以补全已发出的流式增量；
   * 空闲时传快照最后一轮 + fromSeq=lastSeq，等价于不重放。
   */
  turnId?: string;
  onEvent: (ev: TurnEvent) => void;
  /** open / error 两类连接状态；页面据此显示「重连中」。 */
  onStatus?: (status: 'open' | 'error', error?: StreamStatusError) => void;
}

export interface SessionStream {
  /** 幂等关闭。 */
  close: () => void;
}

/**
 * subscribeSessionEvents 打开一条会话 SSE。
 *
 * 库自带的 pollingInterval 只覆盖「服务端正常关闭 / HTTP 错误」，
 * 网络层失败不会自动重连；所以页面在 onStatus('error') 里按退避重建订阅。
 * 对 4xx 直接关闭（重试也不会变好），避免网关一直打空请求。
 */
export function subscribeSessionEvents({
  client,
  sessionId,
  fromSeq,
  turnId,
  onEvent,
  onStatus,
}: SubscribeOptions): SessionStream {
  const params = [`fromSeq=${fromSeq}`];
  if (turnId) params.push(`turnId=${encodeURIComponent(turnId)}`);
  return openEventSource(
    client.url(`/api/sessions/${encodeURIComponent(sessionId)}/events?${params.join('&')}`),
    onEvent,
    onStatus,
  );
}

/**
 * subscribeNotableEvents 订阅跨会话「值得关注」事件（终态 + 三类交互请求）。
 *
 * 列表页用它做实时刷新：别的会话跑完/需要审批时不必等用户下拉。
 * 不复用 fromSeq：跨会话没有统一序号，重连后的状态从 /api/sessions 取。
 */
export function subscribeNotableEvents({
  client,
  onEvent,
  onStatus,
}: {
  client: Client;
  onEvent: (ev: TurnEvent) => void;
  onStatus?: (status: 'open' | 'error', error?: StreamStatusError) => void;
}): SessionStream {
  return openEventSource(client.url('/api/notable-events'), onEvent, onStatus);
}

function openEventSource(
  url: string,
  onEvent: (ev: TurnEvent) => void,
  onStatus?: (status: 'open' | 'error', error?: StreamStatusError) => void,
): SessionStream {
  const source = new EventSource<SessionEventKind>(url, {
    pollingInterval: 3000,
    // 与 REST 请求同样的头：SSE 建连也算「手机在线」，UA 与 REST 用同一个，
    // 设备身份头让桌面在 SSE 请求上也能登记/校验这台设备。
    headers: {
      Accept: 'text/event-stream',
      'User-Agent': currentUserAgent(),
      [PHONE_CLIENT_HEADER]: 'rn',
      ...deviceIdentityHeaders(),
    },
  });

  const handle = (event: { data?: string | null }) => {
    const ev = parseTurnEvent(event.data);
    if (ev) onEvent(ev);
  };

  for (const kind of SESSION_EVENT_KINDS) {
    source.addEventListener(kind, handle);
  }
  // 服务端始终带 event:，这条只是兜底（未来若改成默认 message 事件也不会丢）。
  source.addEventListener('message', handle);

  source.addEventListener('open', () => onStatus?.('open'));

  source.addEventListener('error', (e) => {
    const status = 'xhrStatus' in e && typeof e.xhrStatus === 'number' ? e.xhrStatus : 0;
    const message =
      'message' in e && typeof e.message === 'string' && e.message
        ? e.message
        : status === 0
          ? '连接中断'
          : `连接失败：${status}`;
    onStatus?.('error', { status, message });
    if (status >= 400) source.close();
  });

  return {
    close: () => {
      source.removeAllEventListeners();
      source.close();
    },
  };
}
