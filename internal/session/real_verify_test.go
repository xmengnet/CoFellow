package session

import (
	"os"
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/types"
)

// TestSqliteStoreWithoutJSONDir 验证「纯 SQLite 存储能否完全脱离原版 JSON 会话目录」。
//
// 改造前这个用例直接读写真实用户的 ~/.cofellow/db.sqlite，并在开头断言
// sessions/ 目录不存在——一旦应用跑过一次该目录就会被重建，于是用例失败，
// 看起来像「存储坏了」，实际只是断言前提失效。它还会往用户的真实数据库里
// 写入测试会话，污染用户数据。
//
// 现在在临时 AppHome 里自包含地验证同一个语义：
//  1. 没有 sessions/ 目录、也没有任何业务 JSON 时，SQLite 能建库、读写会话；
//  2. 保存会话不会在磁盘上重建 sessions/ 目录（纯 SQLite 模式的核心诉求）；
//  3. 列表与搜索索引同样可用。
func TestSqliteStoreWithoutJSONDir(t *testing.T) {
	home := t.TempDir()
	prev := config.AppHome()
	config.SetCustomAppHome(home)
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	// 1. 起点：临时 AppHome 里没有任何业务文件。
	//
	// 相比「检查本机是否已手工完成迁移」的环境验证写法，这里在临时目录里
	// 自包含地造起点：断言是确定的，不受用户机器上 sessions/ 是否存在影响，
	// 新环境与已迁移环境都能稳定跑绿。
	sessionsDir := config.SessionsDir()
	if _, err := os.Stat(sessionsDir); !os.IsNotExist(err) {
		t.Fatalf("临时目录起点不该有 sessions 目录: %v", err)
	}

	// 2. 纯 SQLite 建库并可用。
	store, err := NewSqliteSessionStore(config.SessionsDBPath())
	if err != nil {
		t.Fatalf("新建 SQLite 存储失败: %v", err)
	}
	defer store.Close()

	// 3. 写入会话与消息，再读回来。
	const title = "测试会话-验证纯SQLite脱离JSON"
	sess, err := store.CreateSession("/tmp/verify-ws", title)
	if err != nil {
		t.Fatalf("创建会话失败: %v", err)
	}
	sess.Messages = append(sess.Messages, types.ModelMessage{
		Role:    types.RoleUser,
		Content: types.NewTextContent("你好，这是在纯 SQLite 模式下的测试消息"),
	})
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("保存会话失败: %v", err)
	}

	reloaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("重新加载会话失败: %v", err)
	}
	if len(reloaded.Messages) != 1 || reloaded.Messages[0].Content.Text != "你好，这是在纯 SQLite 模式下的测试消息" {
		t.Fatalf("重新读取的会话消息不匹配: %+v", reloaded.Messages)
	}

	// 4. 列表与搜索索引可用。
	metas, err := store.ListSessions()
	if err != nil {
		t.Fatalf("列出会话失败: %v", err)
	}
	if len(metas) == 0 {
		t.Fatal("会话列表为空，刚写入的会话没被列出")
	}
	bodies := store.SearchBodies()
	if _, ok := bodies[sess.ID]; !ok {
		t.Fatalf("搜索索引缺少刚写入的会话 %s", sess.ID)
	}

	// 5. 全程不得在磁盘上重建 sessions/ 目录。
	if _, err := os.Stat(sessionsDir); !os.IsNotExist(err) {
		t.Fatalf("保存会话不应在磁盘重建 sessions 目录，err=%v", err)
	}
}
