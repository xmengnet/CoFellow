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
	// lastInfo 是上次成功读取时的文件状态。轮询先比 mtime+size+inode，
	// 没变就不读文件：config.json 有几十 KB，按 800ms 全量读一年会白白
	// 产生几百 MB 垃圾（pprof 实测 120s 约 15MB），而外部改写几乎不可能
	// 同时保持这三者不变。
	lastInfo os.FileInfo
	// polls 是自上次读取以来的轮询次数。极端情况下外部工具原地覆盖且
	// 长度、mtime、inode 都没变，靠每 fullCheckEvery 次强制读一次兜底。
	polls int
	// readFile 可替换，测试用来统计实际读盘次数。
	readFile func(string) ([]byte, error)
}

// fullCheckEvery 是「即使 stat 没变也强制读一次」的轮询间隔。
//
// 800ms × 10 ≈ 8 秒：比原来每次都读省掉 99% 的读盘，又能兜住
// 「内容变了但 mtime/size/inode 都没变」的病态写入。
const fullCheckEvery = 10

// read 读配置文件，测试可替换 readFile。
func (w *ConfigWatcher) read() ([]byte, error) {
	if w.readFile != nil {
		return w.readFile(w.path)
	}
	return os.ReadFile(w.path)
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

// statUnchanged 报告文件状态是否与上次读取一致。
//
// 每 fullCheckEvery 次轮询强制返回 false，兜住 mtime/size/inode 都不变的
// 病态原地覆盖；否则外部改写一定会改变其中至少一项。
func (w *ConfigWatcher) statUnchanged(info os.FileInfo) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.polls++
	if w.polls >= fullCheckEvery {
		return false
	}
	if info == nil || w.lastInfo == nil {
		return false
	}
	return info.Size() == w.lastInfo.Size() &&
		info.ModTime().Equal(w.lastInfo.ModTime()) &&
		os.SameFile(info, w.lastInfo)
}

// rememberInfo 记录一次成功读取对应的文件状态，并复位强制读计数。
func (w *ConfigWatcher) rememberInfo(info os.FileInfo) {
	w.mu.Lock()
	w.lastInfo = info
	w.polls = 0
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
	// 先 stat 再 read：如果两者之间文件又变了，下一次 stat 会不同，还能补读。
	info, statErr := os.Stat(w.path)
	if statErr == nil {
		w.rememberInfo(info)
	}
	if data, err := w.read(); err == nil {
		w.mu.Lock()
		w.lastRawHash = hashBytes(data)
		w.mu.Unlock()
		if cfg, err := LoadConfig(); err == nil && cfg != nil {
			w.mu.Lock()
			w.lastIntentHash = intentHash(cfg)
			w.mu.Unlock()
		}
	} else {
		w.rememberInfo(nil)
	}

	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		info, statErr := os.Stat(w.path)
		if statErr == nil && w.statUnchanged(info) {
			// 文件没动：跳过整份读取。配置有几十 KB，这是常态路径。
			continue
		}

		data, err := w.read()
		if err != nil {
			// 文件被删除/暂时读不到：保留状态，等它回来再按内容判断。
			continue
		}
		raw := hashBytes(data)
		w.mu.Lock()
		unchanged := raw == w.lastRawHash
		w.mu.Unlock()
		if unchanged {
			// 内容没变（touch 或强制读兜底）：只推进 stat 基线。
			if statErr == nil {
				w.rememberInfo(info)
			}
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
		w.lastInfo = info
		w.polls = 0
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
	// 界面语言是 UI 意图：外部改写 config.json 后要立刻切换界面语言，
	// 不能等下一次重启。
	appendField(cfg.UILanguageValue())
	appendField(cfg.Permission.Mode)
	// 工具加载策略决定每轮请求的工具面，设置页保存后必须即时生效。
	appendField(boolText(cfg.Behavior.ToolLoadingDeferred()))
	// 回复语言与提问自动继续也是运行时意图：外部改写 config.json 后
	// 下一轮/下一个提问就要拿到新值。
	appendField(cfg.Behavior.ReplyLanguageValue())
	appendField(boolText(cfg.Behavior.IsAskAutoContinue()))
	appendField(boolText(cfg.Behavior.IsAgentAlwaysBackground()))
	// 终端 shell 偏好：外部改写 config.json 后，下一次新建终端要用新值。
	// 不放进指纹则界面投影收不到通知（已在跑的会话本就不该重启）。
	appendField(cfg.Terminal.ShellValue())
	appendField(cfg.Plugins.MCPRuntime())
	appendField(boolText(cfg.MemoryEnabled()))
	appendField(boolText(cfg.WebSearch.Enabled))
	appendField(cfg.WebSearch.Source)
	// 网页抓取来源链决定 web_fetch 的第三方回退行为；外部改写配置后
	// 必须触发 ApplyConfig，不能等下一次重启。
	if data, err := json.Marshal(cfg.WebFetch); err == nil {
		appendField(string(data))
	}
	// IM 平台接入：外部改写 config.json（改 token / 开关）后要重起 adapter，
	// 否则用户改完配置得重启整个应用才能让机器人上线。
	//
	// 整段序列化进指纹（含凭据）：token 变化必须算作变更。指纹只参与
	// 哈希比较、不落盘也不打日志，凭据不会外泄。
	if data, err := json.Marshal(cfg.Bots); err == nil {
		appendField(string(data))
	}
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
