package remote

import (
	"sync"

	"liyp.cc/cofellow/internal/config"
)

// store_path.go：remote.json 路径的唯一解析点。
//
// 拆成单独文件的原因：capability.go 里既有「生成/轮换」这类纯函数（好测），
// 也有「读写磁盘」这类副作用（需要可注入路径才好测）。把路径解析与 IO 分开，
// 让纯函数测试不必关心文件系统，IO 测试只需 SetStatePath 一个入口。

var (
	pathMu     sync.RWMutex
	overridePt string
)

// SetStatePath 覆盖 remote.json 的绝对路径，返回恢复函数。
//
// 仅用于测试：生产代码不应调用。返回恢复函数是为了配合 t.Cleanup，
// 避免测试之间通过包级变量互相污染（这是本包唯一可变全局状态）。
func SetStatePath(absPath string) (restore func()) {
	pathMu.Lock()
	prev := overridePt
	overridePt = absPath
	pathMu.Unlock()
	return func() {
		pathMu.Lock()
		overridePt = prev
		pathMu.Unlock()
	}
}

// resolveStatePath 返回实际使用的 remote.json 路径。
func resolveStatePath() string {
	pathMu.RLock()
	p := overridePt
	pathMu.RUnlock()
	if p != "" {
		return p
	}
	// 这里是本包对 internal/config 的**唯一**依赖点：只借用路径根，
	// 不读取任何配置字段，也就不会与 config 的热更新逻辑产生耦合。
	return config.AppHome() + "/" + RemoteFileName
}
