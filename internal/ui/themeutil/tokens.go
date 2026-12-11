// Package themeutil 提供按主题缓存的设计令牌（Lobe Tokens）访问。
//
// 为什么需要这一层：lobe-mygo 的 theme.TokensOf 每次都把整个 Tokens 结构体
// 复制一份再返回（`pkg/theme/apply.go` 里 `t := *tk.(*Tokens); return &t`），
// 而 CoFellow 的界面是每帧每组件都取一次令牌——实测一个两分钟的 profile 里
// 它单独产生约 1.5GB 垃圾（占全部分配的 31%），把 GC 与堆高水位一起顶起来。
//
// Tokens 是只读的设计令牌（全仓库没有任何地方对字段赋值），主题对象由
// 应用在每帧顶部一次性设定，因此「同一主题共享同一份 Tokens」是安全的：
// 条目数与主题数同阶，换肤只是换主题，命中新条目。
package themeutil

import (
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// maxEntries 是缓存条目上限。
//
// 正常只有 light/dark 两条；这里留出余量给「Themed 子树 / 预览用的临时主题」。
// 超过上限说明主题对象在被逐帧重建，此时整体丢弃，宁可多复制几次也不让
// 缓存本身无界增长。
const maxEntries = 32

// key 把「主题对象 + 明暗」作为缓存键。
//
// 明暗单独进 key 是为了不依赖 mygo 的明暗切换一定换指针：即使某个
// 主题对象被原地改 Dark，两条令牌也不会互相串。
type key struct {
	theme *ui.Theme
	dark  bool
}

var (
	mu    sync.RWMutex
	cache = make(map[key]*theme.Tokens, 4)
)

// Of 返回 c 当前主题的 Tokens。
//
// 同一个主题只复制一次，之后所有调用共享同一个指针；调用方只读使用，
// 不要修改返回值。c 为 nil 时退回默认亮色令牌（仅离屏/兜底路径）。
func Of(c *ui.Context) *theme.Tokens {
	if c == nil {
		return theme.Default().Tokens(false)
	}
	th := c.Theme()
	if th == nil {
		return theme.Default().Tokens(false)
	}
	k := key{theme: th, dark: th.Dark}

	mu.RLock()
	if v, ok := cache[k]; ok {
		mu.RUnlock()
		return v
	}
	mu.RUnlock()

	mu.Lock()
	defer mu.Unlock()
	if v, ok := cache[k]; ok {
		return v
	}
	if len(cache) >= maxEntries {
		cache = make(map[key]*theme.Tokens, 4)
	}
	v := theme.TokensOf(c)
	cache[k] = v
	return v
}

// Invalidate 清空缓存，供主题定义本身发生变化（热改令牌）时手动刷新。
//
// 常态不需要调用：换肤换的是主题对象，会自然落到新条目。
func Invalidate() {
	mu.Lock()
	cache = make(map[key]*theme.Tokens, 4)
	mu.Unlock()
}
