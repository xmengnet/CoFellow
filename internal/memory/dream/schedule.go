package dream

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	// MinInterval 是两次自动整合之间的最小间隔（对齐原版
	// AUTO_DREAM_MINIMUM_INTERVAL_MS = 24h）。整合要读全库 + 一次模型调用，
	// 不是每轮该做的事。
	MinInterval = 24 * time.Hour

	// debounceInterval 是失败/空跑之后的防抖（对齐原版 10 分钟）。
	// 没有它时，一个持续超限的记忆库会在每轮收尾都触发一次模型调用。
	debounceInterval = 10 * time.Minute
)

// autoState 记录自动整合的时间戳，落盘在记忆目录下的隐藏文件里。
//
// 为什么不用锁文件兼任：.consolidate-lock 只表达「谁正在整理」，
// 生命周期只有一次运行；而「上次什么时候整理过」必须跨进程、跨重启保留，
// 否则每次启动都会立刻整理一遍。
const autoStateFile = ".consolidate-state"

// shouldAutoConsolidate 判断此刻是否值得自动整理。
//
// 返回 false 的三种情况：距上次成功不足 MinInterval、距上次尝试不足
// debounceInterval、或状态文件读不出来但存在（宁可跳过也不盲目整理）。
func shouldAutoConsolidate(baseDir string, now time.Time) bool {
	state := readAutoState(baseDir)
	last := state.lastAttempt

	if last.IsZero() {
		// 从未整理过：允许立刻整理一次，避免新库因为「没记录」而永远不整理。
		return true
	}
	if state.lastSuccess {
		return now.Sub(last) >= MinInterval
	}
	return now.Sub(last) >= debounceInterval
}

// markAutoConsolidate 记录一次整合尝试的结果。
//
// 写失败不影响主流程：整合已经发生，状态文件只是节流用的提示。
func markAutoConsolidate(baseDir string, success bool, now time.Time) {
	path := filepath.Join(baseDir, autoStateFile)
	content := strconv.FormatInt(now.Unix(), 10)
	if success {
		content += "\nok"
	}
	_ = os.WriteFile(path, []byte(content+"\n"), 0o644)
}

type autoState struct {
	lastAttempt time.Time
	lastSuccess bool
}

// readAutoState 读取状态文件；任何异常都按「没有记录」处理。
func readAutoState(baseDir string) autoState {
	data, err := os.ReadFile(filepath.Join(baseDir, autoStateFile))
	if err != nil {
		return autoState{}
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) == 0 {
		return autoState{}
	}
	sec, err := strconv.ParseInt(strings.TrimSpace(lines[0]), 10, 64)
	if err != nil {
		return autoState{}
	}
	state := autoState{lastAttempt: time.Unix(sec, 0)}
	if len(lines) > 1 && strings.TrimSpace(lines[1]) == "ok" {
		state.lastSuccess = true
	}
	return state
}

// timeNow 是可替换的时钟，供测试注入固定时间。
func timeNow() time.Time { return time.Now() }
