package subagent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/skills"
	"liyp.cc/cofellow/internal/tools"
)

func TestManagerInjectsWorkspaceAgentsMd(t *testing.T) {
	tempWs := t.TempDir()
	agentsMdPath := filepath.Join(tempWs, "AGENTS.md")
	if err := os.WriteFile(agentsMdPath, []byte("- 本项目必须使用中文日志"), 0644); err != nil {
		t.Fatalf("write AGENTS.md: %v", err)
	}

	mock := &mockModelClient{
		chatFunc: func(context.Context, []types.ModelMessage, []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
			return &loop.ModelStepResponse{Text: "done"}, nil
		},
	}
	mgr := NewManager(tools.NewRegistry(), mock)
	mgr.SetWorkspacePath(tempWs)
	mgr.SetUserInstructions("- 用户全局指令")

	spec := SubagentSpec{
		Type:         "test-inject",
		Description:  "测试注入",
		SystemPrompt: "基础提示词",
		Enabled:      true,
	}
	mgr.RegisterSpec(spec)

	inst, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description:  "test",
		Prompt:       "hi",
		SubagentType: "test-inject",
	})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}

	sysText := inst.History[0].Content.Text
	if !strings.Contains(sysText, "基础提示词") {
		t.Errorf("expected base prompt: %q", sysText)
	}
	if !strings.Contains(sysText, "本项目必须使用中文日志") {
		t.Errorf("expected workspace AGENTS.md instructions: %q", sysText)
	}
	if !strings.Contains(sysText, "用户全局指令") {
		t.Errorf("expected user instructions: %q", sysText)
	}
}

func TestManagerSpawnRejectsUnknownAndDisabledType(t *testing.T) {
	mock := &mockModelClient{
		chatFunc: func(context.Context, []types.ModelMessage, []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
			return &loop.ModelStepResponse{Text: "done"}, nil
		},
	}
	mgr := NewManager(tools.NewRegistry(), mock)

	// 未知类型明确报错
	_, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description:  "test",
		Prompt:       "hi",
		SubagentType: "non-existent-type",
	})
	if err == nil || !strings.Contains(err.Error(), "unknown subagent type") {
		t.Fatalf("expected unknown subagent type error, got: %v", err)
	}

	// 停用类型明确报错
	spec := SubagentSpec{
		Type:        "disabled-agent",
		Description: "已停用代理",
		Enabled:     false,
	}
	mgr.RegisterSpec(spec)

	_, err = mgr.Spawn(context.Background(), SpawnOptions{
		Description:  "test",
		Prompt:       "hi",
		SubagentType: "disabled-agent",
	})
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("expected disabled error, got: %v", err)
	}
}

// TestManagerSpawnUsesCallerWorkspace: 子代理的工作目录跟随发起它的那一轮，
// 而不是管理器最近一次 SetWorkspacePath 的全局绑定。
//
// 并发项目时全局绑定可能是另一个会话的工作区：用它会让子代理读到别的
// 项目的 AGENTS.md、把相对路径写到别的目录。
func TestManagerSpawnUsesCallerWorkspace(t *testing.T) {
	globalWs := t.TempDir()
	turnWs := t.TempDir()
	if err := os.WriteFile(filepath.Join(globalWs, "AGENTS.md"), []byte("AGENTS-GLOBAL-OTHER-PROJECT"), 0644); err != nil {
		t.Fatalf("write global AGENTS.md: %v", err)
	}
	if err := os.WriteFile(filepath.Join(turnWs, "AGENTS.md"), []byte("AGENTS-THIS-TURN"), 0644); err != nil {
		t.Fatalf("write turn AGENTS.md: %v", err)
	}

	mock := &mockModelClient{
		chatFunc: func(context.Context, []types.ModelMessage, []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
			return &loop.ModelStepResponse{Text: "done"}, nil
		},
	}
	mgr := NewManager(tools.NewRegistry(), mock)
	mgr.SetWorkspacePath(globalWs)
	mgr.RegisterSpec(SubagentSpec{
		Type:         "test-caller-ws",
		Description:  "跟随父轮工作区",
		SystemPrompt: "基础提示词",
		Enabled:      true,
	})

	inst, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description:   "test",
		Prompt:        "hi",
		SubagentType:  "test-caller-ws",
		WorkspacePath: turnWs,
	})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	sysText := inst.History[0].Content.Text
	if !strings.Contains(sysText, "AGENTS-THIS-TURN") {
		t.Errorf("subagent should read the caller's AGENTS.md: %q", sysText)
	}
	if strings.Contains(sysText, "AGENTS-GLOBAL-OTHER-PROJECT") {
		t.Errorf("subagent leaked the manager's global workspace AGENTS.md: %q", sysText)
	}
}

