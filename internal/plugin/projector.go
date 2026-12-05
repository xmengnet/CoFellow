package plugin

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"liyp.cc/cofellow/internal/logging"
	"liyp.cc/cofellow/internal/skills"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/mcp"
)

// expandVariables 展开 ${NAME} / $NAME 形式的占位符。
// 解析顺序：内置变量 → 已组装的 env；解析不到的保持原样，便于诊断里看到原始写法。
func expandVariables(input string, vars, env map[string]string) string {
	if !strings.Contains(input, "$") {
		return input
	}
	var b strings.Builder
	for i := 0; i < len(input); i++ {
		if input[i] != '$' || i+1 >= len(input) {
			b.WriteByte(input[i])
			continue
		}

		// ${NAME}
		if input[i+1] == '{' {
			if end := strings.IndexByte(input[i+2:], '}'); end >= 0 {
				name := input[i+2 : i+2+end]
				if value, ok := lookupVar(name, vars, env); ok {
					b.WriteString(value)
					i += 2 + end
					continue
				}
			}
			b.WriteByte(input[i])
			continue
		}

		// $NAME
		j := i + 1
		for j < len(input) && (isVarChar(input[j])) {
			j++
		}
		if j > i+1 {
			if value, ok := lookupVar(input[i+1:j], vars, env); ok {
				b.WriteString(value)
				i = j - 1
				continue
			}
		}
		b.WriteByte(input[i])
	}
	return b.String()
}

// describeStartError 把子进程启动失败翻译成可执行的诊断信息。
// 真实插件目录常常缺执行位（安装时没 chmod），这类失败必须说清怎么修，
// 否则用户只会看到「插件不可用」却无从下手。
func describeStartError(serverName, command string, err error) string {
	message := err.Error()
	switch {
	case strings.Contains(message, "permission denied"):
		return fmt.Sprintf("MCP server '%s' 启动失败：%s 没有执行权限，请运行 chmod +x %s",
			serverName, command, command)
	case strings.Contains(message, "no such file or directory"):
		return fmt.Sprintf("MCP server '%s' 启动失败：找不到可执行文件 %s", serverName, command)
	default:
		return fmt.Sprintf("Start MCP server '%s' failed: %v", serverName, err)
	}
}

func lookupVar(name string, vars, env map[string]string) (string, bool) {
	if v, ok := vars[name]; ok {
		return v, true
	}
	if v, ok := env[name]; ok {
		return v, true
	}
	return "", false
}

