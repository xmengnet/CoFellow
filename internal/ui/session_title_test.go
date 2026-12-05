package ui

import (
	"testing"

	"liyp.cc/cofellow/internal/session"
)

// TestDisplaySessionTitleStripsProjectPrefix 覆盖用户反馈「项目下面任务命名能不能
// 不带前面的项目名称」：落在磁盘上的标题仍带「<项目名> · 」，但侧栏/顶栏/搜索
// 展示时必须剥掉，与 Web 端 cleanSessionTitle 保持一致。
func TestDisplaySessionTitleStripsProjectPrefix(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Projects = []*ProjectItem{{ID: "proj_cof", Name: "CoFellow", Path: "/tmp/cof"}}

	cases := []struct {
		name string
		meta session.SessionMeta
		want string
	}{
		{
			name: "项目内任务剥掉前缀",
			meta: session.SessionMeta{ProjectID: "proj_cof", Title: "CoFellow · 简单看下当前项目"},
			want: "简单看下当前项目",
		},
		{
			name: "标题不以项目名开头时原样保留",
			meta: session.SessionMeta{ProjectID: "proj_cof", Title: "修复登录样式"},
			want: "修复登录样式",
		},
		{
			name: "前缀剥完为空时回落到原标题",
			meta: session.SessionMeta{ProjectID: "proj_cof", Title: "CoFellow · "},
			want: "CoFellow ·",
		},
		{
			name: "未归类任务不剥",
			meta: session.SessionMeta{ProjectID: "", Title: "CoFellow · 独立任务里的同名开头"},
			want: "CoFellow · 独立任务里的同名开头",
		},
		{
			name: "项目已删除（孤儿）时不猜前缀",
			meta: session.SessionMeta{ProjectID: "proj_gone", Title: "Old · 任务"},
			want: "Old · 任务",
		},
		{
			name: "空标题给占位名",
			meta: session.SessionMeta{ProjectID: "proj_cof", Title: "   "},
			want: "未命名任务",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := app.displaySessionTitle(tc.meta); got != tc.want {
				t.Fatalf("displaySessionTitle = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestStripProjectTitlePrefix 纯函数边界：只剥「完全匹配 + 分隔符」的前缀。
func TestStripProjectTitlePrefix(t *testing.T) {
	cases := []struct{ title, project, want string }{
		{"CoFellow · 任务", "CoFellow", "任务"},
		{"CoFellow · 任务", "Co", "CoFellow · 任务"}, // 不做模糊前缀匹配
		{"CoFellowX · 任务", "CoFellow", "CoFellowX · 任务"},
		{"任务", "CoFellow", "任务"},
		{"CoFellow · 任务", "", "CoFellow · 任务"},
	}
	for _, tc := range cases {
		if got := stripProjectTitlePrefix(tc.title, tc.project); got != tc.want {
			t.Fatalf("stripProjectTitlePrefix(%q, %q) = %q, want %q",
				tc.title, tc.project, got, tc.want)
		}
	}
}
