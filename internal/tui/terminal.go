package tui

import (
	"bytes"
	"errors"
	"io"
	"os"
	"sync"
	"time"

	"golang.org/x/term"
)

// Terminal 是渲染器依赖的终端能力。
//
// 抽成接口而不是直接用 os.Stdout 有两个理由：
//   - 测试可以用假终端断言「到底写出了哪些字节」；
//   - 将来若要支持 Windows 或其他终端后端，换实现即可，渲染器不动。
type Terminal interface {
	// Size 返回当前的列数与行数。
	Size() (width, height int)
	// Write 写入原始字节（渲染器自己负责 ANSI 序列）。
	Write(s string)
	// IsTerminal 报告输出端是否真的是终端。
	IsTerminal() bool
}

// TTYSession 把终端切到 raw mode 并接管输出。
//
// raw mode 是交互式 TUI 的前提：默认的 cooked 模式会缓冲整行、
// 回显输入、把 Ctrl+C 当信号，全部与我们的逐键处理冲突。
type TTYSession struct {
	in  *os.File
	out io.Writer

	mu     sync.Mutex
	oldSt  *term.State
	width  int
	height int
	inputs chan []byte
	done   chan struct{}
	once   sync.Once
}

// NewTTYSession 打开交互式终端会话。
//
// 失败（stdin 不是终端、raw mode 不可用）时返回 error，调用方应回落到
// 行式 REPL——这保证 `echo "问题" | cofellow-cli` 之类的管道用法仍可用。
func NewTTYSession() (*TTYSession, error) {
	in := os.Stdin
	if !term.IsTerminal(int(in.Fd())) {
		return nil, errors.New("stdin 不是终端")
	}
	oldSt, err := term.MakeRaw(int(in.Fd()))
	if err != nil {
		return nil, err
	}
	s := &TTYSession{
		in:     in,
		out:    os.Stdout,
		oldSt:  oldSt,
		inputs: make(chan []byte, 64),
		done:   make(chan struct{}),
	}
	if w, h, err := term.GetSize(int(in.Fd())); err == nil {
		s.width, s.height = w, h
	} else {
		s.width, s.height = 80, 24
	}
	// 启用 bracketed paste：终端把粘贴内容包在 \x1b[200~ … \x1b[201~ 之间。
	// 没有它时，多行粘贴会被当成多次回车，每个换行都触发提交。
	s.Write(BeginBracketedPaste)
	go s.readLoop()
	return s, nil
}

// readLoop 持续读取原始字节并送到 inputs。
//
// 逐字节读而不是按行读：TUI 需要立即响应方向键、Esc 等控制序列，
// 等换行会把手感毁掉。
func (s *TTYSession) readLoop() {
	buf := make([]byte, 256)
	for {
		n, err := s.in.Read(buf)
		if n > 0 {
			chunk := make([]byte, n)
			copy(chunk, buf[:n])
			select {
			case s.inputs <- chunk:
			case <-s.done:
				return
			}
		}
		if err != nil {
			close(s.inputs)
			return
		}
	}
}

// Input 返回按键字节流。
func (s *TTYSession) Input() <-chan []byte { return s.inputs }

// Size 实现 Terminal。
func (s *TTYSession) Size() (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w, h, err := term.GetSize(int(s.in.Fd())); err == nil {
		s.width, s.height = w, h
	}
	return s.width, s.height
}

// Write 实现 Terminal。所有输出串行化，避免后台事件与主循环交叉写入。
func (s *TTYSession) Write(str string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.out == nil {
		return
	}
	_, _ = io.WriteString(s.out, str)
}

// IsTerminal 实现 Terminal。
func (s *TTYSession) IsTerminal() bool { return true }

// Close 恢复终端原状（cooked mode、显示光标）。
//
// 必须幂等：正常退出、panic 恢复、Ctrl+C 可能都会调用它。
func (s *TTYSession) Close() {
	s.once.Do(func() {
		close(s.done)
		s.Write(EndBracketedPaste)
		// 先显示光标再恢复模式：反序会让光标留在隐藏状态。
		s.Write(ShowCursor)
		s.Write(Reset)
		if s.oldSt != nil {
			_ = term.Restore(int(s.in.Fd()), s.oldSt)
		}
	})
}

