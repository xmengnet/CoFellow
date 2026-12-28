package main

import (
	"liyp.cc/cofellow/internal/acp/host"
)

// runACPSubcommand 是 `cofellow-cli acp`：以 ACP 模式运行，供编辑器驱动。
//
// 为什么做成子命令而不是独立二进制：ACP 生态的主流形态就是
// `<agent> acp`（opencode / gemini --acp / cursor-agent acp / goose acp …），
// 少一个产物、少一处版本漂移。独立 adapter 只留给「原 CLI 改不了」的 Agent。
//
// 铁律：**stdout 只写协议帧**。host.RunSubcommand 会把 os.Stdout 指向 stderr；
// 这里额外传 rebindStdout，让 cmd/cli/color.go 里包级捕获的 writer 跟着走，
// 否则任何走它的输出都会污染协议帧。
func runACPSubcommand(args []string) int {
	return host.RunSubcommand(host.SubcommandOptions{
		Args:           args,
		LogPrefix:      "cofellow-cli acp",
		OnProtocolMode: rebindStdout,
	})
}
