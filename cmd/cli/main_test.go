package main

import (
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/command"
)

// 本文件钉住 CLI 与命令目录的一致性。
//
// CLI 以前是一个大 switch，命令名靠字面量硬编码；目录扩充后
// 最容易出现的退化是「目录里有、switch 里没有」，用户敲下去就变成
// 一条发给模型的消息。这里用「每个 CLI 端命令都必须被某个分支认领」
// 的方式堵住。

// TestCLISurfaceCommandsAreDispatched 检查 CLI 端可见的每条命令都有处理路径。
//
// 判定方式：命令要么在 REPL 里有显式分支（由 dispatchTable 覆盖），
// 要么属于「目录声明但 CLI 未实现 → 明确提示」的集合。两者都算已处理。
func TestCLISurfaceCommandsAreDispatched(t *testing.T) {
	for _, e := range command.Available(command.Gate{Surface: command.SurfaceCLI}) {
		if !cliHandlesCommand(e.Name) {
			t.Errorf("CLI 端命令 /%s 没有任何处理路径（既无执行分支，也无「暂不支持」提示）", e.Name)
		}
	}
}

// TestCLISurfaceExcludesDesktopOnlyCommands 保证桌面专属命令不出现在 CLI 的 /help 里。
func TestCLISurfaceExcludesDesktopOnlyCommands(t *testing.T) {
	help := command.Help("", command.Gate{Surface: command.SurfaceCLI})
	for _, name := range []string{"settings", "side"} {
		if strings.Contains(help, "/"+name) {
			t.Errorf("CLI 的 /help 不应列出桌面专属命令 /%s", name)
		}
	}
}

// TestDesktopSurfaceExcludesCLIOnlyCommands 反向检查：CLI 专属命令不进桌面菜单。
func TestDesktopSurfaceExcludesCLIOnlyCommands(t *testing.T) {
	for _, e := range command.Available(command.Gate{Surface: command.SurfaceDesktop}) {
		switch e.Name {
		case "cron", "offpeak", "plan", "approve", "import", "agents":
			t.Errorf("桌面端菜单不应出现 CLI 专属命令 /%s", e.Name)
		}
	}
}

// TestSplitSkillCommandArgs 覆盖 `/skill <name> [task]` 的切分。
func TestSplitSkillCommandArgs(t *testing.T) {
	cases := []struct{ in, wantName, wantTask string }{
		{"", "", ""},
		{"review", "review", ""},
		{"review 看看登录模块", "review", "看看登录模块"},
		{"  review   多个空格  ", "review", "多个空格"},
	}
	for _, c := range cases {
		name, task := splitSkillCommandArgs(c.in)
		if name != c.wantName || task != c.wantTask {
			t.Errorf("splitSkillCommandArgs(%q) = (%q, %q)，期望 (%q, %q)",
				c.in, name, task, c.wantName, c.wantTask)
		}
	}
}

// TestInitWorkspacePromptTargetsWorkspaceRoot 保证 /init 不会去改用户级 AGENTS.md。
func TestInitWorkspacePromptTargetsWorkspaceRoot(t *testing.T) {
	p := initWorkspacePrompt()
	if !strings.Contains(p, "AGENTS.md") {
		t.Fatal("/init 提示词应提到 AGENTS.md")
	}
	if !strings.Contains(p, "不要改动用户级") {
		t.Errorf("/init 应明确目标是工作区根目录，实际 %q", p)
	}
}

// cliHandlesCommand 判断 CLI 是否认领这条命令。
//
// 名单来自 main.go 的 cliHandledCommands（唯一一份），
// 这里只做目录与名单的交叉检查，不再手写第二份。
func cliHandlesCommand(name string) bool {
	return cliHandledCommands[name]
}
