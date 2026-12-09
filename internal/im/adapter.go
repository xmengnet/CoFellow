package im

// adapter.go：平台适配器的契约。
//
// 宿主（host.go）只认这一层：它不知道 Telegram 的 getUpdates 或飞书的
// webhook 长什么样，只管「构建、运行、异常退避重启、按序停止」。
// 这样加第三个平台不需要碰宿主，写平台协议时也不用想生命周期。

import (
	"context"

	"liyp.cc/cofellow/internal/agent/service"
	"liyp.cc/cofellow/internal/config"
)

// Adapter 是单个 IM 平台的收发循环。
//
// # 契约（宿主正是照这几条做监督的）
//
//   - Run 阻塞，直到 ctx 被取消；取消后应尽快返回（宿主有超时兜底，
//     但超时意味着可能短暂双实例 race，见 host.go 的 stopLocked）。
//   - Run 返回 nil **不代表结束**：除 ctx 取消外的一切返回都被宿主当作
//     异常并退避重启。适配器不要用「返回 nil」表示「配置有问题，放弃」——
//     那会让机器人静默掉线而宿主仍显示运行中。要表达致命错误就返回 error，
//     让日志留下原因。
//   - Run 返回后适配器实例**不再复用**：宿主会重新调工厂建一个新的。
//     因此适配器可以放心在 Run 里建/关自己的 HTTP 客户端与游标。
type Adapter interface {
	// Platform 返回平台标识（PlatformTelegram / PlatformFeishu），用于日志与诊断。
	Platform() string
	// Run 运行收发循环，返回原因。
	Run(ctx context.Context) error
}

// AdapterSpec 是构建适配器所需的全部输入。
//
// 刻意只给「配置 + 服务 + 日志」三样：适配器不该拿到 Runtime、Store 或
// 配置文件路径——那会让它绕开 service 直接动会话数据（见本包 routekey.go
// 的包注释：内核归属 service，适配器只做翻译）。
type AdapterSpec struct {
	// Platform 是平台标识。
	Platform string
	// Config 是该平台的配置（凭据 + 工作区 + 审批开关）。
	Config config.BotPlatformConfig
	// Service 是内核的唯一业务入口。适配器用它做路由绑定、提交、订阅事件、
	// 回应交互，就是手机远控用的同一套方法。
	Service *service.Service
	// Logf 输出日志；适配器应自行带上平台前缀。
	Logf func(format string, args ...any)
	// Guard 是机器人回声闸，由宿主持有并**跨适配器重建存活**。
	//
	// 为什么不能由适配器自己 new 一个：网络抖动会让适配器被重建（退避重启是
	// 常态），闸的状态若跟着实例走，静默期会被重置——两个 bot 互刷时每次
	// 重连都重新放行一轮，闸等于不存在。
	//
	// nil 时适配器应退化出一个私有闸（单独构造适配器的场景），而不是不过闸。
	Guard *LoopGuard
}

// AdapterFactory 按配置构建适配器。
//
// 允许返回 error：凭据缺失、平台参数非法这类问题在构建期就该暴露，
// 而不是等 Run 里发出第一个请求才失败。
type AdapterFactory func(spec AdapterSpec) (Adapter, error)
