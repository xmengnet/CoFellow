package types

// InterruptNotice 是本轮被用户停止后追加到历史的中断标记。
//
// 放在 core/types 而不是 agent/session：它同时被 session 包的
// 「轮次用量截断」判定使用（中断标记不是一轮新提问），而 session 不能
// 反向 import agent/session。agent/session 保留同名常量作为别名。
const InterruptNotice = "[Request interrupted by user]"
