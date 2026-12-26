package termtext

import (
	"slices"
	"strings"
)

type Column struct {
	Name  string
	Cells []string
}

// Table fits a terminal: it leaves out columns in the order of LeftOut, and cuts the text of the column Cut.
type Table struct {
	Columns  []Column
	Cut      string
	AtLeast  int
	LeftOut  []string
	Terminal int
}

const tableGap = 2

// Lines gives the whole table when Terminal is 0.
func (t Table) Lines() []string {
	columns := slices.Clone(t.Columns)
	widths := map[string]int{}
	for _, column := range columns {
		for _, cell := range column.Cells {
			widths[column.Name] = max(widths[column.Name], Width(cell))
		}
	}
	if t.Terminal > 0 {
		besideCut := func() (beside int) {
			for _, column := range columns {
				if column.Name != t.Cut {
					beside += widths[column.Name] + tableGap
				}
			}
			return beside
		}
		for _, name := range t.LeftOut {
			if besideCut()+min(widths[t.Cut], t.AtLeast) <= t.Terminal {
				break
			}
			columns = slices.DeleteFunc(columns, func(column Column) bool { return column.Name == name })
		}
		widths[t.Cut] = min(widths[t.Cut], max(t.Terminal-besideCut(), len(t.Cut)))
	}
	var lines []string
	for row := range columns[0].Cells {
		var line strings.Builder
		for _, column := range columns {
			cell := Cut(widths[column.Name], column.Cells[row])
			line.WriteString(cell + strings.Repeat(" ", widths[column.Name]+tableGap-Width(cell)))
		}
		lines = append(lines, strings.TrimRight(line.String(), " "))
	}
	return lines
}
