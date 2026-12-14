package classdiagram

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/pkg/mermaid/render"
)

// reviewCases are the diagrams the visual review renders and the audit checks.
// Every one of them puts a label where a relation line could run through it.
var reviewCases = []struct {
	name string
	src  string
}{
	{
		name: "relations",
		src: `classDiagram
    class Animal {
        +String name
        +int age
        +makeSound() void
    }
    class Dog {
        +String breed
        +bark() void
    }
    class Owner {
        +String name
    }
    Animal <|-- Dog
    Owner "1" --> "0..*" Dog : owns
`,
	},
	{
		name: "all-relations",
		src: `classDiagram
    class Engine {
        +int power
    }
    class Car {
        +String model
        +start() void
    }
    class Wheel {
        +int size
    }
    class Garage {
        +String address
    }
    Car *-- Engine : composition
    Car o-- Wheel : aggregation
    Garage --> Car : associates
    Wheel ..> Engine : depends
`,
	},
	{
		name: "long-labels",
		src: `classDiagram
    class OrderService {
        +String orderIdentifier
        +createOrderWithValidatedCoupon() Result
    }
    class PaymentGateway {
        +charge() void
    }
    OrderService --> PaymentGateway : 创建一个很长很长很长很长的关系标签
    PaymentGateway ..|> OrderService : 依赖倒置
`,
	},
	{
		name: "note",
		src: `classDiagram
    class User {
        +String name
    }
    class Session {
        +String token
    }
    User --> Session : logs into
    note for User "这是一个说明框，用来检查关系线是否穿过说明文字。"
`,
	},
}

// TestReviewVisual renders the review corpus (light + dark) into
// /tmp/cofellow-mermaid for the PNG review.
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
			path := filepath.Join(dir, fmt.Sprintf("review-class-%s-%s.svg", tc.name, suffix))
			if err := os.WriteFile(path, []byte(svg), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}
