package knowledge

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestService(t *testing.T) *Service {
	t.Helper()
	path := filepath.Join(t.TempDir(), "knowledge.db")
	svc, err := Open(path)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	return svc
}

func TestService_ImportSearchAndRead(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()

	base, err := svc.CreateBase(ctx, "员工手册", "公司制度与流程")
	if err != nil {
		t.Fatalf("CreateBase() error = %v", err)
	}

	content := "# 差旅制度\n\n员工出差住宿费标准为每晚 600 元。\n\n# 年假制度\n\n入职满一年的员工享有 5 天年假。"
	item, err := svc.ImportText(ctx, base.ID, "员工手册.md", content)
	if err != nil {
		t.Fatalf("ImportText() error = %v", err)
	}
	if item.Status != StatusReady {
		t.Errorf("item status = %q, want %q", item.Status, StatusReady)
	}

	// 2 字中文词：trigram 无法索引，必须走短词 LIKE。
	hits, err := svc.Search(ctx, "年假", SearchOptions{BaseIDs: []string{base.ID}, TopK: 5})
	if err != nil {
		t.Fatalf("Search(年假) error = %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("expected a hit for the 2-char CJK query")
	}
	if !strings.Contains(hits[0].Text, "年假") {
		t.Errorf("top hit does not contain 年假: %q", hits[0].Text)
	}

	// 长句：trigram MATCH。
	hits, err = svc.Search(ctx, "住宿费标准", SearchOptions{BaseIDs: []string{base.ID}, TopK: 5})
	if err != nil {
		t.Fatalf("Search(住宿费标准) error = %v", err)
	}
	if len(hits) == 0 || !strings.Contains(hits[0].Text, "住宿费") {
		t.Fatalf("expected a hit containing 住宿费, got %+v", hits)
	}

	// 读取全文。
	got, err := svc.ReadItem(ctx, item.ID)
	if err != nil {
		t.Fatalf("ReadItem() error = %v", err)
	}
	if got.Content != content {
		t.Errorf("ReadItem content mismatch")
	}
}

func TestService_ChunksKeepSourceOffsets(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	base, err := svc.CreateBase(ctx, "偏移测试", "")
	if err != nil {
		t.Fatalf("CreateBase() error = %v", err)
	}
	content := strings.Repeat("# 小节\n\n这是正文内容，用于验证分块偏移。\n\n", 60)
	if _, err := svc.ImportText(ctx, base.ID, "offset.md", content); err != nil {
		t.Fatalf("ImportText() error = %v", err)
	}

	chunks, err := svc.ListChunks(ctx, base.ID)
	if err != nil {
		t.Fatalf("ListChunks() error = %v", err)
	}
	if len(chunks) == 0 {
		t.Fatal("expected chunks")
	}
	for i, chunk := range chunks {
		if got := content[chunk.CharStart:chunk.CharEnd]; got != chunk.Text {
			t.Fatalf("chunk %d violates slice invariant\n got: %q\nwant: %q", i, got, chunk.Text)
		}
	}
}

func TestService_DeleteCascadesSearch(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	base, err := svc.CreateBase(ctx, "删除测试", "")
	if err != nil {
		t.Fatalf("CreateBase() error = %v", err)
	}
	item, err := svc.ImportText(ctx, base.ID, "delete.md", "这是一段会被删除的独特内容：蓝鲸计划。")
	if err != nil {
		t.Fatalf("ImportText() error = %v", err)
	}

	if err := svc.DeleteItem(ctx, item.ID); err != nil {
		t.Fatalf("DeleteItem() error = %v", err)
	}
	hits, err := svc.Search(ctx, "蓝鲸计划", SearchOptions{BaseIDs: []string{base.ID}, TopK: 5})
	if err != nil {
		t.Fatalf("Search() after delete error = %v", err)
	}
	if len(hits) != 0 {
		t.Fatalf("deleted item still searchable: %+v", hits)
	}
}

func TestService_ReopenPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "knowledge.db")
	svc, err := Open(path)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	ctx := context.Background()
	base, err := svc.CreateBase(ctx, "持久化", "")
	if err != nil {
		t.Fatalf("CreateBase() error = %v", err)
	}
	if _, err := svc.ImportText(ctx, base.ID, "persist.md", "持久化测试：翠鸟协议。"); err != nil {
		t.Fatalf("ImportText() error = %v", err)
	}
	if err := svc.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	svc2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen error = %v", err)
	}
	defer svc2.Close()

	hits, err := svc2.Search(ctx, "翠鸟协议", SearchOptions{BaseIDs: []string{base.ID}, TopK: 5})
	if err != nil {
		t.Fatalf("Search() after reopen error = %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("expected persisted chunks to remain searchable after reopen")
	}
}

