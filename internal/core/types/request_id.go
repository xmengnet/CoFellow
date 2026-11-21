package types

import (
	"strconv"
	"sync"
	"time"
)

// NewRequestID 生成交互请求（工具审批 / 澄清提问 / 方案批准）的唯一 ID。
//
// 格式：<进程启动纳秒时间戳>-<自增序号>，进程内唯一。
// 交互请求的等待期是单进程内的生命周期（不落盘、seat 回收即失效），
// 因此不需要跨进程唯一；跨设备答复按 (sessionID, requestID) 路由到持有者。
//
// kernel-ui-decoupling-spec.md §10.2：请求表从 UI 下沉到内核后，
// permission.RequestBroker 与 plan.Controller 共用同一套 ID 生成。
var (
	requestIDMu     sync.Mutex
	requestIDSeq    uint64
	requestIDPrefix = strconv.FormatInt(time.Now().UnixNano(), 10)
)

// NewRequestID 返回一个新的请求 ID。
func NewRequestID() string {
	requestIDMu.Lock()
	defer requestIDMu.Unlock()
	requestIDSeq++
	return requestIDPrefix + "-" + strconv.FormatUint(requestIDSeq, 10)
}
