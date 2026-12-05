package plugin

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"liyp.cc/cofellow/internal/core/hooks"
)

// 插件 hooks 的只读投影。
//
// 契约（刻意保守，不做过度设计）：
//   - 只读：插件的 hooks 定义不会被写回、不会合并进 ~/.cofellow/hooks.json；
//   - 用户优先：同一事件下用户自己的 hook 排在前，插件 hook 追加在后；
//   - 路径展开：command 里的 ${COFELLOW_PLUGIN_ROOT} / ${CLAUDE_PLUGIN_ROOT} /
//     ${ZCODE_PLUGIN_ROOT} / ${PLUGIN_ROOT} 在加载时就替换成插件安装目录，
//     避免执行时把字面量交给 shell；
//   - 失败静默：单个插件 hooks 文件损坏只跳过该插件，不影响用户自己的 hook。

// PluginHook 是一条从插件里读出的 hook，附带来源插件 ID（诊断与去重需要）。
type PluginHook struct {
	PluginID string
	Def      hooks.HookDefinition
	// Root 是插件安装目录（command 已展开过占位符，这里保留供诊断）。
	Root string
}

// LoadPluginHooks 读取所有已启用插件声明的 hooks。
//
// 支持两种声明位置：
//   - <install>/hooks/hooks.json（Claude 生态主流写法）；
//   - 清单内联的 "hooks" 字段（部分官方插件把 hooks 写进 plugin.json）。
//
// hooks.json 事件条目兼容两种写法：
//
//	{"matcher": "bash", "hooks": [{"type":"command","command":"…","timeout":30}]}
//	{"command": "…", "timeoutMs": 5000}
func LoadPluginHooks(store *Store) []PluginHook {
	return LoadPluginHooksForWorkspace(store, "")
}

// LoadPluginHooksForWorkspace 按项目级启停覆盖过滤插件 hooks。
// workspaceKey 为空时等价于用户视图。
func LoadPluginHooksForWorkspace(store *Store, workspaceKey string) []PluginHook {
	if store == nil {
		return nil
	}
	var out []PluginHook
	for _, item := range store.EffectivePluginsForWorkspace(workspaceKey) {
		if !item.Enabled {
			continue
		}
		if _, coupled := IsZCodeCoupledPlugin(item.Name); coupled {
			continue
		}
		out = append(out, loadPluginHooksFrom(item.ID, item.InstallPath)...)
	}
	return out
}

// loadPluginHooksFrom 读取单个插件的 hooks：清单内联 + hooks/hooks.json。
func loadPluginHooksFrom(pluginID, installPath string) []PluginHook {
	var entries []PluginHook

	if manifest, err := LoadManifestFromDir(installPath); err == nil && len(manifest.Hooks) > 0 {
		entries = append(entries, convertPluginHookMap(pluginID, installPath, manifest.Hooks)...)
	}

	hookFile := filepath.Join(installPath, "hooks", "hooks.json")
	if data, err := os.ReadFile(hookFile); err == nil {
		if parsed, err := parseHooksJSON(data); err == nil && len(parsed) > 0 {
			entries = append(entries, convertPluginHookMap(pluginID, installPath, parsed)...)
		}
	}
	return entries
}

// PluginHookEntry 是 hooks.json 里单条事件条目的原始形态。
// 两种写法都要能吃：嵌套的 {"matcher":…,"hooks":[…]} 与扁平的 {"command":…}。
type PluginHookEntry struct {
	Matcher   string              `json:"matcher"`
	Hooks     []PluginHookCommand `json:"hooks"`
	Command   json.RawMessage     `json:"command"`
	Timeout   float64             `json:"timeout"`
	TimeoutMs float64             `json:"timeoutMs"`
}

// PluginHookCommand 是嵌套形态里的单个命令。
type PluginHookCommand struct {
	Type      string  `json:"type"`
	Command   string  `json:"command"`
	Timeout   float64 `json:"timeout"`
	TimeoutMs float64 `json:"timeoutMs"`
}

// parseHooksJSON 把 hooks.json 归一化成 event → 条目列表。
// 顶层既可能是 {"hooks": {...}}，也可能直接是 {"PreToolUse": [...]}。
func parseHooksJSON(data []byte) (map[string][]PluginHookEntry, error) {
	var wrapper struct {
		Hooks map[string][]PluginHookEntry `json:"hooks"`
	}
	if err := json.Unmarshal(data, &wrapper); err == nil && len(wrapper.Hooks) > 0 {
		return wrapper.Hooks, nil
	}

	var direct map[string][]PluginHookEntry
	if err := json.Unmarshal(data, &direct); err != nil {
		return nil, err
	}
	// 直接形态要丢掉非事件键（如 "description"），它们会解析成 nil 条目。
	events := make(map[string][]PluginHookEntry, len(direct))
	for event, list := range direct {
		if len(list) == 0 {
			continue
		}
		events[event] = list
	}
	if len(events) == 0 {
		return nil, fmt.Errorf("hooks json has no hook events")
	}
	return events, nil
}

