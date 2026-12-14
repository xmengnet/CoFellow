package erdiagram

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// scanner is the character level reader the parser drives. Mermaid's
// erDiagram.jison is a lexer/parser pair with several lexer modes (normal,
// block, block_bq, style, accessible title/description); this scanner folds
// those modes into explicit helper methods because the ER grammar is small
// enough that recursive descent over characters is clearer than a token
// stream, and it keeps every error attached to a line number.
type scanner struct {
	src  string
	pos  int
	line int
}

// syntaxError is returned for malformed input. It always carries the 1 based
// line number of the offending character.
type syntaxError struct {
	line int
	msg  string
}

func (e *syntaxError) Error() string {
	return fmt.Sprintf("erdiagram: line %d: %s", e.line, e.msg)
}

func (s *scanner) errorf(format string, args ...any) error {
	return &syntaxError{line: s.line, msg: fmt.Sprintf(format, args...)}
}

func (s *scanner) eof() bool { return s.pos >= len(s.src) }

// peek returns the byte at offset n, or 0 past the end.
func (s *scanner) peekAt(n int) byte {
	if s.pos+n >= len(s.src) || s.pos+n < 0 {
		return 0
	}
	return s.src[s.pos+n]
}

func (s *scanner) peek() byte { return s.peekAt(0) }

// advance consumes one byte, counting newlines.
func (s *scanner) advance() byte {
	c := s.src[s.pos]
	s.pos++
	if c == '\n' {
		s.line++
	}
	return c
}

// advanceRune consumes one rune (size bytes), counting newlines.
func (s *scanner) advanceRune(size int) {
	for i := 0; i < size && s.pos < len(s.src); i++ {
		s.advance()
	}
}

// skipSpaces consumes spaces, tabs and carriage returns, which the jison
// lexer skips outside of blocks.
func (s *scanner) skipSpaces() {
	for !s.eof() {
		switch s.peek() {
		case ' ', '\t', '\r':
			s.pos++
		default:
			return
		}
	}
}

// skipComment consumes a `%%` comment up to (not including) the newline.
func (s *scanner) skipComment() bool {
	if s.peek() != '%' || s.peekAt(1) != '%' {
		return false
	}
	for !s.eof() && s.peek() != '\n' {
		s.pos++
	}
	return true
}

func (s *scanner) atNewline() bool { return s.peek() == '\n' }

func (s *scanner) newline() {
	if s.atNewline() {
		s.advance()
	}
}

// skipToLineEnd consumes the remainder of the current line.
func (s *scanner) skipToLineEnd() string {
	start := s.pos
	for !s.eof() && s.peek() != '\n' {
		s.pos++
	}
	return s.src[start:s.pos]
}

// restOfLine returns the remainder of the line and consumes it.
func (s *scanner) restOfLine() string {
	line := s.skipToLineEnd()
	return strings.TrimSpace(line)
}

// isWordByte reports whether b may appear in an entity name, matching the
// jison rule `([^\x00-\x7F]|\w|\-|\*|\.)+` plus digits.
func isWordByte(b byte) bool {
	switch {
	case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b >= '0' && b <= '9':
		return true
	case b == '_' || b == '-' || b == '*' || b == '.':
		return true
	case b >= 0x80:
		return true
	}
	return false
}

