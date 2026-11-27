package bash

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestMetadataOffersDescription 原版 ZCode 新版本给 Bash 加了 description 参数；
// 我们的 schema 必须同样声明，模型才会填。description 只做展示，不设为必填。
func TestMetadataOffersDescription(t *testing.T) {
	md := (&BashTool{}).Metadata()
	params, ok := md.Parameters.(map[string]interface{})
	if !ok {
		t.Fatalf("parameters = %T", md.Parameters)
	}
	props, ok := params["properties"].(map[string]interface{})
	if !ok {
		t.Fatalf("properties = %T", params["properties"])
	}
	raw, ok := props["description"].(map[string]interface{})
	if !ok {
		t.Fatal("bash schema must offer a description property")
	}
	if raw["type"] != "string" {
		t.Fatalf("description type = %v, want string", raw["type"])
	}
	required, _ := params["required"].([]string)
	if !reflect.DeepEqual(required, []string{"command"}) {
		t.Fatalf("required = %v, want only command", required)
	}
}

// TestExecuteAcceptsDescription 模型带上 description 时不能影响命令执行。
func TestExecuteAcceptsDescription(t *testing.T) {
	tool := &BashTool{WorkDir: t.TempDir()}
	out, err := tool.Execute(t.Context(), json.RawMessage(
		`{"command":"printf ok","description":"Print ok","timeout":5000}`,
	))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if out != "ok" {
		t.Fatalf("output = %q, want ok", out)
	}
}
