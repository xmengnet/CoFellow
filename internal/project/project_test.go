package project

import (
	"path/filepath"
	"testing"

	"zcode-go/internal/config"
)

func TestProjectStore_Lifecycle(t *testing.T) {
	tmpDir := t.TempDir()
	config.SetCustomAppHome(tmpDir)
	defer config.SetCustomAppHome("")

	store := NewStore()

	// 1. 列表初始为空
	list, err := store.ListProjects()
	if err != nil {
		t.Fatalf("ListProjects failed: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("expected empty project list, got %d", len(list))
	}

	// 2. 创建新项目
	item := &ProjectItem{
		Name: "Test Project A",
		Path: filepath.Join(tmpDir, "repo-a"),
		Execution: &ProjectExecution{
			ProviderID:     "deepseek",
			ModelID:        "deepseek-chat",
			ReasoningLevel: "low",
		},
	}
	if err := store.CreateProject(item); err != nil {
		t.Fatalf("CreateProject failed: %v", err)
	}
	if item.ID == "" {
		t.Fatalf("expected non-empty project ID")
	}

	// 3. 查询单项目
	got, err := store.GetProject(item.ID)
	if err != nil {
		t.Fatalf("GetProject failed: %v", err)
	}
	if got.Name != "Test Project A" || got.Execution == nil || got.Execution.ModelID != "deepseek-chat" {
		t.Fatalf("unexpected project content: %+v", got)
	}

	// 4. 更新项目
	got.Name = "Renamed Project"
	got.Pinned = true
	if err := store.UpdateProject(got); err != nil {
		t.Fatalf("UpdateProject failed: %v", err)
	}

	// 5. 校验列表排序与更新
	listAfter, err := store.ListProjects()
	if err != nil {
		t.Fatalf("ListProjects after update failed: %v", err)
	}
	if len(listAfter) != 1 || !listAfter[0].Pinned || listAfter[0].Name != "Renamed Project" {
		t.Fatalf("unexpected updated project list: %+v", listAfter)
	}

	// 6. 删除项目
	if err := store.DeleteProject(item.ID); err != nil {
		t.Fatalf("DeleteProject failed: %v", err)
	}
	if _, err := store.GetProject(item.ID); err == nil {
		t.Fatalf("expected error getting deleted project")
	}
}
