package ui

import (
	"time"

	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/locales"
)

// 本文件是侧栏派生数据的缓存层：把「会话切片 → 项目聚类 / 独立任务 / 分组 /
// 时间线 / 未读」这些原本每帧重算一次的投影，收敛成「同一份输入在一个短窗口
// 内只算一次」。
//
// 为什么不写进 sidebar_filter.go：那里是纯函数层（不碰 ChatApp 状态，便于单测），
// 而缓存键要看伙伴集合与运行态指纹，属于装配层的事，放在那里会污染纯规则。

// sidebarRunningWindow 是运行态顺序允许的最长陈旧时间。
//
// 为什么需要它：侧栏顺序取决于「会话是否正在跑」（sortSidebarSessionsWithRunning
// 把运行中的会话置顶），而运行态的权威事实在 agent/session 的 Seat 里。UI 只能
// 在它自己观察得到的地方递增 sidebarRunningRev（轮次起止回调）；后台委派、
// 自动化等入口不经过 ChatApp 的轮次投影，运行态变了 UI 未必立刻知道。所以再加
// 一道时间窗兜底：即使漏掉一次递增，顺序最多陈旧 250ms，随后由窗口到期强制重算。
//
// 250ms 仍是 4 次/秒，相比改动前每帧（60 次/秒）重排 305 个会话降了一个数量级，
// 而 250ms 内的顺序变化人眼看不出来（与 sessionMetasCached 的 500ms TTL 同量级）。
const sidebarRunningWindow = 250 * time.Millisecond

// sidebarModel 是侧栏某个视图的派生数据快照。
//
// 只读约定：命中缓存时返回的是同一份切片与映射，调用方只能遍历/切片，
// 不得原地排序、追加或改写元素。渲染路径本来就是只读的；新增写入方请先复制。
type sidebarModel struct {
	// 缓存键（全部满足才复用，任一变化就整体重算）
	builder *session.SessionMeta // 输入切片首元素指针：同一底层数组才算同一份输入
	length  int                  // 切片长度：首指针相同的空切片/重切场景兜底
	buddies uint64               // 伙伴主会话指纹：伙伴变化会改变「哪些会话该出现」
	running uint64               // 运行态指纹：轮次起止时递增（见 bumpSidebarRunningRev）
	view    SidebarView          // 本快照是为哪个视图构建的
	locale  string               // 构建时的界面语言：时间分组标题等文案随语言变化
	builtAt time.Time            // 构建时刻：sidebarRunningWindow 的起点

	// 派生数据：按 view 只填其中一组，groupNames 总是填。
	groupNames []string

	// 按项目视图
	projectSessions map[string][]session.SessionMeta // 桶内已按 sortSidebarSessionsWithRunning 排好
	standalone      []session.SessionMeta            // 任务区（未归类且未归档）

	// 按分组视图
	pinned []session.SessionMeta
	groups []SidebarGroup

	// 最近更新 / 按未读视图
	timeline []session.SessionMeta
	unread   []session.SessionMeta
}

// sidebarModelFor 返回视图 view 需要的侧栏派生数据（见 sidebarModel）。
//
// 命中条件（全部满足才复用，任一变化整体重算）：
//   - 同一份输入切片：首元素指针 + 长度相同。指针相同说明是 sessionMetasCached
//     TTL 内那张表的同一份底层数组（filterBuddyCanonical 命中时连过滤结果也是
//     同一份）；只比长度不够——两次查询的长度可能巧合相等，首指针能精确区分。
//   - 伙伴集合指纹不变：伙伴变化会改变「哪些会话该出现」，而输入切片的身份
//     未必变化（例如伙伴的会话本来就不在列表里）。
//   - 运行态指纹不变：排序会把运行中的会话置顶，运行态变了顺序就要重排。
//   - 距上次构建不超过 sidebarRunningWindow：兜住 UI 观察不到的后台运行态变化。
func (app *ChatApp) sidebarModelFor(sessions []session.SessionMeta, view SidebarView) *sidebarModel {
	// 空切片取不到 &sessions[0]：用 nil 表示「没有输入」，同一状态自然命中。
	var builder *session.SessionMeta
	if len(sessions) > 0 {
		builder = &sessions[0]
	}
	buddies := app.sidebarBuddyDigest()
	locale := locales.Current()

	app.sessionMetaMu.Lock()
	cached := app.sidebarModelCache
	running := app.sidebarRunningRev
	app.sessionMetaMu.Unlock()

	if cached != nil && cached.builder == builder && cached.length == len(sessions) &&
		cached.buddies == buddies && cached.running == running && cached.view == view &&
		cached.locale == locale && time.Since(cached.builtAt) < sidebarRunningWindow {
		return cached
	}

	model := &sidebarModel{
		builder: builder,
		length:  len(sessions),
		buddies: buddies,
		running: running,
		view:    view,
		locale:  locale,
		builtAt: time.Now(),
	}
	model.build(app, sessions)

	// 只在渲染线程（View → win.Update 主循环）里构建，因此模型字段本身不需要
	// 额外同步；这里加锁只是为了让后台协程读到的缓存指针与运行态指纹一致。
	app.sessionMetaMu.Lock()
	app.sidebarModelCache = model
	app.sessionMetaMu.Unlock()
	return model
}

