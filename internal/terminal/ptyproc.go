package terminal

// ptyProc 是该平台的伪终端后端。
//
// POSIX（ptyproc_unix.go）实现为 /dev/ptmx + creack/pty；
// Windows（ptyproc_windows.go）实现为 ConPTY（CreatePseudoConsole）。
// Session 只通过这个接口读写屏幕与尺寸，因此滚动回溯、快照、
// WebSocket 流式下发这些上层逻辑与平台完全无关。
type ptyProc interface {
	// Read 返回 shell 的输出；会话结束后返回 io.EOF。
	Read(p []byte) (int, error)
	// Write 把按键字节写进 shell 的输入。
	Write(b []byte) (int, error)
	// Resize 设置终端网格尺寸（单位：字符格）。
	Resize(cols, rows int) error
	// Close 结束会话并回收子进程。
	Close() error
}
