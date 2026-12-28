package host

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"liyp.cc/cofellow/internal/buildinfo"
)

// SubcommandOptions 是 RunSubcommand 的输入。
type SubcommandOptions struct {
	// Args 是子命令之后的参数（`cofellow-cli acp --cwd /x` 里的 `--cwd /x`）。
	Args []string
	// LogPrefix 是诊断日志前缀，用来区分是哪个入口启动的。
	LogPrefix string
	// OnProtocolMode 在「把 os.Stdout 指向 stderr」之后、跑连接之前调用。
	//
	// 给宿主一个机会重绑自己的输出 writer：cmd/cli 的 stdout 是包级捕获，
	// 不重绑的话任何走它的输出都会写进协议帧。
	OnProtocolMode func()
}

// RunSubcommand 是 `acp` 子命令的完整实现：解析参数、保证 stdout 独占、跑连接。
//
// 两个入口共用它：`cofellow-cli acp`（终端客户端）与 `cofellow acp`（桌面端）。
// 桌面端用户不必再装 CLI 就能在编辑器里用 CoFellow。
func RunSubcommand(opts SubcommandOptions) int {
	prefix := opts.LogPrefix
	if prefix == "" {
		prefix = "acp"
	}

	fs := flag.NewFlagSet("acp", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cwd := fs.String("cwd", "", "工作目录（默认进程当前目录）")
	login := fs.Bool("login", false, "在终端里配置模型供应商与 API Key 后退出")
	if err := fs.Parse(opts.Args); err != nil {
		return 2
	}

	// 登录是交互式终端流程，需要真 stdout，必须在协议重定向之前处理。
	if *login {
		if err := Login(os.Stdin, os.Stdout, ReadSecretFromTerminal); err != nil {
			fmt.Fprintf(os.Stderr, "%s: 登录失败：%v\n", prefix, err)
			return 1
		}
		return 0
	}

	// 协议模式：先把真正的 stdout 留给协议，再把 os.Stdout 指向 stderr。
	// 顺序不能反：反了就拿不到协议出口了。
	protoOut := os.Stdout
	os.Stdout = os.Stderr
	if opts.OnProtocolMode != nil {
		opts.OnProtocolMode()
	}

	logf := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, prefix+": "+format+"\n", args...)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := Run(ctx, Options{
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
