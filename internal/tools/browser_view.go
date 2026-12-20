package tools

import "context"

// BrowserViewHandle 是应用内浏览器面板的一个活页面，供 browser 工具的
// WebView 后端驱动。实现方负责把调用投递到 UI 主线程（mygo 的 Page 方法
// 本身可从任意 goroutine 调用，但创建/销毁必须由宿主在 UI 线程完成）。
type BrowserViewHandle interface {
	// LoadURL 导航到 http(s) 地址。
	LoadURL(url string) error
	// Eval 在页面里执行 JavaScript，返回可 JSON 序列化的结果。
	Eval(js string) (any, error)
	// CapturePage 截取当前视口，返回 PNG 字节。
	CapturePage() ([]byte, error)
	// GoBack 后退一页。
	GoBack()
	// Destroy 关闭页面并释放 web 进程。
	Destroy()
	// Alive 报告页面是否仍然可用（用户关闭面板/进程崩溃后为 false）。
	Alive() bool
}

// BrowserViewHost 由桌面宿主实现：打开/聚焦应用内浏览器面板并返回句柄。
// CLI/Web/远控没有这个宿主，browser 工具会回退 chromedp。
type BrowserViewHost interface {
	EnsureBrowserView(ctx context.Context) (BrowserViewHandle, error)
}
