package buddy

// persona_schedule.go：画像蒸馏的节流。
//
// 蒸馏要读整个记忆库并做一次模型调用，不能每轮都跑。除了成本，还有个更
// 要紧的原因：模型输出是非确定性的，每轮重写会让 USER.md 反复微变，
// 而 USER.md 在系统提示词里 —— 它一变，整段前缀缓存就失效。

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	// personaMinInterval 是两次成功蒸馏之间的最小间隔。
	//
	// 取 24h 与记忆整合同口径：「用户是谁」这类事实不会一天之内反复变化，
	// 更频繁地重写只会带来抖动而无收益。
	personaMinInterval = 24 * time.Hour

	// personaDebounce 是失败后的防抖窗口，避免模型持续不可用时每轮重试。
	personaDebounce = 10 * time.Minute

	// personaStateFile 记录上次蒸馏时间，放在伙伴 Home 下。
	//
	// 放在 Home 而不是 AppHome 全局：每个伙伴有自己的画像与记忆库，
	// 节流也应当各自独立。
	personaStateFile = ".persona-state"
)

// DistillIfNeeded 在节流窗口允许时才蒸馏。
//
// 返回是否真的写了文件；被节流挡下时返回 (false, nil) —— 「没跑」不是错误。
func (d *PersonaDistiller) DistillIfNeeded(ctx context.Context) (bool, error) {
	if d == nil || d.home == nil {
		return false, nil
	}
	if !shouldDistillPersona(d.home.Root, time.Now()) {
		return false, nil
	}
	ok, err := d.Distill(ctx)
	// 只在真正跑了模型时记录时间：没候选而跳过不该占用节流窗口。
	if ok || err != nil {
		markPersonaDistill(d.home.Root, err == nil, time.Now())
	}
	return ok, err
}

// shouldDistillPersona 判断此刻是否值得蒸馏。
func shouldDistillPersona(dir string, now time.Time) bool {
	last, success := readPersonaState(dir)
	if last.IsZero() {
		return true
	}
	if success {
		return now.Sub(last) >= personaMinInterval
	}
	return now.Sub(last) >= personaDebounce
}

// markPersonaDistill 记录一次蒸馏的时间与结果。写失败不影响主流程。
func markPersonaDistill(dir string, success bool, now time.Time) {
	content := strconv.FormatInt(now.Unix(), 10)
	if success {
		content += "\nok"
	}
	_ = os.WriteFile(filepath.Join(dir, personaStateFile), []byte(content+"\n"), 0o644)
}

// readPersonaState 读取状态；任何异常都按「没有记录」处理。
func readPersonaState(dir string) (last time.Time, success bool) {
	data, err := os.ReadFile(filepath.Join(dir, personaStateFile))
	if err != nil {
		return time.Time{}, false
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) == 0 {
		return time.Time{}, false
	}
	sec, err := strconv.ParseInt(strings.TrimSpace(lines[0]), 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	return time.Unix(sec, 0), len(lines) > 1 && strings.TrimSpace(lines[1]) == "ok"
}