func isVarChar(c byte) bool {
	return c == '_' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// isRemoteMCPServer 判断插件 MCP 是否应走 URL 直连。
//
// 显式 http/sse 类型优先于 command：部分清单会同时保留启动命令与远程端点，
// 若仍按命令启动会把远程服务误当本地子进程；只有都缺失时才判定无效。
func isRemoteMCPServer(cfg MCPServerConfig) bool {
	switch strings.ToLower(strings.TrimSpace(cfg.Type)) {
	case "http", "sse", "streamable-http", "streamablehttp":
		return true
	case "stdio":
		return false
	}
	return strings.TrimSpace(cfg.Command) == "" && strings.TrimSpace(cfg.URL) != ""
}

// hostEnvForExpansion 返回「宿主环境 + 插件声明环境」的展开表。
// 远程 MCP 没有子进程，`${ENV}` 必须能直接读取宿主环境变量。
func hostEnvForExpansion(env map[string]string) map[string]string {
	merged := make(map[string]string, len(env)+8)
	for _, pair := range os.Environ() {
		key, value, ok := strings.Cut(pair, "=")
		if ok && key != "" {
			merged[key] = value
		}
	}
	for key, value := range env {
		merged[key] = value
	}
	return merged
}

// remoteMCPOptions 展开远程 MCP 的 URL 与鉴权头，并组装客户端选项。
func remoteMCPOptions(cfg MCPServerConfig, vars, env map[string]string) (string, mcp.RemoteOptions) {
	expandedEnv := hostEnvForExpansion(env)
	endpoint := expandVariables(cfg.URL, vars, expandedEnv)

	headers := make(map[string]string, len(cfg.Headers))
	for key, value := range cfg.Headers {
		key = strings.TrimSpace(expandVariables(key, vars, expandedEnv))
		if key == "" {
			continue
		}
		headers[key] = expandVariables(value, vars, expandedEnv)
	}

	timeout := time.Duration(cfg.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return endpoint, mcp.RemoteOptions{
		Headers:         headers,
		Timeout:         timeout,
		ProtocolVersion: cfg.ProtocolVersion,
	}
}

// mcpHandshakeTimeout 单个 MCP 服务器握手 + 列工具的预算。
// 超时即记为诊断并跳过，不阻塞 Agent 启动。
const mcpHandshakeTimeout = 8 * time.Second

// EnvCapabilities 系统环境与运行时探测结果
type EnvCapabilities struct {
	HasNode  bool   `json:"hasNode"`
	NodePath string `json:"nodePath,omitempty"`
	// NodeVersion 是 `node -v` 的原始输出（如 v22.23.5）。探测失败为空串。
	// 插件 MCP 的直跑决策依赖主版本，因此必须在探测阶段一次性取到，不能每次启动现查。
	NodeVersion string `json:"nodeVersion,omitempty"`
	HasNpx      bool   `json:"hasNpx"`
	NpxPath     string `json:"npxPath,omitempty"`
	HasPython   bool   `json:"hasPython"`
	PythonPath  string `json:"pythonPath,omitempty"`
	HasUvx      bool   `json:"hasUvx"`
	UvxPath     string `json:"uvxPath,omitempty"`
	HasBun      bool   `json:"hasBun"`
	BunPath     string `json:"bunPath,omitempty"`
}

// DetectSystemEnvironment 探测宿主系统中可用的 Node、Python 等外部运行时环境
func DetectSystemEnvironment() EnvCapabilities {
	env := EnvCapabilities{}

	if p, err := exec.LookPath("node"); err == nil {
		env.HasNode = true
		env.NodePath = p
		env.NodeVersion = detectNodeVersion(p)
	}
	if p, err := exec.LookPath("npx"); err == nil {
		env.HasNpx = true
		env.NpxPath = p
	}
	if p, err := exec.LookPath("python3"); err == nil {
		env.HasPython = true
		env.PythonPath = p
	} else if p, err := exec.LookPath("python"); err == nil {
		env.HasPython = true
		env.PythonPath = p
	}
	if p, err := exec.LookPath("uvx"); err == nil {
		env.HasUvx = true
		env.UvxPath = p
	}
	if p, err := exec.LookPath("bun"); err == nil {
		env.HasBun = true
		env.BunPath = p
	}

	return env
}

// DiagnosticItem 插件运行前与发现期间的兼容性诊断提示
type DiagnosticItem struct {
	PluginID string `json:"pluginId"`
	Severity string `json:"severity"` // "info", "warning", "error"
	Message  string `json:"message"`
}

// Projector 将已启用的插件能力（Skills, MCP Servers）统一投影至 Agent 运行时
type Projector struct {
	mu          sync.RWMutex
	store       *Store
	env         EnvCapabilities
	skillReg    *skills.Registry
	mcpClients  map[string]*mcp.Client // key: "plugin:<pluginName>:<serverName>"
	diagnostics []DiagnosticItem
	// diagMu 保护 diagnostics 与 mcpClients：MCP 投影在 goroutine 里并发执行。
	diagMu sync.Mutex
	// WorkspaceDir 当前工作区根目录，用于展开 ${ZCODE_PROJECT_DIR} 等占位符。
	WorkspaceDir string
	// WorkspaceKey 是项目级启停覆盖的键（项目主目录绝对路径）。
	// 为空表示用户视图，不叠加任何项目覆盖。
	WorkspaceKey string
	// LaunchMode 决定插件 MCP 子进程用什么运行时启动，见 ResolveLaunchSpec。
	// 默认 auto：优先系统 Node 直跑，避免每个宿主背一份 Electron 二进制。
	LaunchMode LaunchMode
	// LazyStart 为真时 ProjectAll 只登记 MCP server 而不 spawn（默认行为）。
	// 关掉它等价于回到「启动期同步拉起全部插件」的旧路径，用于对照与回退。
	LazyStart bool
	// pool 是懒启动模式的子进程池；初始化为 nil 表示不接管生命周期（LazyStart=false）。
	pool *MCPPool
	// projectedTools 记录最近一次 ProjectAll 产出的**插件**工具名（不含内置工具）。
	// Runtime 用它做集合差分：禁用/卸载插件时把已下线的旧工具从 Registry 移除，
	// 否则模型仍能看到并调用一个指向已关闭子进程的 adapter。
	projectedTools []string
}

// NewProjector 创建能力投影器
func NewProjector(store *Store, skillReg *skills.Registry) *Projector {
	if skillReg == nil {
		skillReg = skills.NewRegistry()
	}
	return &Projector{
		store:      store,
		env:        DetectSystemEnvironment(),
		skillReg:   skillReg,
		mcpClients: make(map[string]*mcp.Client),
		LaunchMode: LaunchAuto,
		LazyStart:  true,
	}
}

// EnableLazyMCP 接入子进程池并开启懒启动。
// 池的所有权仍属于调用方（Runtime），由它在退出时 Close；Projector 只借用。
func (p *Projector) EnableLazyMCP(pool *MCPPool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pool = pool
	p.LazyStart = pool != nil
}

// SystemEnv 返回检测到的系统环境能力
func (p *Projector) SystemEnv() EnvCapabilities {
	return p.env
}

// Diagnostics 获取当前所有插件的兼容性与环境诊断列表
func (p *Projector) Diagnostics() []DiagnosticItem {
	// diagnostics 由 recordDiagnostic 在 diagMu 下写入；这里必须用同一把锁，
	// 否则重投影期间 UI 读诊断会与 append 竞争。
	p.diagMu.Lock()
	defer p.diagMu.Unlock()
	copied := make([]DiagnosticItem, len(p.diagnostics))
	copy(copied, p.diagnostics)
	return copied
}

// projection 是一个待投影插件的运行态快照（安装记录 + 已解析清单）。
type projection struct {
	inst     InstalledPluginRecord
	manifest *Manifest
}

// ProjectAll 扫描全部已安装并处于启用状态的插件，全量投影其技能与 MCP 服务器
func (p *Projector) ProjectAll(ctx context.Context) ([]tools.Tool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.diagMu.Lock()
	p.diagnostics = nil
	p.diagMu.Unlock()
	if p.store == nil {
		return nil, nil
	}
	// 每次投影都重算工具名快照：投影中途早退（无启用插件）时也必须清空，
	// 否则调用方会误以为上一轮的插件工具仍然在役。
	p.projectedTools = nil

	// 用 EffectivePluginsForWorkspace 而不是 ListInstalled：内置插件不写
	// installed_plugins.json，但它们的 cachePath 就在本地；同时叠加项目级启停覆盖。
	//
	// 按插件名排序：同名技能同属插件优先级时先注册者胜出，排序保证结果
	// 不随安装记录/目录遍历顺序漂移（与 LoadPluginSkills 的规则一致）。
	effective := p.store.EffectivePluginsForWorkspace(p.WorkspaceKey)
	sort.SliceStable(effective, func(i, j int) bool { return effective[i].Name < effective[j].Name })

	var candidates []projection
	for _, item := range effective {
		if !item.Enabled {
			continue
		}

		// 强依赖 ZCode 账号/宿主的插件：记一条诊断说明「为什么不可用」，并跳过投影。
		// 只记诊断、照常投影的旧行为会把注定失败的技能与 MCP 工具交给模型，
		// 表现为「工具存在但每次调用都失败」，像 bug（2026-11-27 用户反馈）。
		if reason, coupled := IsZCodeCoupledPlugin(item.Name); coupled {
			p.recordDiagnostic(DiagnosticItem{
				PluginID: item.ID,
				Severity: "warning",
				Message:  fmt.Sprintf("该插件在纯原生版中不可用，已跳过投射：%s", reason),
			})
			continue
		}

		manifest, err := LoadManifestFromDir(item.InstallPath)
		if err != nil {
			p.recordDiagnostic(DiagnosticItem{
				PluginID: item.ID,
				Severity: "error",
				Message:  fmt.Sprintf("Failed to load plugin manifest: %v", err),
			})
			continue
		}

		inst := InstalledPluginRecord{
			ID:          item.ID,
			Name:        item.Name,
			Marketplace: item.Marketplace,
			Version:     item.Version,
			InstallPath: item.InstallPath,
			Enabled:     item.Enabled,
			UserConfig:  item.UserConfig,
		}

		// 1. 投影 Skills（纯本地扫描，很快，串行即可）
		p.projectSkillsLocked(inst, manifest)

		// 2. 必填配置缺失时提前给出可执行诊断，而不是等 MCP 启动后才报错。
		p.checkRequiredUserConfig(inst, manifest)

		// 3. UI 面板降级：CoFellow 没有侧栏面板宿主。声明了 surfaces 的插件，
		//    其面板绑定的 MCP 只服务面板（官方 Office 四件套就是这样）。这类
		//    server 一律不投影：command 通常指向 ZCode 桌面端二进制，保留会让
		//    「没装 ZCode 就用不了」变成隐性依赖；对应的 *-viewer 技能也由
		//    技能投影层跳过。
		surfaceServers := surfaceBackedServers(manifest)
		projectedMCP := manifest.MCPServers
		if len(manifest.UISurfaces) > 0 {
			message := fmt.Sprintf(
				"Plugin declares %d UI surfaces; gracefully degraded in pure native mode",
				len(manifest.UISurfaces))
			if len(surfaceServers) > 0 {
				projectedMCP = make(map[string]MCPServerConfig, len(manifest.MCPServers))
				for name, cfg := range manifest.MCPServers {
					if !surfaceServers[name] {
						projectedMCP[name] = cfg
					}
				}
				message = fmt.Sprintf(
					"CoFellow 无 UI 面板宿主：已跳过 %d 个面板 MCP 与对应 *-viewer 技能；制作类技能不受影响",
					len(surfaceServers))
			}
			p.recordDiagnostic(DiagnosticItem{
				PluginID: inst.ID,
				Severity: "info",
				Message:  message,
			})
		}
		if len(projectedMCP) > 0 {
			cloned := *manifest
			cloned.MCPServers = projectedMCP
			candidates = append(candidates, projection{inst: inst, manifest: &cloned})
		}
	}

	// 懒启动模式下只登记、不 spawn：应用空闲时不应有任何插件宿主进程。
	// 工具元数据来自上次运行的缓存（见 MCPToolCache），首次真实调用时才拉起进程。
	if p.LazyStart {
		lazyTools, err := p.registerLazyMCP(ctx, candidates)
		if err == nil {
			p.snapshotProjectedToolNames(lazyTools)
		}
		return lazyTools, err
	}

	// 3. 并行拉起 MCP 服务器：串行时 8 个服务器逐个握手要 2~3 秒，
	//    并行后启动耗时降到最慢那一个。
	type mcpResult struct {
		tools []tools.Tool
	}
	results := make([]mcpResult, len(candidates))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)

	for i, candidate := range candidates {
		wg.Add(1)
		go func(index int, c projection) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			projected, err := p.projectMCPLocked(ctx, c.inst, c.manifest)
			if err != nil {
				p.recordDiagnostic(DiagnosticItem{
					PluginID: c.inst.ID,
					Severity: "warning",
					Message:  fmt.Sprintf("Failed to project MCP servers: %v", err),
				})
				return
			}
			results[index] = mcpResult{tools: projected}
		}(i, candidate)
	}
	wg.Wait()

	var allTools []tools.Tool
	for _, result := range results {
		allTools = append(allTools, result.tools...)
	}

	p.snapshotProjectedToolNames(allTools)
	return allTools, nil
}

