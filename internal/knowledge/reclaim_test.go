package knowledge

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// TestStore_ReclaimSpaceSkipsBelowThreshold 小删除不应触发 VACUUM（空闲页留给后续写入复用）。
func TestStore_ReclaimSpaceSkipsBelowThreshold(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	base, err := svc.CreateBase(ctx, "小删除", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	for i := 0; i < 8; i++ {
		if _, err := svc.ImportText(ctx, base.ID, fmt.Sprintf("d%d.md", i),
			fmt.Sprintf("# 文档%d\n\n%s", i, strings.Repeat("用于空间回收门槛测试的内容。", 40))); err != nil {
			t.Fatalf("ImportText(%d): %v", i, err)
		}
	}
	items, err := svc.ListItems(ctx, base.ID)
	if err != nil {
		t.Fatalf("ListItems: %v", err)
	}
	for _, it := range items {
		if err := svc.DeleteItem(ctx, it.ID); err != nil {
			t.Fatalf("DeleteItem(%s): %v", it.ID, err)
		}
	}

	// 删除量远小于 8MB 门槛：空闲页留在库里，没有被 VACUUM 重写掉。
	free, err := svc.store.pragmaInt(ctx, "freelist_count")
	if err != nil {
		t.Fatalf("freelist_count: %v", err)
	}
	if free == 0 {
		t.Fatal("expected freed pages to remain below the default VACUUM threshold")
	}
}

// TestStore_ReclaimSpaceVacuumsWhenThresholdMet 达到门槛后删除会触发 FTS optimize + VACUUM，
// 空闲页归零、库文件变小，且检索（FTS）保持正确。
func TestStore_ReclaimSpaceVacuumsWhenThresholdMet(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	base, err := svc.CreateBase(ctx, "空间回收", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	for i := 0; i < 10; i++ {
		if _, err := svc.ImportText(ctx, base.ID, fmt.Sprintf("d%d.md", i),
			fmt.Sprintf("# 文档%d\n\n%s", i, strings.Repeat("用于空间回收测试的内容文本。", 80))); err != nil {
			t.Fatalf("ImportText(%d): %v", i, err)
		}
	}
	keep, err := svc.ImportText(ctx, base.ID, "keep.md", "保留文档：翠鸟协议。")
	if err != nil {
		t.Fatalf("ImportText(keep): %v", err)
	}

	// 默认门槛下删除：不触发 VACUUM，空闲页留在库里。
	items, err := svc.ListItems(ctx, base.ID)
	if err != nil {
		t.Fatalf("ListItems: %v", err)
	}
	for _, it := range items {
		if it.ID == keep.ID {
			continue
		}
		if err := svc.DeleteItem(ctx, it.ID); err != nil {
			t.Fatalf("DeleteItem(%s): %v", it.ID, err)
		}
	}
	freeBefore, err := svc.store.pragmaInt(ctx, "freelist_count")
	if err != nil {
		t.Fatalf("freelist_count: %v", err)
	}
	if freeBefore == 0 {
		t.Fatal("expected freed pages to stay below the default VACUUM threshold")
	}

	// 把门槛降到 0，再删一条触发 optimize + VACUUM。
	oldRatio, oldBytes := vacuumMinFreelistRatio, vacuumMinFreedBytes
	vacuumMinFreelistRatio, vacuumMinFreedBytes = 0, 0
	t.Cleanup(func() { vacuumMinFreelistRatio, vacuumMinFreedBytes = oldRatio, oldBytes })

	extra, err := svc.ImportText(ctx, base.ID, "extra.md", "将被删除的资料：白鹭计划。")
	if err != nil {
		t.Fatalf("ImportText(extra): %v", err)
	}
	pagesBefore, err := svc.store.pragmaInt(ctx, "page_count")
	if err != nil {
		t.Fatalf("page_count before: %v", err)
	}
	if err := svc.DeleteItem(ctx, extra.ID); err != nil {
		t.Fatalf("DeleteItem(extra): %v", err)
	}

	freeAfter, err := svc.store.pragmaInt(ctx, "freelist_count")
	if err != nil {
		t.Fatalf("freelist_count after: %v", err)
	}
	if freeAfter != 0 {
		t.Errorf("freelist_count = %d after vacuum, want 0", freeAfter)
	}
	pagesAfter, err := svc.store.pragmaInt(ctx, "page_count")
	if err != nil {
		t.Fatalf("page_count after: %v", err)
	}
	if pagesAfter >= pagesBefore {
		t.Errorf("page_count = %d after vacuum, want < %d before", pagesAfter, pagesBefore)
	}

	// VACUUM + FTS optimize 之后检索仍正常：保留资料可命中，已删资料不命中。
	hits, err := svc.Search(ctx, "翠鸟协议", SearchOptions{BaseIDs: []string{base.ID}})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) == 0 || hits[0].ItemID != keep.ID {
		t.Errorf("hits = %+v, want the kept item", hits)
	}
	stale, err := svc.Search(ctx, "空间回收测试", SearchOptions{BaseIDs: []string{base.ID}})
	if err != nil {
		t.Fatalf("Search(stale): %v", err)
	}
	if len(stale) != 0 {
		t.Errorf("deleted content still searchable after vacuum: %+v", stale)
	}
}

// TestService_DeleteBaseReclaimsSpace 删除知识库后也走空间回收（门槛满足时 VACUUM）。
func TestService_DeleteBaseReclaimsSpace(t *testing.T) {
	oldRatio, oldBytes := vacuumMinFreelistRatio, vacuumMinFreedBytes
	vacuumMinFreelistRatio, vacuumMinFreedBytes = 0, 0
	t.Cleanup(func() { vacuumMinFreelistRatio, vacuumMinFreedBytes = oldRatio, oldBytes })

	svc := newTestService(t)
	ctx := context.Background()
	base, err := svc.CreateBase(ctx, "删除回收", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	for i := 0; i < 5; i++ {
		if _, err := svc.ImportText(ctx, base.ID, fmt.Sprintf("d%d.md", i),
			fmt.Sprintf("# 文档%d\n\n%s", i, strings.Repeat("删除知识库后回收空间。", 40))); err != nil {
			t.Fatalf("ImportText(%d): %v", i, err)
		}
	}
	if err := svc.DeleteBase(ctx, base.ID); err != nil {
		t.Fatalf("DeleteBase: %v", err)
	}
	free, err := svc.store.pragmaInt(ctx, "freelist_count")
	if err != nil {
		t.Fatalf("freelist_count: %v", err)
	}
	if free != 0 {
		t.Errorf("freelist_count = %d after DeleteBase, want 0 (vacuum ran)", free)
	}
	all, err := svc.Search(ctx, "删除知识库后回收空间", SearchOptions{})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(all) != 0 {
		t.Errorf("deleted base still searchable: %+v", all)
	}
}
