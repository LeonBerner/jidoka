package engine

import (
	"strings"
	"testing"

	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/step/contract"
)

func TestAQuotedLineHidesItsSecretsAndIsCut(t *testing.T) {
	secret := "ghp_" + strings.Repeat("a1B2", 9)
	change := contract.Change{Uncommitted: []contract.FileChange{{Path: "env.sh", Hunks: []contract.Hunk{{NewStart: 1, Lines: []string{"+export TOKEN=" + secret, "+" + strings.Repeat("x", 2*maxQuotedLine)}}}}}}
	for line, check := range map[int]func(string) bool{
		1: func(code string) bool { return strings.Contains(code, "export") && !strings.Contains(code, secret) },
		2: func(code string) bool { return len(code) < maxQuotedLine+50 },
	} {
		about, err := quoteLine(change, jobs.LineComment{Path: "env.sh", Line: line, Body: "Remove this."})
		if err != nil || !check(about.Code) {
			t.Errorf("line %d = %q, %v", line, about.Code, err)
		}
	}
}

func TestACommentOnAMergeNamesTheParentThatItIsAbout(t *testing.T) {
	files := func(line string) []contract.FileChange {
		return []contract.FileChange{{Path: "auth.go", Hunks: []contract.Hunk{{OldStart: 1, NewStart: 1, Lines: []string{line}}}}}
	}
	change := contract.Change{Commits: []contract.CommitChange{
		{SHA: "merge", Parents: []contract.ParentChange{{SHA: "own", Files: files("+from main")}, {SHA: "main", Files: files("+from the job")}}},
		{SHA: "plain", Files: files("+plain")},
	}}
	for name, test := range map[string]struct{ commit, parent, code, refusal string }{
		"the first parent":       {commit: "merge", parent: "own", code: "from main"},
		"the second parent":      {commit: "merge", parent: "main", code: "from the job"},
		"a merge with no parent": {commit: "merge", refusal: "is a merge"},
		"another parent":         {commit: "merge", parent: "plain", refusal: "against a parent"},
		"a parent and no merge":  {commit: "plain", parent: "own", refusal: "against a parent"},
		"a parent and no commit": {parent: "own", refusal: "needs its commit"},
		"no merge":               {commit: "plain", code: "plain"},
	} {
		t.Run(name, func(t *testing.T) {
			about, err := quoteLine(change, jobs.LineComment{Commit: test.commit, Parent: test.parent, Path: "auth.go", Line: 1, Body: "Why?"})
			if test.refusal != "" {
				if err == nil || !strings.Contains(err.Error(), test.refusal) {
					t.Fatalf("error = %v, want %q", err, test.refusal)
				}
				return
			}
			if err != nil || about.Code != test.code || about.Parent != test.parent {
				t.Fatalf("comment = %+v, %v, want it on %q", about, err, test.code)
			}
		})
	}
}