// ProjectedToolNames 返回最近一次 ProjectAll 产出的插件工具名快照（已复制）。
func (p *Projector) ProjectedToolNames() []string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return append([]string(nil), p.projectedTools...)
}

// snapshotProjectedToolNames 记录本次投影的工具名。调用方需持有 p.mu。
func (p *Projector) snapshotProjectedToolNames(projected []tools.Tool) {
	names := make([]string, 0, len(projected))
	for _, tool := range projected {
		if name := tool.Metadata().Name; name != "" {
			names = append(names, name)
		}
	}
	p.projectedTools = names
}

// recordDiagnostic 并发投影期间安全地追加诊断。
func (p *Projector) recordDiagnostic(item DiagnosticItem) {
	p.diagMu.Lock()
	p.diagnostics = append(p.diagnostics, item)
	p.diagMu.Unlock()

	fields := logging.Fields{Context: map[string]any{
		"pluginId": item.PluginID,
		"severity": item.Severity,
	}}
	switch item.Severity {
	case "error":
		pluginLog.Error("plugin.diagnostic", item.Message, nil, fields)
	case "warning":
		pluginLog.Warn("plugin.diagnostic", item.Message, fields)
	default:
		pluginLog.Debug("plugin.diagnostic", item.Message, fields)
	}
}

