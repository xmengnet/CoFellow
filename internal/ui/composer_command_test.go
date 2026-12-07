package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/command"
	"liyp.cc/cofellow/internal/config"
)

// writeTestCommand 在 root/<subdir>/<name> 写一个命令文件，返回路径。
func writeTestCommand(t *testing.T, root, subdir, name, content string) string {
	t.Helper()
	dir := filepath.Join(root, subdir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("创建目录 %s: %v", dir, err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("写入 %s: %v", path, err)
	}
	return path
}

// 本文件钉住「桌面端命令来自单一目录」这条不变量。
//
// 之前的实现是三处各写一份（桌面硬编码、CLI switch、Web 常量），
// 结果同一命令在不同端语义不同。这里从目录侧做等价性检查：
// 只要有人往内置菜单里塞回一份手写名单，测试就会失败。

// TestBuiltinSlashCommands_DerivedFromCatalog 保证菜单条目与目录一一对应。
func TestBuiltinSlashCommands_DerivedFromCatalog(t *testing.T) {
	visible := command.Available(command.Gate{Surface: command.SurfaceDesktop})
	if len(builtinSlashCommands) != len(visible) {
		names := make([]string, len(builtinSlashCommands))
		for i, c := range builtinSlashCommands {
			names[i] = c.Name
		}
		t.Fatalf("内置菜单 %d 条，目录可见 %d 条；菜单内容：%v",
			len(builtinSlashCommands), len(visible), names)
	}
	for i, e := range visible {
		got := builtinSlashCommands[i]
		if got.Name != e.Name {
			t.Fatalf("第 %d 条：菜单=%q，目录=%q（顺序必须一致）", i, got.Name, e.Name)
		}
		if got.Description != e.Summary {
			t.Errorf("%q 的说明=%q，应为目录的 Summary=%q", got.Name, got.Description, e.Summary)
		}
		if !got.AppCommand {
			t.Errorf("%q 应标记为 AppCommand（本地执行，不发给模型）", got.Name)
		}
	}
}

// TestBuiltinSlashCommands_EveryEntryDispatches 检查 resolveSlashPrompt 认识每个内置命令。
//
// 目录声明了命令、菜单也展示，但执行分支漏了，用户敲下去就会变成
// 一条发给模型的消息——这是最难排查的退化，必须在测试里堵死。
func TestBuiltinSlashCommands_EveryEntryDispatches(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	for _, e := range command.Available(command.Gate{Surface: command.SurfaceDesktop}) {
		handled, _ := app.resolveSlashPrompt("/" + e.Name)
		if !handled {
			t.Errorf("目录声明了 /%s，但 resolveSlashPrompt 未处理", e.Name)
		}
	}
}

// TestResolveSlashPrompt_Aliases 覆盖别名折叠。
func TestResolveSlashPrompt_Aliases(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	for alias, want := range map[string]string{
		"/btw":      "side",
		"/continue": "resume",
	} {
		entry, ok := command.Lookup(want)
		if !ok {
			t.Fatalf("目录缺少 %q", want)
		}
		if !entry.Matches(strings.TrimPrefix(alias, "/")) {
			t.Fatalf("%q 应被识别为 %q 的别名", alias, want)
		}
		if handled, _ := app.resolveSlashPrompt(alias); !handled {
			t.Errorf("别名 %q 应被处理", alias)
		}
	}
}

// TestResolveSlashPrompt_HelpRendersCatalog 覆盖 /help 的输出来源。
func TestResolveSlashPrompt_HelpRendersCatalog(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	handled, prompt := app.resolveSlashPrompt("/help")
	if !handled {
		t.Fatal("/help 应本地处理")
	}
	if prompt != "" {
		t.Fatalf("/help 不应产生发给模型的提示词，实际 %q", prompt)
	}
	if !strings.Contains(app.StatusMessage, "/compact") {
		t.Fatalf("状态栏应包含目录内容，实际 %q", app.StatusMessage)
	}
}

// TestResolveSlashPrompt_InitExpandsPrompt 覆盖 /init 的提示词展开。
func TestResolveSlashPrompt_InitExpandsPrompt(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	handled, prompt := app.resolveSlashPrompt("/init")
	if !handled || !strings.Contains(prompt, "AGENTS.md") {
		t.Fatalf("/init 应展开为 AGENTS.md 提示词，handled=%v prompt=%q", handled, prompt)
	}
	if !strings.Contains(prompt, "不要改动用户级") {
		t.Errorf("/init 提示词应明确目标是工作区根目录，实际 %q", prompt)
	}
}

// TestResolveSlashPrompt_CustomCommand 覆盖自定义命令展开。
func TestResolveSlashPrompt_CustomCommand(t *testing.T) {
	withTempHome(t)
	root := t.TempDir()
	writeTestCommand(t, root, ".cofellow/commands", "review.md", `---
description: 审查改动
---
审查 $ARGUMENTS 的改动。
`)

	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	app.DraftWorkspacePath = root
	app.InvalidateSkillsCache()

	if dirs := command.CustomDirs(app.composerWorkspaceRoot(), app.composerWorkspaceRoot(), config.AppHome()); len(dirs) == 0 {
		t.Fatal("自定义命令目录为空")
	}
	if got := app.customSlashCatalog(); len(got) == 0 {
		t.Fatalf("未发现自定义命令，workspace=%q", app.composerWorkspaceRoot())
	}

	handled, prompt := app.resolveSlashPrompt("/review src/a.go")
	if !handled {
		t.Fatal("自定义命令应被处理")
	}
	if !strings.Contains(prompt, "src/a.go") || !strings.Contains(prompt, "审查") {
		t.Fatalf("自定义命令应展开模板，实际 %q", prompt)
	}
}

// TestResolveSlashPrompt_UnknownFallsThrough 保证未知命令仍按普通文本发送。
//
// 这是有意保留的行为：用户可能只是想对模型说一句话，恰好以 / 开头。
func TestResolveSlashPrompt_UnknownFallsThrough(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	handled, prompt := app.resolveSlashPrompt("/definitely-not-a-command 参数")
	if handled {
		t.Fatalf("未知命令不应被拦截，实际 prompt=%q", prompt)
	}
}
