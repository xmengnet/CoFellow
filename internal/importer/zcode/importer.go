package zcode

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"zcode-go/internal/core/types"
	"zcode-go/internal/memory/store"
)

// ImportedSession 从原生 ZCode 结构中解析提取的标准会话实体
type ImportedSession struct {
	ID        string               `json:"id"`
	Title     string               `json:"title"`
	CreatedAt string               `json:"createdAt"`
	Messages  []types.ModelMessage `json:"messages"`
}

// ImportSummary 导入结果摘要统计
type ImportSummary struct {
	MemoriesImported int
	SessionsImported int
	Errors           []string
}

// ZCodeImporter 负责纯只读、无损提取原生 ZCode 资产并导入到当前应用
type ZCodeImporter struct {
	zcodeBaseDir string // 通常指向 ~/.zcode
}

// NewZCodeImporter 初始化导入器
// 若 zcodeDir 为空，自动解析为当前用户的 ~/.zcode
func NewZCodeImporter(zcodeDir string) *ZCodeImporter {
	if zcodeDir == "" {
		userHome, _ := os.UserHomeDir()
		zcodeDir = filepath.Join(userHome, ".zcode")
	}
	return &ZCodeImporter{
		zcodeBaseDir: filepath.Clean(zcodeDir),
	}
}

// ZCodeBaseDir 返回正在读取的原生 ZCode 目录
func (imp *ZCodeImporter) ZCodeBaseDir() string {
	return imp.zcodeBaseDir
}

// DetectZCodeInstallation 检测本地是否存在原生 ZCode 目录
func (imp *ZCodeImporter) DetectZCodeInstallation() bool {
	info, err := os.Stat(imp.zcodeBaseDir)
	return err == nil && info.IsDir()
}

// ImportMemories 扫描并只读提取 ZCode 记忆库，安全导入到目标 MemoryStore 中 (绝不回写原生目录)
func (imp *ZCodeImporter) ImportMemories(targetStore *store.MemoryStore, projectHash string) (int, error) {
	sourceMemDir := filepath.Join(imp.zcodeBaseDir, "cli", "memories", "projects", projectHash, "memory")
	entries, err := os.ReadDir(sourceMemDir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, fmt.Errorf("failed to read zcode memory dir %q: %w", sourceMemDir, err)
	}

	importedCount := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") || entry.Name() == "MEMORY.md" {
			continue
		}

		filePath := filepath.Join(sourceMemDir, entry.Name())
		// 严守只读原则：仅用 os.ReadFile
		data, readErr := os.ReadFile(filePath)
		if readErr != nil {
			continue
		}

		// 利用原有的 store 包只读反序列化逻辑
		memEntry, parseErr := parseMemoryFileHelper(entry.Name(), data)
		if parseErr != nil {
			continue
		}

		// 写入属于我们自己应用隔离的 targetStore
		if saveErr := targetStore.SaveMemory(memEntry); saveErr == nil {
			importedCount++
		}
	}

	return importedCount, nil
}

// ImportSessionFromFile 从指定的 ZCode JSON 会话转录文件中读取并解析会话
func (imp *ZCodeImporter) ImportSessionFromFile(filePath string) (*ImportedSession, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to read zcode session file: %w", err)
	}

	var session ImportedSession
	if err := json.Unmarshal(data, &session); err != nil {
		return nil, fmt.Errorf("failed to unmarshal zcode session format: %w", err)
	}

	if session.ID == "" {
		session.ID = filepath.Base(filePath)
	}
	if session.Title == "" {
		session.Title = "Imported ZCode Session (" + session.ID + ")"
	}

	return &session, nil
}

// 辅助函数：复用现有 yaml 解析
func parseMemoryFileHelper(filename string, data []byte) (*store.MemoryEntry, error) {
	// 创建一个内存临时 store 解析单文件
	tempDir, err := os.MkdirTemp("", "zcode-import-parse-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tempDir)

	tempFile := filepath.Join(tempDir, filename)
	if err := os.WriteFile(tempFile, data, 0644); err != nil {
		return nil, err
	}

	s, err := store.NewMemoryStore(tempDir)
	if err != nil {
		return nil, err
	}
	return s.LoadMemory(filename)
}