// TestSpawnPreloadsSkillsFromParentProject: 规格的 `skills:` 预加载按父轮
// 项目解析，不能读「最后切换的项目」的全局技能表。
func TestSpawnPreloadsSkillsFromParentProject(t *testing.T) {
	wsA, wsB := t.TempDir(), t.TempDir()
	regA := skills.NewRegistry()
	regB := skills.NewRegistry()
	if err := regA.Register(&skills.Skill{Name: "alpha", Content: "ALPHA-BODY", Path: "/a/SKILL.md", Enabled: true}); err != nil {
		t.Fatalf("register alpha: %v", err)
	}
	if err := regB.Register(&skills.Skill{Name: "beta", Content: "BETA-BODY", Path: "/b/SKILL.md", Enabled: true}); err != nil {
		t.Fatalf("register beta: %v", err)
	}

	mock := &mockModelClient{
		chatFunc: func(context.Context, []types.ModelMessage, []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
			return &loop.ModelStepResponse{Text: "done"}, nil
		},
	}
	mgr := NewManager(tools.NewRegistry(), mock)
	mgr.SetSkillRegistryResolver(func(exec, project string) *skills.Registry {
		if project == wsA {
			return regA
		}
		if project == wsB {
			return regB
		}
		return nil
	})
	mgr.RegisterSpec(SubagentSpec{
		Type:        "test-skills-scope",
		Description: "按项目预加载技能",
		Enabled:     true,
		Skills:      []string{"alpha", "beta"},
	})

	spawn := func(ws string) string {
		inst, err := mgr.Spawn(context.Background(), SpawnOptions{
			Description:   "test",
			Prompt:        "hi",
			SubagentType:  "test-skills-scope",
			WorkspacePath: ws,
			ProjectRoot:   ws,
		})
		if err != nil {
			t.Fatalf("Spawn(%s): %v", ws, err)
		}
		return inst.History[0].Content.Text
	}
	if sysA := spawn(wsA); !strings.Contains(sysA, "ALPHA-BODY") || strings.Contains(sysA, "BETA-BODY") {
		t.Errorf("subagent in project A preloaded the wrong skills: %q", sysA)
	}
	if sysB := spawn(wsB); !strings.Contains(sysB, "BETA-BODY") || strings.Contains(sysB, "ALPHA-BODY") {
		t.Errorf("subagent in project B preloaded the wrong skills: %q", sysB)
	}
}

