package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/chromedp/chromedp"
)

// Open 导航到 http(s) 地址并返回页面快照。
func (s *Session) Open(ctx context.Context, rawURL string) (string, error) {
	url := strings.TrimSpace(rawURL)
	if url == "" {
		return "", fmt.Errorf("action=open 需要 url")
	}
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return "", fmt.Errorf("只支持 http/https 地址（拒绝 %q）", url)
	}
	s.beginCall()
	defer s.endCall()
	tab, err := s.ensure()
	if err != nil {
		return "", err
	}
	actCtx, cancel := ActionContext(ctx, tab, NavigateTimeout)
	defer cancel()
	if err := chromedp.Do(actCtx, chromedp.Navigate(url), chromedp.WaitReady("body"), chromedp.Sleep(200*time.Millisecond)); err != nil {
		return "", fmt.Errorf("打开页面失败：%w", ActionErrReason(ctx, err))
	}
	s.rememberTarget(tab)
	return s.snapshotLocked(ctx, tab)
}

// rememberTarget 记录当前 tab 的 target ID，供 CLI 后续命令接回同一页面。
func (s *Session) rememberTarget(tab context.Context) {
	c := chromedp.FromContext(tab)
	if c == nil || c.Target == nil {
		return
	}
	id := string(c.Target.TargetID)
	if id == "" {
		return
	}
	s.mu.Lock()
	s.targetID = id
	s.mu.Unlock()
}

// TargetID 返回当前 tab 的 target ID（未启动/未导航时为空）。
func (s *Session) TargetID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.targetID
}

// Snapshot 返回当前页面快照。
func (s *Session) Snapshot(ctx context.Context) (string, error) {
	s.beginCall()
	defer s.endCall()
	tab, err := s.ensure()
	if err != nil {
		return "", err
	}
	return s.snapshotLocked(ctx, tab)
}

func (s *Session) snapshotLocked(ctx context.Context, tab context.Context) (string, error) {
	actCtx, cancel := ActionContext(ctx, tab, ActionTimeout)
	defer cancel()
	raw, err := chromedp.Run(actCtx, chromedp.Evaluate[string](SnapshotJS))
	if err != nil {
		return "", fmt.Errorf("读取页面失败：%w", ActionErrReason(ctx, err))
	}
	return FormatSnapshot(raw)
}

// Click 点击 snapshot 返回的 ref 并返回新快照。
func (s *Session) Click(ctx context.Context, ref int) (string, error) {
	if ref <= 0 {
		return "", fmt.Errorf("action=click 需要 snapshot 返回的 ref")
	}
	s.beginCall()
	defer s.endCall()
	tab, err := s.ensure()
	if err != nil {
		return "", err
	}
	selector := fmt.Sprintf(`[data-cofellow-ref="%d"]`, ref)
	actCtx, cancel := ActionContext(ctx, tab, ActionTimeout)
	defer cancel()
	if err := chromedp.Do(actCtx,
		chromedp.Click(chromedp.CSS(selector)),
		chromedp.Sleep(300*time.Millisecond),
	); err != nil {
		return "", fmt.Errorf("点击 ref=%d 失败（页面可能已变化，请重新 snapshot）：%w", ref, ActionErrReason(ctx, err))
	}
	return s.snapshotLocked(ctx, tab)
}

// Type 在 snapshot 返回的 ref 上输入文本，可选回车提交，并返回新快照。
func (s *Session) Type(ctx context.Context, ref int, text string, submit bool) (string, error) {
	if ref <= 0 {
		return "", fmt.Errorf("action=type 需要 snapshot 返回的 ref")
	}
	s.beginCall()
	defer s.endCall()
	tab, err := s.ensure()
	if err != nil {
		return "", err
	}
	selector := chromedp.CSS(fmt.Sprintf(`[data-cofellow-ref="%d"]`, ref))
	actCtx, cancel := ActionContext(ctx, tab, ActionTimeout)
	defer cancel()
	if err := chromedp.Do(actCtx,
		chromedp.Focus(selector),
		chromedp.Clear(selector),
		chromedp.SendKeys(selector, text),
	); err != nil {
		return "", fmt.Errorf("输入 ref=%d 失败（页面可能已变化，请重新 snapshot）：%w", ref, ActionErrReason(ctx, err))
	}
	if submit {
		if err := chromedp.Do(actCtx, chromedp.KeyEvent("\r"), chromedp.Sleep(400*time.Millisecond)); err != nil {
			return "", fmt.Errorf("提交失败：%w", ActionErrReason(ctx, err))
		}
	}
	return s.snapshotLocked(ctx, tab)
}

