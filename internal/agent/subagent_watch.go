package agent

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// 子智能体定义目录热监听：外部编辑 agents/*.md 后自动重载规格。
//
// 为什么用轮询而不是 inotify/fsnotify：与技能/配置监听一致——项目铁律要求
// 零 CGO、单二进制、跨平台；子代理目录通常只有几十个 Markdown 文件，
// 2 秒扫一遍的代价可以忽略。
//
// 覆盖范围：用户级 AppHome/agents、工作区 .zcode/agents、插件投影目录，
// 以及 agents-state.json（启用态/模型覆盖）。设置页自己的写盘后会显式
// Reload，这里重复触发是幂等的，不会造成抖动。

// DefaultSubagentWatchInterval 是子代理定义目录的轮询间隔。
const DefaultSubagentWatchInterval = 2 * time.Second

// WatchSubagents 轮询子代理定义目录，发现变化后重载 Manager 的规格表。
//
// interval <= 0 时使用 DefaultSubagentWatchInterval。ctx 取消即停止；
// ctx 没有 Done（测试里的 Background）时不启动，避免测试进程留下永久 ticker。
func (r *Runtime) WatchSubagents(ctx context.Context, interval time.Duration) {
	if r == nil || r.SubagentMgr == nil || ctx == nil || ctx.Done() == nil {
		return
	}
	if interval <= 0 {
		interval = DefaultSubagentWatchInterval
	}

	// 基线在启动前同步计算：否则「启动后立刻写文件」可能被算进基线，
	// 这次变更永远不会触发重载。
	last := r.subagentDirsFingerprint()
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				current := r.subagentDirsFingerprint()
				if current == last {
					continue
				}
				last = current
				// 只重载规格表：正在运行的实例保留各自的 spec 快照，
				// 下一次 Spawn/SendMessage 才看到新定义（与原版「下一轮生效」一致）。
				r.SubagentMgr.Reload()
			}
		}
	}()
}

// subagentDirsFingerprint 计算子代理定义目录的轻量指纹。
//
// 只覆盖真正参与规格加载的内容：各目录下 *.md 文件的大小与修改时间，
// 以及 state 文件本身（启用态变化不改变 Markdown 内容）。
func (r *Runtime) subagentDirsFingerprint() string {
	store := r.SubagentMgr.Store()
	if store == nil {
		return ""
	}
	var sb strings.Builder
	sb.WriteString(store.StatePath())
	if stat, err := os.Stat(store.StatePath()); err == nil {
		sb.WriteByte(':')
		sb.WriteString(strconv.FormatInt(stat.Size(), 10))
		sb.WriteByte(':')
		sb.WriteString(strconv.FormatInt(stat.ModTime().UnixNano(), 10))
	}
	sb.WriteByte('\n')

	for _, dir := range store.WatchDirs() {
		sb.WriteString(dir)
		sb.WriteByte('|')
		entries, err := os.ReadDir(dir)
		if err != nil {
			sb.WriteString("missing\n")
			continue
		}
		sb.WriteByte('\n')
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".md") {
				continue
			}
			stat, err := os.Stat(filepath.Join(dir, entry.Name()))
			if err != nil {
				continue
			}
			sb.WriteString(entry.Name())
			sb.WriteByte(':')
			sb.WriteString(strconv.FormatInt(stat.Size(), 10))
			sb.WriteByte(':')
			sb.WriteString(strconv.FormatInt(stat.ModTime().UnixNano(), 10))
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}
