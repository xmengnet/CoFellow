package config

import (
	"os"
	"path/filepath"
	"sync"
)

const (
	AppName        = "CoFellow"
	AppVersion     = "0.1.0"
	DefaultDirName = ".cofellow"
)

var (
	mu      sync.RWMutex
	appHome string
)

// AppHome 获取当前应用专属的用户数据根目录
// 默认位于 ~/.cofellow，支持通过环境变量 COFELLOW_HOME 自定义重定向 (方便隔离测试)
func AppHome() string {
	mu.RLock()
	if appHome != "" {
		defer mu.RUnlock()
		return appHome
	}
	mu.RUnlock()

	mu.Lock()
	defer mu.Unlock()
	if appHome != "" {
		return appHome
	}

	if env := os.Getenv("COFELLOW_HOME"); env != "" {
		appHome = filepath.Clean(env)
		return appHome
	}

	userHome, err := os.UserHomeDir()
	if err != nil {
		userHome = os.TempDir()
	}
	appHome = filepath.Join(userHome, DefaultDirName)
	return appHome
}

// SetCustomAppHome 覆盖应用根目录路径（主要用于集成测试环境隔离）
func SetCustomAppHome(dir string) {
	mu.Lock()
	defer mu.Unlock()
	appHome = filepath.Clean(dir)
}

// ResetAppHome 重置为默认路径
func ResetAppHome() {
	mu.Lock()
	defer mu.Unlock()
	appHome = ""
}

// SessionsDir 获取会话持久化存储目录
func SessionsDir() string {
	return filepath.Join(AppHome(), "sessions")
}

// MemoriesDir 获取记忆持久化根目录
func MemoriesDir() string {
	return filepath.Join(AppHome(), "memories")
}

// ProjectMemoryDir 获取指定项目在专属目录下的记忆路径
func ProjectMemoryDir(projectHash string) string {
	return filepath.Join(MemoriesDir(), "projects", projectHash, "memory")
}

// EnsureDirectories 保证基础数据子目录已被创建
func EnsureDirectories() error {
	dirs := []string{
		AppHome(),
		SessionsDir(),
		MemoriesDir(),
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0755); err != nil {
			return err
		}
	}
	return nil
}
