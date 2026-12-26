package cli

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const stepLineStart = "== step "

type escapeState int

const (
	noEscape escapeState = iota
	afterEscape
	inSequence
	inString
)

// logText keeps its state between events, because an event can end in the middle of a character, a sequence or a line.
type logText struct {
	text       strings.Builder
	unfinished []byte
	escape     escapeState
	midLine    bool
	visible    bool
	afterCR    bool
}

func (l *logText) clean(output []byte) string {
	output = append(l.unfinished, output...)
	for len(output) > 0 && utf8.FullRune(output) {
		r, size := utf8.DecodeRune(output)
		l.read(r)
		output = output[size:]
	}
	l.unfinished = output
	return l.take()
}

// end also ends the line, so that the next step starts on a line of its own.
func (l *logText) end() string {
	if len(l.unfinished) > 0 {
		l.unfinished = nil
		l.read(utf8.RuneError)
	}
	l.escape = noEscape
	if l.midLine {
		l.newLine()
	}
	l.afterCR = false
	return l.take()
}

func (l *logText) take() string {
	text := l.text.String()
	l.text.Reset()
	return text
}

func (l *logText) read(r rune) {
	switch {
	case r == '\n' || r == '\r':
		l.escape = noEscape
		l.show(r)
	case r == '\x1b':
		l.escape = afterEscape
	case l.escape == inString:
		if r == '\a' {
			l.escape = noEscape
		}
	case l.escape == inSequence && r >= ' ' && r <= '?', l.escape == afterEscape && r >= ' ' && r <= '/':
	case l.escape == afterEscape && r == '[':
		l.escape = inSequence
	case l.escape == afterEscape && strings.ContainsRune("]PX^_", r):
		l.escape = inString
	case l.escape != noEscape && r > ' ' && r <= '~':
		l.escape = noEscape
	default:
		l.escape = noEscape
		l.show(r)
	}
}

func (l *logText) show(r rune) {
	switch {
	case r == '\r':
		if l.midLine {
			l.newLine()
			l.afterCR = true
		}
	case r == '\n' && l.afterCR:
		l.afterCR = false
	case r == '\n':
		l.newLine()
	case r == '\u2028' || r == '\u2029':
		l.newLine()
	case isControl(r):
	default:
		l.midLine, l.afterCR = true, false
		if !l.visible && !isBlank(r) {
			l.visible = true
			// The line of a step starts with "=", so no line of the output does.
			if r == '=' {
				l.text.WriteByte(' ')
			}
		}
		l.text.WriteRune(r)
	}
}

func isBlank(r rune) bool {
	const emptyBraille = '\u2800'
	return r == emptyBraille || unicode.IsSpace(r) || unicode.IsMark(r) || unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r)
}

func (l *logText) newLine() {
	l.text.WriteByte('\n')
	l.midLine, l.visible = false, false
}
