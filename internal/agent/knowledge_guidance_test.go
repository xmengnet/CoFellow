package agent

import (
	"strings"
	"testing"
)

// TestRuntime_KnowledgeGuidanceForSession_EmptyScope: 会话没启用任何知识库时
// 返回空串，loop 据此跳过注入。
func TestRuntime_KnowledgeGuidanceForSession_EmptyScope(t *testing.T) {
	r := &Runtime{knowledgeScope: func(string) []string { return nil }}
	if got := r.knowledgeGuidanceForSession("s1"); got != "" {
		t.Fatalf("empty scope guidance = %q, want empty", got)
	}
}

// TestRuntime_KnowledgeGuidanceForSession_FallbackWithoutNames: 启用了库但拿不到
// 库名（Knowledge 未装配）时，仍要给出去掉库名的通用引导：先 kb_search 再回答、
// 用 [cite:片段ID] 标注出处。
func TestRuntime_KnowledgeGuidanceForSession_FallbackWithoutNames(t *testing.T) {
	r := &Runtime{knowledgeScope: func(id string) []string {
		if id != "s1" {
			t.Fatalf("scope called with %q, want s1", id)
		}
		return []string{"kb_1"}
	}}
	got := r.knowledgeGuidanceForSession("s1")
	if got == "" {
		t.Fatal("non-empty scope should produce guidance")
	}
	if !strings.Contains(got, "kb_search") || !strings.Contains(got, "[cite:") {
		t.Fatalf("guidance should instruct kb_search + cite: %q", got)
	}
}
