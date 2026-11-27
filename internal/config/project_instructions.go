package config

import (
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// ProjectInstructionsFileName 是工作区级指令文件的标准文件名。
//
// 与原版 ZCode 一致：主 agent 同时读取用户级 {AppHome}/AGENTS.md 与
// 项目根目录的 AGENTS.md，并在提示词里标明来源与优先级。
// 子代理的注入逻辑在 subagent 包，这里只服务主 agent。
const ProjectInstructionsFileName = "AGENTS.md"

// ProjectInstructionsMaxBytes 是注入提示词的项目指令大小上限。
//
// 指令文件是行为约束，不是代码仓库；超过上限通常意味着把文档误放进了
// AGENTS.md。截断而不是整份丢弃，至少保住前半部分约束。
const ProjectInstructionsMaxBytes = 64 * 1024

// LoadProjectInstructions 读取工作区根目录的 AGENTS.md。
//
// 返回正文（已 TrimSpace，超限截断）与绝对路径。文件不存在、不可读或为空时
// 返回空串：指令文件缺失不能让 Agent 启动或本轮请求失败。
func LoadProjectInstructions(workspacePath string) (content string, path string) {
	workspacePath = strings.TrimSpace(workspacePath)
	if workspacePath == "" {
		return "", ""
	}
	abs, err := filepath.Abs(workspacePath)
	if err != nil {
		abs = workspacePath
	}
	path = filepath.Join(abs, ProjectInstructionsFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		return "", ""
	}
	body := strings.TrimSpace(string(data))
	if body == "" {
		return "", path
	}
	if len(body) > ProjectInstructionsMaxBytes {
		body = body[:ProjectInstructionsMaxBytes]
		// 截断点可能落在多字节字符中间；退到最近的合法 UTF-8 边界。
		for len(body) > 0 && !utf8.ValidString(body) {
			body = body[:len(body)-1]
		}
		body += "\n\n[File truncated: " + ProjectInstructionsFileName + "]"
	}
	return body, path
}
