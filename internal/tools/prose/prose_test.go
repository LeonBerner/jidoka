package main

import (
	"strings"
	"testing"
)

func lines(problems []problem) []string {
	var out []string
	for _, p := range problems {
		out = append(out, p.String())
	}
	return out
}

func TestCheckProseReportsEachRule(t *testing.T) {
	long := strings.Repeat("word ", maxWords) + "word."
	files := map[string][]byte{
		"docs/guide.md": []byte("# Guide\n\nRun it; then stop.\nIt stops — always.\nWe leverage it.\nIt's done, as \"Can't\" says.\n\n" + long + "\n\n" +
			strings.Repeat("A sentence. ", maxSentences+1) + "\n\n1. Run it. It runs. It ends. It stops.\n\n1. " + strings.Repeat("go ", maxStepWords) + "now.\n\nSet it, e.g. here.\n\nIt is running. It has failed. It is missing. It has held-out tests.\n"),
	}
	problems := lines(check(files))
	want := []string{
		"docs/guide.md:3 has a semicolon",
		"docs/guide.md:4 has a dash",
		"docs/guide.md:5 says \"leverage\"",
		"docs/guide.md:6 has the contraction \"It's\"",
		"docs/guide.md:16 says \"e.g.\"",
		"docs/guide.md:18 has the verb form \"is running\"",
		"docs/guide.md:18 has the verb form \"has failed\"",
		"docs/guide.md:8 has a sentence of 26 words",
		"docs/guide.md:10 has a paragraph of 7 sentences",
		"docs/guide.md:12 has a step of 4 sentences",
		"docs/guide.md:14 has a sentence of 21 words in a step",
	}
	if len(problems) != len(want) {
		t.Fatalf("got %d problems, want %d:\n%s", len(problems), len(want), strings.Join(problems, "\n"))
	}
	for i, prefix := range want {
		if !strings.HasPrefix(problems[i], prefix) {
			t.Errorf("problem %d is %q, want it to start %q", i, problems[i], prefix)
		}
	}
}

func TestCheckProseReadsOnlyProse(t *testing.T) {
	long := strings.Repeat("word ", maxWords+5)
	files := map[string][]byte{
		"docs/code.md":              []byte("---\ndescription: a; b\n---\n\nSet `a; b` and see [it](x;y) at https://example.com/a;b.\n\n```sh\necho a; echo b\n```\n\n| " + long + " |\n\n## " + long + "\n"),
		"CHANGELOG.md":              []byte("Fixed a; b.\n"),
		"internal/x/testdata/in.md": []byte("A; B.\n"),
		"internal/x/notes.txt":      []byte("A; B.\n"),
	}
	if problems := lines(check(files)); len(problems) != 0 {
		t.Errorf("want no problems, got:\n%s", strings.Join(problems, "\n"))
	}
}

func TestSentencesEndAtListItemsAndBlankLines(t *testing.T) {
	got := sentences("One two.\nThree\nfour.\n\n- Five\n- Six seven. Eight.\n- **Nine.** Ten.\n")
	want := []sentence{{1, "One two."}, {2, "Three four."}, {5, "Five"}, {6, "Six seven."}, {6, "Eight."}, {7, "**Nine.**"}, {7, "Ten."}}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("sentence %d is %v, want %v", i, got[i], want[i])
		}
	}
}

func TestAnAnnotationEscapesWhatEndsIt(t *testing.T) {
	got := problem{file: "docs/a,b.md", line: 3, text: "says 50%\nof it"}.annotation()
	if want := "::warning file=docs/a%2Cb.md,line=3,title=Writing::says 50%25%0Aof it"; got != want {
		t.Errorf("annotation = %q, want %q", got, want)
	}
}
