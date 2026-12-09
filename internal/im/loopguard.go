package im

// loopguard.go：IM 机器人互刷闸（bot-to-bot ping-pong）。
//
// # 与 core/context/loop_guard.go 是两件不同的事
//
// 那个看的是「模型连续用相同参数调同一个工具」——**单轮内**的模型异常。
// 这个看的是「两个 bot 各自把对方的消息当成用户输入」——**跨轮、跨会话、
// 跨进程**的平台侧回声。
//
// 典型形态：用户在两个群里各配了一个 CoFellow bot，都开了「群消息自动回复」，
// 于是 bot A 的回答被当作群消息投给 bot B，B 的回答又投回 A。两边都是合法
// 请求，轮次正常起跑，账单以每 10 秒两条的速度增长，谁也不知道该停。
//
// # 为什么是「回复一句暂停」而不是静默丢弃
//
// 静默丢弃会让用户以为 bot 挂了。明确说一句「检测到循环，已暂停」既让人
// 知道发生了什么，也给出了唯一的干预入口（人去群里说句话）。
//
// # 计数器不是「同一会话内重复」，而是「短时间内的事件密度」
//
// 人打字打不出 20 条/5 分钟，bot 可以。所以判据是密度而不是内容相同：
// 内容相同的正常讨论（例如群里连续问「还有吗」）不该被判死。

import (
	"sync"
	"time"
)

const (
	// DefaultLoopWindow 是密度统计的滑动窗口。
	DefaultLoopWindow = 5 * time.Minute
	// DefaultLoopThreshold 是窗口内允许的事件数上限；超过即判定为回声。
	// 20 条/5 分钟 = 每 15 秒一条，人手输入远达不到。
	DefaultLoopThreshold = 20
	// DefaultLoopCooldown 是触发后的静默期：这段时间内该路由的所有入站
	// 事件直接丢弃（只回一次提示），避免闸一开一关地抖动。
	DefaultLoopCooldown = 10 * time.Minute
	// DefaultLoopMaxHops 是「连续无人类介入的往返次数」上限。
	// 密度阈值抓的是快频回声，hop 上限抓的是慢频回声（每 20 秒一条也能
	// 永远跑下去，密度刚好压在阈值下）。
	DefaultLoopMaxHops = 4
)

// LoopGuard 是按路由键隔离的机器人回声闸。并发安全。
//
// 「按路由键隔离」很重要：一个群被判定成回声，不能连带把私聊也停掉。
type LoopGuard struct {
	window    time.Duration
	threshold int
	cooldown  time.Duration
	maxHops   int
	// now 可注入，测试里不用真的等 5 分钟。
	now func() time.Time

	mu    sync.Mutex
	state map[string]*routeLoopState
}

type routeLoopState struct {
	// events 是窗口内的入站时间戳（环形裁剪）。
	events []time.Time
	// hops 是连续「无人介入」的往返计数。人类消息会把它归零。
	hops int
	// cooldownUntil 非零且未过期时，该路由的事件直接丢弃。
	cooldownUntil time.Time
	// cooldownNotified 保证静默期内只回一次提示，而不是每条都回
	// （每条都回就等于用提示消息继续刷屏）。
	cooldownNotified bool
	// lastEventAt 用于清理长期无活动的路由状态。
	lastEventAt time.Time
}

// LoopOptions 覆盖默认阈值（测试与高级配置用）。
type LoopOptions struct {
	Window    time.Duration
	Threshold int
	Cooldown  time.Duration
	MaxHops   int
	// Now 注入时钟；nil 用 time.Now。
	Now func() time.Time
}

// NewLoopGuard 创建回声闸；零值选项取默认值。
func NewLoopGuard(opts LoopOptions) *LoopGuard {
	g := &LoopGuard{
		window:    opts.Window,
		threshold: opts.Threshold,
		cooldown:  opts.Cooldown,
		maxHops:   opts.MaxHops,
		now:       opts.Now,
	}
	if g.window <= 0 {
		g.window = DefaultLoopWindow
	}
	if g.threshold <= 0 {
		g.threshold = DefaultLoopThreshold
	}
	if g.cooldown <= 0 {
		g.cooldown = DefaultLoopCooldown
	}
	if g.maxHops <= 0 {
		g.maxHops = DefaultLoopMaxHops
	}
	if g.now == nil {
		g.now = time.Now
	}
	g.state = make(map[string]*routeLoopState)
	return g
}

