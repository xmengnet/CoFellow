package agent

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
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

// pluginTarget 是一个执行目录（worktree 会话下是 worktree cwd）自己的插件投影：
// 独立的 Projector 与 MCP 子进程池，工具只属于这个执行目录。
//
// 为什么要按执行目录而不是全局：插件 MCP 子进程的 cwd / ${PROJECT_DIR} 跟工作区
// 绑定；两个项目（或两个 worktree）同时启用同一插件时，全局单例会互相覆盖。
// 同名工具不放进全局 Registry，而是注入对应会话的注册表，因此可以并存。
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
		tools:   projected,
		names:   p.ProjectedToolNames(),
	}
	target.touch()
	return target, nil
}

func (t *pluginTarget) close() {
	if t == nil {
		return
	}
	if t.proj != nil {
		_ = t.proj.Close()
	}
	if t.pool != nil {
		_ = t.pool.Close()
	}
}

// pluginTargetFor 取或建立某个执行目录的投影。已存在但项目键变了（理论上
// 同一目录不会换项目）时重建。
func (r *Runtime) pluginTargetFor(execDir, projectRoot string) (*pluginTarget, error) {
	if r == nil || r.PluginStore == nil || r.Config == nil {
		return nil, nil
	}
	execAbs := execDir
	if abs, err := filepath.Abs(execDir); err == nil {
		execAbs = abs
	}
	projectKey := plugin.NormalizeWorkspaceKey(projectRoot)
	if existing := r.lookupPluginTarget(execAbs); existing != nil && existing.project == projectKey {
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
	if prev := r.pluginTargets[execAbs]; prev != nil && prev.project == projectKey {
		// 并发建立：保留先到的那份，关掉本次多余的。
		r.pluginTargetsMu.Unlock()
		target.close()
		return prev, nil
	}
	prev := r.pluginTargets[execAbs]
	r.pluginTargets[execAbs] = target
	r.pluginTargetsMu.Unlock()
	prev.close()
	return target, nil
}

func (r *Runtime) lookupPluginTarget(execAbs string) *pluginTarget {
	r.pluginTargetsMu.RLock()
	defer r.pluginTargetsMu.RUnlock()
	if r.pluginTargets == nil {
		return nil
	}
	return r.pluginTargets[execAbs]
}

// registryForWorkspace 返回「基础工具 + 该执行目录的插件工具」的快照。
//
// 插件工具不再进全局 Registry：同名插件在两个项目启用时，各自会话的
// 注册表各有一份，不会互相覆盖。
func (r *Runtime) registryForWorkspace(execDir, projectRoot string) *tools.Registry {
	if r == nil || r.Registry == nil {
		return nil
	}
	reg := r.Registry
	if target := r.lookupPluginTarget(execDir); target != nil {
		target.touch()
		if len(target.tools) > 0 {
			reg = reg.With(target.tools...)
		}
	}
	if mcpTools := r.mcpToolsForProject(projectRoot); len(mcpTools) > 0 {
		reg = reg.With(mcpTools...)
	}
	// Agent 工具的类型描述也要按会话项目解析：插件/工作区 agents 不同。
	if r.SubagentMgr != nil {
		reg = reg.With(subagent.NewAgentToolForProject(r.SubagentMgr, execDir, projectRoot))
	}
	return reg
}

// mcpToolsForProject 返回该项目的会话可见的 MCP 工具：
// 用户级 server 对所有项目可见，workspace 级只对其 ProjectPath 可见。
//
// 工具实例按 server 持有（连接也按 server 共享），这里只做可见性投影，
// 不再依赖全局 Registry 的 ScopeProject 过滤。
func (r *Runtime) mcpToolsForProject(projectRoot string) []tools.Tool {
	r.mcpMu.Lock()
	defer r.mcpMu.Unlock()
	if len(r.mcpToolsByServer) == 0 {
		return nil
	}
	var out []tools.Tool
	for server, adapters := range r.mcpToolsByServer {
		scope := strings.TrimSpace(r.mcpScopes[server])
		if scope != "" && plugin.NormalizeWorkspaceKey(scope) != plugin.NormalizeWorkspaceKey(projectRoot) {
			continue
		}
		out = append(out, adapters...)
	}
	return out
}

// reprojectPluginTargets 重建所有「有会话在用」的执行目录的投影。
//
// 目标集合来自已创建的 session runner（key 里带执行目录）与当前工作区；
// 尚未有 runner 的会话会在 NewSessionRunner 时按需投影。
func (r *Runtime) reprojectPluginTargets(ctx context.Context, force bool) error {
	if r == nil || r.PluginStore == nil || r.Config == nil {
		return nil
	}
	wanted := map[string]string{}
	add := func(exec, project string) {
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
		wanted[exec] = project
	}
	add(r.workspacePath, r.projectRoot)
	r.runnersMu.RLock()
	for key := range r.sessionRunners {
		add(runnerKeyWorkspace(key), r.runnerMemoryRoot[key])
	}
	r.runnersMu.RUnlock()

	// 保留「最近用过」但当前没会话在用的目标（后台/闲时轮可能还要继续）；
	// 超过 pluginTargetIdleGrace 的回收，避免每个执行目录常驻一套投影与子进程池。
	r.pluginTargetsMu.RLock()
	for exec, t := range r.pluginTargets {
		if _, ok := wanted[exec]; ok {
			continue
		}
		if t.idleFor() < pluginTargetIdleGrace {
			wanted[exec] = t.project
		}
	}
	r.pluginTargetsMu.RUnlock()

	next := make(map[string]*pluginTarget, len(wanted))
	var firstErr error
	for exec, project := range wanted {
		// 只是切工作区时保留其他目录的投影与子进程：它们没有配置变化，
		// 重建会误杀别的项目正在使用的插件宿主。
		if !force {
			if existing := r.lookupPluginTarget(exec); existing != nil && existing.project == plugin.NormalizeWorkspaceKey(project) {
				next[exec] = existing
				continue
			}
		}
		target, err := newPluginTarget(ctx, r.PluginStore, r.Config, exec, project, false)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			// 保留旧目标，失败的项目不至于连旧工具都失去。
			if prev := r.lookupPluginTarget(exec); prev != nil {
				next[exec] = prev
			}
			continue
		}
		next[exec] = target
	}

	r.pluginTargetsMu.Lock()
	old := r.pluginTargets
	r.pluginTargets = next
	r.pluginTargetsMu.Unlock()
	for _, t := range old {
		if next[t.execDir] != t {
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
		reg := r.registryForWorkspace(e.exec, e.project)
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
