//go:build windows

package terminal

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"liyp.cc/cofellow/pkg/shell"
)

// 本文件是 Windows 的 Web 终端后端。
//
// 背景：creack/pty 在 Windows 上只有一个返回 ErrUnsupported 的桩
// （start_windows.go），所以在此之前 Web 端（cmd/web 与桌面内嵌 Web 服务）
// 的终端在 Windows 完全起不来。桌面端走 mygo 插件不受影响。
//
// 这里直接用 kernel32 的 ConPTY（Windows 10 1809+），与桌面的纯 Go 路径一致：
// CreatePseudoConsole + STARTUPINFOEX + CreateProcess，管道收发字节。
// 不使用 cgo。

var (
	conptyKernel32                        = syscall.NewLazyDLL("kernel32.dll")
	procCreatePseudoConsole               = conptyKernel32.NewProc("CreatePseudoConsole")
	procResizePseudoConsole               = conptyKernel32.NewProc("ResizePseudoConsole")
	procClosePseudoConsole                = conptyKernel32.NewProc("ClosePseudoConsole")
	procInitializeProcThreadAttributeList = conptyKernel32.NewProc("InitializeProcThreadAttributeList")
	procUpdateProcThreadAttribute         = conptyKernel32.NewProc("UpdateProcThreadAttribute")
	procDeleteProcThreadAttributeList     = conptyKernel32.NewProc("DeleteProcThreadAttributeList")
)

const (
	procThreadAttributePseudoConsole = 0x00020016
	extendedStartupInfoPresent       = 0x00080000
	createUnicodeEnvironment         = 0x00000400
)

// conPty 是 ConPTY 后端：伪控制台句柄 + 双向管道 + 子进程句柄。
type conPty struct {
	console uintptr
	in      *os.File // 写入子进程 stdin
	out     *os.File // 读取子进程输出
	process syscall.Handle
	mu      sync.Mutex
	closed  bool
}

type conStartupInfoEx struct {
	syscall.StartupInfo
	attributes uintptr
}

// startPTY 在 dir 下启动 shell（Windows / ConPTY 版本）。
//
// preference 是用户选定的 shell ID（config.terminal.shell）；空或 "auto"
// 表示自动选择。解析失败时静默回落到自动选择，终端照常能开。
func startPTY(dir string, cols, rows int, preference string) (ptyProc, error) {
	if err := procCreatePseudoConsole.Find(); err != nil {
		return nil, errors.New("ConPTY needs Windows 10 1809 or later")
	}

	var inR, inW, outR, outW syscall.Handle
	if err := syscall.CreatePipe(&inR, &inW, nil, 0); err != nil {
		return nil, fmt.Errorf("conpty: %w", err)
	}
	if err := syscall.CreatePipe(&outR, &outW, nil, 0); err != nil {
		syscall.CloseHandle(inR)
		syscall.CloseHandle(inW)
		return nil, fmt.Errorf("conpty: %w", err)
	}

	var console uintptr
	r, _, _ := procCreatePseudoConsole.Call(
		conCoord(cols, rows), uintptr(inR), uintptr(outW), 0, uintptr(unsafe.Pointer(&console)))
	// 控制台自己复制了两端。
	syscall.CloseHandle(inR)
	syscall.CloseHandle(outW)
	if r != 0 {
		syscall.CloseHandle(inW)
		syscall.CloseHandle(outR)
		return nil, fmt.Errorf("conpty: CreatePseudoConsole: %w", syscall.Errno(r&0xFFFF))
	}

	p := &conPty{
		console: console,
		in:      os.NewFile(uintptr(inW), "conpty-in"),
		out:     os.NewFile(uintptr(outR), "conpty-out"),
	}
	if err := p.spawn(dir, preference); err != nil {
		procClosePseudoConsole.Call(console)
		_ = p.in.Close()
		_ = p.out.Close()
		return nil, err
	}
	return p, nil
}

