package zcode

import (
	"os"
	"path/filepath"
)

// userHomeDir 是解析默认 ZCode 目录时用的家目录来源。
//
// 单独提成变量而不是直接调 os.UserHomeDir：设置页渲染记忆列表时要反查源项目名，
// 那条路径必须能在测试里隔离，否则用例会读开发机上真实的 ~/.zcode，
// 结果随本机数据变化。
var userHomeDir = os.UserHomeDir

// SetUserHomeDir 覆盖默认家目录来源，仅供测试隔离；传 nil 恢复默认。
func SetUserHomeDir(fn func() (string, error)) {
	if fn == nil {
		userHomeDir = os.UserHomeDir
		return
	}
	userHomeDir = fn
}

// ZCodeImporter 负责纯只读、无损提取原生 ZCode 资产并导入到当前应用。
//
// 具体能力见同包文件：
//   - sqlite_import.go：探测与会话/记忆导入、幂等记录；
//   - select.go：按源项目分桶与显式选择范围；
//   - labels.go：源记忆目录名 → 可读项目名。
//
// 本文件只保留导入器实例本身（源目录解析、安装检测），不再承载具体导入逻辑：
// 旧版 ImportMemories / ImportSessionFromFile 已删除 —— 后者期望一个真实数据里
// 并不存在的会话 JSON 格式，前者只导记忆且不支持按项目选择。
type ZCodeImporter struct {
	zcodeBaseDir string // 通常指向 ~/.zcode
}

// NewZCodeImporter 初始化导入器
// 若 zcodeDir 为空，自动解析为当前用户的 ~/.zcode
func NewZCodeImporter(zcodeDir string) *ZCodeImporter {
	if zcodeDir == "" {
		userHome, _ := userHomeDir()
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
