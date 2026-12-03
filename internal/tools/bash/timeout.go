package bash

import (
	"os"
	"strconv"
	"strings"
)

// 前台 Bash 的等待预算（对齐原版 ZCode 的 bootstrap 策略）：
// 默认 120s，最多 600s；可用环境变量覆盖，但上限不会低于默认值
// ——否则「默认值本身超过上限」会让每次调用都被截断。
const (
	defaultForegroundTimeoutMs = 120_000
	maxForegroundTimeoutMs     = 600_000

	envDefaultTimeout = "BASH_DEFAULT_TIMEOUT_MS"
	envMaxTimeout     = "BASH_MAX_TIMEOUT_MS"
)

// foregroundTimeoutPolicy 返回当前进程生效的 (默认值, 上限)。
func foregroundTimeoutPolicy() (def, max int) {
	def = defaultForegroundTimeoutMs
	if v, ok := readTimeoutEnv(envDefaultTimeout); ok {
		def = v
	}
	max = maxForegroundTimeoutMs
	if v, ok := readTimeoutEnv(envMaxTimeout); ok {
		max = v
	}
	if max < def {
		max = def
	}
	return def, max
}

// readTimeoutEnv 按十进制解析毫秒环境变量；缺失或非法时返回 false。
func readTimeoutEnv(key string) (int, bool) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return 0, false
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

// clampForegroundTimeout 把调用方请求的毫秒数收敛到 [默认值, 上限]：
// 0 或负数表示未指定，取默认值；超过上限按上限执行（与原版
// Math.min(input.timeout || default, max) 一致）。
func clampForegroundTimeout(requested int) int {
	def, max := foregroundTimeoutPolicy()
	if requested <= 0 {
		return def
	}
	if requested > max {
		return max
	}
	return requested
}
