package ui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/plugin"
)

// 插件图标缓存：目录里给的是 CDN 的 png 地址，而 mygo 的 ui.Image 只吃本地 Bitmap/SVG，
// 不能在渲染帧里同步拉网。这里的策略是
//
//  1. 首次渲染时只查内存/磁盘缓存，命中就直接画；
//  2. 未命中则立刻放一个后台下载，下载完成后经 Dispatcher 触发重绘；
//  3. 下载失败回落到语义图标（见 pluginIcon），不重试、不阻塞。
//
// 缓存落在 <AppHome>/plugin-icons/<sha256(url)>.png，跨进程复用，
// 避免每次启动都重新拉一遍；文件名只取哈希，不含 URL（URL 里可能有签名参数）。

const (
	pluginIconFetchTimeout = 8 * time.Second
	pluginIconMaxBytes     = 1 << 20 // 1MB：图标不该更大
	// pluginIconFetchConcurrency 限制同时进行的下载数。
	// 列表首帧会一次看到几十个未缓存条目，无限制并发会把整页拖慢，
	// 也可能触发 CDN 限流；排队后按需下载即可，用户看到的只是图标稍晚出现。
	pluginIconFetchConcurrency = 4
	// pluginIconRetryAfter 是失败后的冷却时间：期间不再重试，过后允许重新下载。
	// 不做永久负数缓存，否则一次断网就会让图标在本次会话里永远缺失。
	pluginIconRetryAfter = 10 * time.Minute
	// pluginIconCacheLimit 是内存里最多保留的图标数。
	// 解码后每个 128px 位图约 64KB，上限 120 个 ≈ 8MB；超限时丢弃最早装入的，
	// 下次需要再从磁盘缓存重新解码（本地读很便宜），不会重新下载。
	pluginIconCacheLimit = 120
)

// pluginIconSem 是下载并发闸门（进程级共享）。
var pluginIconSem = make(chan struct{}, pluginIconFetchConcurrency)

var (
	pluginIconMu      sync.Mutex
	pluginIconCache   = map[string]*ui.Bitmap{}
	pluginIconOrder   []string // 插入顺序，供超限淘汰使用
	pluginIconMiss    = map[string]time.Time{}
	pluginIconPending = map[string]bool{}
)

// cachePluginIcon 写入内存缓存并按上限淘汰最早的一项。调用方必须持有 pluginIconMu。
func cachePluginIcon(key string, bmp *ui.Bitmap) {
	if _, exists := pluginIconCache[key]; !exists {
		pluginIconOrder = append(pluginIconOrder, key)
	}
	pluginIconCache[key] = bmp
	for len(pluginIconOrder) > pluginIconCacheLimit {
		evicted := pluginIconOrder[0]
		pluginIconOrder = pluginIconOrder[1:]
		delete(pluginIconCache, evicted)
	}
}

// pluginIconDir 返回图标磁盘缓存目录。
func pluginIconDir() string {
	return filepath.Join(config.AppHome(), "plugin-icons")
}

// pluginIconKey 把 URL 折算成缓存键（内存键与磁盘文件名共用）。
func pluginIconKey(url string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(url)))
	return hex.EncodeToString(sum[:])
}

// pluginIconBitmap 返回已缓存图标；没有返回 nil 并（首次时）启动后台下载。
//
// onLoaded 在下载成功后回调，调用方传入 Dispatcher 包裹的重绘触发。
func pluginIconBitmap(url string, onLoaded func()) *ui.Bitmap {
	url = strings.TrimSpace(url)
	if url == "" {
		return nil
	}
	key := pluginIconKey(url)

	pluginIconMu.Lock()
	if bmp, ok := pluginIconCache[key]; ok {
		pluginIconMu.Unlock()
		return bmp
	}

	// 内置插件的图标在二进制里：同步解码即可，不涉及网络与磁盘缓存，
	// 也不会失败重试（数据随版本固定）。
	if name := plugin.BuiltinIconName(url); name != "" {
		pluginIconMu.Unlock()
		bmp := builtinIconBitmap(name)
		if bmp != nil {
			pluginIconMu.Lock()
			cachePluginIcon(key, bmp)
			pluginIconMu.Unlock()
		}
		return bmp
	}

	// 失败的条目在重试窗口内不再尝试；窗口过后允许重试（网络恢复后能自愈）。
	if failedAt, missed := pluginIconMiss[key]; missed && time.Since(failedAt) < pluginIconRetryAfter {
		pluginIconMu.Unlock()
		return nil
	}
	if pluginIconPending[key] {
		pluginIconMu.Unlock()
		return nil
	}
	pluginIconPending[key] = true
	pluginIconMu.Unlock()

	// 先看磁盘：命中则同步解码（本地读很便宜，不需要异步）。
	if data, err := os.ReadFile(filepath.Join(pluginIconDir(), key+".png")); err == nil && len(data) > 0 {
		if bmp, decodeErr := ui.DecodeBitmapScaled(data, 128); decodeErr == nil {
			pluginIconMu.Lock()
			cachePluginIcon(key, bmp)
			delete(pluginIconPending, key)
			pluginIconMu.Unlock()
			return bmp
		}
	}

	go func() {
		// 下载与解码都在后台；失败只记 miss，不影响 UI。
		pluginIconSem <- struct{}{}
		bitmap := fetchPluginIcon(url, key)
		<-pluginIconSem

		pluginIconMu.Lock()
		if bitmap != nil {
			cachePluginIcon(key, bitmap)
			delete(pluginIconMiss, key)
		} else {
			pluginIconMiss[key] = time.Now()
		}
		delete(pluginIconPending, key)
		pluginIconMu.Unlock()

		if bitmap != nil && onLoaded != nil {
			onLoaded()
		}
	}()
	return nil
}

// fetchPluginIcon 下载并解码图标；成功后顺带写磁盘缓存。
func fetchPluginIcon(url, key string) *ui.Bitmap {
	ctx, cancel := context.WithTimeout(context.Background(), pluginIconFetchTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", config.UserAgent())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil
	}

	data := make([]byte, 0, 32<<10)
	buf := make([]byte, 32<<10)
	for {
		n, readErr := resp.Body.Read(buf)
		data = append(data, buf[:n]...)
		if len(data) > pluginIconMaxBytes {
			return nil
		}
		if readErr != nil {
			break
		}
	}
	if len(data) == 0 {
		return nil
	}

	bmp, err := ui.DecodeBitmapScaled(data, 128)
	if err != nil {
		return nil
	}

	// 落盘失败不影响本次显示。
	if dirErr := os.MkdirAll(pluginIconDir(), 0755); dirErr == nil {
		_ = os.WriteFile(filepath.Join(pluginIconDir(), key+".png"), data, 0644)
	}
	return bmp
}

// builtinIconBitmap 解码二进制内嵌的内置插件图标（128px 上限，够 56px 详情页用）。
func builtinIconBitmap(name string) *ui.Bitmap {
	data, ok := plugin.BuiltinIconBytes(name)
	if !ok {
		return nil
	}
	bmp, err := ui.DecodeBitmapScaled(data, 128)
	if err != nil {
		return nil
	}
	return bmp
}
