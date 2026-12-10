package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/types"
)

// 本文件锁定「分享为图片」的界面契约：
//   - 助手操作栏出现分享入口；
//   - 点击后弹窗打开，映射出 PNG，复制/保存各自调用宿主钩子；
//   - 关闭后状态清空。
//
// 出图本身（版式/尺寸/配色）由 internal/share 的测试覆盖，这里只测接线。

// setupShareSession 建一个带一问一答的会话并选中它。
func setupShareSession(t *testing.T) *ChatApp {
	t.Helper()
	app, store, _ := newIsolatedChatApp(t)
	sess, err := store.CreateSession(".", "分享测试")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "帮我看看这段代码？"}},
		{Role: types.RoleAssistant, Content: types.ModelMessageContent{IsText: true, Text: "## 结论\n\n代码没有问题，**可以合入**。"}},
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	app.SelectSession(sess.ID)
	return app
}

// 助手操作栏必须出现分享入口。
func TestShareImage_ActionButtonPresent(t *testing.T) {
	app := setupShareSession(t)
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	if _, ok := tt.Find("Share as image"); !ok {
		t.Fatalf("助手操作栏缺少分享入口；当前文本: %v", tt.Texts())
	}
}

// 点击入口后弹窗打开，并最终产出一张图。
func TestShareImage_OpensAndRenders(t *testing.T) {
	app := setupShareSession(t)
	// 无异步派发器时渲染走同步路径，测试里一步到位。
	tt := ui.NewTesterWith(app.View, 1280, 860, ui.TesterOptions{Dark: true})
	tt.Frame()

	if err := tt.Click("Share as image"); err != nil {
		t.Fatalf("点击分享入口失败: %v", err)
	}
	tt.Frame()

	app.mu.Lock()
	open := app.shareImage.Open
	png := len(app.shareImage.PNG)
	width := app.shareImage.Width
	question := app.shareImage.Question
	app.mu.Unlock()

	if !open {
		t.Fatal("弹窗未打开")
	}
	if png == 0 || width == 0 {
		t.Fatalf("没有产出图片：png=%d width=%d err=%q", png, width, app.shareImage.Err)
	}
	// 提问应当被识别到（同一条 user 消息）。
	if question != "帮我看看这段代码？" {
		t.Errorf("提问抽取错误: %q", question)
	}
}

// 复制与保存分别调用宿主钩子，且拿到的是同一张 PNG。
func TestShareImage_CopyAndSaveCallHost(t *testing.T) {
	app := setupShareSession(t)

	var copied, saved []byte
	app.OnCopyImage = func(data []byte) error {
		copied = append([]byte(nil), data...)
		return nil
	}
	app.OnSaveImage = func(name string, data []byte) (string, error) {
		saved = append([]byte(nil), data...)
		return name, nil
	}

	tt := ui.NewTesterWith(app.View, 1280, 860, ui.TesterOptions{Dark: true})
	tt.Frame()
	if err := tt.Click("Share as image"); err != nil {
		t.Fatalf("点击分享入口失败: %v", err)
	}
	tt.Frame()

	app.mu.Lock()
	rendered := append([]byte(nil), app.shareImage.PNG...)
	app.mu.Unlock()

	if err := tt.Click("Copy image"); err != nil {
		t.Fatalf("点击复制失败: %v", err)
	}
	if len(copied) == 0 {
		t.Fatal("复制没有调用 OnCopyImage")
	}
	if len(rendered) > 0 && len(copied) != len(rendered) {
		t.Errorf("复制内容与渲染结果长度不符: %d vs %d", len(copied), len(rendered))
	}

	if err := tt.Click("Save image"); err != nil {
		t.Fatalf("点击保存失败: %v", err)
	}
	// 保存走后台协程，等待钩子被调用。
	deadline := 100
	for i := 0; i < deadline && len(saved) == 0; i++ {
		tt.Frame()
	}
	if len(saved) == 0 {
		t.Fatal("保存没有调用 OnSaveImage")
	}
}

// 关闭弹窗必须清空状态（含位图），避免切会话后残留。
func TestShareImage_CloseClearsState(t *testing.T) {
	app := setupShareSession(t)
	tt := ui.NewTesterWith(app.View, 1280, 860, ui.TesterOptions{Dark: true})
	tt.Frame()
	if err := tt.Click("Share as image"); err != nil {
		t.Fatalf("点击分享入口失败: %v", err)
	}
	tt.Frame()

	app.mu.Lock()
	opened := app.shareImage.Open
	app.mu.Unlock()
	if !opened {
		t.Fatal("弹窗未打开")
	}

	if err := tt.Click("Close share"); err != nil {
		t.Fatalf("点击关闭失败: %v", err)
	}
	tt.Frame()

	app.mu.Lock()
	defer app.mu.Unlock()
	if app.shareImage.Open || app.shareImage.PNG != nil || app.shareImage.Bitmap != nil {
		t.Error("关闭后状态未清空")
	}
}

