package termtext

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

type escapeState int

const (
	noEscape escapeState = iota
	afterEscape
	inSequence
	inString
)

// Log removes what controls a terminal from an output that comes in parts. A part can end anywhere, also in a character.
type Log struct {
	// Reserved starts no line of the text, so that a client can start its own lines with it.
	Reserved rune

	text       strings.Builder
	unfinished []byte
	escape     escapeState
	midLine    bool
	visible    bool
	afterCR    bool
}

func (l *Log) Clean(output []byte) string {
	output = append(l.unfinished, output...)
	for len(output) > 0 && utf8.FullRune(output) {
		r, size := utf8.DecodeRune(output)
		l.read(r)
		output = output[size:]
	}
	l.unfinished = output
	return l.take()
}

// End also ends the line, so that the next text starts on a line of its own.
func (l *Log) End() string {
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

func (l *Log) take() string {
	text := l.text.String()
	l.text.Reset()
	return text
}

func (l *Log) read(r rune) {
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

func (l *Log) show(r rune) {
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
	case IsControl(r):
	default:
		l.midLine, l.afterCR = true, false
		if !l.visible && !isBlank(r) {
			l.visible = true
			if r == l.Reserved {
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

func (l *Log) newLine() {
	l.text.WriteByte('\n')
	l.midLine, l.visible = false, false
}