// LoopDecision 是一次入站事件的处置结论。
type LoopDecision struct {
	// Drop 为 true 时调用方**不得**提交这一条（也不要回「收到」）。
	Drop bool
	// Notify 为 true 时调用方需要在平台上发一句 Reason
	// （静默期只在首次返回 true，避免用提示消息继续刷屏）。
	Notify bool
	// Reason 是给用户看的一句话。
	Reason string
	// Hops 是当前的连续往返计数（诊断用）。
	Hops int
}

// Observe 记录一次入站事件并给出处置结论。
//
// fromHuman 表示这条消息来自真实用户（而不是另一个 bot）。人类介入会把
// hops 归零并解除静默期——这是唯一的人工复位入口，符合「闸的目的是
// 拦住无人看管的互刷，不是拦住用户」。
func (g *LoopGuard) Observe(routeKey string, fromHuman bool) LoopDecision {
	if g == nil || routeKey == "" {
		return LoopDecision{}
	}
	now := g.now()

	g.mu.Lock()
	defer g.mu.Unlock()

	st := g.state[routeKey]
	if st == nil {
		st = &routeLoopState{}
		g.state[routeKey] = st
	}
	st.lastEventAt = now

	// 人类介入 = 显式复位。
	if fromHuman {
		st.hops = 0
		st.cooldownUntil = time.Time{}
		st.cooldownNotified = false
	}

	// 静默期内：只回一次提示，其余全丢。
	if !st.cooldownUntil.IsZero() && now.Before(st.cooldownUntil) {
		notify := !st.cooldownNotified
		st.cooldownNotified = true
		return LoopDecision{
			Drop:   true,
			Notify: notify,
			Reason: "检测到机器人之间的循环对话，已暂停回应。在群里发一句话即可恢复。",
			Hops:   st.hops,
		}
	}
	// 静默期刚过期：窗口与 hop 计数一起归零。
	//
	// hop **必须**归零，否则闸门会永久关死：过期后第一条非人类事件因为
	// hops 还是旧的高值而立刻再判一次回声，于是又进静默期，如此往复，
	// 直到有人类介入为止。归零后的行为是「每个静默期给一次重试机会」——
	// 真回声会在几个往返后再次触发，误判则自然恢复。
	if !st.cooldownUntil.IsZero() {
		st.cooldownUntil = time.Time{}
		st.cooldownNotified = false
		st.events = st.events[:0]
		st.hops = 0
	}

	if !fromHuman {
		st.hops++
	}

	// 窗口裁剪：只保留 window 内的事件。
	cutoff := now.Add(-g.window)
	kept := st.events[:0]
	for _, t := range st.events {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	st.events = append(kept, now)

	reason := ""
	switch {
	case !fromHuman && st.hops > g.maxHops:
		reason = "检测到机器人之间的连续往返，已暂停回应。在群里发一句话即可恢复。"
	case len(st.events) > g.threshold:
		reason = "检测到消息频率异常（疑似机器人互刷），已暂时暂停回应。在群里发一句话即可恢复。"
	}
	if reason == "" {
		return LoopDecision{Hops: st.hops}
	}

	st.cooldownUntil = now.Add(g.cooldown)
	st.cooldownNotified = true
	return LoopDecision{
		Drop:   true,
		Notify: true,
		Reason: reason,
		Hops:   st.hops,
	}
}

// Sweep 清理长期无活动的路由状态（避免群多了以后 map 只增不减）。
// 由宿主按小时级周期调用即可，不必每轮都调。
func (g *LoopGuard) Sweep(idleFor time.Duration) int {
	if g == nil {
		return 0
	}
	if idleFor <= 0 {
		idleFor = 24 * time.Hour
	}
	cutoff := g.now().Add(-idleFor)

	g.mu.Lock()
	defer g.mu.Unlock()

	removed := 0
	for k, st := range g.state {
		if st.lastEventAt.Before(cutoff) {
			delete(g.state, k)
			removed++
		}
	}
	return removed
}