// 长回复的预览必须被限制在弹窗内，而不是撑开弹窗溢出到操作栏下面。
//
// 回归场景（用户实拍）：预览列写 Height(ui.Auto)，高度按内容长，
// 覆盖了外层 Row 的 Stretch 拉伸，ui.Scroll 也就没有高度可滚，
// 图片直接溢出弹窗、盖住页脚按钮，并且滚不动。
func TestShareImage_PreviewStaysWithinModal(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	sess, err := store.CreateSession(".", "长回复分享")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	long := "## 很长的回复\n\n"
	for i := 0; i < 120; i++ {
		long += "这是用来把分享图撑得很高的正文段落，需要足够多行才能验证预览区不会溢出。\n\n"
	}
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "看这段"}},
		{Role: types.RoleAssistant, Content: types.ModelMessageContent{IsText: true, Text: long}},
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	app.SelectSession(sess.ID)

	const winW, winH = 1280, 860
	tt := ui.NewTesterWith(app.View, winW, winH, ui.TesterOptions{Dark: true})
	tt.Frame()
	if err := tt.Click("Share as image"); err != nil {
		t.Fatalf("点击分享入口失败: %v", err)
	}
	tt.Frame()

	app.mu.Lock()
	imgH := app.shareImage.Height
	app.mu.Unlock()
	if imgH == 0 {
		t.Fatal("没有产出图片")
	}

	// 弹窗几何与渲染时一致：高度取 min(max(0.82×winH,480),900)，垂直居中。
	panelH := min(max(float32(winH)*0.82, 480), 900)
	panelTop := (float32(winH) - panelH) / 2
	footerTop := panelTop + panelH - shareFooterHeight

	// 关键断言：预览滚动区必须完全落在页脚之上，不能被长图撑出弹窗。
	r, ok := tt.Find("Share image preview")
	if !ok {
		t.Fatalf("找不到预览区；文本: %v", tt.Texts())
	}
	if r.Y+r.H > footerTop+1 {
		t.Fatalf("预览区溢出到页脚里: 底边=%.1f 页脚上沿=%.1f", r.Y+r.H, footerTop)
	}
	if b, ok := tt.Find("Copy image"); ok && b.Y+b.H > float32(winH)+1 {
		t.Fatalf("页脚按钮超出窗口底部: y=%.1f h=%.1f", b.Y, b.H)
	}
}

// 长图必须真的能滚：预览区可滚动量 > 0，滚轮后位置前移。
//
// 和上面「不溢出」是一体两面：只裁住但滚不动，用户看不到后半段内容。
func TestShareImage_PreviewScrolls(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	sess, err := store.CreateSession(".", "滚动验证")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	long := ""
	for i := 0; i < 60; i++ {
		long += "很长的正文内容用来把分享图撑高，验证预览区可以滚动。\n\n"
	}
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "看"}},
		{Role: types.RoleAssistant, Content: types.ModelMessageContent{IsText: true, Text: long}},
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	app.SelectSession(sess.ID)

	tt := ui.NewTesterWith(app.View, 1280, 860, ui.TesterOptions{Dark: true})
	tt.Frame()
	if err := tt.Click("Share as image"); err != nil {
		t.Fatalf("点击分享入口失败: %v", err)
	}
	tt.Frame()

	r, ok := tt.Find("Share image preview")
	if !ok {
		t.Fatalf("找不到预览区；文本: %v", tt.Texts())
	}
	app.mu.Lock()
	maxY, y0 := app.shareImage.Scroll.MaxY, app.shareImage.Scroll.Y
	app.mu.Unlock()
	if maxY <= 0 {
		t.Fatalf("预览区没有可滚内容（MaxY=%v），长图后半段看不到", maxY)
	}

	tt.Scroll(r.X+r.W/2, r.Y+r.H/2, 0, 300)
	tt.Frame()
	app.mu.Lock()
	y1 := app.shareImage.Scroll.Y
	app.mu.Unlock()
	if y1 <= y0 {
		t.Fatalf("滚轮无效: Y %v -> %v", y0, y1)
	}
}
