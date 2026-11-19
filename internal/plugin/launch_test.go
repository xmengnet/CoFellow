package plugin

import (
	"strings"
	"testing"
)

// 官方四件套的真实声明形态：args = [<宿主 JS>, __zcode-plugin-host, <server 入口>]。
func officialHostArgs(entry string) []string {
	return []string{
		"/opt/ZCode/resources/glm/zcode.cjs",
		PluginHostCommand,
		entry,
	}
}

func TestResolveLaunchSpec_StripsPluginHostWrapper(t *testing.T) {
	caps := EnvCapabilities{HasNode: true, NodePath: "/usr/bin/node", NodeVersion: "v22.23.5"}
	env := map[string]string{"ELECTRON_RUN_AS_NODE": "1", "ZCODE_PLUGIN_ID": "documents@zcode-plugins-official"}
	spec := ResolveLaunchSpec(
		"documents@zcode-plugins-official",
		"/opt/ZCode/zcode",
		officialHostArgs("/plugins/documents/dist/server.mjs"),
		env, "/workspace", LaunchAuto, caps,
	)

	if spec.Mode != LaunchSystemNode {
		t.Fatalf("mode = %q, want %q", spec.Mode, LaunchSystemNode)
	}
	if spec.Command != "/usr/bin/node" {
		t.Errorf("command = %q, want system node", spec.Command)
	}
	want := []string{"/plugins/documents/dist/server.mjs"}
	if len(spec.Args) != 1 || spec.Args[0] != want[0] {
		t.Errorf("args = %v, want %v", spec.Args, want)
	}
	// 系统 Node 下 ELECTRON_RUN_AS_NODE 只会误导插件判断运行时。
	if _, ok := spec.Env["ELECTRON_RUN_AS_NODE"]; ok {
		t.Errorf("ELECTRON_RUN_AS_NODE should be dropped for system-node launch")
	}
	if spec.Env["ZCODE_PLUGIN_ID"] != "documents@zcode-plugins-official" {
		t.Errorf("plugin id env lost: %v", spec.Env)
	}
	// 回退规格必须保留原 wrapper，否则直跑失败就退不回去。
	if spec.Fallback == nil {
		t.Fatal("fallback spec must be kept")
	}
	if spec.Fallback.Mode != LaunchWrapper || spec.Fallback.Command != "/opt/ZCode/zcode" {
		t.Errorf("fallback = %+v, want original wrapper", spec.Fallback)
	}
	if len(spec.Fallback.Args) != 3 || spec.Fallback.Args[1] != PluginHostCommand {
		t.Errorf("fallback args = %v", spec.Fallback.Args)
	}
}

func TestResolveLaunchSpec_KeepsCUAWrapper(t *testing.T) {
	caps := EnvCapabilities{HasNode: true, NodePath: "/usr/bin/node", NodeVersion: "v22.23.5"}
	spec := ResolveLaunchSpec(
		"computer-use@zcode-plugins-official",
		"/opt/ZCode/zcode",
		officialHostArgs("/plugins/computer-use/dist/mcp/server.js"),
		map[string]string{"ELECTRON_RUN_AS_NODE": "1"},
		"/workspace", LaunchAuto, caps,
	)

	// wrapper 负责恢复并校验 CUA broker 凭据；直跑会绕过该校验。
	if spec.Mode != LaunchWrapper || !spec.RequiresWrapper {
		t.Fatalf("spec = %+v, want forced wrapper", spec)
	}
	if spec.Fallback != nil {
		t.Error("forced-wrapper spec must not carry a fallback")
	}
}

func TestResolveLaunchSpec_NonWrapperCommandsUntouched(t *testing.T) {
	caps := EnvCapabilities{HasNode: true, NodePath: "/usr/bin/node", NodeVersion: "v22.23.5"}
	cases := []struct {
		name    string
		command string
		args    []string
	}{
		{"npx", "npx", []string{"-y", "@modelcontextprotocol/server-filesystem", "/tmp"}},
		{"python", "python3", []string{"-m", "some_mcp_server"}},
		{"bare-binary", "/usr/bin/myvendor-mcp", nil},
		// host 子命令后面不是 JS 入口：可能是别的内置子命令，不能当 server 直跑。
		{"host-non-entry", "/opt/ZCode/zcode", []string{"c.js", PluginHostCommand, "--flag"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := ResolveLaunchSpec("third-party@some-market", tc.command, tc.args,
				map[string]string{"FOO": "bar"}, "", LaunchAuto, caps)
			if spec.Mode != LaunchWrapper {
				t.Errorf("mode = %q, want wrapper", spec.Mode)
			}
			if spec.Command != tc.command {
				t.Errorf("command = %q, want %q", spec.Command, tc.command)
			}
			if spec.RequiresWrapper {
				t.Error("non-official plugin must not be marked RequireWrapper")
			}
		})
	}
}

