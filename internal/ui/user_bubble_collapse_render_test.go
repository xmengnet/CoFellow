package ui

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"liyp.cc/cofellow/internal/core/types"
)

// TestUserBubbleCollapseRendersFadeAndButton 用 mygo 的离屏渲染验证折叠效果。
//
// 为什么要在测试里真的画一帧：折叠是纯视觉行为，只断言「按钮存在」无法
// 证明末行真的渐隐、按钮真的居中。这里把帧导出成 PNG，肉眼看一眼即可，
// 不必启动整个应用。
//
// 导出路径由 COFELLOW_RENDER_OUT 控制（缺省写系统临时目录），
// 避免把二进制产物提交进仓库。
func TestUserBubbleCollapseRendersFadeAndButton(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	sess, err := store.CreateSession(".", "折叠渲染")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// 造一条明显超长的用户消息：40 行，足以触发折叠（阈值 12 行）。
	var b strings.Builder
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&b, "第 %d 行：这是一段用于验证折叠效果的示例文本。\n", i)
	}
	longText := strings.TrimRight(b.String(), "\n")

	sess.Messages = append(sess.Messages, types.ModelMessage{
		Role:    types.RoleUser,
		Content: types.NewTextContent(longText),
	})
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	app.SelectSession(sess.ID)

	tt := ui.NewTesterWith(app.View, 1100, 820, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 折叠态：应能看到展开入口（按钮的 accessibility label）。
	if !tt.HasText("展开全部（共 1100 字符）") && !hasAnyCollapseLabel(tt) {
		t.Logf("当前可见文本: %v", tt.Texts())
		t.Fatalf("折叠态缺少展开入口")
	}
	// 第 9 行及以后不应出现在折叠态里：它们被截掉了。
	if tt.HasText("第 20 行：这是一段用于验证折叠效果的示例文本。") {
		t.Fatal("折叠态不应渲染第 20 行")
	}

	outPath := os.Getenv("COFELLOW_RENDER_OUT")
	if outPath == "" {
		outPath = t.TempDir() + "/user-bubble-collapsed.png"
	}
	// 先导出：断言失败时也能拿到帧人工核对。
	writePNG(t, tt, outPath)
	t.Logf("折叠态帧已导出: %s", outPath)

	// 像素级验证：正文底部真的淡出了。
	//
	// 这一条守的是「遮罩有没有生效」：手写 FillGradient 的版本曾把它画在
	// 正文下面（Draw 早于 Children），文本断言全过、视觉上却完全没有淡出。
	assertBottomFades(t, tt.Image())

	// 像素级验证：折叠态的圆形按钮真的画在气泡下方。
	//
	// 为什么必须查像素：按钮只有图标没有文字，纯文本断言只能看到
	// accessibility label，无法证明它真的被绘制、且位于正文之下。
	assertExpandButtonDrawn(t, tt)

	// 展开后再画一帧：完整正文应出现。
	app.mu.Lock()
	for _, m := range app.Messages {
		if m.Role == types.RoleUser {
			m.TextOpen = true
		}
	}
	app.mu.Unlock()
	tt.Frame()
	if !tt.HasText("第 20 行：这是一段用于验证折叠效果的示例文本。") {
		t.Logf("当前可见文本: %v", tt.Texts())
		t.Fatal("展开态应渲染第 20 行")
	}
}

// hasAnyCollapseLabel 兜底匹配「展开全部（共 …）」：字符数会随文本长度变化，
// 用精确字符串容易让测试本身变得脆弱。
func hasAnyCollapseLabel(tt *ui.Tester) bool {
	for _, s := range tt.Texts() {
		if strings.HasPrefix(s, "展开全部") {
			return true
		}
	}
	return false
}

