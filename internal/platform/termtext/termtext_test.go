package termtext

import (
	"slices"
	"strings"
	"testing"
)

func TestATextFitsTheColumnsOfATerminal(t *testing.T) {
	for text, want := range map[string]int{"abc": 3, "漢字": 4, "e\u0301": 1, "": 0} {
		if got := Width(text); got != want {
			t.Errorf("the width of %q is %d, want %d", text, got, want)
		}
	}
	for text, want := range map[string]string{"short": "short", "a longer text": "a lon…", "漢字漢字": "漢字…"} {
		if got := Cut(6, text); got != want {
			t.Errorf("Cut gives %q, want %q", got, want)
		}
	}
	if got := Wrap("one two abcdefghij", 7); !slices.Equal(got, []string{"one two", "abcdefg", "hij"}) {
		t.Errorf("Wrap gives %q", got)
	}
}

func TestATableLeavesOutColumnsBeforeItCutsTheText(t *testing.T) {
	table := Table{
		Columns: []Column{{"ID", []string{"ID", "j_1"}}, {"TITLE", []string{"TITLE", "a title that is long"}}, {"STATE", []string{"STATE", "running"}}},
		Cut:     "TITLE", AtLeast: 10, LeftOut: []string{"STATE"},
	}
	for terminal, want := range map[int][]string{
		0:  {"ID   TITLE                 STATE", "j_1  a title that is long  running"},
		24: {"ID   TITLE       STATE", "j_1  a title t…  running"},
		18: {"ID   TITLE", "j_1  a title that…"},
	} {
		table.Terminal = terminal
		if got := table.Lines(); !slices.Equal(got, want) {
			t.Errorf("with %d columns the table is %q, want %q", terminal, got, want)
		}
	}
}

func TestNoTextControlsTheTerminal(t *testing.T) {
	const text = "a\x1b[2Jb\nc\u202ed"
	if got := OneLine(text); got != "a [2Jb c d" {
		t.Errorf("OneLine gives %q", got)
	}
	if got := VisibleControls(text); got != "a\\x1b[2Jb\nc\\u202ed" {
		t.Errorf("VisibleControls gives %q", got)
	}
}

func TestALogIsTheSameHoweverItIsCut(t *testing.T) {
	const output, want = "\x1b[31mred 漢\x1b[0m\r\n== step fake ==\n\x1b]0;title\aend", "red 漢\n == step fake ==\nend\n"
	for size := 1; size <= len(output); size++ {
		log := Log{Reserved: '='}
		var got strings.Builder
		for part := range slices.Chunk([]byte(output), size) {
			got.WriteString(log.Clean(part))
		}
		got.WriteString(log.End())
		if got.String() != want {
			t.Errorf("in parts of %d bytes the log is %q, want %q", size, got.String(), want)
		}
	}
}
