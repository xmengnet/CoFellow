package agent

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/skills"
)

// 技能目录监听：把「新建/修改 SKILL.md」从手动刷新变成自动生效。
//
// 为什么用轮询而不是 inotify/fsnotify：与配置监听一致——项目铁律要求零 CGO、
// 单二进制、跨平台；技能目录通常只有几十个文件，2 秒扫一遍的代价可以忽略。
//
// 监听只覆盖磁盘来源（用户级/工作区/项目级）。插件技能随插件安装、启停走
// 完整重投影，不在这里重复处理。

// DefaultSkillWatchInterval 是技能目录轮询间隔。
const DefaultSkillWatchInterval = 2 * time.Second

// SkillRegistry 返回当前技能注册表的只读快照。
//
// 注册表本身是不可变的（每次重扫新建一份），但指针会被技能监听协程替换，
// 因此读写都必须经过这里，避免 UI 线程读到半个指针。
func (r *Runtime) SkillRegistry() *skills.Registry {
	if r == nil {
		return nil
	}
	r.skillRegMu.RLock()
	defer r.skillRegMu.RUnlock()
	return r.SkillReg
}

// setSkillRegistry 在锁内替换注册表指针。
func (r *Runtime) setSkillRegistry(reg *skills.Registry) {
	if r == nil {
		return
	}
	r.skillRegMu.Lock()
	r.SkillReg = reg
	r.skillRegMu.Unlock()
}

// SetOnSkillsChanged 注册技能目录变更后的宿主通知（用于清空 UI 的技能缓存）。
//
// 回调在监听协程上串行调用；实现方必须自行切回 UI 线程（win.Update / Dispatcher）。
func (r *Runtime) SetOnSkillsChanged(fn func()) {
	if r == nil {
		return
	}
	r.skillWatchMu.Lock()
	r.onSkillsChanged = fn
	r.skillWatchMu.Unlock()
}

func (r *Runtime) notifySkillsChanged() {
	r.skillWatchMu.RLock()
	fn := r.onSkillsChanged
	r.skillWatchMu.RUnlock()
	if fn != nil {
		fn()
	}
}

// skillSourcesSnapshot 返回当前扫描来源的副本（切工作区会整体替换这个切片）。
func (r *Runtime) skillSourcesSnapshot() []skills.SourceDir {
	r.skillSourcesMu.RLock()
	defer r.skillSourcesMu.RUnlock()
	return append([]skills.SourceDir(nil), r.skillSources...)
}

func (r *Runtime) setSkillSources(sources []skills.SourceDir) {
	r.skillSourcesMu.Lock()
	r.skillSources = sources
	r.skillSourcesMu.Unlock()
}

// WatchSkills 轮询技能目录，发现变化后重建注册表并通知宿主。
//
// interval <= 0 时使用 DefaultSkillWatchInterval。ctx 取消即停止。
func (r *Runtime) WatchSkills(ctx context.Context, interval time.Duration) {
	if r == nil || ctx == nil {
		return
	}
	if interval <= 0 {
		interval = DefaultSkillWatchInterval
	}

	go func() {
		last := skillSourcesFingerprint(r.skillSourcesSnapshot())
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				// 指纹里带来源路径：切工作区换了来源也按变更处理，
				// 与 SetWorkspace 自己的重扫幂等，不会重复加载插件技能。
				current := skillSourcesFingerprint(r.skillSourcesSnapshot())
				if current == last {
					continue
				}
				last = current
				r.ReloadSkills()
				r.notifySkillsChanged()
			}
		}
	}()
}

// skillSourcesFingerprint 计算技能目录的轻量指纹。
//
// 只覆盖注册表真正读取的内容：每个来源根下 `<name>/SKILL.md` 的大小与修改时间。
// 技能目录里只有 SKILL.md 参与注册；references/ 等文件由 Skill 工具在触发后
// 按需读取，不影响清单与触发判断。
func skillSourcesFingerprint(sources []skills.SourceDir) string {
	var sb strings.Builder
	for _, src := range sources {
		sb.WriteString(src.Path)
		sb.WriteByte('|')
		sb.WriteString(string(src.Source))
		sb.WriteByte('\n')

		entries, err := os.ReadDir(src.Path)
		if err != nil {
			sb.WriteString("missing\n")
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			stat, err := os.Stat(filepath.Join(src.Path, entry.Name(), "SKILL.md"))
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
