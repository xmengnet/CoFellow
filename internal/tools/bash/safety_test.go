package bash

import (
	"testing"
)

func TestAnalyzeCommandSafety(t *testing.T) {
	tests := []struct {
		name          string
		cmd           string
		expectedLevel SafetyLevel
	}{
		{
			name:          "纯只读命令 ls",
			cmd:           "ls -la /tmp",
			expectedLevel: SafetyReadOnlySafe,
		},
		{
			name:          "只读管道 cat | grep",
			cmd:           "cat foo.txt | grep 'keyword' | wc -l",
			expectedLevel: SafetyReadOnlySafe,
		},
		{
			name:          "git 只读 status",
			cmd:           "git status --porcelain",
			expectedLevel: SafetyReadOnlySafe,
		},
		{
			name:          "git 只读 diff",
			cmd:           "git diff HEAD~1",
			expectedLevel: SafetyReadOnlySafe,
		},
		{
			name:          "重定向写输出 >",
			cmd:           "ls > list.txt",
			expectedLevel: SafetyNeedConfirm,
		},
		{
			name:          "追加重定向 >>",
			cmd:           "cat a.txt >> b.txt",
			expectedLevel: SafetyNeedConfirm,
		},
		{
			name:          "git 状态变更 commit",
			cmd:           "git commit -m 'fix'",
			expectedLevel: SafetyNeedConfirm,
		},
		{
			name:          "未知写命令 rm",
			cmd:           "rm some_file.go",
			expectedLevel: SafetyNeedConfirm,
		},
		{
			name:          "黑名单高危命令 rm -rf /",
			cmd:           "rm -rf /",
			expectedLevel: SafetyStrictDeny,
		},
		{
			name:          "黑名单 fork 炸弹",
			cmd:           ":(){ :|:& };:",
			expectedLevel: SafetyStrictDeny,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			level, reason := AnalyzeCommandSafety(tc.cmd)
			if level != tc.expectedLevel {
				t.Fatalf("for command %q: expected level %v, got %v (reason: %s)", tc.cmd, tc.expectedLevel, level, reason)
			}
		})
	}
}
