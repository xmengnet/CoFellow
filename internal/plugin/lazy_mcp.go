package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/mcp"
)

// toolCacheFile 是插件 MCP 工具元数据缓存，用于懒启动时无需进程就能提供 schema。
// 内容只含可公开的工具描述，不含任何凭据。
const toolCacheFile = "plugin-mcp-tools.json"

// MCPToolCache 缓存「插件 → server → 工具清单」，键里带 configHash。
type MCPToolCache struct {
	Version int                        `json:"version"`
	Entries map[string]cachedToolEntry `json:"entries"`
}

type cachedToolEntry struct {
	ConfigHash string               `json:"configHash"`
	Tools      []mcp.DiscoveredTool `json:"tools"`
}

// toolCachePath 返回缓存文件路径（放在应用数据目录下，与会话/记忆同级）。
func toolCachePath() string {
	return filepath.Join(config.AppHome(), toolCacheFile)
}

// LoadToolCache 读取缓存；文件缺失或损坏时返回空缓存，不阻塞启动。
func LoadToolCache() *MCPToolCache {
	cache := &MCPToolCache{Version: 1, Entries: map[string]cachedToolEntry{}}
	data, err := os.ReadFile(toolCachePath())
	if err != nil {
		return cache
	}
	if err := json.Unmarshal(data, cache); err != nil {
		return &MCPToolCache{Version: 1, Entries: map[string]cachedToolEntry{}}
	}
	if cache.Entries == nil {
		cache.Entries = map[string]cachedToolEntry{}
	}
	return cache
}

// Save 原子写入缓存；失败只影响下次启动是否能省一次 tools/list，不影响功能。
func (c *MCPToolCache) Save() error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	path := toolCachePath()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Get 返回与 configHash 匹配的缓存工具清单；不匹配（插件升级/配置变更）视为无缓存。
func (c *MCPToolCache) Get(key string, hash string) ([]mcp.DiscoveredTool, bool) {
	entry, ok := c.Entries[key]
	if !ok || entry.ConfigHash != hash {
		return nil, false
	}
	return entry.Tools, true
}

// Put 写入/更新一条缓存。
func (c *MCPToolCache) Put(key string, hash string, tools []mcp.DiscoveredTool) {
	if c.Entries == nil {
		c.Entries = map[string]cachedToolEntry{}
	}
	c.Entries[key] = cachedToolEntry{ConfigHash: hash, Tools: tools}
}

// registerLazyMCP 在懒启动模式下登记所有 MCP server 并返回 lazy 工具适配器。
//
// 元数据优先级：缓存（同 configHash）→ 落盘的兜底描述。二者都没有时不注册工具，
// 因为缺少 inputSchema 的工具有害无益：模型会调用一个无法校验参数的工具。
// 这种情况下诊断里会明确提示「首次使用前需要先启动一次」，用户手动打开插件详情页即可。
func (p *Projector) registerLazyMCP(ctx context.Context, candidates []projection) ([]tools.Tool, error) {
	var allTools []tools.Tool

	for _, c := range candidates {
		inst, manifest := c.inst, c.manifest
		for srvName, srvCfg := range manifest.MCPServers {
			// 懒启动只针对 stdio 子进程。HTTP/SSE 没有进程成本，直接连上并入清单，
			// 交给 projectMCPLocked 的远程分支；否则远程 MCP 工具会因为跳过而消失。
			if isRemoteMCPServer(srvCfg) || strings.TrimSpace(srvCfg.Command) == "" {
				remoteTools, err := p.projectMCPLocked(ctx, inst, &Manifest{
					Name:       manifest.Name,
					Version:    manifest.Version,
					MCPServers: map[string]MCPServerConfig{srvName: srvCfg},
				})
				if err != nil {
					p.recordDiagnostic(DiagnosticItem{
						PluginID: inst.ID,
						Severity: "warning",
						Message:  fmt.Sprintf("Failed to connect MCP server '%s': %v", srvName, err),
					})
					continue
				}
				allTools = append(allTools, remoteTools...)
				continue
			}

			vars := p.varsFor(inst, manifest)
			env := p.envFor(srvCfg, vars, inst)
			command := expandVariables(srvCfg.Command, vars, env)
			args := make([]string, len(srvCfg.Args))
			for i, a := range srvCfg.Args {
				args[i] = expandVariables(a, vars, env)
			}
			cwd := expandVariables(srvCfg.Cwd, vars, env)

			spec := ResolveLaunchSpec(inst.ID, command, args, env, cwd, p.LaunchMode, p.env)
			key := PoolServer{PluginID: inst.ID, Server: srvName}
			serverKey := fmt.Sprintf("plugin:%s:%s", manifest.Name, srvName)
			hash := configHash(inst.InstallPath, manifest.Version, spec)

			if p.pool == nil {
				p.recordDiagnostic(DiagnosticItem{
					PluginID: inst.ID,
					Severity: "error",
					Message:  fmt.Sprintf("MCP server '%s' skipped: lazy pool is not attached", srvName),
				})
				continue
			}
			p.pool.Register(MCPEntry{Key: key, Spec: spec, ConfigHash: hash, ToolsKey: serverKey})
			cached, ok := p.pool.CachedTools(key, hash, serverKey)

			if !ok || len(cached) == 0 {
				// 没有缓存的 schema 时不注册工具：缺 inputSchema 的工具有害无益
				// （模型会调用一个无法校验参数的工具）。首次真实调用后缓存会自动回填。
				p.recordDiagnostic(DiagnosticItem{
					PluginID: inst.ID,
					Severity: "info",
					Message: fmt.Sprintf("MCP server '%s' tools are not cached yet; they appear after the first launch",
						srvName),
				})
				continue
			}

			for _, dt := range cached {
				exposed := fmt.Sprintf("%s__%s", manifest.Name, dt.Name)
				allTools = append(allTools, NewLazyToolAdapter(p.pool, key, dt, exposed))
			}
		}
	}
	return allTools, nil
}

// varsFor 组装 `${...}` 展开用的内置变量表。
func (p *Projector) varsFor(inst InstalledPluginRecord, manifest *Manifest) map[string]string {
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
		vars["PLUGIN_USER_CONFIG_"+strings.ToUpper(k)] = v
	}
	_ = manifest
	return vars
}

// envFor 组装子进程环境：插件声明 env + 内置变量 + UserConfig。
func (p *Projector) envFor(srvCfg MCPServerConfig, vars map[string]string, inst InstalledPluginRecord) map[string]string {
	env := make(map[string]string, len(srvCfg.Env)+len(vars))
	for k, v := range srvCfg.Env {
		env[k] = expandVariables(v, vars, env)
	}
	for k, v := range vars {
		if v != "" {
			env[k] = v
		}
	}
	for k, v := range inst.UserConfig {
		env[fmt.Sprintf("PLUGIN_USER_CONFIG_%s", strings.ToUpper(k))] = v
	}
	return env
}
