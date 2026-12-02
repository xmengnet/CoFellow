package buddy

import (
	"strings"
	"testing"
)

// TestBuildPrompt_AssistantNotCodingAgent 钉住伙伴的角色定位。
//
// 为什么需要测试守提示词：这段文本是产品行为的唯一约束。历史上它曾写着
// 「查资料、读几个文件，就在当前对话里做完」，直接导致伙伴每问一个问题
// 都先调研一大圈，把它长期存活的上下文塞满工具输出——而那些输出每轮都会
// 被重发。规则被改回去时，这个测试会失败。
func TestBuildPrompt_AssistantNotCodingAgent(t *testing.T) {
	stable, _ := BuildPrompt(PromptInput{DisplayName: "小满"})

	mustContain := []string{
		"你是助手，不是编码代理",
		// 上下文成本必须被明确说出来，否则模型不会知道「留着这些输出」有代价。
		"每轮都会被重发",
		// 派活是默认路径，不是例外。
		"事实性调研交给任务",
		// 上限必须可判定：1~2 个文件是明确的边界，模糊表述会被解释成任意宽度。
		"1~2 个文件",
		"超过就派活",
	}
	for _, want := range mustContain {
		if !strings.Contains(stable, want) {
			t.Errorf("伙伴提示词缺少关键约束 %q", want)
		}
	}

	// 旧的「鼓励自己查」表述必须消失：它正是上下文爆炸的来源。
	forbidden := []string{
		"回答、查资料、读几个文件",
		"就在当前对话里做完",
	}
	for _, bad := range forbidden {
		if strings.Contains(stable, bad) {
			t.Errorf("伙伴提示词仍包含旧的鼓励自查表述 %q", bad)
		}
	}
}

// TestBuildPrompt_KeepsDelegationContract 确保改造没有破坏派活的既有契约。
func TestBuildPrompt_KeepsDelegationContract(t *testing.T) {
	stable, _ := BuildPrompt(PromptInput{DisplayName: "小满"})
	for _, want := range []string{
		"SendToSession",
		"TargetSessionID",
		"ProjectPath",
		"ReportToBuddy",
	} {
		if !strings.Contains(stable, want) {
			t.Errorf("派活契约被破坏，缺少 %q", want)
		}
	}
}
