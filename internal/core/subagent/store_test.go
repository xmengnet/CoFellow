package subagent

import (
	"liyp.cc/cofellow/internal/config"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMarkdownParseAndSerialize(t *testing.T) {
	raw := `---
name: "reviewer"
description: "代码审查专家"
color: "purple"
model: "openai/gpt-4o"
thoughtLevel: "high"
tools:
  - read
  - diff
disallowedTools:
  - bash
maxTurns: 12
injectAgentsMd: true
---
你是一名专注代码质量与安全漏洞的审查员。
`
	spec, err := ParseSubagentMarkdown(raw, "/fake/path/reviewer.md", ScopeUser)
	if err != nil {
		t.Fatalf("failed to parse markdown: %v", err)
	}

	if spec.Name != "reviewer" {
		t.Errorf("expected Name 'reviewer', got %q", spec.Name)
	}
	if spec.Description != "代码审查专家" {
		t.Errorf("expected Description '代码审查专家', got %q", spec.Description)
	}
	if spec.Color != "purple" {
		t.Errorf("expected Color 'purple', got %q", spec.Color)
	}
	if spec.MaxSteps != 12 {
		t.Errorf("expected MaxSteps 12, got %d", spec.MaxSteps)
	}
	if !spec.ShouldInjectAgentsMd() {
		t.Errorf("expected ShouldInjectAgentsMd true")
	}
	if spec.ModelSelection == nil || spec.ModelSelection.ProviderID != "openai" || spec.ModelSelection.ModelID != "gpt-4o" || spec.ModelSelection.Reasoning != "high" {
		t.Errorf("unexpected model selection: %+v", spec.ModelSelection)
	}
	if len(spec.AllowedTools) != 2 || spec.AllowedTools[0] != "read" {
		t.Errorf("unexpected allowed tools: %v", spec.AllowedTools)
	}
	if len(spec.DisallowedTools) != 1 || spec.DisallowedTools[0] != "bash" {
		t.Errorf("unexpected disallowed tools: %v", spec.DisallowedTools)
	}
	if !strings.Contains(spec.SystemPrompt, "审查员") {
		t.Errorf("unexpected system prompt: %q", spec.SystemPrompt)
	}

	// 序列化复原验证
	data, err := SerializeSubagentMarkdown(*spec)
	if err != nil {
		t.Fatalf("failed to serialize markdown: %v", err)
	}
	reParsed, err := ParseSubagentMarkdown(string(data), "/fake/path/reviewer.md", ScopeUser)
	if err != nil {
		t.Fatalf("failed to re-parse serialized markdown: %v", err)
	}
	if reParsed.Name != spec.Name || reParsed.Description != spec.Description || reParsed.MaxSteps != spec.MaxSteps {
		t.Errorf("roundtrip mismatch: got %+v, want %+v", reParsed, spec)
	}
}

func TestValidateAgentName(t *testing.T) {
	if err := ValidateAgentName("general-purpose"); err == nil {
		t.Error("expected error for reserved name 'general-purpose'")
	}
	if err := ValidateAgentName("explore"); err == nil {
		t.Error("expected error for reserved name 'explore'")
	}
	if err := ValidateAgentName("a"); err == nil {
		t.Error("expected error for short name")
	}
	if err := ValidateAgentName("invalid name with spaces"); err == nil {
		t.Error("expected error for spaces in name")
	}
	if err := ValidateAgentName("valid-name_123"); err != nil {
		t.Errorf("expected valid-name_123 to be valid, got: %v", err)
	}
}

func TestStoreCRUDAndState(t *testing.T) {
	tempHome := t.TempDir()
	tempWs := t.TempDir()

	prev := config.AppHome()
	config.SetCustomAppHome(tempHome)
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	store := NewStore(tempHome, tempWs)

	// 初始加载：只有内置规格
	specs, err := store.LoadAll()
	if err != nil {
		t.Fatalf("failed to load specs: %v", err)
	}
	if len(specs) != 3 {
		t.Fatalf("expected 3 builtin specs, got %d", len(specs))
	}

	// 新建用户自定义 Agent
	customSpec := SubagentSpec{
		Name:         "doc-writer",
		Description:  "负责编写高质量技术文档",
		SystemPrompt: "你是一个文档编写助手。",
		Color:        "blue",
		AllowedTools: []string{"read", "write"},
		MaxSteps:     10,
	}
	if err := store.CreateUserAgent(customSpec); err != nil {
		t.Fatalf("failed to create user agent: %v", err)
	}

	// 验证同名冲突
	if err := store.CreateUserAgent(customSpec); err == nil {
		t.Error("expected error when creating duplicate agent")
	}

	// 再次加载验证
	specs, err = store.LoadAll()
	if err != nil {
		t.Fatalf("failed to reload specs: %v", err)
	}
	if len(specs) != 4 {
		t.Fatalf("expected 4 specs after creation, got %d", len(specs))
	}
	var found *SubagentSpec
	for _, s := range specs {
		if s.Name == "doc-writer" {
			found = &s
			break
		}
	}
	if found == nil {
		t.Fatalf("doc-writer spec not found")
	}
	if found.Scope != ScopeUser || !found.Enabled || found.Color != "blue" {
		t.Errorf("unexpected doc-writer spec: %+v", found)
	}

	// 停用 Agent 并持久化
	if err := store.SetAgentEnabled(found.ID, false); err != nil {
		t.Fatalf("failed to set agent disabled: %v", err)
	}
	specs, err = store.LoadAll()
	if err != nil {
		t.Fatalf("failed to reload specs: %v", err)
	}
	for _, s := range specs {
		if s.Name == "doc-writer" {
			if s.Enabled {
				t.Errorf("expected doc-writer to be disabled")
			}
			break
		}
	}

	// 恢复启用
	if err := store.SetAgentEnabled(found.ID, true); err != nil {
		t.Fatalf("failed to re-enable agent: %v", err)
	}

	// 内置模型覆盖持久化
	if err := store.SetBuiltInModelOverride("general-purpose", ModelSelection{
		ProviderID: "openai",
		ModelID:    "o3-mini",
		Reasoning:  "high",
	}); err != nil {
		t.Fatalf("failed to set model override: %v", err)
	}
	specs, _ = store.LoadAll()
	for _, s := range specs {
		if s.Type == TypeGeneralPurpose {
			if s.ModelSelection == nil || s.ModelSelection.ModelID != "o3-mini" {
				t.Errorf("expected model override o3-mini, got %+v", s.ModelSelection)
			}
		}
	}

	// 在工作区写入一个 agent 验证发现
	wsAgentDir := filepath.Join(tempWs, ".zcode", "agents")
	if err := os.MkdirAll(wsAgentDir, 0755); err != nil {
		t.Fatalf("failed to create ws agent dir: %v", err)
	}
	wsFile := filepath.Join(wsAgentDir, "ws-tester.md")
	wsContent := `---
name: "ws-tester"
description: "工作区专用测试者"
---
你只在当前工作区运行测试。
`
	if err := os.WriteFile(wsFile, []byte(wsContent), 0644); err != nil {
		t.Fatalf("failed to write ws agent: %v", err)
	}

	specs, _ = store.LoadAll()
	if len(specs) != 5 {
		t.Errorf("expected 5 specs including workspace agent, got %d", len(specs))
	}

	// 删除用户 Agent
	if err := store.DeleteUserAgent("doc-writer"); err != nil {
		t.Fatalf("failed to delete user agent: %v", err)
	}
	specs, _ = store.LoadAll()
	if len(specs) != 4 {
		t.Errorf("expected 4 specs after deletion, got %d", len(specs))
	}
}

// TestStore_LoadAll_BuiltinSearchTools 锁定内置搜索类子智能体的工具面。
//
// 原版 ZCode 的 Explore 具备 Glob/Grep/Bash（只读命令）等检索能力；
// 这里防止回归成只有 read/diff、导致探索类子智能体无法列目录或搜索。
func TestStore_LoadAll_BuiltinSearchTools(t *testing.T) {
	tempHome := t.TempDir()
	tempWs := t.TempDir()
	store := NewStore(tempHome, tempWs)

	specs, err := store.LoadAll()
	if err != nil {
		t.Fatalf("failed to load specs: %v", err)
	}

	byName := make(map[string]SubagentSpec, len(specs))
	for _, s := range specs {
		byName[s.Name] = s
	}

	for _, name := range []string{"explore", "code-search"} {
		spec, ok := byName[name]
		if !ok {
			t.Fatalf("builtin spec %q not found", name)
		}
		allowed := make(map[string]bool, len(spec.AllowedTools))
		for _, tool := range spec.AllowedTools {
			allowed[tool] = true
		}
		for _, want := range []string{"read", "glob", "grep", "bash"} {
			if !allowed[want] {
				t.Errorf("%s should allow %q, got %v", name, want, spec.AllowedTools)
			}
		}
		for _, forbidden := range []string{"write", "edit"} {
			if allowed[forbidden] {
				t.Errorf("%s must not allow %q, got %v", name, forbidden, spec.AllowedTools)
			}
		}
	}
}
