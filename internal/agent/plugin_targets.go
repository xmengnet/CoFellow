package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/subagent"
	"liyp.cc/cofellow/internal/plugin"
	"liyp.cc/cofellow/internal/skills"
	"liyp.cc/cofellow/internal/tools"
)

// pluginTarget 是一个「执行目录 + 会话」自己的插件投影：
// 独立的 Projector 与 MCP 子进程池，工具只属于这个会话。
//
// 为什么要按执行目录+会话而不是全局：插件 MCP 子进程的 cwd / ${PROJECT_DIR}
// 跟工作区绑定，连接内状态（浏览器/IDE bridge）跟会话绑定；共享一个投影
// 会让两个会话互相覆盖。同名工具不放进全局 Registry，而是注入对应会话的
// 注册表，因此可以并存。
type pluginTarget struct {
	execDir string
	project string // 项目级启停覆盖的键
	proj    *plugin.Projector
	pool    *plugin.MCPPool
	tools   []tools.Tool
	names   []string
	// lastUsed 用于回收「没有会话在用」的临时目标（后台/闲时轮创建的）。
	// 用原子时间戳：touch 来自提交/推注册表路径，回收扫描在插件变更路径，
	// 两者会并发。
	lastUsed atomic.Int64
	// lifecycle 保证 close 不会在工具调用中途关掉投影/子进程池：
	// 执行持有读锁，close 持写锁（最多等 pluginTargetDrainTimeout）。
	// closed 用原子量以便新调用在等待锁之前就快速失败。
	lifecycle sync.RWMutex
	closed    atomic.Bool
}

func (t *pluginTarget) touch() {
	if t != nil {
		t.lastUsed.Store(time.Now().UnixNano())
	}
}

// idleFor 返回距离最近一次使用的时长；从未使用按「很久」处理。
func (t *pluginTarget) idleFor() time.Duration {
	if t == nil {
		return pluginTargetIdleGrace
	}
	last := t.lastUsed.Load()
	if last == 0 {
		return pluginTargetIdleGrace
	}
	return time.Since(time.Unix(0, last))
}

// pluginTargetIdleGrace 是没有会话在用的插件投影的保留时长。
const pluginTargetIdleGrace = 10 * time.Minute

// newPluginTarget 为一个执行目录建立投影与独立的子进程池。seed 为真时做一次
// 工具元数据采集（只在启动期使用；新会话按需投影不阻塞）。
func newPluginTarget(ctx context.Context, store *plugin.Store, cfg *config.AppConfig, execDir, projectRoot string, seed bool) (*pluginTarget, error) {
	execAbs := execDir
	if abs, err := filepath.Abs(execDir); err == nil {
		execAbs = abs
	}
	p := plugin.NewProjector(store, skills.NewRegistry())
	p.WorkspaceDir = execAbs
	p.WorkspaceKey = plugin.NormalizeWorkspaceKey(projectRoot)
	p.LaunchMode = plugin.NormalizeLaunchMode(cfg.Plugins.MCPRuntime())
	pool := plugin.NewMCPPool(p.LaunchMode, plugin.DetectSystemEnvironment(), cfg.Plugins.MCPIdleGrace(), nil)
	p.EnableLazyMCP(pool)
	p.LazyStart = cfg.Plugins.MCPLazyStart()

	var projected []tools.Tool
	var err error
	if seed {
		projected, err = projectToolsWithSeed(ctx, p, pool)
	} else {
		projected, err = p.ProjectAll(ctx)
	}
	if err != nil {
		_ = p.Close()
		_ = pool.Close()
		return nil, fmt.Errorf("project plugins for %q: %w", execAbs, err)
	}
	target := &pluginTarget{
		execDir: execAbs,
		project: plugin.NormalizeWorkspaceKey(projectRoot),
		proj:    p,
		pool:    pool,
		names:   p.ProjectedToolNames(),
	}
	target.tools = wrapPluginTargetTools(projected, target)
	target.touch()
	return target, nil
}

