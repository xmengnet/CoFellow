package ui

import (
	"image"
	"image/png"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"liyp.cc/cofellow/internal/core/types"
)

// TestOriginCardRendersAsRichCard 用 headless 渲染验证伙伴来源卡的呈现质量。
//
// 为什么需要它：这张卡是「伙伴回报」的唯一视觉载体，而它的两个关键性质
// 都只能从渲染结果看出来——
//  1. 正文必须走 Markdown（否则伙伴写的 `## 结论` 会原样露出两个井号）；
//  2. 卡片必须与普通消息在视觉上区分开（左侧来源色竖条 + 描边 + 阴影）。
//
// 文本断言能守住第 1 条，像素断言守住第 2 条。
func TestOriginCardRendersAsRichCard(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	sess, err := store.CreateSession(".", "来源卡渲染")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	report := strings.Join([]string{
		"【已完成并提交】commit 636b5c3（main 分支），竞态按根因修复。",
		"",
		"## 结论",
		"两层根因都已修掉，全量测试通过。",
		"",
		"## 提交",
		"636b5c3 fix(ui): 修复竞态",
	}, "\n")

	sess.Messages = append(sess.Messages, types.ModelMessage{
		Role:    types.RoleUser,
		Content: types.NewTextContent(report),
		Origin: &types.MessageOrigin{
			Kind:         types.OriginKindBuddyReport,
			SessionID:    "sess_other",
			SessionTitle: "修复 ui 竞态测试",
			BuddyName:    "小满",
		},
	})
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	app.SelectSession(sess.ID)

	tt := ui.NewTesterWith(app.View, 1100, 820, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 1) 长回报默认折叠：只留首行摘要 + 胶囊，不铺满整屏。
	//    这是「伙伴回报太长」的直接解法——一屏要能放下更多轮对话。
	if tt.HasText("结论") {
		t.Fatal("长回报默认应折叠，不应直接展开全文")
	}
	if !hasPrefixText(tt, "展开全部") {
		t.Fatalf("折叠态缺少胶囊按钮: %v", tt.Texts())
	}
	// 摘要行必须存在（说明是「折叠」而不是「整段没渲染」）。
	if !containsText(tt, "已完成并提交") {
		t.Fatalf("折叠态缺少首行摘要: %v", tt.Texts())
	}
	// 2) `##` 不能作为文本原样出现。
	for _, txt := range tt.Texts() {
		if strings.HasPrefix(strings.TrimSpace(txt), "##") {
			t.Fatalf("伙伴回报露出原始 markdown 标记: %q", txt)
		}
	}

	// 2) 卡片必须与消息流背景区分：存在一道比页面底色明显更亮的描边/底色。
	if !hasElevatedCard(tt.Image()) {
		t.Fatal("伙伴卡片没有从背景中浮起（缺描边或阴影）")
	}

	// 3) 展开后必须走 Markdown：标题「结论」出现、`##` 不残留。
	app.mu.Lock()
	for _, m := range app.Messages {
		if m.Origin != nil {
			m.TextOpen = true
		}
	}
	app.mu.Unlock()
	tt.Frame()
	for _, txt := range tt.Texts() {
		if strings.HasPrefix(strings.TrimSpace(txt), "##") {
			t.Fatalf("展开态露出原始 markdown 标记: %q", txt)
		}
	}
	if !tt.HasText("结论") {
		t.Fatalf("展开态缺少 Markdown 标题「结论」: %v", tt.Texts())
	}

	out := os.Getenv("COFELLOW_RENDER_OUT")
	if out == "" {
		out = t.TempDir() + "/origin-card.png"
	}
	f, err := os.Create(out)
	if err != nil {
		t.Fatalf("创建输出文件失败: %v", err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatalf("编码 PNG 失败: %v", err)
	}
	t.Logf("来源卡帧已导出: %s", out)
}

// hasElevatedCard 判断画面里是否存在「比页面底色更亮的卡片块」。
//
// 做法：统计中亮区间（卡片底色/描边）的像素占比。页面底色约 RGB 13，
// 卡片底与描边在 26~50 之间；只要这类像素成片出现，就说明卡片被画出来了。
// 不锁具体色值，主题调整不会让测试失效。
func hasElevatedCard(img *image.RGBA) bool {
	if img == nil {
		return false
	}
	b := img.Bounds()
	count := 0
	for y := b.Min.Y; y < b.Max.Y; y += 2 {
		for x := b.Min.X; x < b.Max.X; x += 2 {
			if v := int(img.RGBAAt(x, y).R); v >= 24 && v <= 70 {
				count++
			}
		}
	}
	// 卡片约占屏宽 60%、高 200px：抽样后应有数千个命中点。
	return count > 2000
}

// hasPrefixText 判断是否存在以 prefix 开头的可见文本。
func hasPrefixText(tt *ui.Tester, prefix string) bool {
	for _, s := range tt.Texts() {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

// containsText 判断是否存在包含 sub 的可见文本。
func containsText(tt *ui.Tester, sub string) bool {
	for _, s := range tt.Texts() {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}