// Scroll 纵向滚动页面并返回新快照。
func (s *Session) Scroll(ctx context.Context, dy int) (string, error) {
	if dy == 0 {
		dy = 600
	}
	s.beginCall()
	defer s.endCall()
	tab, err := s.ensure()
	if err != nil {
		return "", err
	}
	script := fmt.Sprintf("window.scrollBy(0, %d); true", dy)
	actCtx, cancel := ActionContext(ctx, tab, ActionTimeout)
	defer cancel()
	if _, err := chromedp.Run(actCtx, chromedp.Evaluate[bool](script)); err != nil {
		return "", fmt.Errorf("滚动失败：%w", ActionErrReason(ctx, err))
	}
	return s.snapshotLocked(ctx, tab)
}

// Screenshot 截取当前视口或整页，返回图片字节与扩展名（.png / .jpg）。
func (s *Session) Screenshot(ctx context.Context, fullPage bool) ([]byte, string, error) {
	s.beginCall()
	defer s.endCall()
	tab, err := s.ensure()
	if err != nil {
		return nil, "", err
	}
	var data []byte
	ext := ".png"
	actCtx, cancel := ActionContext(ctx, tab, ActionTimeout)
	if fullPage {
		// FullScreenshot 在 quality<100 时返回 JPEG，扩展名必须跟着变，
		// 否则 MIME 探测会把它当 PNG，预览与回灌都会失败。
		data, err = chromedp.Run(actCtx, chromedp.FullScreenshot(90))
		ext = ".jpg"
	} else {
		data, err = chromedp.Run(actCtx, chromedp.CaptureScreenshot())
	}
	cancel()
	if err != nil {
		return nil, "", fmt.Errorf("截图失败：%w", ActionErrReason(ctx, err))
	}
	return data, ext, nil
}

// Back 后退一页并返回新快照。
func (s *Session) Back(ctx context.Context) (string, error) {
	s.beginCall()
	defer s.endCall()
	tab, err := s.ensure()
	if err != nil {
		return "", err
	}
	actCtx, cancel := ActionContext(ctx, tab, ActionTimeout)
	defer cancel()
	if err := chromedp.Do(actCtx, chromedp.NavigateBack(), chromedp.Sleep(300*time.Millisecond)); err != nil {
		return "", fmt.Errorf("后退失败：%w", ActionErrReason(ctx, err))
	}
	return s.snapshotLocked(ctx, tab)
}

// PageInfo 读取当前页面的短标题，用于截图产物标签；读不到返回空串。
func (s *Session) PageInfo(ctx context.Context) string {
	s.mu.Lock()
	tab := s.tabCtx
	s.mu.Unlock()
	if tab == nil {
		return ""
	}
	actCtx, cancel := ActionContext(ctx, tab, 5*time.Second)
	defer cancel()
	raw, err := chromedp.Run(actCtx, chromedp.Evaluate[string](`JSON.stringify({t:document.title,u:location.href})`))
	if err != nil {
		return ""
	}
	var info struct {
		Title string `json:"t"`
		URL   string `json:"u"`
	}
	if json.Unmarshal([]byte(raw), &info) != nil {
		return ""
	}
	title := strings.TrimSpace(info.Title)
	if title == "" {
		title = info.URL
	}
	return ClampOneLine(title, 80)
}

func ClampOneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len([]rune(s)) <= max {
		return s
	}
	return string([]rune(s)[:max]) + "…"
}
