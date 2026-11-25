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

// TestClampReasoningLevelKeepsValidLevel 验证有效档位原样保留。
func TestClampReasoningLevelKeepsValidLevel(t *testing.T) {
	levels := []string{"low", "high", "max"}
	for _, want := range levels {
		if got := ClampReasoningLevel(levels, want); got != want {
			t.Errorf("ClampReasoningLevel(%v, %q) = %q, want %q", levels, want, got, want)
		}
	}
}

// TestClampReasoningLevelFallsBackNearMedium 验证失效档位回落到最接近中档的值，
// 而不是静默拉满到最高档。
//
// 回归背景：旧实现取 merged 末项（排序后的最高档，可能是 max/ultra），
// 一次普通的模型切换就会把推理强度悄悄提到最高，既费 token 又更容易触发上游 400。
func TestClampReasoningLevelFallsBackNearMedium(t *testing.T) {
	cases := []struct {
		name   string
		levels []string
		in     string
		want   string
	}{
		{name: "无档位返回空", levels: nil, in: "high", want: ""},
		{name: "low/high/max 回落到 high", levels: []string{"low", "high", "max"}, in: "ultra", want: "high"},
		{name: "带 none 的列表回落到 high", levels: []string{"none", "low", "high", "max"}, in: "xhigh", want: "high"},
		{name: "只有两档时取更低的那档", levels: []string{"low", "max"}, in: "ultra", want: "low"},
		{name: "空串输入也走中档", levels: []string{"low", "medium", "high"}, in: "", want: "medium"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClampReasoningLevel(tc.levels, tc.in); got != tc.want {
				t.Fatalf("ClampReasoningLevel(%v, %q) = %q, want %q", tc.levels, tc.in, got, tc.want)
			}
		})
	}
}
