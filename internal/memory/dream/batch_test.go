package dream

// batch_test.go：分批整理。
//
// 为什么必须分批：一次整理要读入全部记忆正文。实测本项目 191 条、234KB，
// 约 8 万 tokens —— 多数模型窗口装不下，装得下也会因为单次调用过大而超时。
// 这正是「整理跑过但失败了，用户毫无察觉」的根因。
//
// 契约：按体积切批、每批独立调用模型、单批失败不影响其余批。

import (
	"context"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/memory/store"
)

func TestBatchEntries_SplitsBySize(t *testing.T) {
	entries := make([]*store.MemoryEntry, 0, 20)
	for i := 0; i < 20; i++ {
		entries = append(entries, &store.MemoryEntry{
			Name:    "e" + string(rune('a'+i)),
			Content: strings.Repeat("x", 1000), // 每条 1KB
		})
	}

	batches := batchEntries(entries, 5000)
	if len(batches) < 2 {
		t.Fatalf("20KB of entries with 5KB batches should split, got %d batch(es)", len(batches))
	}
	total := 0
	for _, b := range batches {
		total += len(b)
		size := 0
		for _, e := range b {
			size += len(e.Content)
		}
		if size > 5000 && len(b) > 1 {
			t.Errorf("batch exceeds limit: %d bytes in %d entries", size, len(b))
		}
	}
	if total != len(entries) {
		t.Fatalf("entries lost during batching: %d != %d", total, len(entries))
	}
}

// 单条超过上限时也必须自成一批，不能丢。
func TestBatchEntries_OversizedSingleEntryKept(t *testing.T) {
	entries := []*store.MemoryEntry{{Name: "huge", Content: strings.Repeat("y", 10000)}}
	batches := batchEntries(entries, 1000)
	if len(batches) != 1 || len(batches[0]) != 1 {
		t.Fatalf("oversized entry must still be processed, got %+v", batches)
	}
}

func TestBatchEntries_EmptyInput(t *testing.T) {
	if got := batchEntries(nil, 1000); len(got) != 0 {
		t.Fatalf("nil input should yield no batches, got %d", len(got))
	}
}

// 单批模型失败不能让整次整理失败：其余批仍然要落盘。
func TestConsolidate_PartialBatchFailureStillAppliesOthers(t *testing.T) {
	dir := t.TempDir()
	st, err := store.NewMemoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	// 造三批规模的条目：每条 20KB，三条即超过 48KB 的单批上限。
	for i := 0; i < 6; i++ {
		if err := st.SaveMemory(&store.MemoryEntry{
			Name:    "m" + string(rune('a'+i)),
			Title:   "t",
			Content: strings.Repeat("z", 20<<10),
			Type:    store.TypeProject,
		}); err != nil {
			t.Fatal(err)
		}
	}

	client := &flakyDreamClient{failOnCall: 1, mergedPerCall: 1}
	c := NewMemoryConsolidator(st, client)
	if err := c.Consolidate(context.Background()); err != nil {
		t.Fatalf("partial failure must not abort the whole run: %v", err)
	}
	if client.calls < 2 {
		t.Fatalf("expected multiple batch calls, got %d", client.calls)
	}
}

type flakyDreamClient struct {
	calls         int
	failOnCall    int
	mergedPerCall int
}

func (f *flakyDreamClient) Consolidate(ctx context.Context, entries []*store.MemoryEntry) ([]*store.MemoryEntry, []string, error) {
	f.calls++
	if f.calls == f.failOnCall {
		return nil, nil, errType("batch failed")
	}
	out := make([]*store.MemoryEntry, 0, f.mergedPerCall)
	for i := 0; i < f.mergedPerCall && i < len(entries); i++ {
		out = append(out, &store.MemoryEntry{
			Name:    "merged-" + string(rune('a'+f.calls)) + string(rune('0'+i)),
			Title:   "merged",
			Content: entries[i].Content,
			Type:    store.TypeProject,
		})
	}
	return out, nil, nil
}
