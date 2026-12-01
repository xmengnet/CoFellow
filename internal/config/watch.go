package config

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"sync"
	"time"
)

// 本文件实现「配置文件被外部改写后自动生效」的轮询监听。
//
// 背景（2026-11-26 用户反馈）：想做一个 Magpie 风格的插件，由外部工具直接改写
// ~/.cofellow/config.json 来换模型/BaseURL/Key。但 Go 版没有任何文件监听，
// 所有热更新都必须经进程内调用（设置页保存 / Runtime.UpdateModelConfig），
// 外部写入只能重启进程才生效——而这恰好是插件最核心的使用方式。
//
// 为什么用轮询而不是 inotify/fsnotify：
//   - 项目铁律要求零 CGO、单一二进制、跨平台，引入 fsnotify 会多一个依赖，
//     且各平台 inotify/FSEvents/ReadDirectoryChangesW 语义不一致
//     （编辑器常用「写临时文件 + rename」落盘，监听目录与监听文件行为不同）；
//   - 配置文件很小（几十 KB），一次读 + SHA256 的成本可以忽略；
//   - 轮询对「原地覆盖 / rename 替换 / 编辑器原子写」三种写法天然一致。
//
// 两级判定，避免做无用功：
//  1. 原始字节哈希没变 → 连解析都跳过；
//  2. 字节能变但「运行时真正关心的字段」没变（例如只改了外观）→ 不触发回调。

// ConfigWatcher 监听配置文件变化，变化后把新配置交给回调。
type ConfigWatcher struct {
	path     string
	interval time.Duration

	mu sync.Mutex
	// lastRawHash 是上次看到的文件字节哈希，只用于跳过解析。
	lastRawHash string
	// lastIntentHash 是上次「已生效」的运行时意图哈希（见 modelFingerprintSource）。
	// 进程内热更新路径写盘后必须调用 MarkApplied，否则监听器会把
	// 自己写的变更当成外部修改，多触发一次客户端重建。
	lastIntentHash string
}

// NewConfigWatcher 创建监听器。interval <= 0 时取 800ms。
//
// 800ms 的依据：用户手改配置后的感知延迟在 1 秒内；即使多个外部工具同时写入，
// 每秒也只多几次读盘，开销可忽略。
func NewConfigWatcher(interval time.Duration) *ConfigWatcher {
	if interval <= 0 {
		interval = 800 * time.Millisecond
	}
	return &ConfigWatcher{path: ConfigFilePath(), interval: interval}
}

// Path 返回被监听的配置文件路径。
func (w *ConfigWatcher) Path() string {
	if w == nil {
		return ""
	}
	return w.path
}

// MarkApplied 记录「这份配置已经生效」，之后即便监听到同样的内容也不再回调。
//
// 所有走进程内热更新的路径（设置页保存、Runtime.UpdateModelConfig、
// SetPermissionMode 等）都应调用它。只记意图哈希不记原始字节：
// 调用方可能还没写盘，下一次轮询会解析一次、发现意图相同就跳过。
func (w *ConfigWatcher) MarkApplied(cfg *AppConfig) {
	if w == nil || cfg == nil {
		return
	}
	w.mu.Lock()
	w.lastIntentHash = intentHash(cfg)
	w.mu.Unlock()
}

// Run 阻塞轮询直到 ctx 结束。检测到「运行时意图」变化时串行调用 onChange。
//
// onChange 拿到的是从磁盘重新解析（含 Normalize 与 EnsureProviders）的配置，
// 与 LoadConfig 的结果完全一致。解析失败时**不**推进状态：
// 外部工具可能正在写入（半截 JSON），下一次轮询会重试；用户不会看到
// 「改到一半的配置把运行中的会话打断」。
func (w *ConfigWatcher) Run(ctx context.Context, onChange func(*AppConfig)) {
	if w == nil || onChange == nil {
		return
	}
	// 启动时对齐基线：进程刚起来，磁盘上的内容就是已经生效的那份。
	if data, err := os.ReadFile(w.path); err == nil {
		w.mu.Lock()
		w.lastRawHash = hashBytes(data)
		w.mu.Unlock()
		if cfg, err := LoadConfig(); err == nil && cfg != nil {
			w.mu.Lock()
			w.lastIntentHash = intentHash(cfg)
			w.mu.Unlock()
		}
	}

	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		data, err := os.ReadFile(w.path)
		if err != nil {
			// 文件被删除/暂时读不到：保留状态，等它回来再按内容判断。
			continue
		}
		raw := hashBytes(data)
		w.mu.Lock()
		unchanged := raw == w.lastRawHash
		w.mu.Unlock()
		if unchanged {
			continue
		}

		cfg, loadErr := LoadConfig()
		if loadErr != nil || cfg == nil {
			// 写入进行中或语法错误：不推进 lastRawHash，下次重试。
			continue
		}
		intent := intentHash(cfg)

		w.mu.Lock()
		w.lastRawHash = raw
		sameIntent := intent == w.lastIntentHash
		w.lastIntentHash = intent
		w.mu.Unlock()
		if sameIntent {
			// 只改了与运行时无关的字段（外观、快捷键…）：不重建客户端。
			continue
		}

		onChange(cfg)
	}
}

