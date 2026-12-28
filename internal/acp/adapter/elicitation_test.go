package adapter

import (
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

func TestElicitationSchema_SingleSelect(t *testing.T) {
	schema := elicitationSchema([]types.QuestionPayload{{
		Header:   "数据库",
		Question: "用哪个数据库？",
		Options: []types.QuestionOptionPayload{
			{Label: "SQLite", Description: "本地文件"},
			{Label: "Postgres"},
		},
	}})

	props := schema["properties"].(map[string]any)
	prop := props["用哪个数据库？"].(map[string]any)
	if prop["type"] != "string" {
		t.Fatalf("单选应为 string：%+v", prop)
	}
	enum := prop["enum"].([]string)
	if len(enum) != 2 || enum[0] != "SQLite" {
		t.Fatalf("enum = %v", enum)
	}
	if prop["description"] != "数据库" {
		t.Fatalf("header 应进 description：%+v", prop)
	}
	required := schema["required"].([]string)
	if len(required) != 1 || required[0] != "用哪个数据库？" {
		t.Fatalf("required = %v", required)
	}
}

func TestElicitationSchema_MultiSelect(t *testing.T) {
	schema := elicitationSchema([]types.QuestionPayload{{
		Question:    "要启用哪些功能？",
		MultiSelect: true,
		Options:     []types.QuestionOptionPayload{{Label: "A"}, {Label: "B"}},
	}})
	prop := schema["properties"].(map[string]any)["要启用哪些功能？"].(map[string]any)
	if prop["type"] != "array" {
		t.Fatalf("多选应为 array：%+v", prop)
	}
	items := prop["items"].(map[string]any)
	if items["type"] != "string" {
		t.Fatalf("items.type = %v", items["type"])
	}
	if enum := items["enum"].([]string); len(enum) != 2 {
		t.Fatalf("items.enum = %v", enum)
	}
}

func TestElicitationSchema_FreeText(t *testing.T) {
	schema := elicitationSchema([]types.QuestionPayload{{Question: "项目叫什么？"}})
	prop := schema["properties"].(map[string]any)["项目叫什么？"].(map[string]any)
	if prop["type"] != "string" {
		t.Fatalf("自由文本应为 string：%+v", prop)
	}
	if _, ok := prop["enum"]; ok {
		t.Fatalf("自由文本不应带 enum：%+v", prop)
	}
}

func TestElicitationSchema_SkipsEmptyQuestion(t *testing.T) {
	schema := elicitationSchema([]types.QuestionPayload{{Question: ""}, {Question: "有效问题"}})
	props := schema["properties"].(map[string]any)
	if len(props) != 1 {
		t.Fatalf("空问题应被跳过：%+v", props)
	}
	if _, ok := props["有效问题"]; !ok {
		t.Fatalf("有效问题丢失：%+v", props)
	}
}

func TestStringifyAnswer(t *testing.T) {
	cases := []struct {
		in   any
		want string
	}{
		{nil, ""},
		{"SQLite", "SQLite"},
		{[]any{"A", "B"}, "A, B"},
		{[]string{"A", "B"}, "A, B"},
		{true, "是"},
		{false, "否"},
		{42, "42"},
		{[]any{"A", nil, "B"}, "A, B"},
	}
	for _, c := range cases {
		if got := stringifyAnswer(c.in); got != c.want {
			t.Errorf("stringifyAnswer(%#v) = %q，期望 %q", c.in, got, c.want)
		}
	}
}

func TestElicitationMessage(t *testing.T) {
	if got := elicitationMessage([]types.QuestionPayload{{Question: "只有一个"}}); got != "只有一个" {
		t.Fatalf("单问题应直接用原文：%q", got)
	}
	got := elicitationMessage([]types.QuestionPayload{{Question: "A"}, {Question: "B"}})
	if got == "" || !contains(got, "A") || !contains(got, "B") {
		t.Fatalf("多问题应列出全部：%q", got)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
