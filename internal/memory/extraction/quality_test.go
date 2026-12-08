package extraction

// quality_test.go：提炼质量闸门。
//
// 为什么要 Go 侧硬拦而不是只靠提示词：提示词里的「不要记进度日志」太软。
// 实测本仓库 126 条记忆里 project 仍占 82 条，其中 21 条描述以日期开头
// （「2026-12-01 完成 X」）—— 典型的逐次开发日志。模型看见「今天做了 A」
// 就会想记一笔，光靠劝阻压不住。
//
// 闸门故意保守：只拦「明显不是耐久事实」的形态，宁可漏拦也不误杀。

import (
	"testing"

	"liyp.cc/cofellow/internal/memory/store"
)

func TestLooksLikeProgressLog(t *testing.T) {
	logs := []string{
		"2026-12-01 完成记忆系统分批改造",
		"2026-11-30 落地 Composer 触发符",
		"今天修复了工具输出滚动问题",
		"本次会话新增了 3 个测试",
		"已完成：索引压缩改为先压缩描述",
		"刚刚把 dream 接上轮次终态",
	}
	for _, s := range logs {
		if !looksLikeProgressLog(s) {
			t.Errorf("should be treated as progress log: %q", s)
		}
	}

	durable := []string{
		"用户偏好纯 Go 实现，拒绝 CGO",
		"提交信息用 type(scope): 中文标题",
		"记忆索引上限 200 行 / 25KB，超限需压缩而非丢弃",
		"伙伴记忆按 workspace 哈希分桶",
	}
	for _, s := range durable {
		if looksLikeProgressLog(s) {
			t.Errorf("must NOT be treated as progress log: %q", s)
		}
	}
}

// project 类里明显是进度日志的条目应当被拦下；
// user / feedback 永不按这个规则拦（偏好与纠偏本身就是耐久事实）。
func TestShouldSkipEntry(t *testing.T) {
	if !shouldSkipEntry(&store.MemoryEntry{
		Type:        store.TypeProject,
		Description: "2026-12-01 完成记忆系统分批改造",
		Content:     "本轮完成了整理的分批改造。",
	}) {
		t.Error("date-prefixed project entry should be skipped")
	}

	if shouldSkipEntry(&store.MemoryEntry{
		Type:        store.TypeUser,
		Description: "2026-12-01 用户说以后都用中文",
	}) {
		t.Error("user entries must never be skipped by the progress-log rule")
	}

	if shouldSkipEntry(&store.MemoryEntry{
		Type:        store.TypeFeedback,
		Description: "今天纠正：不要用 emoji",
	}) {
		t.Error("feedback entries must never be skipped by the progress-log rule")
	}
}

// 正文里有实质约束的 project 条目要保留，哪怕标题带日期。
func TestShouldSkipEntry_KeepsDurableConstraint(t *testing.T) {
	entry := &store.MemoryEntry{
		Type:        store.TypeProject,
		Description: "2026-12-01 确立：索引超限必须压缩描述而不是丢指针",
		Content:     "为什么：丢指针会让模型完全看不见那条记忆。",
	}
	if shouldSkipEntry(entry) {
		t.Error("entry carrying a durable constraint must not be skipped")
	}
}

// 闸门必须真的接在写入路径上：只实现不接线等于没做。
func TestApplyExtraction_FiltersProgressLogs(t *testing.T) {
	st := newTestStore(t)
	apply := newApplier(st)

	stats, err := apply.Apply(t.Context(), &extractionResult{
		Add: []*store.MemoryEntry{
			{
				Name: "progress-log", Type: store.TypeProject,
				Description: "2026-12-01 完成记忆系统分批改造",
				Content:     "本轮完成了整理的分批改造。",
			},
			{
				Name: "real-constraint", Type: store.TypeProject,
				Description: "索引超限必须先压缩描述再考虑丢弃",
				Content:     "为什么：丢指针会让模型完全看不见那条记忆。",
			},
		},
	})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if stats.Filtered != 1 {
		t.Fatalf("want 1 filtered, got %+v", stats)
	}
	if stats.Created != 1 {
		t.Fatalf("want 1 created, got %+v", stats)
	}
	if _, err := st.LoadMemory("progress-log.md"); err == nil {
		t.Fatal("progress log should not have been written")
	}
	if _, err := st.LoadMemory("real-constraint.md"); err != nil {
		t.Fatalf("durable constraint must be kept: %v", err)
	}
}
