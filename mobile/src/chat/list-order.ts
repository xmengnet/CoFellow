// 聊天列表的倒序排列（纯函数，可单测）。
//
// FlatList 用 `inverted` 渲染时，数据 index 0 画在视觉最下方。消息按
// 「最新在前」摆，进入会话时 offset 0 天然就是最新那一条——不需要首屏
// `scrollToEnd`、不需要贴底定时器：新内容长在 offset 0 处，永远可见；
// 用户往上翻历史时 offset 变正，程序不再抢他的滚动位置。
//
// 正序数组仍要留给派生逻辑（待办/变更/子智能体胶囊都按「本轮第一个 user
// 之后」切片），所以只在这里产出一份倒序副本，不改动入参。

/** newestFirst 返回倒序副本：最新的排在 index 0，即 inverted 列表的视觉底部。 */
export function newestFirst<T>(rows: readonly T[]): T[] {
  return [...rows].reverse();
}
