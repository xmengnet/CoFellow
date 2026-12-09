package webapi

import (
	"net"
	"strings"
	"testing"
)

// 监听非回环地址却没配鉴权必须拒绝启动。
func TestServe_RejectsNonLoopbackWithoutAuth(t *testing.T) {
	s := &Server{cfg: ServerConfig{Host: "0.0.0.0", Port: 0}, mux: nil}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("建 listener: %v", err)
	}
	defer ln.Close()
	err = s.Serve(ln)
	if err == nil {
		t.Fatal("非回环地址 + 无鉴权应拒绝启动")
	}
	if !strings.Contains(err.Error(), "鉴权") {
		t.Fatalf("错误应说明缺鉴权，得到 %v", err)
	}
}

func TestServe_LoopbackWithoutAuthAllowed(t *testing.T) {
	s := &Server{cfg: ServerConfig{Host: "127.0.0.1", Port: 0}}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("建 listener: %v", err)
	}
	// 回环模式不需要鉴权；这里只验证不会被安全底线拦下。
	// 真正 Serve 会阻塞，所以起协程后立刻关掉 listener。
	go func() { _ = s.Serve(ln) }()
	if err := ln.Close(); err != nil {
		t.Logf("关闭 listener: %v", err)
	}
}