func TestService_UpdateBase(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	base, err := svc.CreateBase(ctx, "原名", "旧描述")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}

	name, desc, topK := "新名", "新描述", 12
	updated, err := svc.UpdateBase(ctx, base.ID, BasePatch{Name: &name, Description: &desc, TopK: &topK})
	if err != nil {
		t.Fatalf("UpdateBase: %v", err)
	}
	if updated.Name != "新名" || updated.Description != "新描述" || updated.TopK != 12 {
		t.Fatalf("updated = %+v", updated)
	}

	reloaded, err := svc.GetBase(ctx, base.ID)
	if err != nil {
		t.Fatalf("GetBase: %v", err)
	}
	if reloaded.Name != "新名" || reloaded.TopK != 12 {
		t.Fatalf("persisted = %+v", reloaded)
	}

	empty := "  "
	if _, err := svc.UpdateBase(ctx, base.ID, BasePatch{Name: &empty}); err == nil {
		t.Error("empty name should be rejected")
	}
	badOverlap := base.ChunkSize
	if _, err := svc.UpdateBase(ctx, base.ID, BasePatch{ChunkOverlap: &badOverlap}); err == nil {
		t.Error("overlap >= chunk_size should be rejected")
	}
}

func TestService_DeleteBase(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	base, _ := svc.CreateBase(ctx, "待删", "")
	if _, err := svc.ImportText(ctx, base.ID, "a.md", "内容：白鹭。"); err != nil {
		t.Fatal(err)
	}

	if err := svc.DeleteBase(ctx, base.ID); err != nil {
		t.Fatalf("DeleteBase: %v", err)
	}
	if _, err := svc.GetBase(ctx, base.ID); err == nil {
		t.Error("base should be gone")
	}
	hits, err := svc.Search(ctx, "白鹭", SearchOptions{BaseIDs: []string{base.ID}, TopK: 3})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) != 0 {
		t.Fatalf("deleted base still searchable: %+v", hits)
	}
	// FTS 侧也要干净：用无 base 限定的检索确认没有孤儿片段。
	all, err := svc.Search(ctx, "白鹭", SearchOptions{TopK: 3})
	if err != nil {
		t.Fatalf("Search all: %v", err)
	}
	if len(all) != 0 {
		t.Fatalf("orphan chunks left after base delete: %+v", all)
	}
}

func TestService_AddItemFromPath(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	base, _ := svc.CreateBase(ctx, "目录导入", "")

	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.md"), []byte("# A\n\n甲"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "b.md"), []byte("# B\n\n乙"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "skip.bin"), []byte("binary"), 0o644); err != nil {
		t.Fatal(err)
	}

	added, failed, err := svc.AddItemFromPath(ctx, base.ID, dir)
	if err != nil {
		t.Fatalf("AddItemFromPath: %v", err)
	}
	if added != 2 || len(failed) != 0 {
		t.Fatalf("added=%d failed=%v", added, failed)
	}
	items, err := svc.ListItems(ctx, base.ID)
	if err != nil {
		t.Fatalf("ListItems: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("items = %d", len(items))
	}
}

