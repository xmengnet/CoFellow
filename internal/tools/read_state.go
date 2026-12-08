package tools

import (
	"context"

	"sync"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

// 本文件实现 Read 工具的「同视图、文件未变」去重状态（对齐原版
// apps/zcode-cli/packages/core/src/tool/handlers/read.ts 的 ReadFileState）。
//
// 为什么需要：
//   上下文压缩（microcompact / 本地裁剪）会把早期工具输出换成
//   "[Old tool result content cleared]"或整段丢弃。模型此时看不到自己刚才读过
//   什么，就会重读同一批文件；重读又把上下文顶回阈值以上，于是再次被压缩——
//   形成「读 → 压掉 → 再读」的死循环（子智能体上尤其明显，因为它继承的是
//   32k 的小预算且没有摘要器）。
//
//   原版有两条互补的防线：
//     1. 同路径 + 同 offset/limit + 文件未变时，Read 返回
//        "Wasted call — file unchanged since your last Read..."，不再吐全文；
//     2. 压缩后把最近读过的几个文件的当前内容补回上下文
//        （compact-post-reminders.ts），并把这些文件的记录写回状态表。
//
//   第 2 条是第 1 条的前提：**历史一旦被压缩，之前那次读取的结果就不在请求里了**，
//   此时再回「未变更」等于撒谎。补回正文之后才允许说「去看刚才补回的那份」。
//
// 存储形态刻意与第 2 条对齐：每个文件一条记录（不是每个视图一条），
// 且 map 的插入顺序即「最近读取顺序」——补回要按它从新到旧挑文件。

// ReadFileStateEntry 是一次读取的视图与文件指纹。
//
// 视图 = (offset, limit)：同一文件的不同区间是不同的窗口，命中互不影响。
// 指纹 = (size, mtime)：与原版 isCachedReadFresh 的口径一致，任一变化即视为
// 文件已变，必须重新读取。
type ReadFileStateEntry struct {
	// Path 是解析后的绝对路径（补回时直接拿它读盘）。
	Path        string
	Offset      int
	Limit       int
	Size        int64
	ModUnixNano int64
	// ReadAt 是记录时刻：只用来在同一次批量补回里稳定排序。
	ReadAt time.Time
}

// ReadFileUnchangedStub 是「同视图、文件未变」时返回给模型的固定文案。
//
// 逐字对齐原版 read-text.ts 的 READ_FILE_UNCHANGED_STUB：模型在训练里见过这句
// 话的含义，能立刻明白「不要重读，回去看之前那次结果」。自己另写一句会丢掉
// 这层先验。
const ReadFileUnchangedStub = "Wasted call — file unchanged since your last Read. " +
	"Refer to that earlier tool_result instead."

// ReadFileState 是按作用域隔离的读取状态表。
//
// 作用域 = 会话 ID + 子智能体 ID（见 fileStateScope）：父会话与各个子智能体
// 各自独立，互不借用「我读过」的结论——它们的请求历史本来就不是同一份。
type ReadFileState struct {
	mu sync.Mutex
	// entries 的键是 scope，值是该作用域下的「路径 → 记录」。
	// 内层用 map + 显式顺序切片：Go 的 map 遍历无序，而补回必须按最近读取排序。
	entries map[string]*scopeReadState
}

// scopeReadState 是一个作用域的读取记录与插入顺序。
type scopeReadState struct {
	byPath map[string]ReadFileStateEntry
	// order 保存路径的最近写入顺序（最早的在前）。重新读取同一文件时
	// 从中间删掉再追加到末尾，与原版「先 delete 再 set」的语义一致。
	order []string
}

// NewReadFileState 创建一个空状态表。
func NewReadFileState() *ReadFileState {
	return &ReadFileState{entries: make(map[string]*scopeReadState)}
}

// fileStateScope 由执行上下文推导状态作用域。
//
// 会话 ID 为空（直接调工具的脚本 / 无头测试）返回空串：此时不做去重，
// 保持「每次都真实读取」的旧行为，避免把不同调用方的状态混在一起。
func fileStateScope(ctx context.Context) string {
	sessionID := SessionFromContext(ctx)
	if sessionID == "" {
		return ""
	}
	return sessionID + "\x00" + types.StreamScope(ctx)
}

// ReadFileStateScope 是 fileStateScope 的导出形式，供工具实现判断是否启用去重。
func ReadFileStateScope(ctx context.Context) string { return fileStateScope(ctx) }

// Match 判断这次读取是否可以按「文件未变」短路。
func (s *ReadFileState) Match(scope, path string, offset, limit int, size, modUnixNano int64) bool {
	if s == nil || scope == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.entries[scope]
	if st == nil {
		return false
	}
	entry, ok := st.byPath[path]
	if !ok {
		return false
	}
	return entry.Offset == offset && entry.Limit == limit &&
		entry.Size == size && entry.ModUnixNano == modUnixNano
}

// Record 记录一次真实读取的视图与文件指纹。
func (s *ReadFileState) Record(scope, path string, offset, limit int, size, modUnixNano int64) {
	if s == nil || scope == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.entries[scope]
	if st == nil {
		st = &scopeReadState{byPath: make(map[string]ReadFileStateEntry)}
		s.entries[scope] = st
	}
	if _, exists := st.byPath[path]; exists {
		// 重新读取：从顺序里摘掉旧位置，下面追加到末尾。
		for i, p := range st.order {
			if p == path {
				st.order = append(st.order[:i], st.order[i+1:]...)
				break
			}
		}
	} else {
		st.order = append(st.order, path)
	}
	st.byPath[path] = ReadFileStateEntry{
		Path:        path,
		Offset:      offset,
		Limit:       limit,
		Size:        size,
		ModUnixNano: modUnixNano,
		ReadAt:      time.Now(),
	}
}

// Forget 丢掉某个文件的记录（文件被本进程写过时调用）。
//
// 不依赖它兜底正确性——真正的一致性由 (size, mtime) 指纹保证；
// 这里只是避免「同大小同时间戳」改写这种极端情况下给出错误的未变更结论。
func (s *ReadFileState) Forget(scope, path string) {
	if s == nil || scope == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.entries[scope]
	if st == nil {
		return
	}
	if _, ok := st.byPath[path]; !ok {
		return
	}
	delete(st.byPath, path)
	for i, p := range st.order {
		if p == path {
			st.order = append(st.order[:i], st.order[i+1:]...)
			break
		}
	}
}

// Invalidate 清空某个作用域的全部记录。
//
// 调用时机：任何真正改写了该作用域请求历史的压缩（摘要压缩 / 本地裁剪 /
// reactive 压缩）。历史里的 tool_result 已经不在请求里，就不许再说「你没变」。
// 摘要压缩随后会用 Restore 把补回的文件重新写进来（对齐原版
// replaceReadFileStateAfterCompact）。
func (s *ReadFileState) Invalidate(scope string) {
	if s == nil || scope == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.entries, scope)
}

