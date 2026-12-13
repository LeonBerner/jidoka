package ship

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// holdoutOrigin makes a remote whose main has calc.txt broken and the test
// old.test.sh, and pull request 7, which started from main's commit then: it
// fixes calc.txt, adds calc.test.sh and testdata/want.txt, which check the
// fix, removes old.test.sh, and then merges main, where another pull request
// had added other.test.sh, which fails. It returns the remote and the commit
// the pull request started from.
func holdoutOrigin(t *testing.T) (string, string) {
	t.Helper()
	origin := filepath.Join(t.TempDir(), "origin.git")
	run(t, filepath.Dir(origin), "init", "--quiet", "--bare", origin)
	seed := t.TempDir()
	run(t, seed, "init", "--quiet")
	write(t, filepath.Join(seed, "calc.txt"), "broken\n")
	write(t, filepath.Join(seed, "old.test.sh"), "exit 0\n")
	run(t, seed, "add", ".")
	run(t, seed, "commit", "--quiet", "-m", "Start")
	base := run(t, seed, "rev-parse", "HEAD")

	run(t, seed, "checkout", "--quiet", "-b", "jidoka/j_1")
	write(t, filepath.Join(seed, "calc.txt"), "fixed\n")
	write(t, filepath.Join(seed, "calc.test.sh"), "grep -qx fixed calc.txt && cmp -s calc.txt testdata/want.txt\n")
	if err := os.MkdirAll(filepath.Join(seed, "testdata"), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(seed, "testdata", "want.txt"), "fixed\n")
	run(t, seed, "add", ".")
	run(t, seed, "commit", "--quiet", "-m", "Fix calc")
	run(t, seed, "rm", "--quiet", "old.test.sh")
	run(t, seed, "commit", "--quiet", "-m", "Drop the old test")

	run(t, seed, "checkout", "--quiet", "main")
	write(t, filepath.Join(seed, "other.test.sh"), "exit 1\n")
	run(t, seed, "add", ".")
	run(t, seed, "commit", "--quiet", "-m", "Another pull request")
	run(t, seed, "checkout", "--quiet", "jidoka/j_1")
	run(t, seed, "merge", "--quiet", "--no-edit", "main")

	run(t, seed, "push", "--quiet", origin, "main", "jidoka/j_1:refs/pull/7/head")
	return origin, base
}

// evalWorkspace clones origin and starts an eval job's branch at base, then
// lets work change it and commits.
func evalWorkspace(t *testing.T, origin, base string, work func(directory string)) string {
	t.Helper()
	directory := t.TempDir()
	run(t, directory, "clone", "--quiet", origin, ".")
	run(t, directory, "checkout", "--quiet", "-b", "jidoka/j_2", base)
	work(directory)
	run(t, directory, "add", "--all")
	run(t, directory, "commit", "--quiet", "--allow-empty", "-m", "Eval work")
	return directory
}

// holdoutIn runs Holdout in directory for pull request number, with a command
// that runs calc.test.sh when it is in place, and returns what it found, the
// files the command was given and the log. It fails the test when
// holdout.json says something else.
func holdoutIn(t *testing.T, directory, base string, number int) (runnerv1.Holdout, []string, string, error) {
	t.Helper()
	control := t.TempDir()
	var given []string
	command := func(ctx context.Context, files []string) (int, string) {
		given = files
		shell := exec.CommandContext(ctx, "sh", "calc.test.sh")
		shell.Dir = directory
		output, err := shell.CombinedOutput()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), string(output)
		}
		if err != nil {
			return -1, err.Error()
		}
		return 0, string(output)
	}
	var log bytes.Buffer
	holdout, err := Holdout(t.Context(), HoldoutOptions{
		Git: repoGit(directory), Run: command, Command: []string{"sh", "calc.test.sh"},
		Base: base, PullRequest: number, Control: control, Log: &log,
	})
	if err != nil {
		if _, readErr := ReadHoldout(control); !errors.Is(readErr, ErrNoHoldout) {
			t.Fatalf("Holdout failed with %v and left holdout.json: %v", err, readErr)
		}
		return holdout, given, log.String(), err
	}
	written, readErr := ReadHoldout(control)
	if readErr != nil || !reflect.DeepEqual(written, holdout) {
		t.Fatalf("holdout.json = %+v, %v, want %+v", written, readErr, holdout)
	}
	return holdout, given, log.String(), nil
}

