import type { SessionMeta, Snapshot } from '../api/types';

// 会话快照的新鲜度判定（纯函数，可单测）。
//
// 背景：聊天页每次从后台回到前台、每次断线重连都会 load() 一次完整快照。
// 长会话（500+ 条、1MB+）这一拉就是全量 JSON，既慢又浪费——而绝大多数
// 回前台的时候，会话根本没有新内容。
//
// 判据取自会话列表接口（root 布局的 notable SSE 会持续刷新它）：
//   - messageCount 是本端「有没有新消息」的权威信号；
//   - running / awaitingInteraction 是进程内实时信号，meta 说有而本地没有，
//     说明切后台期间漏掉了 turn.started 或交互请求，必须重拉做自愈。
//
// 刻意不比 updatedAt：轮次进行中的检查点落盘会每 10s 推一次 updated_at，
// 长轮次里时间戳几乎必然变化，拿它判定会退化成「每次都重拉」。

/** snapshotIsFresh 报告本地快照是否已经覆盖会话列表报告的最新状态。 */
export function snapshotIsFresh(
  snapshot: Snapshot | null,
  meta: SessionMeta | undefined,
): boolean {
  if (!snapshot?.session || !meta) return false;

  // 待确认交互：meta 说有待确认而本地一张卡都没有，说明事件丢了。
  if (meta.awaitingInteraction && !(snapshot.pendingInteractions ?? []).length) {
    return false;
  }
  // 正在跑而本地不知道：可能是切后台期间错过的 turn.started，重拉自愈。
  if (meta.running && !snapshot.running) return false;

  const messages = snapshot.session.messages;
  if (typeof meta.messageCount === 'number' && Array.isArray(messages)) {
    return meta.messageCount === messages.length;
  }
  // 老桌面不返回 messageCount 时无从判断，按「不新鲜」保守处理。
  return false;
}
