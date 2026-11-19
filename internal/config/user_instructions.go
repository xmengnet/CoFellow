package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"unicode/utf8"
)

// 本文件是设置页「个性化」（用户自定义指令）的唯一读写入口。
//
// 文件落点跟随 Go 版数据目录（~/.cofellow/AGENTS.md），不读写 Electron 版的
// ~/.zcode/AGENTS.md：两个应用的数据完全隔离，互相覆盖用户指令会造成难以排查的分叉。
// 上限 100 KiB 与原版 USER_INSTRUCTIONS_MAX_BYTES、CLI adapter 的 DEFAULT_MAX_BYTES 对齐；
// 超出部分 Agent 不读取，因此保存侧必须拒绝、读取侧必须截断。

// UserInstructionsFileName 用户级默认指令文件名。
const UserInstructionsFileName = "AGENTS.md"

// UserInstructionsMaxBytes 用户自定义指令的 UTF-8 字节上限（100 KiB）。
const UserInstructionsMaxBytes = 100 * 1024

// ErrUserInstructionsTooLarge 保存内容超过上限时返回的错误。
var ErrUserInstructionsTooLarge = errors.New("个性化指令超过 100 KB 上限")

// UserInstructions 是一次用户指令读取的结果。
type UserInstructions struct {
	// Content 是实际注入 Agent 的内容；缺失文件为空串。
	Content string
	// FilePath 是唯一事实源路径，供 UI 展示与写入。
	FilePath string
	// Truncated 表示文件被外部改到超限，读取侧已截断。
	Truncated bool
}

// UserInstructionsPath 返回 {AppHome}/AGENTS.md 的绝对路径。
func UserInstructionsPath() string {
	return filepath.Join(AppHome(), UserInstructionsFileName)
}

// LoadUserInstructions 读取用户指令文件。
//
// 文件不存在不是错误：返回空内容，让设置页显示空编辑器并允许首次保存。
// 超过上限的文件只读取前 100 KiB，并在合法 UTF-8 边界截断；这是防御外部编辑，
// 不是把超限内容静默注入提示词。
func LoadUserInstructions() (UserInstructions, error) {
	path := UserInstructionsPath()
	result := UserInstructions{FilePath: path}

	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return result, nil
		}
		return result, fmt.Errorf("读取 %s: %w", path, err)
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, UserInstructionsMaxBytes+1))
	if err != nil {
		return result, fmt.Errorf("读取 %s: %w", path, err)
	}

	if len(data) > UserInstructionsMaxBytes {
		data = utf8SafePrefix(data, UserInstructionsMaxBytes)
		result.Truncated = true
		result.Content = string(data) + "\n\n[File truncated: " + UserInstructionsFileName + "]"
		return result, nil
	}

	result.Content = string(data)
	return result, nil
}

// SaveUserInstructions 原子写回用户指令文件并固定为 0600。
//
// 顺序与 SaveConfig 一致：先在 AppHome 内创建同目录临时文件（避免跨文件系统 rename），
// 显式 chmod 0600 后写内容，再 rename 替换。显式 chmod 不能省：rename 会换 inode，
// 不设权限会落到 umask 默认值（常见 0644），同机其他账号即可读取用户指令。
func SaveUserInstructions(content string) error {
	if len([]byte(content)) > UserInstructionsMaxBytes {
		return ErrUserInstructionsTooLarge
	}

	dir := AppHome()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建 %s: %w", dir, err)
	}

	tmpFile, err := os.CreateTemp(dir, ".agents-tmp-*")
	if err != nil {
		return fmt.Errorf("创建临时文件: %w", err)
	}
	tmpName := tmpFile.Name()
	defer os.Remove(tmpName)

	if err := os.Chmod(tmpName, 0o600); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("设置临时文件权限: %w", err)
	}
	if _, err := io.WriteString(tmpFile, content); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("写入临时文件: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("关闭临时文件: %w", err)
	}

	if err := os.Rename(tmpName, UserInstructionsPath()); err != nil {
		return fmt.Errorf("替换 %s: %w", UserInstructionsPath(), err)
	}
	return nil
}

// utf8SafePrefix 返回 data 中不超过 maxBytes 的最长合法 UTF-8 前缀。
// 文件被截断在 rune 中间时，多字节字符的后半个字节会被丢掉，避免注入替换字符。
func utf8SafePrefix(data []byte, maxBytes int) []byte {
	if len(data) > maxBytes {
		data = data[:maxBytes]
	}
	for len(data) > 0 && !utf8.Valid(data) {
		data = data[:len(data)-1]
	}
	return data
}
