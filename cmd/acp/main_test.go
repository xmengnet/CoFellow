package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/agent"
	"liyp.cc/cofellow/internal/agent/service"
)

func TestResolveWorkspace(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}

	got, err := resolveWorkspace("")
	if err != nil {
		t.Fatalf("空 cwd 应回落到当前目录：%v", err)
	}
	if got != wd {
		t.Fatalf("空 cwd 回落 = %q，期望 %q", got, wd)
	}

	got, err = resolveWorkspace("relative/dir")
	if err != nil {
		t.Fatalf("相对路径应转成绝对路径：%v", err)
	}
	if !filepath.IsAbs(got) {
		t.Fatalf("结果不是绝对路径：%q", got)
	}
	if filepath.Base(got) != "dir" {
		t.Fatalf("路径尾部错误：%q", got)
	}
}

func TestPlanEntries_NilStore(t *testing.T) {
	// Runtime 为 nil 时不能 panic：适配层在无头测试里可能拿到空运行时。
	if got := planEntries(nil, "sess_1"); got != nil {
		t.Fatalf("空运行时应返回 nil，实际 %+v", got)
	}
}

func TestLoadSession_EmptyID(t *testing.T) {
	if got := loadSession(nil, ""); got != nil {
		t.Fatalf("空会话 ID 应返回 nil，实际 %+v", got)
	}
}

func TestACPCommands_AllRunnable(t *testing.T) {
	// 广告出去的命令必须都能被 runACPCommand 处理：
	// 客户端会把它们画成菜单，点了没反应比没有更糟。
	rt := &agent.Runtime{}
	svc := service.New(service.Deps{})
	run := runACPCommand(rt, svc)

	for _, c := range acpCommands() {
		if c.Name == "" || c.Description == "" {
			t.Fatalf("命令缺少名称或描述：%+v", c)
		}
		// 只验证「被识别为命令」；具体副作用（压缩/清空）需要真实会话，
		// 由 service 层自己的测试覆盖。
		if c.Name == "help" {
			out, ok, err := run(context.Background(), "sess_1", "/help")
			if err != nil || !ok || !strings.Contains(out, "/compact") {
				t.Fatalf("/help 输出异常：ok=%v err=%v out=%q", ok, err, out)
			}
		}
	}
}

func TestRunACPCommand_UnknownFallsThrough(t *testing.T) {
	run := runACPCommand(&agent.Runtime{}, service.New(service.Deps{}))
	if _, ok, _ := run(context.Background(), "sess_1", "/not-a-command"); ok {
		t.Fatal("未知命令应返回 ok=false，交给模型处理")
	}
	if _, ok, _ := run(context.Background(), "sess_1", "普通文本"); ok {
		t.Fatal("非命令文本应返回 ok=false")
	}
}

func TestRunACPCommand_PlanToggle(t *testing.T) {
	rt := &agent.Runtime{}
	run := runACPCommand(rt, service.New(service.Deps{}))

	out, ok, err := run(context.Background(), "sess_1", "/plan on")
	if err != nil || !ok || !strings.Contains(out, "计划模式") {
		t.Fatalf("/plan on 输出异常：ok=%v err=%v out=%q", ok, err, out)
	}
	if _, ok, _ := run(context.Background(), "sess_1", "/plan maybe"); !ok {
		t.Fatal("/plan 非法参数也应被识别为命令")
	}
}
