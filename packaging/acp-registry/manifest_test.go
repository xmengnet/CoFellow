// Package acpregistry 只承载 ACP Registry 条目的校验测试。
//
// 条目本身由 scripts/package-acp-registry.sh 生成（归档 + sha256 + agent.json），
// 这里守住两条最容易踩的规则：图标必须是 16x16 单色，清单必须字段齐全。
package acpregistry

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestIcon_IsMonochrome16 守住注册表的图标规则。
//
// 规则来源：agentclientprotocol/registry CONTRIBUTING.md
//   - 16x16 SVG（更大的会被缩放，糊）；
//   - 只用 currentColor / none，写死颜色会直接校验失败。
func TestIcon_IsMonochrome16(t *testing.T) {
	raw, err := os.ReadFile("icon.svg")
	if err != nil {
		t.Fatalf("读 icon.svg: %v", err)
	}
	svg := string(raw)

	if !strings.Contains(svg, `width="16"`) || !strings.Contains(svg, `height="16"`) {
		t.Fatalf("图标必须是 16x16：%s", svg)
	}
	if !strings.Contains(svg, "currentColor") {
		t.Fatal("图标必须用 currentColor 才能跟随主题")
	}

	// 任何写死的颜色（#rgb / #rrggbb / 颜色名）都会让注册表校验失败。
	hardcoded := regexp.MustCompile(`(?i)(fill|stroke|stop-color)\s*=\s*"(#[0-9a-f]{3,8}|red|blue|green|black|white|orange|gray|grey)"`)
	if m := hardcoded.FindString(svg); m != "" {
		t.Fatalf("图标不能写死颜色：%s", m)
	}
}

// TestManifest_GeneratedShape 跑一次打包脚本，校验生成的 agent.json。
//
// 只打一个平台（linux/amd64）以控制耗时；脚本本身对每个平台走同一段逻辑。
func TestManifest_GeneratedShape(t *testing.T) {
	if testing.Short() {
		t.Skip("打包脚本会交叉编译，-short 下跳过")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("没有 go 工具链")
	}

	out := t.TempDir()
	cmd := exec.Command("bash", "../../scripts/package-acp-registry.sh", "linux/amd64")
	cmd.Env = append(os.Environ(), "VERSION=9.9.9", "OUTDIR="+out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("打包脚本失败：%v\n%s", err, b)
	}

	raw, err := os.ReadFile(filepath.Join(out, "agent.json"))
	if err != nil {
		t.Fatalf("读 agent.json: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("agent.json 不是合法 JSON：%v", err)
	}

	// 注册表必填字段（FORMAT.md）。
	for _, key := range []string{
		"id", "name", "version", "description", "repository",
		"license", "license_url", "distribution",
	} {
		if v, ok := m[key]; !ok || v == "" {
			t.Errorf("缺少必填字段 %q：%v", key, m)
		}
	}
	if m["version"] != "9.9.9" {
		t.Errorf("version = %v，期望脚本注入的 9.9.9", m["version"])
	}

	dist, ok := m["distribution"].(map[string]any)
	if !ok {
		t.Fatalf("distribution 形状错误：%v", m["distribution"])
	}
	binary, ok := dist["binary"].(map[string]any)
	if !ok {
		t.Fatalf("distribution.binary 形状错误：%v", dist)
	}
	entry, ok := binary["linux-x86_64"].(map[string]any)
	if !ok {
		t.Fatalf("缺少 linux-x86_64 平台：%v", binary)
	}
	for _, key := range []string{"archive", "sha256", "cmd"} {
		if v, ok := entry[key]; !ok || v == "" {
			t.Errorf("平台条目缺少 %q：%v", key, entry)
		}
	}
	if entry["cmd"] != "./cofellow-cli" {
		t.Errorf("cmd = %v，期望 ./cofellow-cli", entry["cmd"])
	}
	// ACP 入口是子命令：清单必须带 args: ["acp"]，否则客户端会启动 TUI。
	args, ok := entry["args"].([]any)
	if !ok || len(args) != 1 || args[0] != "acp" {
		t.Errorf("args = %v，期望 [\"acp\"]", entry["args"])
	}
	if sha, _ := entry["sha256"].(string); len(sha) != 64 {
		t.Errorf("sha256 长度 = %d，期望 64", len(sha))
	}

	// 归档必须真的存在且只含一个可执行文件。
	archive := filepath.Join(out, "cofellow-cli-linux-x86_64.tar.gz")
	if _, err := os.Stat(archive); err != nil {
		t.Fatalf("归档不存在：%v", err)
	}
	list, err := exec.Command("tar", "-tzf", archive).Output()
	if err != nil {
		t.Fatalf("列归档内容失败：%v", err)
	}
	if got := strings.TrimSpace(string(list)); got != "cofellow-cli" {
		t.Fatalf("归档内容 = %q，期望只含 cofellow-cli", got)
	}
}
