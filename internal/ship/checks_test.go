package ship

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// checksRepo makes a repository whose main branch holds declared as its
// checks.yaml, or none when declared is empty, with a job branch checked out.
func checksRepo(t *testing.T, declared string) string {
	t.Helper()
	repo := t.TempDir()
	run(t, repo, "init", "--quiet")
	write(t, filepath.Join(repo, "state.txt"), "safe\n")
	if declared != "" {
		if err := os.Mkdir(filepath.Join(repo, ".jidoka"), 0o700); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(repo, RepositoryChecksPath), declared)
	}
	run(t, repo, "add", ".")
	run(t, repo, "commit", "--quiet", "-m", "Start")
	run(t, repo, "checkout", "--quiet", "-b", "jidoka/j_1")
	return repo
}

func runChecksIn(t *testing.T, repo, control string, secrets ...string) (RepositoryChecks, error) {
	t.Helper()
	return RunChecks(t.Context(), ChecksOptions{
		Git: repoGit(repo), Base: "main", Control: control, Secrets: secrets,
		Run: func(ctx context.Context, command string, output io.Writer) (int, error) {
			shell := exec.CommandContext(ctx, "sh", "-c", command)
			shell.Dir, shell.Stdout, shell.Stderr = repo, output, output
			shell.WaitDelay = time.Second
			err := shell.Run()
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				return exit.ExitCode(), nil
			}
			return 0, err
		},
	})
}

// readChecks also fails the test when checks.json is too big for a control file.
func readChecks(t *testing.T, control string) RepositoryChecks {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(control, ChecksFile))
	if err != nil {
		t.Fatal(err)
	}
	if len(body) > runnerv1.MaxControlFileBytes {
		t.Fatalf("checks.json is %d bytes", len(body))
	}
	var checks RepositoryChecks
	if err := json.Unmarshal(body, &checks); err != nil {
		t.Fatal(err)
	}
	return checks
}

func TestRunChecksRunsEveryCheckOfTheBaseBranch(t *testing.T) {
	repo := checksRepo(t, "checks:\n  - name: state\n    command: echo looking; grep -qx safe state.txt || exit 3\n  - name: unit\n    command: echo fine\n")
	write(t, filepath.Join(repo, "state.txt"), "unsafe\n")
	write(t, filepath.Join(repo, RepositoryChecksPath), "checks:\n  - name: unit\n    command: 'true'\n")
	run(t, repo, "commit", "--quiet", "--all", "-m", "Drop the check")
	control := t.TempDir()
	checks, err := runChecksIn(t, repo, control)
	if err != nil {
		t.Fatal(err)
	}
	want := RepositoryChecks{Head: run(t, repo, "rev-parse", "HEAD"), Checks: []RepositoryCheckReport{
		{Name: "state", Command: "echo looking; grep -qx safe state.txt || exit 3", Result: CheckFail, ExitCode: 3, Output: "looking\n"},
		{Name: "unit", Command: "echo fine", Result: CheckPass, Output: "fine\n"},
	}}
	if !reflect.DeepEqual(checks, want) || !reflect.DeepEqual(readChecks(t, control), want) {
		t.Fatalf("checks = %+v, want %+v", checks, want)
	}
	if failed := checks.Failed(); !reflect.DeepEqual(failed, []string{"state"}) {
		t.Fatalf("failed = %v", failed)
	}
}

func TestRunChecksStopsACheckAtItsTimeout(t *testing.T) {
	control := t.TempDir()
	checks, err := runChecksIn(t, checksRepo(t, "checks:\n  - name: slow\n    command: exec sleep 60\n    timeout: 50ms\n  - name: unit\n    command: 'true'\n"), control)
	if err != nil {
		t.Fatal(err)
	}
	slow := checks.Checks[0]
	if slow.Result != CheckFail || slow.ExitCode != -1 || !strings.Contains(slow.Output, "stopped slow after its timeout of 50ms") || checks.Checks[1].Result != CheckPass {
		t.Fatalf("checks = %+v", checks)
	}
}

