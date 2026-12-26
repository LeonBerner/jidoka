// Package termtext fits text to a terminal. Filter the text of others first. Then cut it, wrap it or put it in a table,
// because these functions do not filter.
package termtext

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// IsControl leaves out the end of a line and a tab.
func IsControl(r rune) bool {
	return r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r))
}

// VisibleControls writes each character that could hide or change what a person reads as an escape.
func VisibleControls(text string) string {
	var visible strings.Builder
	for len(text) > 0 {
		r, size := utf8.DecodeRuneInString(text)
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&visible, `\x%02x`, text[0])
		case !IsControl(r):
			visible.WriteString(text[:size])
		case r == '\r':
			visible.WriteString(`\r`)
		case r < utf8.RuneSelf:
			fmt.Fprintf(&visible, `\x%02x`, r)
		case r > 0xffff:
			fmt.Fprintf(&visible, `\U%08x`, r)
		default:
			fmt.Fprintf(&visible, `\u%04x`, r)
		}
		text = text[size:]
	}
	return visible.String()
}

// OneLine keeps text of an issue or an agent from moving the cursor of the
// terminal.
func OneLine(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return ' '
		}
		return r
	}, text)
}
