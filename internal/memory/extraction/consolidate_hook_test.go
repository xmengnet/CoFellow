package extraction

// consolidate_hook_test.go：提炼结束后在索引超限时触发一次整理。
//
// 关注点是「接线正确」与「不影响提炼本身」：
//   - 没设整理器时什么都不做；
//   - 设了就且仅当被调用一次；
//   - 整理失败不能冒泡成提炼失败。

import (
	"context"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/memory/store"
)

type fakeConsolidator struct {
	calls int
	block chan struct{}
	err   error
}

func (f *fakeConsolidator) ConsolidateIfNeeded(ctx context.Context) (bool, error) {
	f.calls++
	if f.block != nil {
		select {
		case <-f.block:
		case <-time.After(2 * time.Second):
		}
	}
	return true, f.err
}

func TestMemoryExtractor_ConsolidateHook_DisabledByDefault(t *testing.T) {
	st, err := store.NewMemoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := NewMemoryExtractor(st, nil)

	// 不应 panic，也不应做任何事。
	e.consolidateIfIndexOverLimit(context.Background())
}

func TestMemoryExtractor_ConsolidateHook_CalledOnce(t *testing.T) {
	st, err := store.NewMemoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := NewMemoryExtractor(st, nil)
	f := &fakeConsolidator{}
	e.SetConsolidator(f)

	e.consolidateIfIndexOverLimit(context.Background())

	if f.calls != 1 {
		t.Fatalf("want 1 consolidation call, got %d", f.calls)
	}
}

// 整理失败必须被吞掉：它只是维护动作，不能把提炼链路的错误语义搅乱。
func TestMemoryExtractor_ConsolidateHook_SwallowsError(t *testing.T) {
	st, err := store.NewMemoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := NewMemoryExtractor(st, nil)
	f := &fakeConsolidator{err: errBoom{}}
	e.SetConsolidator(f)

	done := make(chan struct{})
	go func() {
		e.consolidateIfIndexOverLimit(context.Background())
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("consolidation hook blocked")
	}
}

type errBoom struct{}

func (errBoom) Error() string { return "boom" }

// 克隆必须继承整理器，否则每个会话 runner 都不会触发整理。
func TestMemoryExtractor_FreshCursorInheritsConsolidator(t *testing.T) {
	st, err := store.NewMemoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := NewMemoryExtractor(st, nil)
	f := &fakeConsolidator{}
	e.SetConsolidator(f)

	fresh := e.FreshCursor()
	fresh.consolidateIfIndexOverLimit(context.Background())

	if f.calls != 1 {
		t.Fatalf("cloned extractor lost its consolidator (calls=%d)", f.calls)
	}
}