// TestSpawnResolvesPluginAgentPerProject: 插件提供的子代理规格按父轮项目
// 解析，A 项目可见的插件 agent 不能被 B 项目派生出。
func TestSpawnResolvesPluginAgentPerProject(t *testing.T) {
	wsA, wsB := t.TempDir(), t.TempDir()
	pluginDir := t.TempDir()
	agentMD := `---
name: "proj-agent"
description: "只在项目 A 提供"
---
你是项目 A 的专用代理。
`
	if err := os.WriteFile(filepath.Join(pluginDir, "proj-agent.md"), []byte(agentMD), 0o644); err != nil {
		t.Fatalf("write agent: %v", err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "proj-bg.md"), []byte("---\nname: \"proj-bg\"\ndescription: \"后台代理\"\nbackground: true\n---\nbody\n"), 0o644); err != nil {
		t.Fatalf("write bg agent: %v", err)
	}

	mock := &mockModelClient{
		chatFunc: func(context.Context, []types.ModelMessage, []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
			return &loop.ModelStepResponse{Text: "done"}, nil
		},
	}
	mgr := NewManager(tools.NewRegistry(), mock)
	mgr.SetStore(NewStore(t.TempDir(), ""))
	mgr.SetPluginAgentDirsResolver(func(project string) []string {
		if project == wsA {
			return []string{pluginDir}
		}
		return nil
	})

	if _, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description: "A", Prompt: "hi", SubagentType: "proj-agent",
		WorkspacePath: wsA, ProjectRoot: wsA,
	}); err != nil {
		t.Fatalf("project A should resolve the plugin agent: %v", err)
	}
	if _, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description: "B", Prompt: "hi", SubagentType: "proj-agent",
		WorkspacePath: wsB, ProjectRoot: wsB,
	}); err == nil || !strings.Contains(err.Error(), "unknown subagent type") {
		t.Fatalf("project B must not see project A's plugin agent, got: %v", err)
	}

	// 与原版一致：类型由每轮 ambient listing 告知，不在 Agent 工具 schema 里。
	listA := mgr.FormatAgentListingFor(wsA, wsA)
	listB := mgr.FormatAgentListingFor(wsB, wsB)
	if !strings.Contains(listA, "proj-agent") || strings.Contains(listB, "proj-agent") {
		t.Errorf("agent listing should follow the session project: A=%q B=%q", listA, listB)
	}
	if strings.Contains(fmt.Sprint(NewAgentTool(mgr).Metadata().Parameters), "proj-agent") {
		t.Error("agent types must not be baked into the Agent tool schema")
	}
	if !mgr.SpecBackgroundFor("proj-bg", wsA, wsA) {
		t.Error("a project-only background agent must be detected for its own session")
	}
	if mgr.SpecBackgroundFor("proj-bg", wsB, wsB) {
		t.Error("project B must not see project A's background agent")
	}
}

// TestProjectSpecsDoNotLeakFromActiveProject: 桌面端切到项目 B 后，全局 store
// 的工作区与插件目录都指向 B。A 会话的 listing / Spawn 仍不能看到 B 的
// workspace/插件 agent——原版每个 AgentRuntime 只加载自己 workingDirectory
// 的 definitions，不存在「最后活动项目」这一层全局快照。
func TestProjectSpecsDoNotLeakFromActiveProject(t *testing.T) {
	wsA, wsB := t.TempDir(), t.TempDir()
	pluginDirB := t.TempDir()

	writeAgent := func(path, name, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
		}
		content := fmt.Sprintf("---\nname: %q\ndescription: %q\n---\n%s\n", name, name+" desc", body)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	writeAgent(filepath.Join(wsA, ".zcode", "agents", "a-workspace.md"), "a-workspace", "A body")
	writeAgent(filepath.Join(wsB, ".zcode", "agents", "b-workspace.md"), "b-workspace", "B body")
	writeAgent(filepath.Join(pluginDirB, "b-plugin.md"), "b-plugin", "B plugin body")

	mgr := NewManager(tools.NewRegistry(), nil)
	mgr.SetStore(NewStore(t.TempDir(), ""))
	mgr.SetPluginAgentDirsResolver(func(project string) []string {
		if project == wsB {
			return []string{pluginDirB}
		}
		return nil
	})

	// 模拟桌面端当前活动项目切到 B：全局 store 的工作区与插件目录都指向 B。
	mgr.SetWorkspacePath(wsB)
	mgr.Store().SetPluginAgentDirs([]string{pluginDirB})
	mgr.Reload()

	listA := mgr.FormatAgentListingFor(wsA, wsA)
	if strings.Contains(listA, "b-workspace") || strings.Contains(listA, "b-plugin") {
		t.Fatalf("project A listing leaked the active project B's agents:\n%s", listA)
	}
	if !strings.Contains(listA, "a-workspace") {
		t.Fatalf("project A listing lost its own workspace agent:\n%s", listA)
	}
	for _, typ := range []SubagentType{"b-workspace", "b-plugin"} {
		if _, err := mgr.Spawn(context.Background(), SpawnOptions{
			Description: "B", Prompt: "hi", SubagentType: typ,
			WorkspacePath: wsA, ProjectRoot: wsA,
		}); err == nil || !strings.Contains(err.Error(), "unknown subagent type") {
			t.Fatalf("project A must not spawn %q from project B, got: %v", typ, err)
		}
	}
}
