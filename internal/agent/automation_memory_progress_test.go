package agent

// automation_memory_progress_test.go：整理过程必须可见。
//
// 用户反馈「没看到输出，结束后才有输出」。原因是报告只在终态追加一次，
// 中间过程（扫了几个会话、合并跑没跑、失败在哪）全程静默。一个要跑几分钟
// 的后台任务如果是黑盒，用户只能靠「记忆条数变没变」猜它干了什么。

import (
	"strings"
	"testing"
)

func TestMemoryMaintenanceProgress_ReportsEachStage(t *testing.T) {
	var got []string
	emit := func(stage, detail string) {
		got = append(got, stage+": "+detail)
	}

	// 三个关键阶段都应当有可读的进度。
	emitMaintenanceProgress(emit, "scan", "开始扫描最近会话")
	emitMaintenanceProgress(emit, "extract", "已完成 3/5 个会话")
	emitMaintenanceProgress(emit, "consolidate", "索引 213 行，开始合并")

	if len(got) != 3 {
		t.Fatalf("want 3 progress events, got %d: %v", len(got), got)
	}
	for i, want := range []string{"scan", "extract", "consolidate"} {
		if !strings.HasPrefix(got[i], want) {
			t.Errorf("event %d: stage = %q, want prefix %q", i, got[i], want)
		}
	}
}

// emit 为 nil 时不能 panic：进度是尽力而为的。
func TestEmitMaintenanceProgress_NilEmitterIsSafe(t *testing.T) {
	emitMaintenanceProgress(nil, "scan", "x")
}
