package agent

import (
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/model"
)

// TestBuiltinTools_LocalSearchGating 服务端联网生效后，本地搜索工具与
// web-search 技能必须一起下架，且下架范围随实际覆盖能力变化。
//
// 三条路径（请求层摘 schema、执行层禁调用、技能清单下架）共用同一份
// model.LocalSearchToolNames 判定，本用例锁住它们的一致性。
func TestBuiltinTools_LocalSearchGating(t *testing.T) {
	cases := []struct {
		name string
		// builtin 是模型勾选的服务端内置工具（规范名）。
		builtin []string
		// wantSkill 表示 web-search 技能是否应下架（本地 WebSearch 被摘掉）。
		wantSkill bool
		// wantTools 是本地工具黑名单的期望项数。
		wantTools int
	}{
		{
			name:      "搜索加读取：两者都下架",
			builtin:   []string{"deepseek_web_search", "deepseek_read_url"},
			wantSkill: true,
			wantTools: 5, // websearch, web_search, web_fetch, webfetch, fetch
		},
		{
			name:      "只开搜索：只摘 WebSearch",
			builtin:   []string{"deepseek_web_search"},
			wantSkill: true,
			wantTools: 2, // websearch, web_search
		},
		{
			name: "只开读取：本地 WebSearch 仍可用，技能不下架",
			// read_url 在部分中转上接受参数却不真正开页，不能因为它
			// 就把本地搜索能力连带砍掉。
			builtin:   []string{"deepseek_read_url"},
			wantSkill: false,
			wantTools: 3, // web_fetch, webfetch, fetch
		},
		{
			name:      "未启用任何服务端工具：本地工具全保留",
			builtin:   nil,
			wantSkill: false,
			wantTools: 0,
		},
		{
			name:      "只开出图：与联网无关",
			builtin:   []string{"image_generation"},
			wantSkill: false,
			wantTools: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.AppConfig{}
			cfg.Model.BuiltinTools = tc.builtin

			skills := disabledSkillsForBuiltinToolsOf(cfg)
			gotSkill := len(skills) == 1 && skills[0] == "web-search"
			if gotSkill != tc.wantSkill {
				t.Fatalf("技能下架 = %v, want web-search 下架=%v", skills, tc.wantSkill)
			}

			tools := model.LocalSearchToolNames(tc.builtin)
			if len(tools) != tc.wantTools {
				t.Fatalf("工具黑名单 = %v（%d 项），want %d 项", tools, len(tools), tc.wantTools)
			}
		})
	}
}
