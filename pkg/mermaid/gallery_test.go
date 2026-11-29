package mermaid

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// gallerySamples 是各图表类型的视觉验收样例。
var gallerySamples = map[string]string{
	"flowchart": `---
title: 请求处理流程
---
flowchart TD
    A([用户请求]) --> B{是否需要鉴权?}
    B -->|是| C[校验 Token]
    B -->|否| D[限流检查]
    C --> D
    D --> E[(Redis 计数)]
    E --> F{超过阈值?}
    F -->|否| G[/转发到后端/]
    F -->|是| H>返回 429]
    G --> I(((完成)))
    H --> I

    subgraph 后端["后端服务"]
        J[网关] --> K[业务服务]
        K --> L[(数据库)]
    end

    I -.-> J
    style H fill:#ffe0b2,stroke:#e65100
    linkStyle 0,1 stroke:#0969da,stroke-width:2px
`,
	"flowchart-shapes": `flowchart LR
    A[矩形] --> B(圆角)
    B --> C([胶囊])
    C --> D[[子程序]]
    D --> E{菱形}
    E --> F{{六角形}}
    F --> G[(数据库)]
    G --> H((圆))
    H --> I(((双圆)))
    I --> J[/平行四边形/]
    J --> K[\反平行四边形\]
    K --> L[/梯形\]
    L --> M[\反梯形/]
    M --> N>不对称]
    N --> O & P
    O o--o Q
    P x--x R
    Q <--> S
`,
	"flowchart-nested": `flowchart TD
    A[入口] --> B[准备]
    subgraph outer["外层容器"]
        B --> C[处理一]
        subgraph inner["内层容器"]
            C --> D[处理二]
            D --> E[处理三]
        end
        E --> F[汇总]
    end
    F --> G[出口]
`,
	"sequence": `sequenceDiagram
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
    alt 库存充足
        S-->>-C: 201 Created
    else 库存不足
        S-->>-C: 409 Conflict
    end
    C-->>U: 展示结果

    loop 每 30 秒
        C->>S: 心跳
    end
    C->>C: 本地刷新缓存
`,
	"class": `classDiagram
    direction LR
    class Shape {
        <<interface>>
        +noOfVertices int
        +draw() void
    }
    class Animal {
        +String name
        -int age
        +eat() void
        +sleep() void
    }
    class Duck {
        +swim() void
    }
    class Leg
    class Wing
    class Water

    Shape <|.. Duck
    Animal <|-- Duck
    Animal *-- Leg : has 2
    Animal o-- Wing
    Duck --> Water : needs
    Animal ..> Food : eats

    note for Duck "会游泳的鸟"
    class Food
`,
	"state": `stateDiagram-v2
    [*] --> Idle
    Idle --> Running : start
    state Running {
        [*] --> Preparing
        Preparing --> Executing
        Executing --> Preparing : retry
        Executing --> [*] : done
    }
    Running --> Paused : pause
    Paused --> Running : resume
    state Choice <<choice>>
    Running --> Choice
    Choice --> Done : ok
    Choice --> Failed : error
    Done --> [*]
    Failed --> [*]
    note right of Paused : 可恢复
`,
	"er": `erDiagram
    title 订单领域模型
    CUSTOMER ||--o{ ORDER : places
    ORDER ||--|{ LINE-ITEM : contains
    CUSTOMER }|..|{ DELIVERY-ADDRESS : uses

    CUSTOMER {
        string name
        string custNumber PK
        string sector
    }
    ORDER {
        int orderNumber PK
        string deliveryAddress FK
    }
    LINE-ITEM {
        string productCode PK
        int quantity
        float price
    }
    DELIVERY-ADDRESS {
        string address PK
        string city
    }
`,
	"pie": `pie showData
    title 模型调用量分布
    "Claude" : 42.96
    "GPT" : 50.05
    "Gemini" : 10.01
    "Llama" : 5
`,
	"gantt": `gantt
    title 发布计划
    dateFormat YYYY-MM-DD
    axisFormat %m/%d
    excludes weekends

    section 设计
        需求评审 :done, a1, 2026-11-02, 3d
        交互稿   :active, a2, after a1, 4d

    section 开发
        接口开发 :crit, b1, 2026-11-09, 6d
        前端开发 :b2, after b1, 5d
        联调     :b3, after b2, 3d

    section 发布
        灰度发布 :milestone, m1, 2026-11-30, 0d
`,
}

// TestRenderGallery 在设置 MERMAID_GALLERY_DIR 时把各类型样例写成 SVG，便于人工看效果。
func TestRenderGallery(t *testing.T) {
	dir := os.Getenv("MERMAID_GALLERY_DIR")
	if dir == "" {
		t.Skip("set MERMAID_GALLERY_DIR to write sample SVGs")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, src := range gallerySamples {
		svg, err := Render(src, DefaultThemeOptions(false))
		if err != nil {
			t.Errorf("%s: render failed: %v", name, err)
			continue
		}
		if _, err := ui.ParseSVG([]byte(svg)); err != nil {
			t.Errorf("%s: mygo ParseSVG failed: %v", name, err)
		}
		if strings.TrimSpace(svg) == "" {
			t.Errorf("%s: empty SVG", name)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".svg"), []byte(svg), 0o644); err != nil {
			t.Errorf("%s: write failed: %v", name, err)
		}
		svgDark, err := Render(src, DefaultThemeOptions(true))
		if err != nil {
			t.Errorf("%s (dark): render failed: %v", name, err)
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, name+"-dark.svg"), []byte(svgDark), 0o644); err != nil {
			t.Errorf("%s (dark): write failed: %v", name, err)
		}
	}
}