// spawn 用伪控制台属性启动 shell 子进程。
func (p *conPty) spawn(dir, preference string) error {
	var size uintptr
	procInitializeProcThreadAttributeList.Call(0, 1, 0, uintptr(unsafe.Pointer(&size)))
	list := make([]byte, size)
	if r, _, err := procInitializeProcThreadAttributeList.Call(
		uintptr(unsafe.Pointer(&list[0])), 1, 0, uintptr(unsafe.Pointer(&size))); r == 0 {
		return fmt.Errorf("conpty: InitializeProcThreadAttributeList: %w", err)
	}
	defer procDeleteProcThreadAttributeList.Call(uintptr(unsafe.Pointer(&list[0])))
	if r, _, err := procUpdateProcThreadAttribute.Call(
		uintptr(unsafe.Pointer(&list[0])), 0, procThreadAttributePseudoConsole,
		p.console, unsafe.Sizeof(p.console), 0, 0); r == 0 {
		return fmt.Errorf("conpty: UpdateProcThreadAttribute: %w", err)
	}

	si := conStartupInfoEx{attributes: uintptr(unsafe.Pointer(&list[0]))}
	si.Cb = uint32(unsafe.Sizeof(si))
	// 控制台自带标准句柄；不显式给无效句柄时，输出被重定向的子进程会写错地方。
	si.Flags = syscall.STARTF_USESTDHANDLES
	si.StdInput, si.StdOutput, si.StdErr = syscall.InvalidHandle, syscall.InvalidHandle, syscall.InvalidHandle

	// 用 ResolvePreference 而不是 Resolve：这里要起的是「给用户看的交互终端」，
	// 与桌面终端（mygo 插件）用同一份偏好与同一套回落规则，
	// 标题栏的 shell 名才与网格里实际跑的一致。
	spec := shell.ResolvePreference(preference)
	argv := append([]string{spec.Path}, spec.Args...)
	cmdline, err := syscall.UTF16PtrFromString(conCommandLine(spec.Path, argv))
	if err != nil {
		return err
	}
	var cwd *uint16
	if dir != "" {
		if cwd, err = syscall.UTF16PtrFromString(dir); err != nil {
			return err
		}
	}
	block := conEnvironmentBlock(shellEnv())
	var env *uint16
	if len(block) > 0 {
		env = &block[0]
	}

	var pi syscall.ProcessInformation
	if err := syscall.CreateProcess(nil, cmdline, nil, nil, false,
		extendedStartupInfoPresent|createUnicodeEnvironment, env, cwd, &si.StartupInfo, &pi); err != nil {
		return fmt.Errorf("conpty: starting %s: %w", spec.Path, err)
	}
	syscall.CloseHandle(pi.Thread)
	p.process = pi.Process
	return nil
}

func (p *conPty) Read(b []byte) (int, error) { return p.out.Read(b) }

func (p *conPty) Write(b []byte) (int, error) {
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	if closed {
		return 0, os.ErrClosed
	}
	return p.in.Write(b)
}

func (p *conPty) Resize(cols, rows int) error {
	p.mu.Lock()
	console, closed := p.console, p.closed
	p.mu.Unlock()
	if closed || console == 0 {
		return os.ErrClosed
	}
	if r, _, _ := procResizePseudoConsole.Call(console, conCoord(cols, rows)); r != 0 {
		return fmt.Errorf("conpty: ResizePseudoConsole: %w", syscall.Errno(r&0xFFFF))
	}
	return nil
}

func (p *conPty) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	console, process := p.console, p.process
	p.mu.Unlock()

	// ClosePseudoConsole 结束挂在控制台上的进程。
	procClosePseudoConsole.Call(console)
	_ = p.in.Close()
	_ = p.out.Close()
	if process != 0 {
		_, _ = syscall.WaitForSingleObject(process, syscall.INFINITE)
		syscall.CloseHandle(process)
	}
	return nil
}

// conCoord 打包 ConPTY 的 COORD（按值传参）。
func conCoord(cols, rows int) uintptr {
	return uintptr(uint16(max(1, min(cols, 0x7FFF)))) | uintptr(uint16(max(1, min(rows, 0x7FFF))))<<16
}

// conCommandLine 按 CreateProcess 的规则拼接命令行（argv[0] 是程序名）。
func conCommandLine(path string, argv []string) string {
	parts := []string{syscall.EscapeArg(path)}
	for _, a := range argv[1:] {
		parts = append(parts, syscall.EscapeArg(a))
	}
	return strings.Join(parts, " ")
}

// conEnvironmentBlock 按 CreateProcess 的格式编码环境：
// 每个 "KEY=value" 为 NUL 结尾的 UTF-16，最后再加一个 NUL。
func conEnvironmentBlock(env []string) []uint16 {
	var b []uint16
	for _, kv := range env {
		b = append(b, utf16.Encode([]rune(kv))...)
		b = append(b, 0)
	}
	if len(b) == 0 {
		b = append(b, 0)
	}
	return append(b, 0)
}
