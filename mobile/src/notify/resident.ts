// 常驻通知 / 超级岛的内容推导（纯函数）。
//
// 为什么单独抽出来：通知内容要在「一轮正在跑 / 多个任务 / 刚完成 / 断线重连」
// 几种状态之间切换，混在 notifications.ts 的副作用里既难测也难对齐参考实现。
//
// 状态集合参考第三方 zcode-remote-app 的 StatusNotifier（只借思路）：
//   RUNNING(工作中) / WAITING(等输入) / DONE(已完成) / SEND_FAILED(发送失败) /
//   RECONNECTING(重连中)，空闲 IDLE 不上岛。
// 与它的差异：CoFellow 的「完成」来自一轮的终态（turn.finished），不是常驻会话态；
// 用户在会话里看着结果时不保留「已完成」，避免重复提示。

export type ResidentSessionState = 'running' | 'waiting';

export interface ResidentSession {
  id: string;
  title: string;
  state: ResidentSessionState;
  detail: string;
  preview?: string;
}

/** 最近一轮的终态；只保留到下轮开始或用户主动停止。 */
export interface ResidentOutcome {
  title: string;
  body: string;
  sessionId: string;
  ok: boolean;
}

export interface ResidentView {
  title: string;
  body: string;
  /** 点击通知进入的会话；空串表示回任务列表。 */
  sessionId: string;
  /** 超级岛/胶囊的短文本（≤4 字）；空串表示不上岛。 */
  chip: string;
  /** 是否发 Android 16 Live Update（提升的常驻通知）。 */
  island: boolean;
}

export interface ResidentInput {
  sessions: ResidentSession[];
  hostname: string;
  /** 桌面此刻是否可达；不可达时优先进「重连中」。 */
  hostOnline: boolean;
  outcome: ResidentOutcome | null;
}

/**
 * buildResidentView 决定常驻通知文案与是否上岛。
 *
 * 优先级：断线重连 > 进行中的会话 > 最近终态 > 空闲。
 * 断线排第一是参考实现的做法：桌面不可达时「工作中」已经不可信，
 * 「重连中」才是此刻的事实；恢复后 refreshResident 会自然切回进行中。
 */
export function buildResidentView(input: ResidentInput): ResidentView {
  const { sessions, hostname, hostOnline, outcome } = input;
  const link = hostname ? `${hostname} · ` : '';

  if (!hostOnline) {
    return {
      title: sessions[0]?.title || outcome?.title || 'CoFellow',
      body: '连接中断，正在重连…',
      sessionId: sessions[0]?.id || outcome?.sessionId || '',
      chip: '重连中',
      island: true,
    };
  }

  if (sessions.length === 1) {
    const only = sessions[0];
    return {
      title: only.title,
      body: only.preview || only.detail,
      sessionId: only.id,
      chip: only.state === 'waiting' ? '等输入' : '工作中',
      island: true,
    };
  }

  if (sessions.length > 1) {
    const running = sessions.filter((session) => session.state === 'running').length;
    const waiting = sessions.length - running;
    const parts: string[] = [];
    if (running > 0) parts.push(`${running} 个工作中`);
    if (waiting > 0) parts.push(`${waiting} 个等输入`);
    return {
      title: '任务列表',
      body: parts.join(' · ') || '有任务进行中',
      sessionId: '',
      chip: waiting > 0 ? '等输入' : '工作中',
      island: true,
    };
  }

  if (outcome) {
    return {
      title: outcome.title,
      body: outcome.body,
      sessionId: outcome.sessionId,
      chip: outcome.ok ? '已完成' : '发送失败',
      island: true,
    };
  }

  return {
    title: 'CoFellow',
    body: `${link}已连接`,
    sessionId: '',
    chip: '',
    island: false,
  };
}
