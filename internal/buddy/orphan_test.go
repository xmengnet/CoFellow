package buddy

// orphan_test.go：被删除伙伴遗留的 Home 与记忆。
//
// Delete 刻意不删 Home（SOUL、记忆、任务产出都是用户数据，静默删除不可逆），
// 但库里已经没有 Profile 了 —— 那个目录连同里面的记忆就变成「看不见也删不掉」
// 的孤儿。用户的实际感受是「新建伙伴后旧伙伴的记忆没了」：记忆还在磁盘上，
// 只是没有任何入口能到达它。
//
// 这里提供检测与归还入口，让遗留数据可被发现、可被清理，而不是永远沉默。

import (
	"context"
	"fmt"
	"os"
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/memory/store"
)

func (e *testEnv) writeBuddyMemory(t *testing.T, buddyID string, n int) {
	t.Helper()
	home := OpenHome(buddyID)
	if err := home.Ensure("孤儿伙伴"); err != nil {
		t.Fatalf("ensure home: %v", err)
	}
	st, err := store.NewMemoryStore(config.ProjectMemoryDir(store.ComputeProjectHash(home.Workspace)))
	if err != nil {
		t.Fatalf("memory store: %v", err)
	}
	for i := 0; i < n; i++ {
		entry := &store.MemoryEntry{
			Name:        fmt.Sprintf("orphan-memory-%d", i),
			Title:       fmt.Sprintf("孤儿记忆 %d", i),
			Description: "被删除伙伴留下的记忆",
			Type:        store.TypeProject,
			Content:     "被删除伙伴留下的记忆正文",
		}
		if err := st.SaveMemory(entry); err != nil {
			t.Fatalf("save memory: %v", err)
		}
	}
}

func TestListOrphans_ReportsDeletedBuddyHomes(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	// 一个正常伙伴：不应被算作孤儿。
	live, err := env.svc.Create(ctx, CreateInput{DisplayName: "小O"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// 一个「已删除」的伙伴：Home 与记忆都还在，但库里没有 Profile。
	env.writeBuddyMemory(t, "buddy_deadbeefdeadbeef", 3)

	orphans, err := env.svc.ListOrphans(ctx)
	if err != nil {
		t.Fatalf("ListOrphans: %v", err)
	}

	var found bool
	for _, o := range orphans {
		if o.BuddyID == live.ID {
			t.Fatalf("live buddy %s must not be reported as orphan", live.ID)
		}
		if o.BuddyID == "buddy_deadbeefdeadbeef" {
			found = true
			if o.MemoryCount != 3 {
				t.Errorf("orphan memory count = %d, want 3", o.MemoryCount)
			}
			if o.Workspace == "" {
				t.Error("orphan must report its workspace so the user can find the data")
			}
		}
	}
	if !found {
		t.Fatalf("deleted buddy home was not reported as orphan: %+v", orphans)
	}
}

// 删除后原目录仍在（既有设计），但必须能从孤儿列表里找到它，
// 否则记忆就是永久黑洞。
func TestDelete_LeavesRecoverableOrphan(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	profile, err := env.svc.Create(ctx, CreateInput{DisplayName: "要被删的"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	env.writeBuddyMemory(t, profile.ID, 2)

	if _, err := env.svc.Delete(ctx, profile.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}

	// Home 不删是既定设计：用户数据不可逆删除。
	if _, err := os.Stat(OpenHome(profile.ID).Root); err != nil {
		t.Fatalf("home should be preserved for manual recovery: %v", err)
	}

	// 但它必须出现在孤儿列表里，带上残留记忆数。
	orphans, err := env.svc.ListOrphans(ctx)
	if err != nil {
		t.Fatalf("ListOrphans: %v", err)
	}
	for _, o := range orphans {
		if o.BuddyID == profile.ID {
			if o.MemoryCount != 2 {
				t.Errorf("memory count = %d, want 2", o.MemoryCount)
			}
			return
		}
	}
	t.Fatalf("deleted buddy %s not listed as orphan", profile.ID)
}

// 孤儿清理必须是显式动作，且只删指定目录；误传 id 不能删到别人的数据。
func TestPurgeOrphan_RemovesOnlyTargetHome(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	keep, err := env.svc.Create(ctx, CreateInput{DisplayName: "保留"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	env.writeBuddyMemory(t, "buddy_deadbeefdeadbeef", 1)

	if err := env.svc.PurgeOrphan(ctx, "buddy_deadbeefdeadbeef"); err != nil {
		t.Fatalf("PurgeOrphan: %v", err)
	}
	if _, err := os.Stat(OpenHome("buddy_deadbeefdeadbeef").Root); !os.IsNotExist(err) {
		t.Fatal("orphan home should be removed")
	}
	if _, err := os.Stat(OpenHome(keep.ID).Root); err != nil {
		t.Fatalf("live buddy home must be untouched: %v", err)
	}
}

// 有 Profile 的伙伴绝不能被当孤儿清掉。
func TestPurgeOrphan_RefusesLiveBuddy(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	live, err := env.svc.Create(ctx, CreateInput{DisplayName: "活着的"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := env.svc.PurgeOrphan(ctx, live.ID); err == nil {
		t.Fatal("purging a live buddy must be refused")
	}
	if _, err := os.Stat(OpenHome(live.ID).Root); err != nil {
		t.Fatalf("live home must survive: %v", err)
	}
}

