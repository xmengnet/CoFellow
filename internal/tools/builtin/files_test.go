package builtin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuiltinFiles_WriteReadEditFlow(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "zcode-builtin-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	ctx := context.Background()
	filePath := filepath.Join(tmpDir, "sub", "hello.txt")

	// 1. Write 测试
	writeTool := &WriteTool{}
	writeInput, _ := json.Marshal(WriteInput{
		FilePath: filePath,
		Content:  "Line 1: Hello World\nLine 2: Repeated Pattern\nLine 3: Repeated Pattern\nLine 4: End",
	})
	res, err := writeTool.Execute(ctx, writeInput)
	if err != nil {
		t.Fatalf("Write failed: %v", err)
	}
	if !strings.Contains(res, "successfully written") {
		t.Fatalf("unexpected write result: %s", res)
	}

	// 2. Read 测试 (读取行号、分页)
	readTool := &ReadTool{}
	readInput, _ := json.Marshal(ReadInput{
		FilePath: filePath,
		Offset:   2,
		Limit:    2,
	})
	readRes, err := readTool.Execute(ctx, readInput)
	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	if !strings.Contains(readRes, "Line 2: Repeated Pattern") || !strings.Contains(readRes, "Line 3: Repeated Pattern") {
		t.Fatalf("Read paging failed: %s", readRes)
	}
	if strings.Contains(readRes, "Line 1") || strings.Contains(readRes, "Line 4") {
		t.Fatalf("Read offset/limit violated: %s", readRes)
	}

	// 3. Edit 测试: 替换唯一出现的字符串 (正常路径)
	editTool := &EditTool{}
	editInput1, _ := json.Marshal(EditInput{
		FilePath:  filePath,
		OldString: "Line 1: Hello World",
		NewString: "Line 1: Hello ZCode Go",
	})
	if _, err := editTool.Execute(ctx, editInput1); err != nil {
		t.Fatalf("Edit failed on unique string: %v", err)
	}

	// 4. Edit 测试: 目标字符串不存在 (必须报错)
	editInputNotFound, _ := json.Marshal(EditInput{
		FilePath:  filePath,
		OldString: "ThisDoesNotExit",
		NewString: "SomethingElse",
	})
	if _, err := editTool.Execute(ctx, editInputNotFound); err == nil {
		t.Fatalf("expected error when old_string not found")
	}

	// 5. Edit 测试: 目标字符串多次出现且未开启 replace_all (铁律：必须报错拒绝对齐 ZCode 行为)
	editInputMultiple, _ := json.Marshal(EditInput{
		FilePath:  filePath,
		OldString: "Repeated Pattern",
		NewString: "New Pattern",
	})
	if _, err := editTool.Execute(ctx, editInputMultiple); err == nil {
		t.Fatalf("expected error when old_string appears multiple times without replace_all")
	}

	// 6. Edit 测试: 开启 replace_all 成功替换多处
	editInputReplaceAll, _ := json.Marshal(EditInput{
		FilePath:   filePath,
		OldString:  "Repeated Pattern",
		NewString:  "Unique Pattern",
		ReplaceAll: true,
	})
	if _, err := editTool.Execute(ctx, editInputReplaceAll); err != nil {
		t.Fatalf("Edit failed with replace_all=true: %v", err)
	}

	// 验证最终内容
	finalRead, _ := readTool.Execute(ctx, []byte(`{"file_path":"`+filePath+`"}`))
	if !strings.Contains(finalRead, "Line 1: Hello ZCode Go") {
		t.Fatalf("unexpected content after edits: %s", finalRead)
	}
	if strings.Contains(finalRead, "Repeated Pattern") {
		t.Fatalf("old pattern still exists: %s", finalRead)
	}
}
