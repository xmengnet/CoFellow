package automation

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestOffPeak_QueueAndRun(t *testing.T) {
	q := NewOffPeakQueue()

	task, pos := q.Enqueue("Clean unused code", "find and remove dead code", "guarded")
	if pos != 1 {
		t.Errorf("expected position 1, got %d", pos)
	}
	if task.Status != OffPeakQueued {
		t.Errorf("expected status queued, got %v", task.Status)
	}

	executed := false
	runner := func(ctx context.Context, prompt string) (string, error) {
		executed = true
		return "Removed 12 unused functions", nil
	}

	finished, err := q.RunNext(context.Background(), runner)
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if !executed || finished.Status != OffPeakCompleted {
		t.Errorf("expected completed task, got %v", finished.Status)
	}
	if finished.Output != "Removed 12 unused functions" {
		t.Errorf("unexpected output: %s", finished.Output)
	}
}

func TestOffPeak_ToolsExecution(t *testing.T) {
	q := NewOffPeakQueue()
	createTool := NewOffPeakCreateTool(q)
	listTool := NewOffPeakListTool(q)

	createInput, _ := json.Marshal(OffPeakCreateInput{
		Title:  "Heavy indexing",
		Prompt: "index all symbols",
	})

	outCreate, err := createTool.Execute(context.Background(), createInput)
	if err != nil {
		t.Fatalf("OffPeakCreate failed: %v", err)
	}
	if !strings.Contains(outCreate, "successfully queued") {
		t.Errorf("unexpected create output: %s", outCreate)
	}

	outList, err := listTool.Execute(context.Background(), nil)
	if err != nil {
		t.Fatalf("OffPeakList failed: %v", err)
	}
	if !strings.Contains(outList, "Heavy indexing") || !strings.Contains(outList, "queued") {
		t.Errorf("unexpected list output: %s", outList)
	}
}