// writePNG 把当前帧写成 PNG 供人工核对。
func writePNG(t *testing.T, tt *ui.Tester, path string) {
	t.Helper()
	img := tt.Image()
	if img == nil {
		t.Fatal("Tester 没有产出帧图像")
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("创建输出文件失败: %v", err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("编码 PNG 失败: %v", err)
	}
}

// assertExpandButtonDrawn 验证折叠态底部真的画出了圆形展开按钮。
//
// 为什么用像素扫描而不是 Tester.Find：按钮只有图标、没有文字节点，
// Find 按文本标签查不到它。这里直接找「气泡底色之上的圆形亮块」：
// 在正文底部以下的区域里，按钮直径约 32px，横向连续 20 个以上像素
// 明显亮于背景即成圆。这比断言 accessibility 属性更能证明「真的画出来了」。
func assertExpandButtonDrawn(t *testing.T, tt *ui.Tester) {
	t.Helper()
	img := tt.Image()
	if img == nil {
		t.Fatal("没有帧图像")
	}
	b := img.Bounds()

	// 气泡是右对齐块：在右侧 1/3 宽度里扫「连续亮像素带」。
	// 背景亮度约 13（页面底）/ 38（气泡底），按钮底 + 箭头明显更高。
	x0, x1 := b.Dx()*3/5, b.Dx()-10
	found := 0
	// 覆盖式布局后按钮贴在正文底边，位置随消息长度上移：
	// 从窗口 1/8 高度开始扫，覆盖「顶栏之下到中下部」的整个消息区。
	for y := b.Dy() / 8; y < b.Dy()*3/5; y++ {
		run := 0
		for x := x0; x < x1; x++ {
			if img.RGBAAt(x+b.Min.X, y+b.Min.Y).R > 45 {
				run++
			} else {
				run = 0
			}
			// 横向连续 20px 的亮带 = 圆形的水平切面（正文行已被截断，此处只可能是按钮）。
			if run >= 20 {
				found++
				break
			}
		}
	}
	// 按钮内含箭头图标，横向连续亮带不会出现在每一行（图标是不连续的），
	// 实测稳定命中 6 行。阈值取 4 留足余量，同时仍能排除「一片纯背景」。
	if found < 4 {
		t.Fatalf("折叠态底部没有找到圆形按钮（命中行数 %d）", found)
	}
}

// assertBottomFades 验证折叠态正文底部存在亮度递减的淡化带。
//
// 取气泡区域内「有文字的行」，比较前段与末段的平均亮度：
// 淡化生效时末段应明显更暗（实测 159 → 97）。不锁死具体数值——
// 主题色、字号都可能变，要守的是「底部比上方暗」这个视觉不变量。
func assertBottomFades(t *testing.T, img *image.RGBA) {
	t.Helper()
	if img == nil {
		t.Fatal("没有帧图像")
	}
	b := img.Bounds()
	// 气泡右对齐，只看右半屏，避开左侧头像与元信息。
	x0, x1 := b.Dx()/2, b.Dx()-20

	// 每行的「墨量」= 高于背景的亮度之和。文字行墨量以千计，
	// 圆形按钮的平滑切面只有几百，二者能分开。
	type rowStat struct{ y, ink int }
	const bg = 60 // 页面底约 13、气泡底约 38，取 60 作为「有内容」的下限
	var rows []rowStat
	// 扫整个消息区而不是固定一条带：折叠后约十行，行高随字体度量变化
	// （CI 没有这些字体，走得更高），写死 H/5–2H/5 会把淡出带漏在带外，
	// 于是「底部没变暗」——那是采样位置的问题，不是遮罩没生效。
	for y := b.Dy() / 8; y < b.Dy()*3/5; y++ {
		ink := 0
		for x := x0; x < x1; x++ {
			if v := int(img.RGBAAt(x+b.Min.X, y+b.Min.Y).R); v > bg {
				ink += v - bg
			}
		}
		if ink > 400 {
			rows = append(rows, rowStat{y: y, ink: ink})
		}
	}
	if len(rows) < 4 {
		t.Fatalf("文字行太少（%d），无法验证淡化", len(rows))
	}
	// 顶部最清晰的那一行 vs 底部最暗的那一行：遮罩生效时最后几行按
	// 0.28 透明度画，墨量只剩两三成，和顶部形成断崖。
	//
	// 为什么不用「后三分之一的峰值」：折叠态只有十来行，字体度量一变
	// （CI 无字体、行更高）后三分之一里会混进未淡化的行，峰值照样很高，
	// 断言就变成对采样窗口的赌博。
	head := rows[:len(rows)/3]
	tail := rows[len(rows)-3:]
	maxOf := func(rs []rowStat) int {
		m := 0
		for _, r := range rs {
			if r.ink > m {
				m = r.ink
			}
		}
		return m
	}
	minOf := func(rs []rowStat) int {
		m := -1
		for _, r := range rs {
			if m < 0 || r.ink < m {
				m = r.ink
			}
		}
		return m
	}
	h, tl := maxOf(head), minOf(tail)
	if tl*5 >= h*3 {
		t.Fatalf("底部没有淡化，遮罩可能没生效：顶部峰值 %d，底部最暗 %d", h, tl)
	}
}
