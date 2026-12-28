package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"liyp.cc/cofellow/internal/acp/host"
	"liyp.cc/cofellow/internal/buildinfo"
)

// runACPSubcommand 是 `cofellow-cli acp`：以 ACP 模式运行，供编辑器驱动。
//
// 为什么做成子命令而不是独立二进制：ACP 生态的主流形态就是
// `<agent> acp`（opencode / gemini --acp / cursor-agent acp / goose acp …），
// 少一个产物、少一处版本漂移。独立 adapter 只留给「原 CLI 改不了」的 Agent。
//
// 铁律：**stdout 只写协议帧**。这里在解析完参数、进入协议模式之前把
// os.Stdout 指向 stderr，并同步重绑 CLI 自己的 stdout 变量——否则
// cmd/cli/color.go 里包级捕获的 writer 仍指向真 stdout，任何走它的输出
// 都会污染协议帧。
func runACPSubcommand(args []string) int {
	fs := flag.NewFlagSet("acp", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cwd := fs.String("cwd", "", "工作目录（默认进程当前目录）")
	login := fs.Bool("login", false, "在终端里配置模型供应商与 API Key 后退出")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	// 登录是交互式终端流程，需要真 stdout，必须在协议重定向之前处理。
	if *login {
		if err := host.Login(os.Stdin, os.Stdout, host.ReadSecretFromTerminal); err != nil {
			fmt.Fprintf(os.Stderr, "cofellow-cli acp: 登录失败：%v\n", err)
			return 1
		}
		return 0
	}

	// 协议模式：先把真正的 stdout 留给协议，再把 os.Stdout 指向 stderr。
	// 顺序不能反：反了就拿不到协议出口了。
	protoOut := os.Stdout
	os.Stdout = os.Stderr
	rebindStdout()

	logf := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, "cofellow-cli acp: "+format+"\n", args...)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := host.Run(ctx, host.Options{
		Workspace: *cwd,
		Version:   buildinfo.DisplayVersion(),
		In:        os.Stdin,
		Out:       protoOut,
		Logf:      logf,
	}); err != nil {
		logf("%v", err)
		return 1
	}
	return 0
}