// isASCIINameByte is the JavaScript `\w` class used for the `\b` assertions in
// the attribute block lexer rules.
func isASCIINameByte(b byte) bool {
	return b == '_' || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

// isAttrByte reports whether b may appear in an attribute word. The jison rule
// is `[\*A-Za-z_\u00C0-\uFFFF][A-Za-z0-9\-\_\[\]\(\)\.,\u00C0-\uFFFF\*]*`;
// '<' and '>' are accepted on top of that so `List<string>` survives, which is
// what the tilde escape (`type~T~`) is meant to express anyway.
func isAttrByte(b byte) bool {
	switch {
	case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b >= '0' && b <= '9':
		return true
	case b >= 0x80:
		return true
	}
	switch b {
	case '_', '-', '[', ']', '(', ')', '.', ',', '*', '<', '>', '$', '/', '#', '@', '!', '\'':
		return true
	}
	return false
}

// peekNonSpaceRun returns the run of non-space bytes at the cursor, stopping
// at whitespace, '}', '"' or the end of input.
func (s *scanner) peekNonSpaceRun() string {
	i := s.pos
	for i < len(s.src) {
		switch s.src[i] {
		case ' ', '\t', '\r', '\n', '}', '"':
			return s.src[s.pos:i]
		}
		i++
	}
	return s.src[s.pos:i]
}

// readWord reads a run of isWordByte bytes.
func (s *scanner) readWord() string {
	start := s.pos
	for !s.eof() && isWordByte(s.peek()) {
		s.pos++
	}
	return s.src[start:s.pos]
}

// peekWord returns the next word without consuming it.
func (s *scanner) peekWord() string {
	save := s.pos
	w := s.readWord()
	s.pos = save
	return w
}

// readQuoted reads a double quoted string. When strict is set the rules of the
// jison ENTITY_NAME token apply: at least one character and none of `%`, `\`,
// newline, vertical tab or backspace, because those would collide with comment
// handling and escaping.
func (s *scanner) readQuoted(strict bool) (string, error) {
	if s.peek() != '"' {
		return "", s.errorf("expected a quoted string")
	}
	open := s.line
	s.advance()
	start := s.pos
	for !s.eof() {
		c := s.peek()
		switch c {
		case '"':
			text := s.src[start:s.pos]
			s.advance()
			if strict && text == "" {
				return "", &syntaxError{line: open, msg: "entity name must not be empty"}
			}
			return text, nil
		case '\n', '\r', '\v', '\b':
			return "", &syntaxError{line: open, msg: "quoted text must not contain a line break"}
		case '%':
			if strict {
				return "", &syntaxError{line: open, msg: "entity name must not contain % (it starts a comment)"}
			}
		case '\\':
			if strict {
				return "", &syntaxError{line: open, msg: `entity name must not contain \ (it starts an escape)`}
			}
		}
		s.advance()
	}
	return "", &syntaxError{line: open, msg: "unterminated quoted string"}
}

// matchKeyword consumes the given ASCII word at the cursor, ignoring case, and
// requires a word boundary after it.
func (s *scanner) matchKeyword(kw string) bool {
	if len(s.src)-s.pos < len(kw) {
		return false
	}
	if !strings.EqualFold(s.src[s.pos:s.pos+len(kw)], kw) {
		return false
	}
	if s.pos+len(kw) < len(s.src) && isWordByte(s.src[s.pos+len(kw)]) {
		return false
	}
	s.pos += len(kw)
	return true
}

// matchLiteral consumes literal at the cursor.
func (s *scanner) matchLiteral(literal string) bool {
	if strings.HasPrefix(s.src[s.pos:], literal) {
		s.pos += len(literal)
		return true
	}
	return false
}

// matchFold consumes literal at the cursor, ignoring case, and requires the
// word to end there when atWord is set.
func (s *scanner) matchFold(literal string, atWord bool) bool {
	if len(s.src)-s.pos < len(literal) {
		return false
	}
	if !strings.EqualFold(s.src[s.pos:s.pos+len(literal)], literal) {
		return false
	}
	if atWord {
		end := s.pos + len(literal)
		if end < len(s.src) {
			r, _ := utf8.DecodeRuneInString(s.src[end:])
			if isNameRune(r) {
				return false
			}
		}
	}
	s.pos += len(literal)
	return true
}

// isNameRune is the rune form of isWordByte.
func isNameRune(r rune) bool {
	if r >= 0x80 {
		return true
	}
	return isWordByte(byte(r))
}
