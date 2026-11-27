package config

import (
	"testing"
)

// TestBehaviorConfig_DefaultUnset 关闭行为默认「未设置」：
// 首次点关闭要询问一次，不能替用户做决定。
func TestBehaviorConfig_DefaultUnset(t *testing.T) {
	var b BehaviorConfig
	b.Normalize()
	if b.CloseAction != CloseActionUnset {
		t.Fatalf("close action = %q, want %q", b.CloseAction, CloseActionUnset)
	}
}

// TestBehaviorConfig_ExplicitKept 显式选择必须被保留（Normalize 不能覆盖用户决定）。
func TestBehaviorConfig_ExplicitKept(t *testing.T) {
	for _, want := range []string{CloseActionMinimize, CloseActionQuit} {
		b := BehaviorConfig{CloseAction: want}
		b.Normalize()
		if b.CloseAction != want {
			t.Fatalf("close action = %q, want %q", b.CloseAction, want)
		}
	}
}

// TestBehaviorConfig_UnknownFallsBackToUnset 手改配置写成未知值 → 回落为未设置，
// 下次关闭重新询问，而不是静默采用一个用户没选过的行为。
func TestBehaviorConfig_UnknownFallsBackToUnset(t *testing.T) {
	b := BehaviorConfig{CloseAction: "explode"}
	b.Normalize()
	if b.CloseAction != CloseActionUnset {
		t.Fatalf("unknown close action should fall back to unset, got %q", b.CloseAction)
	}
}

// TestBehaviorConfig_Persists ShouldCloseToTray / ShouldQuit 语义正确。
func TestBehaviorConfig_Semantics(t *testing.T) {
	if (BehaviorConfig{CloseAction: CloseActionMinimize}).ShouldQuit() {
		t.Fatal("minimize must not quit")
	}
	if !(BehaviorConfig{CloseAction: CloseActionMinimize}).ShouldCloseToTray() {
		t.Fatal("minimize must close to tray")
	}
	if !(BehaviorConfig{CloseAction: CloseActionQuit}).ShouldQuit() {
		t.Fatal("quit must quit")
	}
	if (BehaviorConfig{CloseAction: CloseActionQuit}).ShouldCloseToTray() {
		t.Fatal("quit must not close to tray")
	}
	// 未设置时既不静默退出也不静默隐藏：宿主必须先询问。
	if (BehaviorConfig{CloseAction: CloseActionUnset}).ShouldQuit() {
		t.Fatal("unset must not decide to quit")
	}
	if (BehaviorConfig{CloseAction: CloseActionUnset}).ShouldCloseToTray() {
		t.Fatal("unset must not decide to hide")
	}
}

// TestBehaviorConfig_ToolLoadingDefaultsToDefer 工具加载默认按需：
// 旧配置没有该字段时必须收敛到 defer，否则升级后仍会每轮全量下发 80+ schema。
func TestBehaviorConfig_ToolLoadingDefaultsToDefer(t *testing.T) {
	var b BehaviorConfig
	b.Normalize()
	if b.ToolLoading != ToolLoadingDefer {
		t.Fatalf("tool loading = %q, want %q", b.ToolLoading, ToolLoadingDefer)
	}
	if !b.ToolLoadingDeferred() {
		t.Fatal("missing toolLoading must be treated as deferred")
	}
}

// TestBehaviorConfig_ToolLoadingExplicitKept 显式选择必须保留；未知值回落为按需。
func TestBehaviorConfig_ToolLoadingExplicitKept(t *testing.T) {
	b := BehaviorConfig{ToolLoading: ToolLoadingFull}
	b.Normalize()
	if b.ToolLoading != ToolLoadingFull || b.ToolLoadingDeferred() {
		t.Fatalf("explicit full must be kept, got %q deferred=%v", b.ToolLoading, b.ToolLoadingDeferred())
	}

	b = BehaviorConfig{ToolLoading: "sometimes"}
	b.Normalize()
	if b.ToolLoading != ToolLoadingDefer {
		t.Fatalf("unknown tool loading should fall back to defer, got %q", b.ToolLoading)
	}
}