// sidebarBuddyDigest 把伙伴主会话 ID 序列折叠成一个指纹（FNV-1a）。
//
// 用哈希而不是拼字符串：这个函数每帧都要跑，拼串会立刻产生一次小分配，
// 而伙伴数量少、ID 固定，哈希在这里既够用又不分配。
func (app *ChatApp) sidebarBuddyDigest() uint64 {
	app.mu.Lock()
	buddies := app.Buddies
	app.mu.Unlock()
	if len(buddies) == 0 {
		return 0
	}
	const (
		offset64 = 14695981039346656037
		prime64  = 1099511628211
	)
	h := uint64(offset64)
	for _, b := range buddies {
		if b == nil || b.CanonicalSessionID == "" {
			continue
		}
		for i := 0; i < len(b.CanonicalSessionID); i++ {
			h ^= uint64(b.CanonicalSessionID[i])
			h *= prime64
		}
		// 分隔符：避免 ("a","bc") 与 ("ab","c") 折成同一个指纹。
		h ^= ';'
		h *= prime64
	}
	return h
}

// bumpSidebarRunningRev 标记「某会话的运行态可能变了」，让下次渲染重算顺序。
//
// 复用 sessionMetaMu 而不是新增锁对象：调用方（轮次起止路径）通常已持有 app.mu，
// 再加一把新锁只会多一种加锁顺序要维护。加锁顺序固定为 app.mu → sessionMetaMu
// （写入方都是先拿 app.mu），sessionMetasCached 也从不在持有 sessionMetaMu 时
// 回头去拿 app.mu，因此不会形成环。
func (app *ChatApp) bumpSidebarRunningRev() {
	app.sessionMetaMu.Lock()
	app.sidebarRunningRev++
	app.sessionMetaMu.Unlock()
}

// build 填充某个视图需要的派生数据。
func (m *sidebarModel) build(app *ChatApp, sessions []session.SessionMeta) {
	// 「移动到分组」子菜单的可选分组在每个视图的右键菜单里都要用，故不分视图。
	m.groupNames = SidebarGroupOptions(sessions)

	switch m.view {
	case SidebarViewGrouped:
		m.pinned = PinnedSidebarSessions(sessions)
		m.groups = GroupSidebarSessions(sessions, app.isSessionRunningLocked)
	case SidebarViewTimeline:
		m.timeline = TimelineSidebarSessions(sessions)
	case SidebarViewUnread:
		m.unread = UnreadSidebarSessions(sessions)
	default:
		m.projectSessions = sidebarProjectBuckets(app, sessions)
		m.standalone = sidebarStandaloneSessions(sessions)
	}
}

// sidebarProjectBuckets 按项目 ID 聚类（同一会话只属于一个项目），
// 桶内按 sortSidebarSessionsWithRunning 做两层排序。
//
// 为什么排序必须在构建期而不是渲染期：排序是原地重排底层数组，而缓存命中时
// 这份切片是共享只读的；渲染期再排就会和同一窗口内的其它帧抢同一份底层数组，
// 语义上也会让「缓存内容」与「首次算出的顺序」不一致。
func sidebarProjectBuckets(app *ChatApp, sessions []session.SessionMeta) map[string][]session.SessionMeta {
	buckets := make(map[string][]session.SessionMeta)
	for _, s := range sessions {
		if s.ProjectID == "" || s.Archived {
			continue
		}
		buckets[s.ProjectID] = append(buckets[s.ProjectID], s)
	}
	for _, list := range buckets {
		// 项目内任务行走两层排序：运行中置顶且按创建时间稳定，非运行按完成时间。
		// 不能直接用服务端的 updated_at 顺序——运行中的会话每步工具调用都会刷新它，
		// 同一批任务会在项目里反复换位。
		sortSidebarSessionsWithRunning(list, app.isSessionRunningLocked)
	}
	return buckets
}

// sidebarStandaloneSessions 返回任务区要展示的会话（未归类且未归档）。
//
// 刻意不排序：改动前任务区就沿用会话列表本身的顺序（store 已按「置顶优先 +
// 更新时间倒序」排好），这里保持一模一样，避免顺手改变用户看到的顺序。
func sidebarStandaloneSessions(sessions []session.SessionMeta) []session.SessionMeta {
	out := make([]session.SessionMeta, 0, len(sessions))
	for _, meta := range sessions {
		if meta.ProjectID == "" && !meta.Archived {
			out = append(out, meta)
		}
	}
	return out
}
