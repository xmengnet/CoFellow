package sequence

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/pkg/mermaid/render"
)

// reviewCases are the diagrams the visual review renders for eyeballing:
// every case exercises a different way a line could cut through a label.
var reviewCases = []struct {
	name string
	src  string
}{
	{
		name: "basic",
		src: `sequenceDiagram
    participant C as 客户端
    participant S as 服务端
    C->>S: 点击提交
    Note over S,C: 订单正在处理中
    S-->>C: 处理完成
`,
	},
	{
		name: "actor-autonumber",
		src: `sequenceDiagram
    autonumber
    actor U as 用户
    participant C as 客户端
    participant S as 服务端
    participant DB as 数据库
    U->>C: 点击提交
    C->>+S: POST /api/orders
    S->>DB: 写入订单
    DB-->>S: OK
    Note over S,DB: 订单落库完成
    S-->>-C: 201 Created
    C-->>U: 显示成功
`,
	},
	{
		name: "loop-alt",
		src: `sequenceDiagram
    participant C as 客户端
    participant S as 服务端
    C->>S: 登录
    loop 每 30 秒重试
        S->>C: 心跳
    end
    alt 凭证有效
        S-->>C: 返回 token
    else 凭证过期
        S-->>C: 401 未授权
    end
    Note right of C: 保存 token
`,
	},
	{
		name: "self-and-note",
		src: `sequenceDiagram
    participant A as 调用方
    participant B as 服务端
    A->>A: 校验入参
    A->>B: 发起请求
    Note left of B: 记录访问日志
    B->>B: 解析请求体
    B-->>A: 返回响应
`,
	},
	{
		name: "long-labels",
		src: `sequenceDiagram
    participant Client as 浏览器客户端组件
    participant Gateway as 统一接入网关服务
    participant Order as 订单领域微服务实例
    Client->>Gateway: 提交一个非常长的请求体，包含订单号、用户标识、优惠券信息以及收货地址
    Note over Gateway,Order: 这是一段很长的说明文字，用来检查换行与不透明背景是否正常工作
    Gateway->>Order: 转发请求到订单服务并等待下游响应
    Order-->>Gateway: 返回包含错误信息的完整响应体
    Gateway-->>Client: 透传下游结果
`,
	},
}

// TestReviewVisual renders the review corpus (light + dark) into
// /tmp/cofellow-mermaid so the SVG can be converted to PNG and eyeballed.
func TestReviewVisual(t *testing.T) {
	dir := "/tmp/cofellow-mermaid"
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range reviewCases {
		for _, dark := range []bool{false, true} {
			suffix := "light"
			if dark {
				suffix = "dark"
			}
			d, err := Parse(tc.src)
			if err != nil {
				t.Fatalf("%s: parse: %v", tc.name, err)
			}
			svg, err := Render(d, render.DefaultTheme(dark))
			if err != nil {
				t.Fatalf("%s: render: %v", tc.name, err)
			}
			path := filepath.Join(dir, fmt.Sprintf("review-seq-%s-%s.svg", tc.name, suffix))
			if err := os.WriteFile(path, []byte(svg), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}
