package factory

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
)

func TestUnifiedDiff(t *testing.T) {
	if got := UnifiedDiff("a", "b", "same\n", "same\n"); got != "" {
		t.Fatalf("identical texts produced diff: %q", got)
	}
	diff := UnifiedDiff("installed", "shipped", "line1\nold\nline3\n", "line1\nnew\nline3\n")
	for _, want := range []string{"--- installed\n", "+++ shipped\n", "@@ -1,3 +1,3 @@\n", " line1\n", "-old\n", "+new\n", " line3\n"} {
		if !strings.Contains(diff, want) {
			t.Fatalf("diff missing %q:\n%s", want, diff)
		}
	}

	oldText := "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\n12\n"
	newText := "1\nTWO\n3\n4\n5\n6\n7\n8\n9\n10\nELEVEN\n12\n"
	multi := UnifiedDiff("a", "b", oldText, newText)
	if count := strings.Count(multi, "@@ "); count != 2 {
		t.Fatalf("expected 2 hunks, got %d:\n%s", count, multi)
	}

	nlDiff := UnifiedDiff("a", "b", "hello", "hello\n")
	if !strings.Contains(nlDiff, `\ No newline at end of file`) {
		t.Fatalf("expected no-newline marker:\n%s", nlDiff)
	}

	added := UnifiedDiff("a", "b", "", "one\ntwo\n")
	if !strings.Contains(added, "+one\n+two\n") {
		t.Fatalf("expected added lines:\n%s", added)
	}
}

func TestUnifiedDiffShowsEachMissingNewlineAtTheEndOfAFile(t *testing.T) {
	const missing = "\\ No newline at end of file\n"
	for _, test := range []struct{ name, before, after, want string }{
		{"removed", "a\n", "a", "@@ -1 +1 @@\n-a\n+a\n" + missing},
		{"added", "a", "a\n", "@@ -1 +1 @@\n-a\n" + missing + "+a\n"},
		{"in both", "a\nb", "x\nb", "@@ -1,2 +1,2 @@\n-a\n+x\n b\n" + missing},
		{"removed beside another change", "a\nb\n", "x\nb", "@@ -1,2 +1,2 @@\n-a\n-b\n+x\n+b\n" + missing},
		{"removed far from another change", "a\n1\n2\n3\n4\n5\n6\n7\n8\n", "x\n1\n2\n3\n4\n5\n6\n7\n8", "@@ -1,4 +1,4 @@\n-a\n+x\n 1\n 2\n 3\n@@ -6,4 +6,4 @@\n 5\n 6\n 7\n-8\n+8\n" + missing},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got, want := UnifiedDiff("a", "b", test.before, test.after), "--- a\n+++ b\n"+test.want; got != want {
				t.Errorf("diff = %q, want %q", got, want)
			}
		})
	}
}

func TestUnifiedDiffOfARewrittenFileStaysCheap(t *testing.T) {
	const lines = 5000
	var before, after strings.Builder
	before.WriteString("kept\n")
	after.WriteString("kept\n")
	for line := range lines {
		fmt.Fprintf(&before, "old %d\n", line)
		fmt.Fprintf(&after, "new %d\n", line)
	}
	var start, end runtime.MemStats
	runtime.ReadMemStats(&start)
	diff := UnifiedDiff("a", "b", before.String(), after.String())
	runtime.ReadMemStats(&end)
	if allocated := end.TotalAlloc - start.TotalAlloc; allocated > 64<<20 {
		t.Fatalf("diffing %d rewritten lines allocated %d MiB", lines, allocated>>20)
	}
	header := fmt.Sprintf("@@ -1,%d +1,%d @@\n kept\n-old 0\n", lines+1, lines+1)
	removed := strings.Index(diff, fmt.Sprintf("-old %d\n", lines-1))
	if !strings.Contains(diff, header) || removed < 0 || removed > strings.Index(diff, "+new 0\n") {
		t.Fatalf("diff does not remove every old line before it adds the new ones:\n%.300s", diff)
	}
}
