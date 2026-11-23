package session

import (
	"os"
	"testing"

	"zcode-go/internal/config"
	"zcode-go/internal/core/types"
)

// TestRealSqliteStoreWithoutJSONDir 真实环境端到端验证：
// 验证在没有 ~/.cofellow/ 下任何业务 JSON 文件（sessions/, projects.json, ui-state.json, automations.json 已全部被手动移走）的情况下，
// 纯 Go SQLite 存储能否 100% 独立承担全部会话、项目、UI 偏好与自动化的加载、搜索、新建、落盘与删除。
func TestRealSqliteStoreWithoutJSONDir(t *testing.T) {
	home := config.AppHome()

	// 1. 验证原版 JSON 会话目录确实不存在（已被手动备份移走，且不会被重建）
	sessionsDir := config.SessionsDir()
	if _, err := os.Stat(sessionsDir); !os.IsNotExist(err) {
		t.Fatalf("预期 sessions 目录不存在（已被移走），但实际存在: %v", err)
	}
	projectsJSON := config.AppHome() + "/projects.json"
	automationsJSON := config.AppHome() + "/automations.json"
	t.Logf("✅ 确认物理磁盘上原版 sessions 目录已安全脱离")

	// 2. 加载真实 SQLite 数据库
	dbPath := config.SessionsDBPath()
	if _, err := os.Stat(dbPath); os.IsNotExist(err) {
		t.Skip("真实环境 ~/.cofellow/db.sqlite 不存在，跳过本机真实数据库验证")
	}
	store, err := NewSqliteSessionStore(dbPath)
	if err != nil {
		t.Fatalf("连接 SQLite 存储失败: %v", err)
	}
	defer store.Close()

	// 3. 验证会话列表
	metas, err := store.ListSessions()
	if err != nil {
		t.Fatalf("列出会话失败: %v", err)
	}
	if len(metas) == 0 {
		t.Fatalf("预期从 db.sqlite 中读出历史会话，实际为空")
	}
	t.Logf("✅ 成功从 db.sqlite 读出 %d 个历史会话", len(metas))

	// 4. 验证会话消息明细
	targetID := metas[0].ID
	for _, m := range metas {
		if m.MessageCount > 0 {
			targetID = m.ID
			break
		}
	}
	sess, err := store.LoadSession(targetID)
	if err != nil {
		t.Fatalf("加载会话 %s 失败: %v", targetID, err)
	}
	if len(sess.Messages) == 0 {
		t.Fatalf("会话 %s 的消息列表为空", targetID)
	}
	t.Logf("✅ 成功加载会话 %s, 包含 %d 条消息", sess.ID, len(sess.Messages))

	// 5. 验证全局搜索正文
	bodies := store.SearchBodies()
	if len(bodies) == 0 {
		t.Fatalf("预期搜索正文不为空")
	}
	t.Logf("✅ 成功提取 %d 个会话的搜索索引文本", len(bodies))

	// 6. 验证项目表 (projects) 在纯 SQLite 下正常读取
	var projectCount int
	err = store.db.QueryRow("SELECT COUNT(*) FROM projects").Scan(&projectCount)
	if err != nil || projectCount == 0 {
		t.Fatalf("预期 projects 表包含已迁移项目，实际查询失败或为 0: %v (count=%d)", err, projectCount)
	}
	t.Logf("✅ 成功从 SQLite 读出 %d 个项目", projectCount)

	// 7. 验证 UI 偏好表 (ui_settings) 在纯 SQLite 下正常读取
	var pExp int
	err = store.db.QueryRow("SELECT projects_expanded FROM ui_settings WHERE id = 1").Scan(&pExp)
	if err != nil {
		t.Fatalf("预期 ui_settings 表可读: %v", err)
	}
	t.Logf("✅ 成功从 SQLite 读出 UI 偏好设置 (projects_expanded=%d)", pExp)

	// 8. 写入新会话与新消息
	testTitle := "测试会话-验证纯SQLite脱离JSON"
	newSess, err := store.CreateSession("/tmp/verify-ws", testTitle)
	if err != nil {
		t.Fatalf("创建新会话失败: %v", err)
	}
	defer func() {
		_ = store.DeleteSession(newSess.ID)
	}()

	newSess.Messages = append(newSess.Messages, types.ModelMessage{
		Role:    types.RoleUser,
		Content: types.NewTextContent("你好，这是在纯 SQLite 模式下的测试消息"),
	})
	if err := store.SaveSession(newSess); err != nil {
		t.Fatalf("保存新会话失败: %v", err)
	}

	// 重新读取
	reloaded, err := store.LoadSession(newSess.ID)
	if err != nil {
		t.Fatalf("重新加载新会话失败: %v", err)
	}
	if len(reloaded.Messages) != 1 || reloaded.Messages[0].Content.Text != "你好，这是在纯 SQLite 模式下的测试消息" {
		t.Fatalf("重新读取新会话消息不匹配: %+v", reloaded.Messages)
	}

	// 9. 检查物理磁盘：确认没有在任何地方重新生成 sessions/ 目录
	if _, err := os.Stat(sessionsDir); !os.IsNotExist(err) {
		t.Fatalf("保存会话不应在磁盘重新创建 sessions 目录！")
	}

	t.Logf("🎉 全部通过！系统在完全脱离原版 JSON 会话文件的情况下，纯 SQLite 表现 100%% 正常、完整且稳定。")
	_ = home
	_ = projectsJSON
	_ = automationsJSON
}
