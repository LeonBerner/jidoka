package runner

import (
	"os"
	"path/filepath"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func TestARunReportsTheCommittedChangeAgainstItsBase(t *testing.T) {
	bare := initBareRemote(t)
	base := runTestGit(t, bare, "rev-parse", "main")
	req := stepsRequest(
		runnerv1.Step{Name: "checkout", Run: checkoutScript(bare)},
		runnerv1.Step{Name: "implement", Run: `
printf 'one\ntwo\nthree\n' > feature.txt
printf 'hello\nworld\n' > README.md
printf '\000\001' > logo.bin
git add feature.txt README.md logo.bin
git commit -q -m "Add feature"
echo "not committed" >> feature.txt
echo done > "$JIDOKA_DIR/result.md"
`},
	)
	res, _ := run(t, req)
	if res.State != StateSucceeded {
		t.Fatalf("result = %+v", res)
	}
	want := runnerv1.Change{BaseSHA: base, Files: 3, Additions: 4, Deletions: 0}
	if res.Change == nil || *res.Change != want {
		t.Fatalf("change = %+v, want %+v", res.Change, want)
	}
}

func TestARunStartsFromAndMeasuresAgainstItsBaseCommit(t *testing.T) {
	bare := initBareRemote(t)
	first := runTestGit(t, bare, "rev-parse", "main")
	// main moves on after the commit the job starts from.
	seed := t.TempDir()
	runTestGit(t, seed, "clone", "--quiet", bare, ".")
	if err := os.WriteFile(filepath.Join(seed, "later.txt"), []byte("later\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, seed, "add", "later.txt")
	runTestGit(t, seed, "commit", "-q", "-m", "Later work")
	runTestGit(t, seed, "push", "-q", "origin", "main")

	req := stepsRequest(
		runnerv1.Step{Name: "checkout", Run: `git clone --quiet '` + bare + `' . && git switch -q --no-track -c "$JIDOKA_BRANCH" "$JIDOKA_BASE_REF"`},
		runnerv1.Step{Name: "implement", Run: `
test "$JIDOKA_BASE_SHA" = "$JIDOKA_BASE_REF"
test ! -e later.txt
echo feature > feature.txt
git add feature.txt
git commit -q -m "Add feature"
echo done > "$JIDOKA_DIR/result.md"
`},
	)
	req.BaseSHA = first
	res, _ := run(t, req)
	if res.State != StateSucceeded {
		t.Fatalf("result = %+v", res)
	}
	want := runnerv1.Change{BaseSHA: first, Files: 1, Additions: 1}
	if res.Change == nil || *res.Change != want {
		t.Fatalf("change = %+v, want %+v", res.Change, want)
	}
}

func TestARunWithoutARepositoryReportsNoChange(t *testing.T) {
	res, _ := run(t, stepsRequest(runnerv1.Step{Name: "note", Run: `echo done > "$JIDOKA_DIR/result.md"`}))
	if res.State != StateSucceeded || res.Change != nil {
		t.Fatalf("result = %+v, want success with no change", res)
	}
}

func TestAnInvalidBaseCommitIsRejected(t *testing.T) {
	req := stepsRequest(runnerv1.Step{Name: "env", Run: "true"})
	req.BaseSHA = "HEAD~1"
	root := t.TempDir()
	if _, err := PrepareWorkspace(WorkspaceOptions{Request: req, Root: root, GitHubToken: "tok", Home: filepath.Join(root, "home")}); err == nil {
		t.Fatal("PrepareWorkspace accepted a base commit that is not a full SHA")
	}
}