// The runner masks the step's log, but checks.json reaches an agent as it is.
func TestChecksFileMasksSecretsAndKeepsTheEnd(t *testing.T) {
	const secret = "hunter2-hunter2"
	token := "ghp_" + strings.Repeat("a", 36)
	control := t.TempDir()
	checks, err := runChecksIn(t, checksRepo(t, "checks:\n  - name: unit\n    command: |\n      echo START\n      head -c 40000 /dev/zero | tr '\\0' x\n"+
		"      printf hunter2-; sleep 0.1; echo hunter2\n      echo "+token+"\n      echo 'FAIL: é'\n      exit 1\n"), control, secret)
	if err != nil {
		t.Fatal(err)
	}
	check := readChecks(t, control).Checks[0]
	if !check.OutputCut || len(check.Output) > maxCheckOutput || strings.Contains(check.Output, "START") || !strings.HasSuffix(check.Output, "x***\n***\nFAIL: é\n") {
		t.Fatalf("cut = %v, %d bytes, ends %q", check.OutputCut, len(check.Output), check.Output[max(0, len(check.Output)-80):])
	}
	if !reflect.DeepEqual(checks.Checks[0], check) {
		t.Fatal("RunChecks returned something other than it wrote")
	}
}

// Escapes make JSON up to six times as long as the output it holds.
func TestChecksFileFitsAControlFile(t *testing.T) {
	checks := RepositoryChecks{Head: "abc"}
	for range maxRepositoryChecks / 2 {
		checks.Checks = append(checks.Checks,
			RepositoryCheckReport{Name: "fine", Result: CheckPass, Output: strings.Repeat("ok é\x1b", 2000)},
			RepositoryCheckReport{Name: "broken", Result: CheckFail, Output: strings.Repeat("é\x1b", 4000) + "the summary"})
	}
	body, err := checks.encode()
	if err != nil {
		t.Fatal(err)
	}
	if len(body) > runnerv1.MaxControlFileBytes {
		t.Fatalf("checks.json is %d bytes", len(body))
	}
	for _, check := range checks.Checks {
		if !check.OutputCut || !utf8.ValidString(check.Output) || check.Result == CheckFail && !strings.HasSuffix(check.Output, "the summary") {
			t.Fatalf("%s: cut = %v, output = %q", check.Name, check.OutputCut, check.Output)
		}
	}
}

func TestRunChecksWithNoFilePassesWithNoChecks(t *testing.T) {
	control := t.TempDir()
	checks, err := runChecksIn(t, checksRepo(t, ""), control)
	if err != nil || len(checks.Checks) != 0 || checks.Head == "" {
		t.Fatalf("checks = %+v, err = %v", checks, err)
	}
	body, err := os.ReadFile(filepath.Join(control, ChecksFile))
	if err != nil || !strings.Contains(string(body), `"checks": []`) {
		t.Fatalf("checks.json = %s, err = %v", body, err)
	}
}

func TestRunChecksRefusesAFileItCannotRead(t *testing.T) {
	for name, test := range map[string]struct{ declared, want string }{
		"not YAML":         {"checks: [", "yaml"},
		"an unknown key":   {"check:\n  - name: lint\n", "field check not found"},
		"no checks":        {"# nothing yet\n", "lists no checks"},
		"two documents":    {"checks:\n  - {name: lint, command: a}\n---\nchecks: []\n", "one YAML document"},
		"a bad name":       {"checks:\n  - {name: Lint it, command: a}\n", `names a check "Lint it"`},
		"one name twice":   {"checks:\n  - {name: lint, command: a}\n  - {name: lint, command: b}\n", "names two checks lint"},
		"no command":       {"checks:\n  - {name: lint, command: ' '}\n", "gives check lint no command"},
		"a bad timeout":    {"checks:\n  - {name: lint, command: a, timeout: soon}\n", `the timeout "soon"`},
		"a timeout of 0":   {"checks:\n  - {name: lint, command: a, timeout: 0s}\n", `the timeout "0s"`},
		"a lot of entries": {"checks:\n" + strings.Repeat("  - {name: lint, command: a}\n", maxRepositoryChecks+1), "more than 20"},
	} {
		t.Run(name, func(t *testing.T) {
			control := t.TempDir()
			write(t, filepath.Join(control, ChecksFile), "left by an earlier step")
			_, err := runChecksIn(t, checksRepo(t, test.declared), control)
			if err == nil || !strings.Contains(err.Error(), test.want) || !strings.Contains(err.Error(), RepositoryChecksPath+" on main") {
				t.Fatalf("err = %v, want %q", err, test.want)
			}
			if _, err := os.Stat(filepath.Join(control, ChecksFile)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("checks.json is still there: %v", err)
			}
		})
	}
}
