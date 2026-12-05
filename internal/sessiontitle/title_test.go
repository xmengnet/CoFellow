package sessiontitle

import (
	"context"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// stubTitleClient 是标题调用的桩客户端：只回固定文本，并记录收到的消息。
type stubTitleClient struct {
	reply    string
	err      error
	messages []types.ModelMessage
}

func (s *stubTitleClient) Chat(_ context.Context, messages []types.ModelMessage, _ []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	s.messages = messages
	if s.err != nil {
		return nil, s.err
	}
	return &loop.ModelStepResponse{Text: s.reply}, nil
}

func TestClean(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"纯 JSON", `{"title":"修复登录验证码流程"}`, "修复登录验证码流程"},
		{"带说明的 JSON", `标题如下：{"title":"整理侧栏任务列表"} 希望有帮助`, "整理侧栏任务列表"},
		{"围栏 JSON", "```json\n{\"title\":\"排查网关 400 错误\"}\n```", "排查网关 400 错误"},
		{"思考块", " thinking先想一下用户要什么</think>{\"title\":\"实现标题自动命名\"}", "实现标题自动命名"},
		{"普通首行", "重构记忆召回链路\n\n补充说明不要用", "重构记忆召回链路"},
		{"引号与尾部标点", `"修复 bug。"`, "修复 bug"},
		{"markdown 前缀", "### 增删改查接口对齐", "增删改查接口对齐"},
		{"压缩空白", "  实现   会话   标题  ", "实现 会话 标题"},
		{"纯符号", "!!! --- ...", ""},
		{"空", "   ", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Clean(tc.raw); got != tc.want {
				t.Fatalf("Clean(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}

	long := strings.Repeat("标", MaxTitleChars+20)
	got := Clean(long)
	if len([]rune(got)) != MaxTitleChars {
		t.Fatalf("long title runes = %d, want %d", len([]rune(got)), MaxTitleChars)
	}
	if !strings.HasSuffix(got, "...") {
		t.Fatalf("long title must end with ellipsis: %q", got)
	}
}

func TestGenerateWithClient(t *testing.T) {
	stub := &stubTitleClient{reply: `{"title":"接入首轮标题生成"}`}
	if got := GenerateWithClient(context.Background(), stub, "帮我实现标题生成"); got != "接入首轮标题生成" {
		t.Fatalf("title = %q, want 接入首轮标题生成", got)
	}
	// 请求必须是 system + user 两条，user 是首条输入。
	if len(stub.messages) != 2 {
		t.Fatalf("messages = %d, want 2", len(stub.messages))
	}
	if stub.messages[0].Role != types.RoleSystem || stub.messages[1].Role != types.RoleUser {
		t.Fatalf("roles = %q/%q, want system/user", stub.messages[0].Role, stub.messages[1].Role)
	}
	if stub.messages[1].Content.Text != "帮我实现标题生成" {
		t.Fatalf("user seed = %q", stub.messages[1].Content.Text)
	}

	if got := GenerateWithClient(context.Background(), &stubTitleClient{err: context.DeadlineExceeded}, "任何输入"); got != "" {
		t.Fatalf("error case title = %q, want empty", got)
	}
	if got := GenerateWithClient(context.Background(), &stubTitleClient{reply: `{"title":""}`}, "任何输入"); got != "" {
		t.Fatalf("empty title case = %q, want empty", got)
	}
	if got := GenerateWithClient(context.Background(), nil, "任何输入"); got != "" {
		t.Fatalf("nil client = %q, want empty", got)
	}
}

func TestShouldGenerate(t *testing.T) {
	if ShouldGenerate("  ") {
		t.Fatalf("blank seed must not generate")
	}
	if ShouldGenerate("看看这个") { // 4 字
		t.Fatalf("short seed must keep the local title")
	}
	if ShouldGenerate("帮我看看这个项目") { // 8 字，仍不足 10
		t.Fatalf("8-char seed must not generate")
	}
	if !ShouldGenerate("帮我看看这个项目里的代码") { // 12 字
		t.Fatalf("long enough seed should generate")
	}
	// 空白折叠后按有效字符数计算。
	if ShouldGenerate("a  b   c    d     e") {
		t.Fatalf("collapsed short latin seed must not generate")
	}
}

func TestNormalizeSeedTruncates(t *testing.T) {
	seed := strings.Repeat("长", MaxSeedChars+50)
	got := NormalizeSeed(seed)
	if len([]rune(got)) != MaxSeedChars {
		t.Fatalf("seed runes = %d, want %d", len([]rune(got)), MaxSeedChars)
	}
	if normalized := NormalizeSeed("第一行\n第二行\t第三行"); normalized != "第一行 第二行 第三行" {
		t.Fatalf("normalized = %q", normalized)
	}
}