// pluginTargetDrainTimeout 是 force 重投影/退出时等待在途插件工具调用的上限。
// 超过后强制关闭底层投影与子进程池（与旧行为一致，调用方会收到连接关闭错误）。
const pluginTargetDrainTimeout = 5 * time.Second

// pluginTargetTool 给每个插件工具绑上 target 的生命周期：
// 执行期间持有读锁，close 必须等这些调用结束再关投影/子进程池。
// 默认 session 隔离后，项目 A 的插件变更不会再把项目 B 正在执行的插件
// MCP 调用中途杀掉（只影响真正被重建的那个 target）。
type pluginTargetTool struct {
	target *pluginTarget
	inner  tools.Tool
}

func (t *pluginTargetTool) Metadata() tools.ToolMetadata { return t.inner.Metadata() }

func (t *pluginTargetTool) Execute(ctx context.Context, input json.RawMessage) (string, error) {
	if t.target == nil || t.target.closed.Load() {
		return "", fmt.Errorf("plugin target is closed")
	}
	t.target.lifecycle.RLock()
	defer t.target.lifecycle.RUnlock()
	if t.target.closed.Load() {
		return "", fmt.Errorf("plugin target is closed")
	}
	return t.inner.Execute(ctx, input)
}

func wrapPluginTargetTools(projected []tools.Tool, target *pluginTarget) []tools.Tool {
	if len(projected) == 0 {
		return projected
	}
	out := make([]tools.Tool, 0, len(projected))
	for _, tool := range projected {
		if tool == nil {
			continue
		}
		out = append(out, &pluginTargetTool{target: target, inner: tool})
	}
	return out
}

