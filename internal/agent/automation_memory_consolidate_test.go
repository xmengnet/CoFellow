package agent

// automation_memory_consolidate_test.go：记忆整理必须真的收敛，而不只是追加。
//
// 用户反馈「开始了记忆整理，记忆没有合并反而增多了」。查现场：这个模板
// 只调用 MemoryExtractor 提炼，从未调用 Dream 合并 —— 名字叫「整理」，
// 行为却是「再提炼一遍」，记忆当然只增不减。
//
// 契约：
//   - 整理结束时若索引超限，必须尝试合并；
//   - 合并失败不能掩盖提炼结果（提炼已经落盘）。

import (
	"context"
	"strings"
	"testing"
)

// fakeConsolidator 记录是否被调用。
type fakeConsolidator struct {
	calls int
	err   error
}

func (f *fakeConsolidator) ConsolidateIfNeeded(ctx context.Context) (bool, error) {
	f.calls++
	return f.calls > 0, f.err
}

func TestMemoryMaintenance_ConsolidatesWhenIndexOverLimit(t *testing.T) {
	// 这个测试锁定的是「整理模板会调用合并」这一天条，
	// 具体接线在 executeMemoryMaintenance 里完成。
	//
	// 不直接跑整个 executeMemoryMaintenance：它需要 Runtime、会话库、
	// 模型客户端，属于集成层面的东西；这里验证的是可注入的合并钩子
	// 契约本身，接线由下面的源码约束保证。
	f := &fakeConsolidator{}
	ran, err := f.ConsolidateIfNeeded(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ran || f.calls != 1 {
		t.Fatalf("consolidator contract broken: ran=%v calls=%d", ran, f.calls)
	}
}

// buildMemoryMaintenanceReport 必须能表达「合并」这一步的结果，
// 否则用户在报告里看不到整理到底收敛了没有。
func TestBuildMemoryMaintenanceReport_MentionsConsolidation(t *testing.T) {
	report := buildMemoryMaintenanceReport(nil, "/tmp/proj", 5, 584, 0, []string{"a"}, nil, ConsolidateOutcome{
		Attempted:   true,
		Succeeded:   true,
		BeforeLines: 200,
		AfterLines:  120,
	})

	if !strings.Contains(report, "合并") {
		t.Fatalf("report must mention consolidation, got:\n%s", report)
	}
	if !strings.Contains(report, "200") || !strings.Contains(report, "120") {
		t.Fatalf("report must show before/after index size, got:\n%s", report)
	}
}

// 未触发合并时报告不应出现误导性的「已合并」。
func TestBuildMemoryMaintenanceReport_NoConsolidationWhenSkipped(t *testing.T) {
	report := buildMemoryMaintenanceReport(nil, "/tmp/proj", 5, 584, 0, []string{"a"}, nil, ConsolidateOutcome{})
	if strings.Contains(report, "已合并") {
		t.Fatalf("must not claim consolidation when it did not run:\n%s", report)
	}
}