// intentHash 取「热更新真正关心」的配置摘要哈希。
//
// 不用整份 JSON：UI 展开态、快捷键等字段与运行时无关，
// 纳入哈希会让「改了个外观值」也触发模型客户端重建。
func intentHash(cfg *AppConfig) string {
	if cfg == nil {
		return ""
	}
	return hashBytes([]byte(intentSource(cfg)))
}

// intentSource 拼出运行时意图的稳定文本表示。
//
// 只取**用户可写的源字段**（providers / selection / permission / memory /
// plugins / webSearch），刻意不包含 cfg.Model：
// 后者是 ResolveSelection 从 providers 派生出来的，同一次改写在
// 「写盘前」与「写盘后重新读盘」两轮里可能不同（EnsureProviders 会按目录
// 补 MaxOutputTokens / ReasoningLevels 等元数据）。把它算进来会让
// 每一次自写盘都被误判成「意图变了」，MarkApplied 就失效了。
func intentSource(cfg *AppConfig) string {
	var b []byte
	appendField := func(s string) {
		b = append(b, s...)
		b = append(b, 0)
	}
	appendField(cfg.Selection.ProviderID)
	appendField(cfg.Selection.ModelID)
	appendField(cfg.Selection.ReasoningLevel)
	appendField(cfg.Permission.Mode)
	// 工具加载策略决定每轮请求的工具面，设置页保存后必须即时生效。
	appendField(boolText(cfg.Behavior.ToolLoadingDeferred()))
	// 回复语言与提问自动继续也是运行时意图：外部改写 config.json 后
	// 下一轮/下一个提问就要拿到新值。
	appendField(cfg.Behavior.ReplyLanguageValue())
	appendField(boolText(cfg.Behavior.IsAskAutoContinue()))
	appendField(boolText(cfg.Behavior.IsAgentAlwaysBackground()))
	appendField(cfg.Plugins.MCPRuntime())
	appendField(boolText(cfg.MemoryEnabled()))
	appendField(boolText(cfg.WebSearch.Enabled))
	appendField(cfg.WebSearch.Source)
	appendField(itoa(cfg.Budget.MaxContextTokens))
	appendField(itoa(cfg.Budget.MaxSteps))
	appendField(itoa(cfg.Budget.KeepRecentToolTurns))
	// MCP 服务器是运行态的一部分：新增/删除/改地址必须触发 ApplyConfig，
	// 否则设置页保存或外部改写 config.json 都不会重连（只能重启）。
	//
	// 只在非空时写字段：内存里的空 map 与磁盘上省略字段读回来的 nil map
	// 都表示「没有配置」，不能因为 JSON 一个是 {} 一个是 null 就误判成变更。
	if len(cfg.MCPServers) > 0 {
		if data, err := json.Marshal(cfg.MCPServers); err == nil {
			appendField(string(data))
		}
	}
	// 技能启停覆盖：外部改写后也要触发 ApplyConfig，再重扫技能注册表。
	if len(cfg.SkillOverrides) > 0 {
		if data, err := json.Marshal(cfg.SkillOverrides); err == nil {
			appendField(string(data))
		}
	}
	for _, p := range cfg.Providers {
		appendField(p.ID)
		appendField(p.BaseURL)
		appendField(p.APIKey)
		appendField(p.Protocol)
		appendField(boolText(p.Disabled))
		for _, m := range p.Models {
			appendField(m.ID)
			appendField(boolText(m.Disabled))
		}
	}
	return string(b)
}

// itoa 是 strconv.Itoa 的极简替代，避免为一个数字引入 import。
func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func boolText(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

// hashBytes 对内容取 SHA256，返回十六进制串。
func hashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
