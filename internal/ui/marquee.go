package ui

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// 长标题在侧栏单行展示时，鼠标悬停横向滚动（跑马灯），
// 避免用省略号把任务名截得看不懂；离开悬停立即复位。

type titleMarquee struct {
	offset float32
	last   time.Time
}

// marqueeSpeed 悬停滚动速度（DIP/秒）。
const marqueeSpeed = 36

// titleScrollOffset 计算当前标题的横向偏移。
// 只有文本宽度超过可用宽度且行处于悬停状态时才滚动；否则复位并返回 0。
func (app *ChatApp) titleScrollOffset(c *ui.Context, id, text string, avail float32, hovered bool) float32 {
	textW, _ := c.MeasureText(0, ui.Span{Text: text, Size: 13})
	if !hovered || textW <= avail || avail <= 0 {
		app.setMarqueeOffset(id, 0, c.Now())
		return 0
	}

	app.mu.Lock()
	if app.TitleMarquees == nil {
		app.TitleMarquees = make(map[string]*titleMarquee)
	}
	st, ok := app.TitleMarquees[id]
	if !ok || st == nil {
		st = &titleMarquee{last: c.Now()}
		app.TitleMarquees[id] = st
	}
	last := st.last
	st.last = c.Now()
	offset := st.offset
	loop := textW + 32
	if last.IsZero() {
		last = c.Now()
	}
	dt := c.Now().Sub(last)
	if dt <= 0 {
		dt = 16 * time.Millisecond
	}
	// 一帧里时间跳得太大（例如测试 Advance 或掉帧）按 100ms 计，避免一次跳太远。
	if dt > 100*time.Millisecond {
		dt = 100 * time.Millisecond
	}
	offset += float32(dt.Seconds()) * marqueeSpeed
	if offset >= loop {
		offset = 0
	}
	st.offset = offset
	app.mu.Unlock()
	return offset
}

// setMarqueeOffset 复位指定标题的滚动偏移（不持锁版本，供非悬停路径使用）。
func (app *ChatApp) setMarqueeOffset(id string, offset float32, now time.Time) {
	app.mu.Lock()
	defer app.mu.Unlock()
	if app.TitleMarquees == nil {
		return
	}
	if st, ok := app.TitleMarquees[id]; ok && st != nil {
		st.offset = offset
		st.last = now
	}
}