// TestService_EmptyDocumentMarkedFailed 空文档不能显示为「就绪」。
//
// 回归：空内容切不出分块，条目却以 ready 落库，用户看到「就绪」却检索不到。
func TestService_EmptyDocumentMarkedFailed(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	base, err := svc.CreateBase(ctx, "空文档", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	item, err := svc.ImportText(ctx, base.ID, "empty.md", "   \n\n\t  ")
	if err != nil {
		t.Fatalf("ImportText: %v", err)
	}
	if item.Status != StatusFailed {
		t.Errorf("status = %q, want failed", item.Status)
	}
	if item.Error == "" {
		t.Error("empty document should carry a reason")
	}

	stored, err := svc.ReadItem(ctx, item.ID)
	if err != nil {
		t.Fatalf("ReadItem: %v", err)
	}
	if stored.Status != StatusFailed || stored.Error == "" {
		t.Errorf("stored = status %q error %q, want failed with reason", stored.Status, stored.Error)
	}

	// 统计口径：空文档算失败，不能算「索引中」。
	stats, err := svc.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if st := stats[base.ID]; st.Failed != 1 {
		t.Errorf("stats = %+v, want failed=1", st)
	}
}

// TestService_ThresholdAppliesToAllBases 不指定库时阈值也要生效。
//
// 回归：thresholdFor 在 baseIDs 为空时直接返回 0，
// 「检索全部库」会静默绕过用户配置的相关性阈值。
func TestService_ThresholdAppliesToAllBases(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	base, err := svc.CreateBase(ctx, "阈值", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	if _, err := svc.ImportText(ctx, base.ID, "a.md", "内容：翠鸟协议。"); err != nil {
		t.Fatalf("ImportText: %v", err)
	}

	// 配一个高阈值 + 重排器：分数低于阈值的结果应被过滤。
	svc.SetReranker(&fakeReranker{scores: []float64{0.1}})
	threshold := 0.9
	if _, err := svc.UpdateBase(ctx, base.ID, BasePatch{Threshold: &threshold}); err != nil {
		t.Fatalf("UpdateBase: %v", err)
	}

	// 不指定 baseIDs（检索全部库）时阈值同样生效。
	hits, err := svc.Search(ctx, "翠鸟协议", SearchOptions{TopK: 5})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) != 0 {
		t.Errorf("hits = %d, want 0 (threshold should apply to all bases)", len(hits))
	}
}

// SetCreateDefaults 注入后，新建库采用注入值；零值字段回落到包级默认常量。
func TestService_SetCreateDefaults(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()

	// 注入部分值：分块/TopK 生效，未注入的重叠回落到默认。
	svc.SetCreateDefaults(CreateDefaults{ChunkSize: 512, TopK: 9, Threshold: 0.25})
	base, err := svc.CreateBase(ctx, "自定义默认", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	if base.ChunkSize != 512 {
		t.Errorf("ChunkSize = %d, want 512", base.ChunkSize)
	}
	if base.TopK != 9 {
		t.Errorf("TopK = %d, want 9", base.TopK)
	}
	if base.Threshold != 0.25 {
		t.Errorf("Threshold = %v, want 0.25", base.Threshold)
	}
	if base.ChunkOverlap != DefaultChunkOverlap {
		t.Errorf("ChunkOverlap = %d, want default %d", base.ChunkOverlap, DefaultChunkOverlap)
	}
	if base.ChunkStrategy != DefaultChunkStrategy {
		t.Errorf("ChunkStrategy = %q, want default %q", base.ChunkStrategy, DefaultChunkStrategy)
	}

	// 重叠大于等于分块属于非法，应回落而不是建出非法库。
	svc.SetCreateDefaults(CreateDefaults{ChunkSize: 128, ChunkOverlap: 256})
	base2, err := svc.CreateBase(ctx, "非法重叠", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	if base2.ChunkOverlap >= base2.ChunkSize {
		t.Errorf("overlap %d must be < chunk %d after fallback", base2.ChunkOverlap, base2.ChunkSize)
	}
}

// TestService_SearchDefaultsToBaseTopK 缺省 TopK 取知识库配置，显式 TopK 覆盖，多库取最大值。
func TestService_SearchDefaultsToBaseTopK(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	base, err := svc.CreateBase(ctx, "缺省 TopK", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	for i := 0; i < 3; i++ {
		if _, err := svc.ImportText(ctx, base.ID, fmt.Sprintf("d%d.md", i),
			fmt.Sprintf("住宿费标准：每晚 %d 元。", 600+i)); err != nil {
			t.Fatalf("ImportText(%d): %v", i, err)
		}
	}
	one := 1
	if _, err := svc.UpdateBase(ctx, base.ID, BasePatch{TopK: &one}); err != nil {
		t.Fatalf("UpdateBase: %v", err)
	}

	// 不传 TopK：取库配置 1。
	hits, err := svc.Search(ctx, "住宿费标准", SearchOptions{BaseIDs: []string{base.ID}})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) != 1 {
		t.Errorf("hits = %d, want 1 (base top_k)", len(hits))
	}

	// 显式 TopK 覆盖库配置。
	hits, err = svc.Search(ctx, "住宿费标准", SearchOptions{BaseIDs: []string{base.ID}, TopK: 3})
	if err != nil {
		t.Fatalf("Search(TopK=3): %v", err)
	}
	if len(hits) != 3 {
		t.Errorf("hits = %d, want 3 (explicit TopK overrides base)", len(hits))
	}

	// 多库/全部库取最大值：再建一个 top_k=2 的库，不指定 baseIDs 时应按 2 返回。
	other, err := svc.CreateBase(ctx, "另一个库", "")
	if err != nil {
		t.Fatalf("CreateBase(other): %v", err)
	}
	two := 2
	if _, err := svc.UpdateBase(ctx, other.ID, BasePatch{TopK: &two}); err != nil {
		t.Fatalf("UpdateBase(other): %v", err)
	}
	for i := 0; i < 3; i++ {
		if _, err := svc.ImportText(ctx, other.ID, fmt.Sprintf("o%d.md", i),
			fmt.Sprintf("住宿费标准补充：第 %d 条。", i)); err != nil {
			t.Fatalf("ImportText(other %d): %v", i, err)
		}
	}
	hits, err = svc.Search(ctx, "住宿费标准", SearchOptions{})
	if err != nil {
		t.Fatalf("Search(all): %v", err)
	}
	if len(hits) != 2 {
		t.Errorf("hits across bases = %d, want 2 (max top_k of the bases)", len(hits))
	}
}
