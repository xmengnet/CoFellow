package service

// routes.go：IM 路由绑定的服务层门面。
//
// 为什么不让适配器直接拿 *session.SqliteSessionStore：适配器（internal/im）
// 不该知道存储实现是谁。这里与幂等表用完全一样的取舍（见 idempotency.go）：
//   - 存储实现了 RouteStore 就持久化，跨重启生效；
//   - JSON 文件存储 / 测试桩没实现，就退化为进程内 map 并只记一次日志。
//
// 退化可以是「有损」的，因为 RouteKey 是纯函数：map 丢了，重算还是同一个
// 键，最坏结果是为同一个群新开一个会话（上下文接不上），不会串会话。
// 这是这套设计相对「映射表即事实」的核心好处。

import (
	"fmt"

	sessionstore "liyp.cc/cofellow/internal/session"
)

// RouteStore 持久化「路由键 → 会话」绑定。
type RouteStore interface {
	// LookupRoute 查绑定；不存在返回 ok=false。
	LookupRoute(routeKey string) (sessionstore.RouteRecord, bool, error)
	// SaveRoute 写入绑定（同键以首次为准），返回最终生效的记录。
	// 必须返回生效记录：并发首建时输的一方要拿到赢家的 sessionID。
	SaveRoute(rec sessionstore.RouteRecord) (sessionstore.RouteRecord, error)
	// TouchRoute 刷新最近活跃时间；键不存在是空操作。
	TouchRoute(routeKey string) error
	// DeleteRoute 解绑（会话删除 / 用户显式解绑）。
	DeleteRoute(routeKey string) error
}

// ResolveRoute 返回路由键上挂着的会话 ID；未绑定时 ok=false。
//
// 语义上**只读**：调用方拿到 ok=false 后自己做「新建会话 + BindRoute」，
// 因为「建会话用什么工作区/标题」只有适配器知道。
func (s *Service) ResolveRoute(routeKey string) (string, bool, error) {
	if routeKey == "" {
		return "", false, nil
	}
	if s.deps.RouteStore != nil {
		rec, ok, err := s.deps.RouteStore.LookupRoute(routeKey)
		if err != nil {
			return "", false, fmt.Errorf("resolve route: %w", err)
		}
		if !ok {
			return "", false, nil
		}
		return rec.SessionID, true, nil
	}
	s.initMemRoutes()
	s.routesMu.Lock()
	defer s.routesMu.Unlock()
	sessionID, ok := s.memRoutes[routeKey]
	return sessionID, ok, nil
}

// BindRoute 把路由键绑到会话上，返回最终生效的会话 ID。
//
// 返回值的意义：并发首建时本调用可能「输」了（别人先绑上），
// 返回值是赢家的会话 ID，调用方应当用它提交，而不是用自己刚建的会话。
func (s *Service) BindRoute(routeKey, sessionID string) (string, error) {
	if routeKey == "" {
		return "", fmt.Errorf("bind route: empty route key")
	}
	if sessionID == "" {
		return "", fmt.Errorf("bind route: empty session id")
	}
	if s.deps.RouteStore != nil {
		rec, err := s.deps.RouteStore.SaveRoute(sessionstore.RouteRecord{
			RouteKey:  routeKey,
			SessionID: sessionID,
		})
		if err != nil {
			return "", fmt.Errorf("bind route: %w", err)
		}
		return rec.SessionID, nil
	}
	s.initMemRoutes()
	s.routesMu.Lock()
	defer s.routesMu.Unlock()
	// 首次为准：与 SQLite 侧的 ON CONFLICT DO NOTHING 同语义。
	if existing, ok := s.memRoutes[routeKey]; ok {
		return existing, nil
	}
	s.memRoutes[routeKey] = sessionID
	return sessionID, nil
}

// TouchRoute 刷新路由键的最近活跃时间（错误只记不抛：这不是业务关键路径）。
func (s *Service) TouchRoute(routeKey string) error {
	if routeKey == "" || s.deps.RouteStore == nil {
		return nil
	}
	return s.deps.RouteStore.TouchRoute(routeKey)
}

// UnbindRoute 解绑（会话被删除 / 用户在设置里断开会话）。
func (s *Service) UnbindRoute(routeKey string) error {
	if routeKey == "" {
		return nil
	}
	if s.deps.RouteStore != nil {
		return s.deps.RouteStore.DeleteRoute(routeKey)
	}
	s.initMemRoutes()
	s.routesMu.Lock()
	defer s.routesMu.Unlock()
	delete(s.memRoutes, routeKey)
	return nil
}

// RouteBound 报告当前是否走了持久化路由表（诊断/日志用）。
func (s *Service) RouteBound() bool {
	return s.deps.RouteStore != nil
}

// initMemRoutes 惰性初始化内存路由表。
//
// 用 sync.Once 串起来的原因：调用点在 routesOnce.Do(s.initMemRoutes) 与
// s.routesOnce.Do(...) 里外混用会重复初始化；这里把「建 map」与「记一次降级
// 日志」都收进同一个 Once，保证只发生一次且不需要额外锁。
func (s *Service) initMemRoutes() {
	s.routeFallbackOnce.Do(func() {
		s.routesMu.Lock()
		if s.memRoutes == nil {
			s.memRoutes = make(map[string]string)
		}
		s.routesMu.Unlock()
		// 只记一次：每来一条 IM 消息都打一行会把日志刷满，
		// 而这件事本来就该在启动时被发现。
		if s.deps.Logf != nil {
			s.deps.Logf("im: 路由绑定没有持久化存储，退化为进程内映射（重启后 IM 会话会新开）")
		}
	})
}

// memRoutesLocked 仅供测试与诊断。
func (s *Service) memRoutesLocked() map[string]string {
	s.routesMu.Lock()
	defer s.routesMu.Unlock()
	out := make(map[string]string, len(s.memRoutes))
	for k, v := range s.memRoutes {
		out[k] = v
	}
	return out
}
