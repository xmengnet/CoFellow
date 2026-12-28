package adapter

import (
	"testing"

	"liyp.cc/cofellow/internal/acp"
)

func TestMCPServersFromACP_Stdio(t *testing.T) {
	got := mcpServersFromACP([]acp.MCPServer{{
		Name:    "filesystem",
		Command: "/usr/bin/mcp-fs",
		Args:    []string{"--root", "/p"},
		Env:     []acp.EnvVar{{Name: "TOKEN", Value: "x"}},
	}}, t.Logf)

	cfg, ok := got["filesystem"]
	if !ok {
		t.Fatalf("stdio server 未转换：%+v", got)
	}
	if cfg.Type != "stdio" || cfg.Command != "/usr/bin/mcp-fs" {
		t.Fatalf("stdio 字段错误：%+v", cfg)
	}
	if len(cfg.Args) != 2 || cfg.Args[0] != "--root" {
		t.Fatalf("args = %v", cfg.Args)
	}
	if cfg.Env["TOKEN"] != "x" {
		t.Fatalf("env = %v", cfg.Env)
	}
	// 会话级注入必须对项目过滤放行，且默认会话隔离。
	if cfg.Scope != "user" || cfg.Isolation != "session" {
		t.Fatalf("scope/isolation = %q/%q", cfg.Scope, cfg.Isolation)
	}
}

func TestMCPServersFromACP_HTTPAndSSE(t *testing.T) {
	got := mcpServersFromACP([]acp.MCPServer{
		{Name: "remote", Type: "http", URL: "https://mcp.example/sse", Headers: []acp.HTTPHeader{{Name: "Authorization", Value: "Bearer t"}}},
		{Name: "legacy", Type: "sse", URL: "https://mcp.example/legacy"},
		{Name: "streamable", Type: "streamable-http", URL: "https://mcp.example/s"},
	}, t.Logf)

	if cfg := got["remote"]; cfg.Type != "http" || cfg.URL != "https://mcp.example/sse" || cfg.Headers["Authorization"] != "Bearer t" {
		t.Fatalf("http 字段错误：%+v", cfg)
	}
	if cfg := got["legacy"]; cfg.Type != "sse" || cfg.URL != "https://mcp.example/legacy" {
		t.Fatalf("sse 字段错误：%+v", cfg)
	}
	// streamable-http 归一化成 http。
	if cfg := got["streamable"]; cfg.Type != "http" {
		t.Fatalf("streamable-http 应归一化为 http：%+v", cfg)
	}
}

func TestMCPServersFromACP_SkipsUnusable(t *testing.T) {
	got := mcpServersFromACP([]acp.MCPServer{
		{Name: "no-command"},                              // stdio 缺 command
		{Name: "no-url", Type: "http"},                    // http 缺 url
		{Name: "", Command: "/bin/x"},                     // 缺名字
		{Name: "weird", Type: "carrier-pigeon", URL: "x"}, // 未知传输
		{Name: "ok", Command: "/bin/ok"},                  // 唯一可用
	}, t.Logf)

	if len(got) != 1 {
		t.Fatalf("应只保留 1 个可用 server，实际 %d：%+v", len(got), got)
	}
	if _, ok := got["ok"]; !ok {
		t.Fatalf("可用 server 丢失：%+v", got)
	}
}

func TestMCPServersFromACP_Empty(t *testing.T) {
	if got := mcpServersFromACP(nil, t.Logf); got != nil {
		t.Fatalf("空输入应返回 nil，实际 %+v", got)
	}
	if got := mcpServersFromACP([]acp.MCPServer{}, t.Logf); got != nil {
		t.Fatalf("空切片应返回 nil，实际 %+v", got)
	}
}