// RecentPaths 返回某个作用域下最近读取的文件路径，最新的在前。
func (s *ReadFileState) RecentPaths(scope string) []string {
	if s == nil || scope == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.entries[scope]
	if st == nil || len(st.order) == 0 {
		return nil
	}
	out := make([]string, 0, len(st.order))
	for i := len(st.order) - 1; i >= 0; i-- {
		out = append(out, st.order[i])
	}
	return out
}

// Restore 用一组记录替换某个作用域的状态表。
//
// 对齐原版 replaceReadFileStateAfterCompact：压缩补回文件后，状态表里
// 只保留「这次真的补进上下文」的那几个文件，其余全部作废。
// 不做「先 Invalidate 再逐条 Restore」的两次加锁，避免别的协程看到中间态。
func (s *ReadFileState) Restore(scope string, entries []ReadFileStateEntry) {
	if s == nil || scope == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(entries) == 0 {
		delete(s.entries, scope)
		return
	}
	st := &scopeReadState{byPath: make(map[string]ReadFileStateEntry, len(entries))}
	for _, entry := range entries {
		if entry.Path == "" {
			continue
		}
		if _, dup := st.byPath[entry.Path]; !dup {
			st.order = append(st.order, entry.Path)
		}
		st.byPath[entry.Path] = entry
	}
	s.entries[scope] = st
}

// readFileStateKey 是 ReadFileState 在 context 里的键。
type readFileStateKey struct{}

// ContextWithReadFileState 把共享的读取状态挂到 ctx 上（TurnLoop 每轮注入一次）。
func ContextWithReadFileState(ctx context.Context, state *ReadFileState) context.Context {
	if state == nil || ctx == nil {
		return ctx
	}
	return context.WithValue(ctx, readFileStateKey{}, state)
}

// ReadFileStateFromContext 读取共享状态；未注入时返回 nil（工具退化为不去重）。
func ReadFileStateFromContext(ctx context.Context) *ReadFileState {
	if ctx == nil {
		return nil
	}
	state, _ := ctx.Value(readFileStateKey{}).(*ReadFileState)
	return state
}

// InvalidateReadFileState 让当前作用域的读取记录全部失效。
//
// 由 TurnLoop 在压缩真正改写请求历史后调用；不在上下文中时是空操作。
func InvalidateReadFileState(ctx context.Context) {
	state := ReadFileStateFromContext(ctx)
	if state == nil {
		return
	}
	state.Invalidate(fileStateScope(ctx))
}

// ForgetReadFileState 让当前作用域下某个文件的读取记录失效（写工具调用）。
func ForgetReadFileState(ctx context.Context, path string) {
	state := ReadFileStateFromContext(ctx)
	if state == nil || path == "" {
		return
	}
	state.Forget(fileStateScope(ctx), path)
}

// RecentReadPaths 返回当前作用域最近读取过的文件（最新的在前），供压缩后补回。
func RecentReadPaths(ctx context.Context) []string {
	state := ReadFileStateFromContext(ctx)
	if state == nil {
		return nil
	}
	paths := state.RecentPaths(fileStateScope(ctx))
	return paths
}

// RestoreReadFileState 用补回的文件记录替换当前作用域的状态表。
func RestoreReadFileState(ctx context.Context, entries []ReadFileStateEntry) {
	state := ReadFileStateFromContext(ctx)
	if state == nil {
		return
	}
	state.Restore(fileStateScope(ctx), entries)
}