func (t *pluginTarget) close() {
	if t == nil {
		return
	}
	t.closed.Store(true)
	locked := false
	deadline := time.Now().Add(pluginTargetDrainTimeout)
	for {
		if t.lifecycle.TryLock() {
			locked = true
			break
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if t.proj != nil {
		_ = t.proj.Close()
	}
	if t.pool != nil {
		_ = t.pool.Close()
	}
	if locked {
		t.lifecycle.Unlock()
	}
}

// pluginTargetKey 是一个投影目标的键：执行目录 + 会话。
//
// 为什么带 sessionID：插件 MCP 子进程默认是 session 隔离（原版
// McpServerConfig.isolation 的默认值），同一执行目录的两个会话共享一个
// pool 会让浏览器/IDE bridge 这类有连接内状态的插件互相改状态。
// sessionID 为空表示「设置页/草稿视图」的投影，只用于展示与状态。
func pluginTargetKey(execAbs, sessionID string) string {
	return execAbs + "\x00" + sessionID
}

// pluginTargetSessionID 从投影键取回会话 ID（键尾，允许执行目录含其他字符）。
func pluginTargetSessionID(key string) string {
	if i := strings.LastIndex(key, "\x00"); i >= 0 {
		return key[i+1:]
	}
	return ""
}

// pluginTargetFor 取或建立某个「执行目录 + 会话」的投影。已存在但项目键变了
// （理论上同一目录不会换项目）时重建。
func (r *Runtime) pluginTargetFor(sessionID, execDir, projectRoot string) (*pluginTarget, error) {
	if r == nil || r.PluginStore == nil || r.Config == nil {
		return nil, nil
	}
	execAbs := execDir
	if abs, err := filepath.Abs(execDir); err == nil {
		execAbs = abs
	}
	projectKey := plugin.NormalizeWorkspaceKey(projectRoot)
	key := pluginTargetKey(execAbs, sessionID)
	if existing := r.lookupPluginTarget(sessionID, execAbs); existing != nil && existing.project == projectKey {
		existing.touch()
		return existing, nil
	}
	target, err := newPluginTarget(context.Background(), r.PluginStore, r.Config, execAbs, projectRoot, false)
	if err != nil {
		return nil, err
	}
	r.pluginTargetsMu.Lock()
	if r.pluginTargets == nil {
		r.pluginTargets = make(map[string]*pluginTarget)
	}
	if prev := r.pluginTargets[key]; prev != nil && prev.project == projectKey {
		// 并发建立：保留先到的那份，关掉本次多余的。
		r.pluginTargetsMu.Unlock()
		target.close()
		return prev, nil
	}
	prev := r.pluginTargets[key]
	r.pluginTargets[key] = target
	r.pluginTargetsMu.Unlock()
	prev.close()
	return target, nil
}

func (r *Runtime) lookupPluginTarget(sessionID, execAbs string) *pluginTarget {
	r.pluginTargetsMu.RLock()
	defer r.pluginTargetsMu.RUnlock()
	if r.pluginTargets == nil {
		return nil
	}
	return r.pluginTargets[pluginTargetKey(execAbs, sessionID)]
}

// registryForWorkspace 返回「基础工具 + 该执行目录的插件工具 + 本项目可见的
// MCP 工具」的快照。
//
// 插件/MCP 工具都不再进全局 Registry：同名工具在两个项目启用时，各自会话
// 的注册表各有一份，不会互相覆盖。MCP 工具实例绑定的是本会话的 isolation
// scope（默认每会话一条连接），不是别的会话共享的 client。
func (r *Runtime) registryForWorkspace(sessionID, execDir, projectRoot string) *tools.Registry {
	if r == nil || r.Registry == nil {
		return nil
	}
	reg := r.Registry
	if target := r.lookupPluginTarget(sessionID, execDir); target != nil {
		target.touch()
		if len(target.tools) > 0 {
			reg = reg.With(target.tools...)
		}
	}
	if mcpTools := r.mcpToolsForSessionProject(sessionID, projectRoot); len(mcpTools) > 0 {
		reg = reg.With(mcpTools...)
	}
	// Agent 工具的类型描述也要按会话项目解析：插件/工作区 agents 不同。
	if r.SubagentMgr != nil {
		reg = reg.With(subagent.NewAgentToolForProject(r.SubagentMgr, execDir, projectRoot))
	}
	return reg
}

// reprojectPluginTargets 重建所有「有会话在用」的执行目录的投影。
//
// 目标集合来自已创建的 session runner（key 里带会话与执行目录）与当前工作区；
// 尚未有 runner 的会话会在 NewSessionRunner 时按需投影。
func (r *Runtime) reprojectPluginTargets(ctx context.Context, force bool) error {
	if r == nil || r.PluginStore == nil || r.Config == nil {
		return nil
	}
	type wantedTarget struct {
		exec    string
		project string
		session string
	}
	wanted := map[string]wantedTarget{}
	add := func(sessionID, exec, project string) {
		exec = strings.TrimSpace(exec)
		if exec == "" {
			return
		}
		if abs, err := filepath.Abs(exec); err == nil {
			exec = abs
		}
		if project == "" {
			project = exec
		}
		wanted[pluginTargetKey(exec, sessionID)] = wantedTarget{exec: exec, project: project, session: sessionID}
	}
	// 设置页/草稿视图：sessionID 为空，只用于状态与诊断。
	add("", r.workspacePath, r.projectRoot)
	r.runnersMu.RLock()
	for key := range r.sessionRunners {
		add(runnerKeySessionID(key), runnerKeyWorkspace(key), r.runnerMemoryRoot[key])
	}
	r.runnersMu.RUnlock()

	// 保留「最近用过」但当前没会话在用的目标（后台/闲时轮可能还要继续）；
	// 超过 pluginTargetIdleGrace 的回收，避免每个执行目录常驻一套投影与子进程池。
	r.pluginTargetsMu.RLock()
	for key, t := range r.pluginTargets {
		if _, ok := wanted[key]; ok {
			continue
		}
		if t.idleFor() < pluginTargetIdleGrace {
			wanted[key] = wantedTarget{exec: t.execDir, project: t.project, session: pluginTargetSessionID(key)}
		}
	}
	r.pluginTargetsMu.RUnlock()

	next := make(map[string]*pluginTarget, len(wanted))
	var firstErr error
	for key, w := range wanted {
		// 只是切工作区时保留其他目录的投影与子进程：它们没有配置变化，
		// 重建会误杀别的项目正在使用的插件宿主。
		if !force {
			if existing := r.lookupPluginTarget(w.session, w.exec); existing != nil && existing.project == plugin.NormalizeWorkspaceKey(w.project) {
				next[key] = existing
				continue
			}
		}
		target, err := newPluginTarget(ctx, r.PluginStore, r.Config, w.exec, w.project, false)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			// 保留旧目标，失败的项目不至于连旧工具都失去。
			if prev := r.lookupPluginTarget(w.session, w.exec); prev != nil {
				next[key] = prev
			}
			continue
		}
		next[key] = target
	}

	r.pluginTargetsMu.Lock()
	old := r.pluginTargets
	r.pluginTargets = next
	r.pluginTargetsMu.Unlock()
	for key, t := range old {
		if next[key] != t {
			t.close()
		}
	}

	r.pushScopeRegistries()
	return firstErr
}

// pushScopeRegistries 把各会话的注册表换成「基础 + 自己的插件/MCP 工具」。
func (r *Runtime) pushScopeRegistries() {
	r.runnersMu.RLock()
	type entry struct {
		key     string
		runner  agentsession.TurnRunner
		exec    string
		project string
	}
	entries := make([]entry, 0, len(r.sessionRunners))
	for key, runner := range r.sessionRunners {
		entries = append(entries, entry{
			key:     key,
			runner:  runner,
			exec:    runnerKeyWorkspace(key),
			project: r.runnerMemoryRoot[key],
		})
	}
	r.runnersMu.RUnlock()
	for _, e := range entries {
		setter, ok := e.runner.(registrySetter)
		if !ok {
			continue
		}
		// MCP 工具必须绑定 runner 自己会话的 isolation scope；
		// 空 sessionID 只出现在主 loop/测试路径，按 session 空串处理。
		sessionID := runnerKeySessionID(e.key)
		reg := r.registryForWorkspace(sessionID, e.exec, e.project)
		// Skill 工具按本会话工作区解析（与 SkillsPrompt 同源）。
		if r.skillTool != nil && reg != nil {
			reg = reg.With(skills.NewSkillTool(r.skillsRegistryFor(e.exec, e.project)))
		}
		// 伙伴/委派会话的覆盖层工具（跨会话工具、回报工具）不在基础注册表里；
		// 换注册表时必须重新叠加，否则插件改动一次就把它们弄丢。
		if overlay, ok := r.sessionOverlay(runnerKeySessionID(e.key)); ok {
			reg = applySessionOverlay(overlay, &loop.TurnLoopOptions{}, reg)
		}
		setter.SetRegistry(reg)
	}
}

// registrySetter 由 TurnLoop 实现；用可选接口而不是扩展 TurnRunner，
// 避免所有测试桩都要补一个方法。
type registrySetter interface {
	SetRegistry(*tools.Registry)
}

// runnerKeySessionID 从 runnerKey 取回会话 ID（用户级默认 runner 为空）。
func runnerKeySessionID(key string) string {
	if i := strings.Index(key, "\x00"); i >= 0 {
		return key[:i]
	}
	return ""
}

func absOrSelf(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}

// releasePluginTargetsForSession 关闭某会话自己的插件投影/子进程池。
// workspace 隔离的插件池不按会话分（本项目目标才有 sessionID），不会误关他人。
func (r *Runtime) releasePluginTargetsForSession(sessionID string) {
	if r == nil || sessionID == "" {
		return
	}
	var targets []*pluginTarget
	r.pluginTargetsMu.Lock()
	for key, target := range r.pluginTargets {
		if pluginTargetSessionID(key) == sessionID {
			delete(r.pluginTargets, key)
			targets = append(targets, target)
		}
	}
	r.pluginTargetsMu.Unlock()
	for _, target := range targets {
		target.close()
	}
}
