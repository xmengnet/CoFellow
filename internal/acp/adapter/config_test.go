package adapter

import (
	"testing"

	"liyp.cc/cofellow/internal/acp"
)

// TestConfigOptions_DefaultModelFallback 验证会话没有显式模型时，
// configOptions 的当前值回落到全局默认，而不是模型列表第一项。
//
// 这是「界面显示 A、请求发给 B」的回归点：运行时用的是全局 selection，
// 列表第一项只是碰巧排在最前的另一个模型。
func TestConfigOptions_DefaultModelFallback(t *testing.T) {
	a, st, _ := newProjector(t)
	a.cfg.Models = func() []ModelChoice {
		return []ModelChoice{
			{Value: "p/first", Name: "First"},
			{Value: "p/global", Name: "Global"},
		}
	}
	a.cfg.SessionModel = func(string) (string, string, string) { return "", "", "" }
	a.cfg.DefaultModel = func() (string, string, string) { return "p", "global", "high" }

	var model *acp.ConfigOption
	for _, opt := range a.configOptions(st) {
		if opt.ID == configIDModel {
			o := opt
			model = &o
		}
	}
	if model == nil {
		t.Fatalf("没有 model 配置项")
	}
	if model.CurrentValue != "p/global" {
		t.Fatalf("current = %v，期望回落到全局默认 p/global", model.CurrentValue)
	}
}

// TestConfigOptions_SessionModelWins 验证会话显式模型优先于全局默认。
func TestConfigOptions_SessionModelWins(t *testing.T) {
	a, st, _ := newProjector(t)
	a.cfg.Models = func() []ModelChoice {
		return []ModelChoice{
			{Value: "p/first", Name: "First"},
			{Value: "p/session", Name: "Session"},
		}
	}
	a.cfg.SessionModel = func(string) (string, string, string) { return "p", "session", "low" }
	a.cfg.DefaultModel = func() (string, string, string) { return "p", "first", "high" }

	var model *acp.ConfigOption
	for _, opt := range a.configOptions(st) {
		if opt.ID == configIDModel {
			o := opt
			model = &o
		}
	}
	if model == nil {
		t.Fatalf("没有 model 配置项")
	}
	if model.CurrentValue != "p/session" {
		t.Fatalf("current = %v，期望会话自己的模型 p/session", model.CurrentValue)
	}
}
