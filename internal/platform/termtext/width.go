package termtext

import (
	"strings"
	"unicode"

	"golang.org/x/text/width"
)

// The mark that asks for an emoji can make the character before it wide.
const asEmoji = '\ufe0f'

// A terminal can know a newer Unicode than the table of widths of this program.
var wideInNewerUnicode = &unicode.RangeTable{
	R16: []unicode.Range16{{Lo: 0x2630, Hi: 0x2637, Stride: 1}, {Lo: 0x268a, Hi: 0x268f, Stride: 1}, {Lo: 0x4dc0, Hi: 0x4dff, Stride: 1}},
	R32: []unicode.Range32{{Lo: 0x1d300, Hi: 0x1d356, Stride: 1}, {Lo: 0x1d360, Hi: 0x1d376, Stride: 1}, {Lo: 0x1f000, Hi: 0x1faff, Stride: 1}},
}

// Width is the number of columns that a terminal needs for the text.
func Width(text string) int {
	columns := 0
	for _, r := range text {
		columns += widthOfRune(r)
	}
	return columns
}

func widthOfRune(r rune) int {
	if r != asEmoji && unicode.In(r, unicode.Mn, unicode.Me) {
		return 0
	}
	if unicode.Is(wideInNewerUnicode, r) {
		return 2
	}
	switch width.LookupRune(r).Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return 2
	}
	return 1
}

func headOf(columns int, text string) string {
	for at, r := range text {
		if columns -= widthOfRune(r); columns < 0 {
			return text[:at]
		}
	}
	return text
}

// Cut ends a text that is too long with a mark.
func Cut(columns int, text string) string {
	if Width(text) <= columns {
		return text
	}
	return headOf(columns-1, text) + "…"
}

// Wrap breaks a word only when it is longer than a line.
func Wrap(text string, columns int) []string {
	if Width(text) <= columns {
		return []string{text}
	}
	var lines []string
	line := ""
	for _, word := range strings.Fields(text) {
		if line != "" && Width(line)+1+Width(word) > columns {
			lines = append(lines, line)
			line = ""
		}
		for Width(word) > columns {
			start := headOf(columns, word)
			lines = append(lines, start)
			word = word[len(start):]
		}
		line = strings.TrimPrefix(line+" "+word, " ")
	}
	return append(lines, line)
}