// Resize 写终端窗口大小的当前值，供渲染器在收到 SIGWINCH 后重排。
//
// 不订阅 SIGWINCH 本身：不同平台差异大（Windows 没有），
// 而且逐帧比较 Size() 更简单可靠——渲染器每帧只多一次系统调用。
func (s *TTYSession) Resize() (int, int, bool) {
	w, h, err := term.GetSize(int(s.in.Fd()))
	if err != nil {
		return 0, 0, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := w != s.width || h != s.height
	s.width, s.height = w, h
	return w, h, changed
}

// Key 是一次按键的解析结果。
type Key struct {
	// Runes 是普通字符（含中文）。
	Runes []rune
	// Name 是控制键的名字："enter" "esc" "up" "down" "left" "right"
	// "home" "end" "backspace" "delete" "tab" "ctrl+c" "ctrl+d" 等。
	Name string
	// Ctrl 表示带 Ctrl 修饰。
	Ctrl bool
	// Alt 表示带 Alt 修饰。
	Alt bool
	// Paste 非空表示这是一次粘贴（bracketed paste）。
	// 粘贴内容必须整段插入，不能逐字符走按键路径——
	// 否则中间的回车会触发提交、Tab 会变成换行。
	Paste string
}

// ParseKeys 把原始字节解析成按键序列。
//
// 只覆盖本 TUI 用到的按键：方向键、Home/End/Delete、Ctrl 组合、
// 普通字符（含 UTF-8 中文）。完整的终端键盘协议（Kitty 扩展、
// CSI-u 等）留到需要时再加。
func ParseKeys(data []byte) []Key {
	var keys []Key
	i := 0
	for i < len(data) {
		b := data[i]
		switch {
		case b == 0x1b:
			// 粘贴：\x1b[200~ … \x1b[201~。整段内容作为一个 Key 返回，
			// 让调用方一次插入，而不是逐字符走按键路径。
			if rest, ok := consumePaste(data[i:]); ok {
				keys = append(keys, Key{Paste: rest.text})
				i += rest.consumed
				continue
			}
			// ESC 开头的序列：优先尝试方向键等 CSI。
			if i+1 < len(data) && data[i+1] == '[' {
				j := i + 2
				for j < len(data) && (data[j] >= '0' && data[j] <= '9') {
					j++
				}
				if j < len(data) {
					key := Key{Name: csiKeyName(data[j])}
					if key.Name != "" {
						keys = append(keys, key)
						i = j + 1
						continue
					}
				}
			}
			// 孤立 ESC。
			keys = append(keys, Key{Name: "esc"})
			i++
		case b == 0x03:
			keys = append(keys, Key{Name: "c", Ctrl: true})
			i++
		case b == 0x04:
			keys = append(keys, Key{Name: "d", Ctrl: true})
			i++
		case b == 0x08 || b == 0x7f:
			keys = append(keys, Key{Name: "backspace"})
			i++
		case b == '\r' || b == '\n':
			keys = append(keys, Key{Name: "enter"})
			i++
		case b == '\t':
			keys = append(keys, Key{Name: "tab"})
			i++
		case b < 0x20:
			// 其他控制字符：ctrl+字母。
			keys = append(keys, Key{Name: string(rune('a' + b - 1)), Ctrl: true})
			i++
		default:
			r, size := decodeRune(data[i:])
			if r == 0 {
				i++
				continue
			}
			keys = append(keys, Key{Runes: []rune{r}})
			i += size
		}
	}
	return keys
}

// consumePaste 尝试从 data 开头解析一次 bracketed paste。
//
// 格式：\x1b[200~ <正文> \x1b[201~
// 正文里可能含任意字节（包括换行与 ESC），所以要找结束标记而不是擦边解析。
func consumePaste(data []byte) (pasteResult, bool) {
	const begin = "\x1b[200~"
	const end = "\x1b[201~"
	if !bytes.HasPrefix(data, []byte(begin)) {
		return pasteResult{}, false
	}
	body := data[len(begin):]
	idx := bytes.Index(body, []byte(end))
	if idx < 0 {
		// 还没收到结束标记：把已有的当一段粘贴先交出去，
		// 剩下的下次继续。块很大时不会卡住不显示。
		if len(body) == 0 {
			return pasteResult{}, false
		}
		return pasteResult{text: string(body), consumed: len(data)}, true
	}
	return pasteResult{
		text:     string(body[:idx]),
		consumed: len(begin) + idx + len(end),
	}, true
}

// pasteResult 是一次粘贴的解析结果。
type pasteResult struct {
	text     string
	consumed int
}

func csiKeyName(final byte) string {
	switch final {
	case 'A':
		return "up"
	case 'B':
		return "down"
	case 'C':
		return "right"
	case 'D':
		return "left"
	case 'H':
		return "home"
	case 'F':
		return "end"
	case '~':
		return "delete"
	default:
		return ""
	}
}

// decodeRune 解一个 UTF-8 字符，顺便挡掉非法字节。
func decodeRune(b []byte) (rune, int) {
	if len(b) == 0 {
		return 0, 0
	}
	if b[0] < 0x80 {
		return rune(b[0]), 1
	}
	// 用标准库解码（这里包一层是为了避免调用方引入 utf8 依赖）。
	r := []rune(string(b))
	if len(r) == 0 {
		return 0, 0
	}
	// 估算原字符占几个字节。
	for size := 2; size <= 4 && size <= len(b); size++ {
		if string(r[:1]) == string(b[:size]) {
			return r[0], size
		}
	}
	return r[0], 1
}

// now 是渲染节流用的时间源，测试可替换。
var now = time.Now
