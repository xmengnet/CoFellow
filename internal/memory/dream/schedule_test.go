package dream

// schedule_test.go 与 consolidate_test.go 的关注点不同：
//   - 这里测「什么时候该整理」（节流窗口）；
//   - consolidate 那部分测「整理时怎么保证不丢数据」。

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/memory/store"
)

// 与 store.MemoryIndexLineLimit 对齐；这里只用来构造超限输入。
const MemoryIndexLineLimitForTest = 200

func TestShouldAutoConsolidate_FirstRunAllowed(t *testing.T) {
	dir := t.TempDir()
	if !shouldAutoConsolidate(dir, time.Now()) {
		t.Fatal("first run with no state file should be allowed")
	}
}

func TestShouldAutoConsolidate_ThrottlesAfterSuccess(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()

	markAutoConsolidate(dir, true, now)

	if shouldAutoConsolidate(dir, now.Add(time.Hour)) {
		t.Fatalf("must wait %v after a success", MinInterval)
	}
	if !shouldAutoConsolidate(dir, now.Add(MinInterval+time.Minute)) {
		t.Fatalf("should be allowed after %v", MinInterval)
	}
}

func TestShouldAutoConsolidate_DebouncesAfterFailure(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()

	markAutoConsolidate(dir, false, now)

	if shouldAutoConsolidate(dir, now.Add(time.Minute)) {
		t.Fatalf("must debounce failures for %v", debounceInterval)
	}
	if !shouldAutoConsolidate(dir, now.Add(debounceInterval+time.Second)) {
		t.Fatalf("should retry after %v", debounceInterval)
	}
}

func TestReadAutoState_CorruptFileIsTreatedAsEmpty(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, autoStateFile), []byte("not-a-number\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	state := readAutoState(dir)
	if !state.lastAttempt.IsZero() {
		t.Fatalf("corrupt state must read as zero, got %v", state.lastAttempt)
	}
}

// ---- ConsolidateIfNeeded ----

func TestConsolidateIfNeeded_SkipsWhenIndexFits(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveMemory(testEntry("a", "short")); err != nil {
		t.Fatal(err)
	}

	called := false
	c := NewMemoryConsolidator(st, &countingDreamClient{onCall: func() { called = true }})

	ran, err := c.ConsolidateIfNeeded(t.Context())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ran || called {
		t.Fatal("must not consolidate while the index fits")
	}
}

func TestConsolidateIfNeeded_RunsWhenIndexOverLimit(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	// 制造一个超限索引：行数远超上限。
	lines := make([]string, 0, 300)
	for i := 0; i < 300; i++ {
		lines = append(lines, "- [e](e.md) — hook")
	}
	if err := writeIndex(dir, lines); err != nil {
		t.Fatal(err)
	}
	// Consolidate 在条目数 <= 1 时直接返回，这里至少要有两条。
	for _, n := range []string{"a", "b"} {
		if err := st.SaveMemory(testEntry(n, "body")); err != nil {
			t.Fatal(err)
		}
	}

	called := false
	c := NewMemoryConsolidator(st, &countingDreamClient{onCall: func() { called = true }})

	ran, err := c.ConsolidateIfNeeded(t.Context())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ran || !called {
		t.Fatal("expected consolidation to run when the index is over limit")
	}
}

// 失败后必须落在防抖窗口里，不能每轮都重试。
func TestConsolidateIfNeeded_DebouncesAfterFailure(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeIndex(dir, overLimitLines()); err != nil {
		t.Fatal(err)
	}
	// 至少要有两个条目，否则 Consolidate 直接返回、不算失败。
	for _, n := range []string{"a", "b"} {
		if err := st.SaveMemory(testEntry(n, "body")); err != nil {
			t.Fatal(err)
		}
	}

	fixed := time.Now()
	restore := nowFunc
	nowFunc = func() time.Time { return fixed }
	defer func() { nowFunc = restore }()

	calls := 0
	c := NewMemoryConsolidator(st, &countingDreamClient{
		err:     errAlways,
		onCall:  func() { calls++ },
	})

	if _, err := c.ConsolidateIfNeeded(t.Context()); err == nil {
		t.Fatal("expected the model error to surface")
	}
	if calls != 1 {
		t.Fatalf("want 1 call, got %d", calls)
	}

	// 立刻再试一次：应被防抖挡住，模型不再被调用。
	if ran, err := c.ConsolidateIfNeeded(t.Context()); err != nil || ran {
		t.Fatalf("expected debounce to skip, ran=%v err=%v", ran, err)
	}
	if calls != 1 {
		t.Fatalf("debounce failed: model called %d times", calls)
	}
}

// ---- 测试辅助 ----

var errAlways = errType("model down")

type errType string

func (e errType) Error() string { return string(e) }

type countingDreamClient struct {
	err    error
	onCall func()
}

func (c *countingDreamClient) Consolidate(ctx context.Context, entries []*store.MemoryEntry) ([]*store.MemoryEntry, []string, error) {
	if c.onCall != nil {
		c.onCall()
	}
	if c.err != nil {
		return nil, nil, c.err
	}
	return nil, nil, nil
}

func newTestStore(dir string) (*store.MemoryStore, error) {
	return store.NewMemoryStore(dir)
}

func testEntry(name, body string) *store.MemoryEntry {
	return &store.MemoryEntry{
		Name:        name,
		Title:       name,
		Description: name,
		Type:        store.TypeProject,
		Content:     body,
	}
}

func writeIndex(dir string, lines []string) error {
	return os.WriteFile(filepath.Join(dir, "MEMORY.md"), []byte(strings.Join(lines, "\n")+"\n"), 0o644)
}

func overLimitLines() []string {
	lines := make([]string, 0, MemoryIndexLineLimitForTest+50)
	for i := 0; i < MemoryIndexLineLimitForTest+50; i++ {
		lines = append(lines, "- [e](e.md) — hook")
	}
	return lines
}
