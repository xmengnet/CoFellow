package session

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// MigrationReport 迁移结果摘要
type MigrationReport struct {
	TotalFound int
	Migrated   int
	Skipped    int
	Errors     []string
}

// MigrateJSONToSqlite 将旧版 JSON 会话目录中的全部会话无损导入到 SQLite 存储中。
// 如果 SQLite 中已存在同 ID 会话，且 SQLite 中的更新时间较新，则安全跳过，确保幂等性。
func MigrateJSONToSqlite(jsonDir string, sqliteStore *SqliteSessionStore) (*MigrationReport, error) {
	report := &MigrationReport{}

	entries, err := os.ReadDir(jsonDir)
	if err != nil {
		if os.IsNotExist(err) {
			return report, nil
		}
		return nil, fmt.Errorf("read json dir %q: %w", jsonDir, err)
	}

	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".json") || strings.HasPrefix(name, ".") {
			continue
		}
		report.TotalFound++

		filePath := filepath.Join(jsonDir, name)
		data, err := os.ReadFile(filePath)
		if err != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("read %s: %v", name, err))
			continue
		}

		var sess Session
		if err := json.Unmarshal(data, &sess); err != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("unmarshal %s: %v", name, err))
			continue
		}

		// 检查 SQLite 中是否已有该会话
		existing, loadErr := sqliteStore.LoadSession(sess.ID)
		if loadErr == nil && existing != nil {
			if !sess.UpdatedAt.After(existing.UpdatedAt) {
				report.Skipped++
				continue
			}
		}

		if err := sqliteStore.SaveSession(&sess); err != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("save to sqlite %s: %v", sess.ID, err))
			continue
		}
		if len(sess.TurnUsages) > 0 {
			if err := sqliteStore.replaceTurnUsages(sess.ID, sess.TurnUsages); err != nil {
				report.Errors = append(report.Errors, fmt.Sprintf("migrate turn usages %s: %v", sess.ID, err))
				continue
			}
		}
		report.Migrated++
	}

	return report, nil
}