// The tests a pull request added run on an eval job's work: they pass on work
// that makes the same fix and fail on work that does not. Only the tests come
// over, never the fix, and never the tests its base branch merged in.
func TestHeldOutTestsPassOnlyOnWorkThatMakesTheFix(t *testing.T) {
	origin, base := holdoutOrigin(t)
	for _, test := range []struct {
		name   string
		work   func(directory string)
		passed bool
	}{
		{name: "the fix", work: func(directory string) { write(t, filepath.Join(directory, "calc.txt"), "fixed\n") }, passed: true},
		{name: "another change", work: func(directory string) { write(t, filepath.Join(directory, "notes.txt"), "a note\n") }},
	} {
		t.Run(test.name, func(t *testing.T) {
			directory := evalWorkspace(t, origin, base, test.work)
			holdout, given, log, err := holdoutIn(t, directory, base, 7)
			if err != nil {
				t.Fatal(err)
			}
			files := []string{"calc.test.sh", "testdata/want.txt"}
			if !slices.Equal(holdout.Files, files) || !slices.Equal(given, files) || holdout.PullRequest != 7 {
				t.Fatalf("holdout = %+v, command given %q, want the files %q from pull request 7", holdout, given, files)
			}
			if holdout.Passed != test.passed || (holdout.ExitCode == 0) != test.passed {
				t.Fatalf("holdout = %+v, want passed %t\n%s", holdout, test.passed, log)
			}
			if _, err := os.Stat(filepath.Join(directory, "old.test.sh")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("old.test.sh, which the pull request removed, is still there: %v", err)
			}
			if _, err := os.Stat(filepath.Join(directory, "other.test.sh")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("other.test.sh came over from the base branch the pull request merged: %v", err)
			}
			if !strings.Contains(log, "calc.test.sh, testdata/want.txt") || !strings.Contains(log, "old.test.sh") {
				t.Fatalf("the log does not name the files:\n%s", log)
			}
		})
	}
}

// A replayed job with no merged pull request, or one that changed no test,
// holds no test out, and nothing runs.
func TestNoTestIsHeldOutWithoutAPullRequestThatChangedOne(t *testing.T) {
	origin, base := holdoutOrigin(t)
	directory := evalWorkspace(t, origin, base, func(string) {})
	holdout, given, _, err := holdoutIn(t, directory, base, 0)
	if err != nil || holdout.Ran() || given != nil || !reflect.DeepEqual(holdout, runnerv1.Holdout{}) {
		t.Fatalf("holdout = %+v, err = %v, command given %q; want none", holdout, err, given)
	}

	head := run(t, directory, "rev-parse", "HEAD")
	run(t, directory, "push", "--quiet", "origin", "HEAD:refs/pull/8/head")
	holdout, given, _, err = holdoutIn(t, directory, base, 8)
	if err != nil || holdout.Ran() || given != nil || holdout.PullRequest != 8 {
		t.Fatalf("pull request 8 at %s, which changed no test: holdout = %+v, err = %v, command given %q", head, holdout, err, given)
	}
}

// Holdout fails, and leaves no holdout.json, only when it cannot learn what is
// held out, such as when the pull request cannot be fetched. A holdout.json an
// earlier step left is gone either way.
func TestAHoldoutThatCannotBeFetchedRecordsNothing(t *testing.T) {
	origin, base := holdoutOrigin(t)
	directory := evalWorkspace(t, origin, base, func(string) {})
	control := t.TempDir()
	write(t, filepath.Join(control, HoldoutFile), `{"pull_request":9,"files":["x_test.go"],"command":["true"],"exit_code":0,"passed":true}`)
	_, err := Holdout(t.Context(), HoldoutOptions{
		Git: repoGit(directory), Run: func(context.Context, []string) (int, string) { return 0, "" }, Command: []string{"true"},
		Base: base, PullRequest: 9, Control: control,
	})
	if err == nil || !strings.Contains(err.Error(), "pull request #9") {
		t.Fatalf("err = %v, want one that says pull request #9 could not be fetched", err)
	}
	if _, err := ReadHoldout(control); !errors.Is(err, ErrNoHoldout) {
		t.Fatalf("read = %v, want no holdout.json", err)
	}
}

