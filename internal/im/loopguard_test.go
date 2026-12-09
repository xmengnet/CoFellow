package im

// loopguard_test.go：回声闸的判据边界。
//
// 这几条测试的核心是「别误杀正常对话」：密度阈值与 hop 上限都必须
// 只在机器人形态下触发。

import (
	"testing"
	"time"
)

// fakeClock 是可控时钟，测试里不用真的等 5 分钟。
type fakeClock struct {
	t time.Time
}

func (c *fakeClock) Now() time.Time          { return c.t }
func (c *fakeClock) Advance(d time.Duration) { c.t = c.t.Add(d) }

func newTestGuard(clk *fakeClock) *LoopGuard {
	return NewLoopGuard(LoopOptions{Now: clk.Now})
}

func TestLoopGuard_HumanConversationNeverTrips(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	g := newTestGuard(clk)

	// 人手极速输入：20 秒一条，连发 15 条——远低于 20 条/5 分钟的阈值。
	for i := 0; i < 15; i++ {
		d := g.Observe("telegram:1:group:-1", true)
		if d.Drop {
			t.Fatalf("第 %d 条人类消息被拦：%s", i+1, d.Reason)
		}
		if d.Hops != 0 {
			t.Fatalf("人类消息不该累计 hop，实际 %d", d.Hops)
		}
		clk.Advance(20 * time.Second)
	}
}

func TestLoopGuard_RapidEchoTrips(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	g := newTestGuard(clk)

	var decision LoopDecision
	tripped := false
	// 每 10 秒一条 bot 消息（真实互刷的典型节奏）。
	for i := 0; i < 40; i++ {
		decision = g.Observe("telegram:1:group:-1", false)
		if decision.Drop {
			tripped = true
			break
		}
		clk.Advance(10 * time.Second)
	}
	if !tripped {
		t.Fatal("高频机器人回声没有被拦下")
	}
	if !decision.Notify {
		t.Fatal("首次判定为回声时必须回一句提示，静默丢弃会让用户以为 bot 挂了")
	}
	if decision.Reason == "" {
		t.Fatal("提示文案不能为空")
	}
}

func TestLoopGuard_SlowEchoTripsByHops(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	g := newTestGuard(clk)

	// 慢频回声：每 2 分钟一条，密度永远压在阈值下（5 分钟只有 ~2.5 条），
	// 但往返次数会一直涨。这正是密度阈值抓不到的形态。
	// 前 maxHops 次放行，第 maxHops+1 次才拦。
	for i := 0; i < DefaultLoopMaxHops; i++ {
		d := g.Observe("telegram:1:group:-1", false)
		if d.Drop {
			t.Fatalf("第 %d 次往返就拦下了，应当允许 %d 次", i+1, DefaultLoopMaxHops)
		}
		clk.Advance(2 * time.Minute)
	}
	if d := g.Observe("telegram:1:group:-1", false); !d.Drop {
		t.Fatalf("连续往返超过 %d 次仍未被拦下（hops=%d）", DefaultLoopMaxHops, d.Hops)
	}
}

func TestLoopGuard_CooldownOnlyNotifiesOnce(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	g := newTestGuard(clk)

	// 打到触发为止。
	for i := 0; i < 40; i++ {
		if d := g.Observe("telegram:1:group:-1", false); d.Drop {
			if !d.Notify {
				t.Fatal("触发时应回一次提示")
			}
			break
		}
		clk.Advance(10 * time.Second)
	}

	// 静默期内的后续事件：全部丢弃，但只有第一次回提示。
	notifyCount := 0
	for i := 0; i < 10; i++ {
		d := g.Observe("telegram:1:group:-1", false)
		if !d.Drop {
			t.Fatalf("静默期内第 %d 条没有被丢弃", i+1)
		}
		if d.Notify {
			notifyCount++
		}
		clk.Advance(10 * time.Second)
	}
	if notifyCount != 0 {
		t.Fatalf("静默期内又回了 %d 次提示：等于用提示消息继续刷屏", notifyCount)
	}
}

func TestLoopGuard_HumanResetsCooldown(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	g := newTestGuard(clk)

	for i := 0; i < 40; i++ {
		if d := g.Observe("telegram:1:group:-1", false); d.Drop {
			break
		}
		clk.Advance(10 * time.Second)
	}
	// 确认已在静默期。
	if d := g.Observe("telegram:1:group:-1", false); !d.Drop {
		t.Fatal("应当处于静默期")
	}

	// 人类说话 = 显式复位：这是唯一的人工干预入口。
	if d := g.Observe("telegram:1:group:-1", true); d.Drop {
		t.Fatal("人类消息不该被丢：闸的目的是拦住无人看管的互刷")
	}
	if d := g.Observe("telegram:1:group:-1", false); d.Drop {
		t.Fatalf("人类介入后 bot 消息仍被拦：%s", d.Reason)
	}
}

func TestLoopGuard_RoutesAreIsolated(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	g := newTestGuard(clk)

	for i := 0; i < 40; i++ {
		if d := g.Observe("telegram:1:group:-1", false); d.Drop {
			break
		}
		clk.Advance(10 * time.Second)
	}
	if d := g.Observe("telegram:1:group:-1", false); !d.Drop {
		t.Fatal("群 A 应当已被拦")
	}
	// 另一个群（以及私聊）不受牵连。
	if d := g.Observe("telegram:1:group:-2", false); d.Drop {
		t.Fatal("一个群被判回声不能连带停掉别的群")
	}
	if d := g.Observe("telegram:1:private:9", false); d.Drop {
		t.Fatal("一个群被判回声不能连带停掉私聊")
	}
}

func TestLoopGuard_CooldownExpiryClearsWindow(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	g := NewLoopGuard(LoopOptions{
		Now:       clk.Now,
		Cooldown:  10 * time.Minute,
		Threshold: 5,
		Window:    time.Minute,
	})

	for i := 0; i < 10; i++ {
		if d := g.Observe("k", false); d.Drop {
			break
		}
		clk.Advance(time.Second)
	}
	// 静默期结束后第一条不该立刻又被历史事件判死。
	clk.Advance(11 * time.Minute)
	if d := g.Observe("k", false); d.Drop {
		t.Fatalf("静默期刚过就被历史事件再判一次：%s", d.Reason)
	}
}

func TestLoopGuard_SweepRemovesIdleRoutes(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	g := newTestGuard(clk)

	g.Observe("a", true)
	clk.Advance(time.Hour)
	g.Observe("b", true)

	if removed := g.Sweep(30 * time.Minute); removed != 1 {
		t.Fatalf("清理了 %d 条，want 1（只剩 a 该被清）", removed)
	}
	if removed := g.Sweep(30 * time.Minute); removed != 0 {
		t.Fatalf("再清一次不该有可清项，实际 %d", removed)
	}
}

func TestLoopGuard_NilAndEmptyAreSafe(t *testing.T) {
	var g *LoopGuard
	if d := g.Observe("k", false); d.Drop {
		t.Fatal("nil guard 不应拦截")
	}
	if n := g.Sweep(time.Hour); n != 0 {
		t.Fatal("nil guard 的 Sweep 应返回 0")
	}
	if d := newTestGuard(&fakeClock{t: time.Unix(0, 0)}).Observe("", false); d.Drop {
		t.Fatal("空路由键不应被拦")
	}
}
