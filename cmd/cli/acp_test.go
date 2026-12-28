package main

import (
	"io"
	"os"
	"testing"
)

// TestSubcommands_IncludesACP 守住「acp 是注册过的子命令」。
//
// 没注册的话 `cofellow-cli acp` 会被当成一条提示词发给模型——
// 用户以为在启动协议，实际消耗了一次 API 调用。
func TestSubcommands_IncludesACP(t *testing.T) {
	for _, s := range subcommands {
		if s.Name == "acp" {
			if s.Summary == "" {
				t.Fatal("acp 子命令缺少说明")
			}
			return
		}
	}
	t.Fatal("subcommands 里没有 acp")
}

func TestParseInvocation_ACPSubcommand(t *testing.T) {
	_, sub, err := parseInvocation([]string{"acp", "--cwd", "/tmp"})
	if err != nil {
		t.Fatalf("parseInvocation: %v", err)
	}
	if sub == nil || sub.Name != "acp" {
		t.Fatalf("未识别为 acp 子命令：%+v", sub)
	}
	if len(sub.Args) != 2 || sub.Args[0] != "--cwd" || sub.Args[1] != "/tmp" {
		t.Fatalf("子命令参数 = %v", sub.Args)
	}
}

// TestRebindStdout_FollowsOsStdout 守住「重定向后 CLI 的 stdout 跟着走」。
//
// cmd/cli/color.go 的 stdout 是包级捕获，init 时就抓住了当时的 os.Stdout。
// ACP 子命令把 os.Stdout 指向 stderr 后必须重绑，否则任何走 stdout 的输出
// 都会写进协议帧，客户端直接解析失败。
func TestRebindStdout_FollowsOsStdout(t *testing.T) {
	orig := stdout
	t.Cleanup(func() { stdout = orig })

	// 先把它指到别处，模拟「init 时捕获的旧值」。
	stdout = io.Discard
	rebindStdout()

	if stdout != io.Writer(os.Stdout) {
		t.Fatalf("rebindStdout 后 stdout 未指向 os.Stdout：%T", stdout)
	}
}
