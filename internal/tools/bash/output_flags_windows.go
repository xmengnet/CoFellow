//go:build windows

package bash

// Windows 没有等价的 no-follow 打开标志；Go 的 os.OpenFile 直接走
// CreateFile，append 语义由平台实现，不需要额外标志。
const outputNoFollowFlag = 0
