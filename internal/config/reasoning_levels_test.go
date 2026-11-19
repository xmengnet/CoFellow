package config

import "testing"

// TestMergeReasoningLevelsKeepsProviderVariants 验证真实供应商档位不会被折成三档。
//
// 回归背景：旧实现把 max/xhigh 折叠成 high、丢弃 none，
// 导致 `/v1/models` 已声明四档以上的模型在设置页刷新后只剩两到三档。
func TestMergeReasoningLevelsKeepsProviderVariants(t *testing.T) {
	cases := []struct {
		name string
		in   [][]string
		want []string
	}{
		{
			name: "low/high/max 保留三档",
			in:   [][]string{{"low", "high", "max"}},
			want: []string{"low", "high", "max"},
		},
		{
			name: "五档按强度排序",
			in:   [][]string{{"max", "low", "xhigh", "medium", "high"}},
			want: []string{"low", "medium", "high", "xhigh", "max"},
		},
		{
			name: "关闭档与极致档保留",
			in:   [][]string{{"ultra", "none", "low", "high", "max"}},
			want: []string{"none", "low", "high", "max", "ultra"},
		},
		{
			name: "本地旧值与远端新值取并集",
			in:   [][]string{{"low", "high"}, {"low", "high", "max"}},
			want: []string{"low", "high", "max"},
		},
		{
			name: "等价写法只去重不降级",
			in:   [][]string{{"off", "minimal", "min", "extra-high", "xhigh"}},
			want: []string{"none", "minimal", "xhigh"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := MergeReasoningLevels(tc.in...)
			if len(got) != len(tc.want) {
				t.Fatalf("levels = %v, want %v", got, tc.want)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Fatalf("levels[%d] = %q, want %q (all=%v)", i, got[i], tc.want[i], got)
				}
			}
		})
	}
}
