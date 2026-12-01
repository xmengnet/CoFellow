// 「工作中 N 秒」的起点解析（纯函数，可单测）。
//
// 为什么不能就地起算：手机常常是「PC 上任务已经跑了两分钟，用户才点进来」，
// 若以进入页面的时刻为准，读数永远从 0 开始，与桌面、Web 完全对不上。
// 真实起点有三个来源，按可信度降序：
//
//   1. turn.started 事件的 at（服务端盖章的发射时刻，天然属于这一轮；
//      整轮重放也保留原值）；
//   2. 快照的 turnStartedAt（桌面 seat 记录的起跑时刻；断线重连或环形缓冲
//      已经滚掉 turn.started 时靠它兜底，但它可能还停在上一轮）；
//   3. 本端第一次看到这一轮在跑的时刻（最后兜底，宁可少算也不能倒退）。
//
// 两条不变量：
//   - **同一轮一旦定下起点就不再变**（快照刷新、事件重放都不让计时往回跳）；
//   - 归属不明的起点（快照）**不能早于本端确认的上一次收尾**，否则新一轮会
//     继承上一轮已经跑过的时长。事件的 at 自带轮次身份，不受这条限制。

export interface WorkingStart {
  /** 这条起点属于哪一轮；null 表示「还不知道轮次身份」（快照先于事件到达）。 */
  turnId: string | null;
  /** 起点（Unix 毫秒）。 */
  at: number;
}

/** parseIso 解析 ISO 时间串；非法或缺省返回 null。 */
function parseIso(iso: string | undefined): number | null {
  if (!iso) return null;
  const t = Date.parse(iso);
  return Number.isFinite(t) ? t : null;
}

/**
 * resolveWorkingStart 算出当前轮工时的起点。
 *
 * lastFinished 是「本端确认到上一次收尾」的时刻：快照可能还停在上一轮
 * （running=true + 旧 turnStartedAt），用这个下限把归属不明的旧起点挡掉。
 *
 * 取舍：事件 at 优先（它自带轮次身份，不会串轮）；只有在「轮次身份还没确定」
 * 时定过起点，才把那个时刻作为下限，保证补到事件后读数不往回跳。
 */
export function resolveWorkingStart(params: {
  turnId: string | null;
  /** turn.started 事件的 at（自带轮次身份，最高可信）。 */
  eventStartedAt?: string;
  /** 快照的 turnStartedAt（仅当快照自称 running 时可信，可能属于上一轮）。 */
  snapshotStartedAt?: string;
  /** 上一次定下的起点；turnId 相同则原样返回。 */
  previous?: WorkingStart | null;
  /** 本端最近一次确认收尾的时刻（0 表示还没见过一次收尾）。 */
  lastFinished?: number;
  now: number;
}): WorkingStart {
  const { turnId, previous, lastFinished = 0, now } = params;
  if (previous && previous.turnId === turnId) return previous;

  // 轮次身份未知时定下的起点：只能当地板用，不能当唯一来源。
  const provisional =
    previous && previous.turnId === null && previous.at >= lastFinished ? previous.at : null;

  const isValid = (at: number | null): at is number => at != null && at <= now;

  let best: number | null = null;
  const eventAt = parseIso(params.eventStartedAt);
  if (isValid(eventAt)) {
    best = eventAt;
  } else {
    const snapshotAt = parseIso(params.snapshotStartedAt);
    // 快照起点归属不明，必须不早于本端确认的上一次收尾。
    if (isValid(snapshotAt) && snapshotAt >= lastFinished) best = snapshotAt;
  }

  // 事件补到「轮次身份未知」的那一轮时，取更早的地板，读数只增不减。
  if (best != null && provisional != null) best = Math.min(best, provisional);
  return { turnId, at: best ?? now };
}