// The tripwire and the held-out tests agree on what a test file is, except
// where the copy would carry a fix: Rust keeps tests beside the code.
func TestATestFileIsOneTableForTheTripwireAndTheHeldOutTests(t *testing.T) {
	for _, test := range []struct {
		path              string
		tripwire, heldOut bool
	}{
		{path: "internal/ship/holdout_test.go", tripwire: true, heldOut: true},
		{path: "internal/ship/testdata/golden.json", heldOut: true},
		{path: "testdata/x.txt", heldOut: true},
		{path: "tests/test_calc.py", tripwire: true, heldOut: true},
		{path: "calc_test.py", tripwire: true, heldOut: true},
		{path: "web/src/app.test.tsx", tripwire: true, heldOut: true},
		{path: "web/src/app.spec.ts", tripwire: true, heldOut: true},
		{path: "web/__tests__/app.js", tripwire: true, heldOut: true},
		{path: "web/__tests__/fixture.json"},
		{path: "src/lib.rs", tripwire: true},
		{path: "internal/ship/holdout.go"},
		{path: "testdatabase/x.go"},
		{path: "bad\nname_test.go", tripwire: true},
	} {
		if got := isTestFile(test.path); got != test.tripwire {
			t.Errorf("isTestFile(%q) = %t, want %t", test.path, got, test.tripwire)
		}
		if got := isHeldOutFile(test.path); got != test.heldOut {
			t.Errorf("isHeldOutFile(%q) = %t, want %t", test.path, got, test.heldOut)
		}
	}
}

func TestReadHoldoutTakesOnlyWhatJidokaHoldoutWrites(t *testing.T) {
	for _, test := range []struct {
		name, body string
		ok         bool
	}{
		{name: "passed", body: `{"pull_request":7,"files":["a_test.go"],"command":["go","test"],"exit_code":0,"passed":true,"output":"ok"}`, ok: true},
		{name: "failed", body: `{"pull_request":7,"files":["a_test.go"],"command":["go","test"],"exit_code":1,"passed":false}`, ok: true},
		{name: "none", body: `{"pull_request":7,"exit_code":0,"passed":false}`, ok: true},
		{name: "no pull request", body: `{"exit_code":0,"passed":false}`, ok: true},
		{name: "passed with a failing exit code", body: `{"pull_request":7,"files":["a_test.go"],"command":["go","test"],"exit_code":1,"passed":true}`},
		{name: "files but no command", body: `{"pull_request":7,"files":["a_test.go"],"exit_code":0,"passed":true}`},
		{name: "files but no pull request", body: `{"files":["a_test.go"],"command":["go","test"],"exit_code":0,"passed":true}`},
		{name: "a result with no files", body: `{"pull_request":7,"exit_code":0,"passed":true}`},
		{name: "a file over two lines", body: `{"pull_request":7,"files":["a\nb_test.go"],"command":["go","test"],"exit_code":0,"passed":true}`},
		{name: "an unknown field", body: `{"pull_request":7,"exit_code":0,"passed":false,"verdict":"pass"}`},
		{name: "two objects", body: `{"exit_code":0,"passed":false}{}`},
		{name: "too much output", body: `{"pull_request":7,"files":["a_test.go"],"command":["go","test"],"exit_code":1,"passed":false,"output":"` + strings.Repeat("x", runnerv1.MaxHoldoutOutput+1) + `"}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := ParseHoldout([]byte(test.body))
			if (err == nil) != test.ok {
				t.Fatalf("ParseHoldout = %v, want ok %t", err, test.ok)
			}
		})
	}
}
