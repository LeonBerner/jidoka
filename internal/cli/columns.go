package cli

import (
	"io"
	"slices"
	"strings"
	"unicode"

	"github.com/mattn/go-isatty"
	"golang.org/x/sys/unix"
	"golang.org/x/text/width"
)

const usualColumns = 80

func isTerminal(stream any) bool {
	file, ok := stream.(interface{ Fd() uintptr })
	return ok && isatty.IsTerminal(file.Fd())
}

// terminalColumns is 0 for a pipe, and the default for a terminal that does not say how wide it is.
func terminalColumns(out io.Writer, byDefault int) int {
	if !isTerminal(out) {
		return 0
	}
	file := out.(interface{ Fd() uintptr })
	size, err := unix.IoctlGetWinsize(int(file.Fd()), unix.TIOCGWINSZ)
	if err != nil || size.Col == 0 {
		return byDefault
	}
	return int(size.Col)
}

// The mark that asks for an emoji can make the character before it wide.
const asEmoji = '\ufe0f'

// A terminal can know a newer Unicode than the table of widths of this program.
var wideInNewerUnicode = &unicode.RangeTable{
	R16: []unicode.Range16{{Lo: 0x2630, Hi: 0x2637, Stride: 1}, {Lo: 0x268a, Hi: 0x268f, Stride: 1}, {Lo: 0x4dc0, Hi: 0x4dff, Stride: 1}},
	R32: []unicode.Range32{{Lo: 0x1d300, Hi: 0x1d356, Stride: 1}, {Lo: 0x1d360, Hi: 0x1d376, Stride: 1}, {Lo: 0x1f000, Hi: 0x1faff, Stride: 1}},
}

func columnsOf(text string) int {
	columns := 0
	for _, r := range text {
		columns += columnsOfRune(r)
	}
	return columns
}

func columnsOfRune(r rune) int {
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
		if columns -= columnsOfRune(r); columns < 0 {
			return text[:at]
		}
	}
	return text
}

func cutTo(columns int, text string) string {
	if columnsOf(text) <= columns {
		return text
	}
	return headOf(columns-1, text) + "…"
}

func wrapped(text string, columns int) []string {
	if columnsOf(text) <= columns {
		return []string{text}
	}
	var lines []string
	line := ""
	for _, word := range strings.Fields(text) {
		if line != "" && columnsOf(line)+1+columnsOf(word) > columns {
			lines = append(lines, line)
			line = ""
		}
		for columnsOf(word) > columns {
			start := headOf(columns, word)
			lines = append(lines, start)
			word = word[len(start):]
		}
		line = strings.TrimPrefix(line+" "+word, " ")
	}
	return append(lines, line)
}

type tableColumn struct {
	name  string
	cells []string
}

// A table fits a terminal: it leaves out columns in the order of leftOut, and cuts the text of the column cut.
type table struct {
	columns  []tableColumn
	cut      string
	atLeast  int
	leftOut  []string
	terminal int
}

const tableGap = 2

func (t table) lines() []string {
	columns := slices.Clone(t.columns)
	widths := map[string]int{}
	for _, column := range columns {
		for _, cell := range column.cells {
			widths[column.name] = max(widths[column.name], columnsOf(cell))
		}
	}
	if t.terminal > 0 {
		besideCut := func() (beside int) {
			for _, column := range columns {
				if column.name != t.cut {
					beside += widths[column.name] + tableGap
				}
			}
			return beside
		}
		for _, name := range t.leftOut {
			if besideCut()+min(widths[t.cut], t.atLeast) <= t.terminal {
				break
			}
			columns = slices.DeleteFunc(columns, func(column tableColumn) bool { return column.name == name })
		}
		widths[t.cut] = min(widths[t.cut], max(t.terminal-besideCut(), len(t.cut)))
	}
	var lines []string
	for row := range columns[0].cells {
		var line strings.Builder
		for _, column := range columns {
			cell := cutTo(widths[column.name], column.cells[row])
			line.WriteString(cell + strings.Repeat(" ", widths[column.name]+tableGap-columnsOf(cell)))
		}
		lines = append(lines, strings.TrimRight(line.String(), " "))
	}
	return lines
}