// checkRequiredUserConfig 检查 manifest 声明的必填配置是否已填写。
// 缺失时不阻止投影（Skills 仍可用），但必须让用户在诊断里看到具体缺哪个 key。
func (p *Projector) checkRequiredUserConfig(inst InstalledPluginRecord, manifest *Manifest) {
	if len(manifest.UserConfig) == 0 {
		return
	}

	keys := make([]string, 0, len(manifest.UserConfig))
	for key := range manifest.UserConfig {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, key := range keys {
		item := manifest.UserConfig[key]
		if !item.Required || strings.TrimSpace(inst.UserConfig[key]) != "" {
			continue
		}
		p.recordDiagnostic(DiagnosticItem{
			PluginID: inst.ID,
			Severity: "warning",
			Message:  fmt.Sprintf("缺少必填配置 %s，请在插件详情页的「配置」中填写", key),
		})
	}
}

// projectSkillsLocked 将插件声明的技能扫描并注册进 skills.Registry。
//
// 具体扫描规则与优先级在 registerManifestSkills 里，与 ReloadSkills 共用。
func (p *Projector) projectSkillsLocked(inst InstalledPluginRecord, manifest *Manifest) {
	if p == nil || p.skillReg == nil {
		return
	}
	registerManifestSkills(p.skillReg, inst, manifest)
}

// surfaceBackedServers 返回被 ui.surfaces 显式绑定的 MCP server 名。
//
// 只有清单写了 `"server": "<name>"` 才返回；旧格式（仅 path）没有映射，
// 保持原样交给 MCP 投影，不擅自跳过。官方 Office 四件套的 server 都只服务于
// 侧栏面板，CoFellow 没有面板宿主，这些 server 的 command 又通常指向
// ZCode 桌面端二进制——保留就会让「本机没装 ZCode」变成隐性运行依赖。
func surfaceBackedServers(manifest *Manifest) map[string]bool {
	if manifest == nil || len(manifest.UISurfaces) == 0 || len(manifest.MCPServers) == 0 {
		return nil
	}
	out := make(map[string]bool, len(manifest.UISurfaces))
	for _, surface := range manifest.UISurfaces {
		name := strings.TrimSpace(surface.Server)
		if name == "" {
			continue
		}
		if _, ok := manifest.MCPServers[name]; ok {
			out[name] = true
		}
	}
	return out
}

// fileExists 判断路径存在（不看类型）；缺失或读不了都按不存在处理。
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// projectMCPLocked 启动 MCP 服务器并转接 Tools
func (p *Projector) projectMCPLocked(ctx context.Context, inst InstalledPluginRecord, manifest *Manifest) ([]tools.Tool, error) {
	if len(manifest.MCPServers) == 0 {
		return nil, nil
	}

	var registeredTools []tools.Tool

	for srvName, srvCfg := range manifest.MCPServers {
		namespacedKey := fmt.Sprintf("plugin:%s:%s", manifest.Name, srvName)

		// 组装变量与环境：stdio 与 HTTP/SSE 共用同一套 `${...}` 展开。
		// 真实清单大量使用 ${CLAUDE_PLUGIN_ROOT}、${user_config.KEY} 这类占位符，
		// 必须先展开，否则命令或 URL 会变成字面量，直接启动/连接失败。
		vars := map[string]string{
			"COFELLOW_PLUGIN_ROOT": inst.InstallPath,
			"COFELLOW_PLUGIN_DATA": p.store.DataDir(inst.ID),
			"COFELLOW_PROJECT_DIR": p.WorkspaceDir,
			"CLAUDE_PLUGIN_ROOT":   inst.InstallPath,
			"PLUGIN_ROOT":          inst.InstallPath,
			"CLAUDE_PLUGIN_DATA":   p.store.DataDir(inst.ID),
			"PLUGIN_DATA":          p.store.DataDir(inst.ID),
			"ZCODE_PLUGIN_ROOT":    inst.InstallPath,
			"ZCODE_PROJECT_DIR":    p.WorkspaceDir,
			"CLAUDE_PROJECT_DIR":   p.WorkspaceDir,
		}
		for k, v := range inst.UserConfig {
			if strings.TrimSpace(k) == "" {
				continue
			}
			vars["user_config."+k] = v
			vars["user_config."+strings.ToUpper(k)] = v
			// 让其它 env 值里的 ${PLUGIN_USER_CONFIG_<KEY>} 也能按顺序展开。
			vars["PLUGIN_USER_CONFIG_"+strings.ToUpper(k)] = v
		}

		env := make(map[string]string, len(srvCfg.Env)+len(vars))
		for k, v := range srvCfg.Env {
			env[k] = expandVariables(v, vars, env)
		}
		for k, v := range vars {
			if v != "" {
				env[k] = v
			}
		}

		// 注入已配置的 UserConfig，供子进程直接读取。
		for k, v := range inst.UserConfig {
			env[fmt.Sprintf("PLUGIN_USER_CONFIG_%s", strings.ToUpper(k))] = v
		}

		// 同名的旧 client 先关闭，避免重投影时管道或连接泄漏。
		p.diagMu.Lock()
		oldClient, hadClient := p.mcpClients[namespacedKey]
		if hadClient {
			delete(p.mcpClients, namespacedKey)
		}
		p.diagMu.Unlock()
		if hadClient {
			_ = oldClient.Close()
		}

		var (
			client     *mcp.Client
			discovered []mcp.DiscoveredTool
			err        error
		)

		switch {
		case !isRemoteMCPServer(srvCfg) && strings.TrimSpace(srvCfg.Command) != "":
			cmdName := strings.ToLower(filepath.Base(srvCfg.Command))
			if strings.Contains(cmdName, "node") || strings.Contains(cmdName, "npx") {
				if !p.env.HasNode && !p.env.HasNpx {
					p.recordDiagnostic(DiagnosticItem{
						PluginID: inst.ID,
						Severity: "warning",
						Message:  fmt.Sprintf("MCP server '%s' requires Node.js/npx, which was not found in system PATH", srvName),
					})
				}
			} else if strings.Contains(cmdName, "python") || strings.Contains(cmdName, "uv") {
				if !p.env.HasPython && !p.env.HasUvx {
					p.recordDiagnostic(DiagnosticItem{
						PluginID: inst.ID,
						Severity: "warning",
						Message:  fmt.Sprintf("MCP server '%s' requires Python/uv, which was not found in system PATH", srvName),
					})
				}
			}

			command := expandVariables(srvCfg.Command, vars, env)
			args := make([]string, len(srvCfg.Args))
			for i, a := range srvCfg.Args {
				args[i] = expandVariables(a, vars, env)
			}
			cwd := expandVariables(srvCfg.Cwd, vars, env)

			// 归一化启动方式：官方插件的 __zcode-plugin-host 包装层可以剥掉，
			// 直接用系统 Node 跑 server 入口，省掉每个宿主一份 Electron 运行时。
			// spec.Fallback 保留原 wrapper 规格，直跑失败时行为不劣于改造前。
			spec := ResolveLaunchSpec(inst.ID, command, args, env, cwd, p.LaunchMode, p.env)
			client, discovered, err = p.dialStdioServer(ctx, inst.ID, srvName, spec)
			if err != nil {
				p.recordDiagnostic(DiagnosticItem{
					PluginID: inst.ID,
					Severity: "error",
					Message:  err.Error(),
				})
				continue
			}

		case isRemoteMCPServer(srvCfg):
			endpoint, remoteOpts := remoteMCPOptions(srvCfg, vars, env)
			if strings.TrimSpace(endpoint) == "" {
				p.recordDiagnostic(DiagnosticItem{
					PluginID: inst.ID,
					Severity: "error",
					Message:  fmt.Sprintf("MCP server '%s' 声明了远程传输但没有 URL", srvName),
				})
				continue
			}
			switch strings.ToLower(strings.TrimSpace(srvCfg.Type)) {
			case "", "http", "streamable-http", "streamablehttp":
				client = mcp.NewHTTPClientWithOptions(endpoint, remoteOpts)
			case "sse":
				client, err = mcp.NewSSEClientWithOptions(endpoint, remoteOpts)
			default:
				p.recordDiagnostic(DiagnosticItem{
					PluginID: inst.ID,
					Severity: "error",
					Message: fmt.Sprintf("MCP server '%s' 声明了不支持的传输类型 '%s'（支持 stdio/http/sse）",
						srvName, srvCfg.Type),
				})
				continue
			}
			if err != nil {
				p.recordDiagnostic(DiagnosticItem{
					PluginID: inst.ID,
					Severity: "error",
					Message:  fmt.Sprintf("连接远程 MCP server '%s' 失败：%v", srvName, err),
				})
				continue
			}
			// 远程传输的握手在下面统一做：stdio 已经在 dialStdioServer 里带超时完成。
			discovered, err = handshakeAndList(ctx, client)
			if err != nil {
				_ = client.Close()
				p.recordDiagnostic(DiagnosticItem{
					PluginID: inst.ID,
					Severity: "error",
					Message:  fmt.Sprintf("MCP server '%s' handshake failed: %v", srvName, err),
				})
				continue
			}

		default:
			p.recordDiagnostic(DiagnosticItem{
				PluginID: inst.ID,
				Severity: "error",
				Message:  fmt.Sprintf("MCP server '%s' 既没有 command 也没有 url，无法启动", srvName),
			})
			continue
		}

		p.diagMu.Lock()
		p.mcpClients[namespacedKey] = client
		p.diagMu.Unlock()

		// 转接为 tools.Tool
		for _, dt := range discovered {
			// 工具名附带命名空间前缀，避免与内核内置工具冲突；
			// 服务端真实工具名由 adapter 单独保留，tools/call 只发后者。
			namespacedToolName := fmt.Sprintf("%s__%s", manifest.Name, dt.Name)
			registeredTools = append(registeredTools, mcp.NewToolAdapterAs(client, namespacedToolName, dt))
		}
	}

	return registeredTools, nil
}

// handshakeAndList 在单个超时预算内完成 initialize + tools/list。
// 真实插件可能指向需要 Electron 宿主的脚本，这类命令在纯 Go 下不会响应握手；
// 必须给单次投影设超时，否则启动会被拖住。
func handshakeAndList(ctx context.Context, client *mcp.Client) ([]mcp.DiscoveredTool, error) {
	srvCtx, cancel := context.WithTimeout(ctx, mcpHandshakeTimeout)
	defer cancel()

	if err := client.Initialize(srvCtx); err != nil {
		return nil, fmt.Errorf("initialize failed: %w", err)
	}
	tools, err := client.ListTools(srvCtx)
	if err != nil {
		return nil, fmt.Errorf("tools/list failed: %w", err)
	}
	return tools, nil
}

// dialStdioServer 启动 stdio MCP 子进程并完成握手。
//
// 直跑（system-node / electron）只在握手阶段才能确认真的可用——进程起得来不代表会响应
// JSON-RPC。因此 spec.Fallback 存在时，任何失败（启动失败或握手失败）都要回退到原 wrapper，
// 保证改造后的行为不劣于改造前；只有回退也失败才返回错误。
func (p *Projector) dialStdioServer(ctx context.Context, pluginID, srvName string, spec LaunchSpec) (*mcp.Client, []mcp.DiscoveredTool, error) {
	client, tools, err := startAndHandshake(ctx, srvName, spec)
	if err == nil {
		if spec.Mode != LaunchWrapper {
			p.recordDiagnostic(DiagnosticItem{
				PluginID: pluginID,
				Severity: "info",
				Message:  fmt.Sprintf("MCP server '%s' launched via %s", srvName, spec.Mode),
			})
		}
		return client, tools, nil
	}

	if spec.Fallback == nil {
		return nil, nil, err
	}

	p.recordDiagnostic(DiagnosticItem{
		PluginID: pluginID,
		Severity: "warning",
		Message: fmt.Sprintf("MCP server '%s' failed on %s (%v); fell back to plugin host wrapper",
			srvName, spec.Mode, err),
	})
	client, tools, fallbackErr := startAndHandshake(ctx, srvName, *spec.Fallback)
	if fallbackErr != nil {
		return nil, nil, fmt.Errorf("MCP server '%s' failed both natively and via wrapper: %v / %w",
			srvName, err, fallbackErr)
	}
	return client, tools, nil
}

// startAndHandshake 是「启动 + 握手」的最小单元；失败时保证已关闭进程，不泄漏子进程。
func startAndHandshake(ctx context.Context, srvName string, spec LaunchSpec) (*mcp.Client, []mcp.DiscoveredTool, error) {
	client, err := mcp.StartSubprocessClientSpec(mcp.SubprocessSpec{
		Command: spec.Command,
		Args:    spec.Args,
		Env:     spec.Env,
		Cwd:     spec.Cwd,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("%s", describeStartError(srvName, spec.Command, err))
	}

	tools, err := handshakeAndList(ctx, client)
	if err != nil {
		_ = client.Close()
		return nil, nil, fmt.Errorf("MCP server '%s' handshake failed: %w", srvName, err)
	}
	return client, tools, nil
}

// Close 关闭所有由投影器维护的外部子进程客户端
func (p *Projector) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.diagMu.Lock()
	clients := make([]*mcp.Client, 0, len(p.mcpClients))
	for k, c := range p.mcpClients {
		clients = append(clients, c)
		delete(p.mcpClients, k)
	}
	p.diagMu.Unlock()

	for _, c := range clients {
		_ = c.Close()
	}
	return nil
}
