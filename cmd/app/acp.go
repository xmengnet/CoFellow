package main

import (
	"liyp.cc/cofellow/internal/acp/host"
)

// runACPSubcommand 是 `cofellow acp`：桌面端二进制也提供 ACP 入口。
//
// 为什么桌面端也要有：装了 CoFellow 的用户不该为了在编辑器里用而再装一个
// CLI。两个入口共用 internal/acp/host，行为完全一致。
//
// 注意：这个分支必须在单实例锁之前处理——ACP 是「每个编辑器窗口一个子进程」，
// 抢 GUI 的单实例锁会让第二个窗口的 Agent 直接退出。
// acpSubcommandArgs 判断命令行是否在请求 ACP 子命令，返回其后的参数。
//
// 单独抽出来是为了可测：这个判断必须发生在单实例锁之前，而 main() 本身
// 一进去就会抢锁、初始化 GUI，没法在单元测试里跑。
func acpSubcommandArgs(argv []string) ([]string, bool) {
	if len(argv) > 1 && argv[1] == "acp" {
		return argv[2:], true
	}
	return nil, false
}

func runACPSubcommand(args []string) int {
	return host.RunSubcommand(host.SubcommandOptions{
		Args:      args,
		LogPrefix: "cofellow acp",
	})
}
