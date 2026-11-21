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
		{
			name:          "rm -rf / 的引号变体仍按根目录拦截",
			cmd:           `rm -rf "/"`,
			expectedLevel: SafetyStrictDeny,
		},
		{
			name:          "rm -rf /./ 路径清洗后仍是根",
			cmd:           "rm -rf /./",
			expectedLevel: SafetyStrictDeny,
		},
		{
			name:          "rm 清理普通目录只确认不硬拒 (回归: 宽松子串误伤 rm -rf /var/tmp)",
			cmd:           "rm -rf /var/tmp/cache",
			expectedLevel: SafetyNeedConfirm,
		},
		{
			name:          "dd 文件压测只确认不硬拒 (回归: dd if= 宽松匹配误伤)",
			cmd:           "dd if=/dev/zero of=./test.bin bs=1M count=10",
			expectedLevel: SafetyNeedConfirm,
		},
		{
			name:          "dd 整盘备份到镜像只确认不硬拒",
			cmd:           "dd if=/dev/sda of=./backup.img",
			expectedLevel: SafetyNeedConfirm,
		},
		{
			name:          "dd 写穿裸块设备硬拒",
			cmd:           "dd if=/dev/zero of=/dev/sda",
			expectedLevel: SafetyStrictDeny,
		},
		{
			name:          "mkfs 文件镜像只确认不硬拒 (回归: mkfs 宽松匹配误伤)",
			cmd:           "mkfs.ext4 ./disk.img",
			expectedLevel: SafetyNeedConfirm,
		},
		{
			name:          "mkfs 格式化裸块设备硬拒",
			cmd:           "mkfs.ext4 /dev/sda1",
			expectedLevel: SafetyStrictDeny,
		},
		{
			name:          "重定向写穿 sda 之外的裸盘同样硬拒",
			cmd:           "cat image.iso > /dev/sdb",
			expectedLevel: SafetyStrictDeny,
		},
		{
			name:          "命令里出现裸盘字样但不是重定向目标不硬拒",
			cmd:           "echo 'do not write > /dev/sda'",
			expectedLevel: SafetyReadOnlySafe,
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
