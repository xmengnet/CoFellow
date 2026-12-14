package session

import (
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

func msg(role types.RoleType, text string) types.ModelMessage {
	return types.ModelMessage{
		ID:        "msg_" + text,
		Role:      role,
		Content:   types.NewTextContent(text),
		CreatedAt: time.Now(),
	}
}

func TestProjectActiveContextFallsBackToTranscript(t *testing.T) {
	sess := &Session{Messages: []types.ModelMessage{
		msg(types.RoleUser, "q1"),
		msg(types.RoleAssistant, "a1"),
	}}
	got := ProjectActiveContext(sess)
	if len(got) != 2 || got[0].Content.Text != "q1" {
		t.Fatalf("expected transcript fallback, got %+v", got)
	}
	// 返回值必须是副本：调用方 append 不应污染会话。
	got = append(got, msg(types.RoleUser, "extra"))
	if len(sess.Messages) != 2 {
		t.Fatalf("projection aliased transcript: %d", len(sess.Messages))
	}
}

func TestRebuildActiveContextKeepsTranscript(t *testing.T) {
	sess := &Session{Messages: []types.ModelMessage{
		msg(types.RoleUser, "old-q"),
		msg(types.RoleAssistant, "old-a"),
		msg(types.RoleUser, "recent-q"),
		msg(types.RoleAssistant, "recent-a"),
	}}
	sess.CompactBoundary = &types.CompactBoundary{
		ID:              "cmp_1",
		Summary:         "Summary of earlier work",
		CoverFromID:     "msg_old-q",
		CoverToID:       "msg_old-a",
		PreservedFromID: "msg_recent-q",
		Trigger:         "auto",
	}
	RebuildActiveContext(sess)

	if len(sess.Messages) != 4 {
		t.Fatalf("compaction must not delete transcript, got %d", len(sess.Messages))
	}
	if len(sess.ActiveContext) != 3 {
		t.Fatalf("expected summary + 2 preserved, got %d", len(sess.ActiveContext))
	}
	if sess.ActiveContext[0].Role != types.RoleSystem ||
		!strings.Contains(sess.ActiveContext[0].Content.Text, "Summary of earlier work") {
		t.Fatalf("summary must be a system message, got %+v", sess.ActiveContext[0])
	}
	if sess.ActiveContext[1].Content.Text != "recent-q" {
		t.Fatalf("preserved tail mismatch: %+v", sess.ActiveContext[1])
	}
}

func TestRebuildActiveContextRestoresPlanReference(t *testing.T) {
	sess := &Session{Messages: []types.ModelMessage{
		msg(types.RoleUser, "old-q"),
		msg(types.RoleAssistant, "old-a"),
		msg(types.RoleUser, "recent-q"),
		msg(types.RoleAssistant, "recent-a"),
	}}
	reference := "A plan file exists from plan mode at: /p/.cofellow/plans/plan-sess_1.md\n\nPlan contents:\n\n1. Continue"
	sess.CompactBoundary = &types.CompactBoundary{
		ID:                "cmp_1",
		Summary:           "Summary of earlier work",
		CoverFromID:       "msg_old-q",
		CoverToID:         "msg_old-a",
		PreservedFromID:   "msg_recent-q",
		Trigger:           "auto",
		PlanFileReference: reference,
	}
	RebuildActiveContext(sess)

	if len(sess.ActiveContext) != 4 {
		t.Fatalf("expected summary + plan reference + 2 preserved, got %d", len(sess.ActiveContext))
	}
	ref := sess.ActiveContext[1]
	if !ref.Synthetic || ref.Role != types.RoleUser || ref.Content.Text != reference {
		t.Fatalf("plan reference not restored as synthetic user note: %+v", ref)
	}
	if sess.ActiveContext[2].Content.Text != "recent-q" || sess.ActiveContext[3].Content.Text != "recent-a" {
		t.Fatalf("preserved tail must follow the plan reference: %+v", sess.ActiveContext[2:])
	}
}

func TestInvalidateCompactionAfterTruncate(t *testing.T) {
	sess := &Session{
		Messages: []types.ModelMessage{
			msg(types.RoleUser, "q1"),
			msg(types.RoleAssistant, "a1"),
			msg(types.RoleUser, "q2"),
		},
		CompactBoundary: &types.CompactBoundary{
			Summary:         "stale",
			CoverFromID:     "msg_q1",
			CoverToID:       "msg_q1",
			PreservedFromID: "msg_a1",
		},
		ActiveContext: []types.ModelMessage{msg(types.RoleSystem, "stale")},
	}
	InvalidateCompaction(sess)
	if sess.CompactBoundary != nil || len(sess.ActiveContext) != 0 {
		t.Fatalf("compaction state should be cleared: %+v / %d", sess.CompactBoundary, len(sess.ActiveContext))
	}
	if len(sess.Messages) != 3 {
		t.Fatalf("invalidate must not touch transcript")
	}
}

func TestNormalizeCompactionDropsOutOfRangeBoundary(t *testing.T) {
	sess := &Session{
		Messages: []types.ModelMessage{msg(types.RoleUser, "q")},
		CompactBoundary: &types.CompactBoundary{
			Summary:         "bad",
			CoverFromID:     "msg_q",
			CoverToID:       "msg_missing",
			PreservedFromID: "msg_missing",
		},
	}
	NormalizeCompaction(sess)
	if sess.CompactBoundary != nil {
		t.Fatalf("out-of-range boundary should be dropped")
	}
	if len(sess.ActiveContext) != 0 {
		t.Fatalf("projection should be empty after invalidate")
	}
}
