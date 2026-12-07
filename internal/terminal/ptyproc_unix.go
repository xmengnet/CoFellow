//go:build !windows

package terminal

import (
	"os"
	"os/exec"

	"github.com/creack/pty"

	"liyp.cc/cofellow/pkg/shell"
)

// unixPty 是 POSIX 的伪终端后端：creack/pty 打开 /dev/ptmx 并把
// 子进程的 stdin/stdout/stderr 挂上去。
type unixPty struct {
	file *os.File
	cmd  *exec.Cmd
}

// startPTY 在 dir 下启动 shell（POSIX 版本）。
//
// spec 由调用方解析好（New 走 config.terminal.shell 偏好，测试直接给固定
// shell），这里只负责把进程挂到 PTY 上。
func startPTY(dir string, cols, rows int, spec shell.Spec) (ptyProc, error) {
	cmd := exec.Command(spec.Path, spec.Args...)
	cmd.Dir = dir
	// TERM 若沿用宿主的 dumb/空值，shell 会关掉颜色与行编辑，这里给一个稳定的 xterm 值。
	cmd.Env = shellEnv()

	file, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if err != nil {
		return nil, err
	}
	return &unixPty{file: file, cmd: cmd}, nil
}

func (p *unixPty) Read(b []byte) (int, error)  { return p.file.Read(b) }
func (p *unixPty) Write(b []byte) (int, error) { return p.file.Write(b) }

func (p *unixPty) Resize(cols, rows int) error {
	return pty.Setsize(p.file, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
}

func (p *unixPty) Close() error {
	_ = p.file.Close()
	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
		_, _ = p.cmd.Process.Wait()
	}
	return nil
}