// convertPluginHookMap 把原始事件表转换成统一的 HookDefinition。
// 只保留 CoFellow 支持的 6 个事件；未知事件（如 UserPromptExpansion）忽略，
// 避免把不可能触发的事件装进 Runner 让用户以为配好了。
func convertPluginHookMap(pluginID, root string, events map[string][]PluginHookEntry) []PluginHook {
	supported := make(map[string]bool, len(hooks.AllEvents))
	for _, e := range hooks.AllEvents {
		supported[e] = true
	}

	var out []PluginHook
	for event, entries := range events {
		if !supported[event] {
			continue
		}
		for _, entry := range entries {
			// 嵌套形态：每个内层 command 各成一条 hook，共享外层 matcher。
			if len(entry.Hooks) > 0 {
				for _, cmd := range entry.Hooks {
					if def, ok := buildHookDefinition(event, entry.Matcher, cmd.Command, cmd.Timeout, cmd.TimeoutMs, root, pluginID); ok {
						out = append(out, PluginHook{PluginID: pluginID, Def: def, Root: root})
					}
				}
				continue
			}
			// 扁平形态：command 直接写在条目上。
			if def, ok := buildHookDefinition(event, entry.Matcher, decodeRawString(entry.Command), entry.Timeout, entry.TimeoutMs, root, pluginID); ok {
				out = append(out, PluginHook{PluginID: pluginID, Def: def, Root: root})
			}
		}
	}
	return out
}

// decodeRawString 兼容 command 写成字符串或 {"command": "…"} 对象。
func decodeRawString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var literal string
	if err := json.Unmarshal(raw, &literal); err == nil {
		return literal
	}
	var obj struct {
		Command string `json:"command"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		return obj.Command
	}
	return ""
}

// buildHookDefinition 展开占位符并换算超时（秒/毫秒两种声明都支持）。
func buildHookDefinition(event, matcher, command string, timeoutSec, timeoutMs float64, root, pluginID string) (hooks.HookDefinition, bool) {
	command = strings.TrimSpace(command)
	if command == "" {
		return hooks.HookDefinition{}, false
	}
	for _, placeholder := range []string{"${COFELLOW_PLUGIN_ROOT}", "${CLAUDE_PLUGIN_ROOT}", "${ZCODE_PLUGIN_ROOT}", "${PLUGIN_ROOT}"} {
		command = strings.ReplaceAll(command, placeholder, root)
	}

	seconds := int(timeoutSec)
	if seconds <= 0 && timeoutMs > 0 {
		// 毫秒不足 1 秒时向上取整，避免配置成 500ms 后变成「不超时」。
		seconds = int(timeoutMs/1000 + 0.999)
	}
	if seconds <= 0 {
		seconds = 10
	}

	return hooks.HookDefinition{
		// ID 带上插件前缀：用户配置与插件 hook 同时存在时便于定位来源。
		ID:         pluginID + ":" + event,
		Event:      event,
		Matcher:    strings.TrimSpace(matcher),
		Command:    command,
		TimeoutSec: seconds,
	}, true
}

// MergeInto 把插件 hooks 追加到用户配置之后（用户优先，同事件按顺序执行）。
//
// 同 ID 且同 command 的条目跳过：插件可能同时在清单内联与 hooks.json 声明同一事件，
// 反复重投影也不应该让 hook 越堆越多。
func MergeInto(base *hooks.HooksConfig, pluginHooks []PluginHook) {
	if base == nil {
		return
	}
	if base.Hooks == nil {
		base.Hooks = make(map[string][]hooks.HookDefinition)
	}
	for _, ph := range pluginHooks {
		if ph.Def.Event == "" || ph.Def.Command == "" {
			continue
		}
		existing := base.Hooks[ph.Def.Event]
		duplicate := false
		for _, h := range existing {
			if h.ID == ph.Def.ID && h.Command == ph.Def.Command {
				duplicate = true
				break
			}
		}
		if duplicate {
			continue
		}
		base.Hooks[ph.Def.Event] = append(existing, ph.Def)
	}
}

// HooksConfigWithPlugins 组合「用户 hooks」与「插件 hooks」成一份只读配置。
// 用户配置为 nil 时返回一份只含插件 hooks 的新对象，不修改入参。
func HooksConfigWithPlugins(user *hooks.HooksConfig, store *Store) *hooks.HooksConfig {
	return HooksConfigWithPluginsForWorkspace(user, store, "")
}

// HooksConfigWithPluginsForWorkspace 在用户 hooks 上合并指定项目的插件 hooks。
func HooksConfigWithPluginsForWorkspace(user *hooks.HooksConfig, store *Store, workspaceKey string) *hooks.HooksConfig {
	merged := &hooks.HooksConfig{Hooks: make(map[string][]hooks.HookDefinition)}
	if user != nil {
		for event, defs := range user.Hooks {
			merged.Hooks[event] = append([]hooks.HookDefinition(nil), defs...)
		}
	}
	MergeInto(merged, LoadPluginHooksForWorkspace(store, workspaceKey))
	return merged
}