func TestResolveLaunchSpec_NodeMinVersionGate(t *testing.T) {
	caps := EnvCapabilities{HasNode: true, NodePath: "/usr/bin/node", NodeVersion: "v18.20.4"}
	spec := ResolveLaunchSpec("documents@zcode-plugins-official", "/opt/ZCode/zcode",
		officialHostArgs("/x/dist/server.mjs"), map[string]string{"ELECTRON_RUN_AS_NODE": "1"},
		"", LaunchAuto, caps)
	// 版本不足时不能硬用系统 node，要降级到 Electron-as-node 直跑（Electron 自带更新的 Node）。
	if spec.Mode != LaunchElectron {
		t.Fatalf("mode = %q, want electron for node 18", spec.Mode)
	}

	// 版本探测失败且 command 不像 Electron → wrapper（没有可用的 JS 运行时）。
	caps.NodeVersion = ""
	if got := ResolveLaunchSpec("documents@zcode-plugins-official", "/usr/local/bin/runner",
		officialHostArgs("/x/dist/server.mjs"), nil, "", LaunchAuto, caps); got.Mode != LaunchWrapper {
		t.Fatalf("mode = %q, want wrapper when version probe failed", got.Mode)
	}

	// 强制 system-node 且版本不足 → wrapper（不回退到 Electron，用户明确要求了系统 node）。
	if got := ResolveLaunchSpec("documents@zcode-plugins-official", "/opt/ZCode/zcode",
		officialHostArgs("/x/dist/server.mjs"), nil, "", LaunchSystemNode,
		EnvCapabilities{HasNode: true, NodePath: "/usr/bin/node", NodeVersion: "v18.20.4"}); got.Mode != LaunchWrapper {
		t.Fatalf("mode = %q, want wrapper for forced system-node with node 18", got.Mode)
	}
}

func TestResolveLaunchSpec_ElectronFallbackAndForcedModes(t *testing.T) {
	noNode := EnvCapabilities{}
	env := map[string]string{"ELECTRON_RUN_AS_NODE": "1"}
	args := officialHostArgs("/x/dist/server.mjs")

	// auto + 无系统 Node → 用 manifest 自带的 Electron 直跑。
	spec := ResolveLaunchSpec("documents@zcode-plugins-official", "/opt/ZCode/zcode", args, env,
		"/ws", LaunchAuto, noNode)
	if spec.Mode != LaunchElectron || spec.Command != "/opt/ZCode/zcode" {
		t.Fatalf("spec = %+v, want electron direct", spec)
	}
	if spec.Env["ELECTRON_RUN_AS_NODE"] != "1" {
		t.Error("electron direct needs ELECTRON_RUN_AS_NODE=1")
	}

	// 显式 wrapper 模式：任何环境都原样执行。
	if got := ResolveLaunchSpec("documents@zcode-plugins-official", "/opt/ZCode/zcode", args, env,
		"", LaunchWrapper, EnvCapabilities{HasNode: true, NodePath: "/usr/bin/node", NodeVersion: "v24.0.0"}); got.Mode != LaunchWrapper {
		t.Errorf("mode = %q, want wrapper", got.Mode)
	}

	// 强制 system-node 但没有 node → 回退 wrapper 而不是失败。
	if got := ResolveLaunchSpec("documents@zcode-plugins-official", "/opt/ZCode/zcode", args, env,
		"", LaunchSystemNode, noNode); got.Mode != LaunchWrapper {
		t.Errorf("mode = %q, want wrapper when forced system-node without node", got.Mode)
	}

	// 强制 electron 但 command 不是 Electron（无 ELECTRON_RUN_AS_NODE 声明）→ 回退 wrapper。
	if got := ResolveLaunchSpec("third@m", "/usr/bin/node", args, nil, "", LaunchElectron, noNode); got.Mode != LaunchWrapper {
		t.Errorf("mode = %q, want wrapper for non-electron command", got.Mode)
	}
}

func TestNormalizeLaunchMode(t *testing.T) {
	cases := map[string]LaunchMode{
		"":             LaunchAuto,
		"auto":         LaunchAuto,
		" SYSTEM-NODE": LaunchSystemNode,
		"electron":     LaunchElectron,
		"wrapper":      LaunchWrapper,
		"nonsense":     LaunchAuto,
	}
	for raw, want := range cases {
		if got := NormalizeLaunchMode(raw); got != want {
			t.Errorf("NormalizeLaunchMode(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestNodeMajor(t *testing.T) {
	cases := map[string]int{
		"v22.23.5": 22, "v20.0.0": 20, "24": 24, "": 0, "garbage": 0, "v9.9.9": 9,
	}
	for in, want := range cases {
		if got := nodeMajor(in); got != want {
			t.Errorf("nodeMajor(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestResolveLaunchSpec_PropagatesCwdAndExtraArgs(t *testing.T) {
	caps := EnvCapabilities{HasNode: true, NodePath: "/usr/bin/node", NodeVersion: "v22.0.0"}
	spec := ResolveLaunchSpec("p@m", "/opt/ZCode/zcode",
		[]string{"c.js", PluginHostCommand, "/x/dist/server.mjs", "--trace"},
		nil, "/workspace/proj", LaunchAuto, caps)
	if spec.Cwd != "/workspace/proj" {
		t.Errorf("cwd = %q", spec.Cwd)
	}
	if len(spec.Args) != 2 || spec.Args[1] != "--trace" {
		t.Errorf("args = %v, want server entry + passthrough args", spec.Args)
	}
	if strings.HasPrefix(spec.Command, PluginHostCommand) {
		t.Error("command must not be the host subcommand")
	}
}
