package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/config"
)

// newOverridesTestApp 构造一个只够渲染「请求覆盖」三段的 app 与草稿。
func newOverridesTestApp(t *testing.T) (*ChatApp, *SettingsModelDraft) {
	t.Helper()
	app := NewChatApp(nil, nil, nil, nil)
	app.SettingsDraft.Providers = []config.ProviderConfig{{
		ID: "magpie", Name: "magpie", BaseURL: "http://127.0.0.1:3425/v1", Protocol: config.ProtocolOpenAI,
	}}
	d := &app.SettingsDraft.ModelDialog
	d.Open = true
	d.Provider = "magpie"
	d.ID = "auto/deepseek-v4.1-flash"
	return app, d
}

// TestSettingsModelRequestOverrides_DeleteBodyRow 复现线上崩溃：
// 在 range d.CustomBody 的循环体内删除元素，range 的长度在循环开始时就固定，
// 下一轮 d.BodyDraft[i] 越界（panic: index out of range [1] with length 1）。
//
// 空的 body（Key 与值都没填）最容易触发：删除后立刻少一条，且没有任何
// 用户输入把 i 推回去。日志里那次崩溃正是这条路径。
func TestSettingsModelRequestOverrides_DeleteBodyRow(t *testing.T) {
	app, d := newOverridesTestApp(t)
	d.CustomBody = []config.CustomBody{{}, {}}
	d.BodyDraft = []string{"", ""}

	tt := ui.NewTester(func(c *ui.Context) {
		app.settingsModelRequestOverrides(c, theme.TokensOf(c), d)
	}, 520, 720)
	tt.Frame()

	if err := tt.Click("删除该 Body 字段"); err != nil {
		t.Fatalf("click delete: %v", err)
	}
	// 崩溃发生在删除后的这一帧：循环继续走到已不存在的下标。
	tt.Frame()

	if len(d.CustomBody) != 1 || len(d.BodyDraft) != 1 {
		t.Fatalf("rows = %d/%d, want 1/1", len(d.CustomBody), len(d.BodyDraft))
	}
}

// TestSettingsModelRequestOverrides_DeleteHeaderRow 请求头是同一写法，
// 只是尚未被触发；一并钉住。
func TestSettingsModelRequestOverrides_DeleteHeaderRow(t *testing.T) {
	app, d := newOverridesTestApp(t)
	d.CustomHeaders = []config.CustomHeader{{}, {}}

	tt := ui.NewTester(func(c *ui.Context) {
		app.settingsModelRequestOverrides(c, theme.TokensOf(c), d)
	}, 520, 720)
	tt.Frame()

	if err := tt.Click("删除该请求头"); err != nil {
		t.Fatalf("click delete: %v", err)
	}
	tt.Frame()

	if len(d.CustomHeaders) != 1 {
		t.Fatalf("CustomHeaders = %d, want 1", len(d.CustomHeaders))
	}
}

// TestSettingsModelRequestOverrides_DeleteLastRow 删到只剩一条再删空：
// 循环在末尾删除时最容易越界，也最容易在下一帧渲染空列表时出错。
func TestSettingsModelRequestOverrides_DeleteLastRow(t *testing.T) {
	app, d := newOverridesTestApp(t)
	d.CustomBody = []config.CustomBody{{}}
	d.BodyDraft = []string{""}

	tt := ui.NewTester(func(c *ui.Context) {
		app.settingsModelRequestOverrides(c, theme.TokensOf(c), d)
	}, 520, 720)
	tt.Frame()

	if err := tt.Click("删除该 Body 字段"); err != nil {
		t.Fatalf("click delete: %v", err)
	}
	tt.Frame()

	if len(d.CustomBody) != 0 || len(d.BodyDraft) != 0 {
		t.Fatalf("rows = %d/%d, want 0/0", len(d.CustomBody), len(d.BodyDraft))
	}
}

// TestSettingsModelRequestOverrides_DeleteMiddleRowKeepsPairing 删中间一行时
// CustomBody 与 BodyDraft 必须成对删除：只删一边会让后续行的 Key 与 JSON
// 文本错位到别的条目上（界面看不出，保存后配置就错了）。
func TestSettingsModelRequestOverrides_DeleteMiddleRowKeepsPairing(t *testing.T) {
	app, d := newOverridesTestApp(t)
	d.CustomBody = []config.CustomBody{
		{Key: "a", Value: []byte(`{"a":1}`)},
		{Key: "b", Value: []byte(`{"b":2}`)},
		{Key: "c", Value: []byte(`{"c":3}`)},
	}
	d.BodyDraft = []string{`{"a":1}`, `{"b":2}`, `{"c":3}`}

	tt := ui.NewTester(func(c *ui.Context) {
		app.settingsModelRequestOverrides(c, theme.TokensOf(c), d)
	}, 520, 720)
	tt.Frame()

	// 删第一个：剩下 b、c 必须仍然成对。
	if err := tt.Click("删除该 Body 字段"); err != nil {
		t.Fatalf("click delete: %v", err)
	}
	tt.Frame()

	if len(d.CustomBody) != 2 || len(d.BodyDraft) != 2 {
		t.Fatalf("rows = %d/%d, want 2/2", len(d.CustomBody), len(d.BodyDraft))
	}
	if d.CustomBody[0].Key != "b" || d.BodyDraft[0] != `{"b":2}` {
		t.Fatalf("配对错位：key=%q draft=%q", d.CustomBody[0].Key, d.BodyDraft[0])
	}
	if d.CustomBody[1].Key != "c" || d.BodyDraft[1] != `{"c":3}` {
		t.Fatalf("配对错位：key=%q draft=%q", d.CustomBody[1].Key, d.BodyDraft[1])
	}
}
