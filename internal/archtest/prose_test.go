package archtest

import (
	"strings"
	"testing"
)

func TestTheDocsFollowTheWritingGuide(t *testing.T) {
	for _, problem := range checkProse(trackedFiles(t)) {
		t.Error(problem)
	}
}

var longPages = map[string]int{
	"GLOSSARY.md":             3090,
	"SECURITY.md":             4894,
	"docs/design-system.md":   5665,
	"docs/development.md":     2815,
	"docs/home-repository.md": 2696,
	"docs/merging.md":         4564,
	"docs/pipelines.md":       6634,
	"docs/remote-access.md":   3058,
	"docs/runner-protocol.md": 3483,
	"docs/runners.md":         3185,
}

func TestNoPageIsTooLong(t *testing.T) {
	for _, problem := range checkPageLengths(trackedFiles(t), longPages) {
		t.Error(problem)
	}
}

func TestTheCommentsFollowTheWritingGuide(t *testing.T) {
	for _, problem := range checkComments(trackedFiles(t)) {
		t.Error(problem)
	}
}

func TestCheckProseReportsEachRule(t *testing.T) {
	long := strings.Repeat("word ", maxWords) + "word."
	files := map[string][]byte{
		"docs/guide.md": []byte("# Guide\n\nRun it; then stop.\nIt stops — always.\nWe leverage it.\nIt's done, as \"Can't\" says.\n\n" + long + "\n\n" +
			strings.Repeat("A sentence. ", maxSentences+1) + "\n\n1. Run it. It runs. It ends. It stops.\n\n1. " + strings.Repeat("go ", maxStepWords) + "now.\n\nSet it, e.g. here.\n\nIt is running. It has failed. It is missing. It has held-out tests.\n"),
		"docs/agents.md": []byte("# Agents\n"),
	}
	problems := checkProse(files)
	want := []string{
		"docs/agents.md:0 is named like an agent's instruction file",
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
	if problems := checkProse(files); len(problems) != 0 {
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

func TestALongPageCanOnlyGetShorter(t *testing.T) {
	page := func(words int) []byte { return []byte("# A page\n\n" + strings.Repeat("word ", words) + "\n") }
	files := map[string][]byte{
		"docs/at-limit.md":      page(maxPageWords),
		"docs/over.md":          page(maxPageWords + 1),
		"README.md":             page(maxPageWords + 1),
		"docs/same.md":          page(maxPageWords + 5),
		"docs/grew.md":          page(maxPageWords + 6),
		"docs/shrank.md":        page(maxPageWords + 4),
		"docs/fits.md":          page(maxPageWords),
		"docs/adr/0001-long.md": page(maxPageWords + 1),
		"CHANGELOG.md":          page(maxPageWords + 1),
		"internal/x/AGENTS.md":  page(maxPageWords + 1),
	}
	list := map[string]int{
		"docs/same.md":   maxPageWords + 5,
		"docs/grew.md":   maxPageWords + 5,
		"docs/shrank.md": maxPageWords + 5,
		"docs/fits.md":   maxPageWords + 5,
		"docs/gone.md":   maxPageWords + 5,
	}

	problems := checkPageLengths(files, list)

	want := []string{
		"README.md has 2501 words of prose, over 2500",
		"docs/fits.md has 2500 words of prose now; remove it",
		"docs/grew.md grew from 2505 to 2506 words",
		"docs/over.md has 2501 words of prose, over 2500",
		"docs/shrank.md has 2504 words of prose now; lower its entry",
		"docs/gone.md is in longPages",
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

func TestProseWordsLeaveOutTablesCodeAndHeadings(t *testing.T) {
	doc := "---\nname: x\n---\n\n# A long heading\n\nRun `just check` now.\n\n- One item.\n\n1. A step.\n\n   ```sh\n   echo one two\n   ```\n\n| A | table |\n| --- | --- |\n| of | words |\n"
	if got := proseWords(doc); got != 7 {
		t.Errorf("proseWords = %d, want 7", got)
	}
}
