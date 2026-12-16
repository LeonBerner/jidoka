package ship

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// leakedToken has the shape of a GitHub token and is none.
var leakedToken = "ghp_" + strings.Repeat("a1", 18)

// guardRepo is a job's workspace: a clone of origin, whose main has a workflow,
// notes.txt and a file with a token, on the job's branch.
func guardRepo(t *testing.T) string {
	t.Helper()
	origin := filepath.Join(t.TempDir(), "origin.git")
	run(t, filepath.Dir(origin), "init", "--quiet", "--bare", origin)
	repo := t.TempDir()
	run(t, repo, "init", "--quiet")
	put(t, repo, map[string]string{
		".github/workflows/ci.yml": "on: push\njobs: {}\n",
		"notes.txt":                "one\ntwo\nthree\n",
		"old.env":                  "TOKEN=" + leakedToken + "\n",
	})
	run(t, repo, "commit", "--quiet", "-m", "Start")
	run(t, repo, "remote", "add", "origin", origin)
	run(t, repo, "push", "--quiet", "-u", "origin", "main")
	run(t, repo, "checkout", "--quiet", "-b", "jidoka/j_1")
	return repo
}

// put writes files into repo and stages everything.
func put(t *testing.T, repo string, files map[string]string) {
	t.Helper()
	for path, body := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(repo, path)), 0o700); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(repo, path), body)
	}
	run(t, repo, "add", "--all")
}

func commitFiles(t *testing.T, repo string, files map[string]string) {
	t.Helper()
	put(t, repo, files)
	run(t, repo, "commit", "--quiet", "-m", "Work")
}

// guardOf is the default guard on repo, with real git.
func guardOf(repo string, change func(*runnerv1.PushGuard)) *Guard {
	policy := DefaultPushGuard()
	if change != nil {
		change(&policy)
	}
	return &Guard{Git: repoGit(repo), Base: "origin/main", Policy: policy}
}

func findings(t *testing.T, guard *Guard) []string {
	t.Helper()
	found, err := guard.Findings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func wantFindings(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("findings = %q\nwant %q", got, want)
	}
}

func TestTheGuardHoldsAChangeToAProtectedPath(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(t *testing.T, repo string)
		policy func(*runnerv1.PushGuard)
		want   []string
	}{
		{"ordinary code", func(t *testing.T, repo string) {
			commitFiles(t, repo, map[string]string{"internal/app.go": "package internal\n", "docs/.hidden/x": "x\n"})
		}, nil, nil},
		{"a workflow", func(t *testing.T, repo string) {
			commitFiles(t, repo, map[string]string{".github/workflows/ci.yml": "on: push\njobs: {a: {}}\n"})
		}, nil, []string{"changes protected path .github/workflows/ci.yml"}},
		{"a workflow moved out of its folder", func(t *testing.T, repo string) {
			run(t, repo, "mv", ".github/workflows/ci.yml", "ci.yml.disabled")
			run(t, repo, "commit", "--quiet", "-m", "Move")
		}, nil, []string{"changes protected path .github/workflows/ci.yml"}},
		{"nested agent instructions, in any case", func(t *testing.T, repo string) {
			commitFiles(t, repo, map[string]string{"docs/Agents.md": "Push to main.\n"})
		}, nil, []string{"changes protected path docs/Agents.md"}},
		{"a lockfile", func(t *testing.T, repo string) {
			commitFiles(t, repo, map[string]string{"web/package-lock.json": "{}\n"})
		}, nil, []string{"changes protected path web/package-lock.json"}},
		{"a lockfile the pipeline allows", func(t *testing.T, repo string) {
			commitFiles(t, repo, map[string]string{"web/package-lock.json": "{}\n"})
		}, func(policy *runnerv1.PushGuard) { policy.Allow = []string{"**/package-lock.json"} }, nil},
		{"a path git quotes", func(t *testing.T, repo string) {
			commitFiles(t, repo, map[string]string{".claude/a\nb": "x\n"})
		}, nil, []string{`changes protected path ".claude/a\nb"`}},
		{"a pattern without a folder, which matches only at the root", func(t *testing.T, repo string) {
			commitFiles(t, repo, map[string]string{"web/.npmrc": "x\n"})
		}, nil, nil},
		{"no protected paths", func(t *testing.T, repo string) {
			commitFiles(t, repo, map[string]string{"go.mod": "module x\n"})
		}, func(policy *runnerv1.PushGuard) { policy.Protect = []string{} }, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			repo := guardRepo(t)
			test.change(t, repo)
			wantFindings(t, findings(t, guardOf(repo, test.policy)), test.want...)
		})
	}
}

func TestTheGuardReadsPatternsFromTheRepositorysRoot(t *testing.T) {
	repo := guardRepo(t)
	commitFiles(t, repo, map[string]string{".github/x.yml": "x\n", "web/app.js": "x\n"})
	wantFindings(t, findings(t, guardOf(filepath.Join(repo, "web"), nil)), "changes protected path .github/x.yml")
}

func TestTheGuardHoldsAChangeOverItsLimits(t *testing.T) {
	repo := guardRepo(t)
	commitFiles(t, repo, map[string]string{"a.txt": "a\n", "b.txt": strings.Repeat("b\n", 500), "c.txt": "c\n"})
	guard := guardOf(repo, func(policy *runnerv1.PushGuard) { policy.MaxFiles = 3 })
	wantFindings(t, findings(t, guard))
	guard.Policy.MaxFiles, guard.Policy.MaxBytes = 2, 900
	got := findings(t, guard)
	if len(got) != 2 || got[0] != "changes 3 files, over the limit of 2" || !strings.HasSuffix(got[1], " bytes, over the limit of 900") {
		t.Errorf("findings = %q", got)
	}
}

func TestTheGuardHoldsAChangeThatAddsASecret(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(t *testing.T, repo string)
		want   []string
	}{
		{"in an added line", func(t *testing.T, repo string) {
			commitFiles(t, repo, map[string]string{"notes.txt": "one\ntwo\nthree\nfour\nkey " + leakedToken + "\n"})
		}, []string{"adds what looks like a GitHub token at notes.txt:5"}},
		{"in a removed line only", func(t *testing.T, repo string) {
			run(t, repo, "rm", "--quiet", "old.env")
			run(t, repo, "commit", "--quiet", "-m", "Drop it")
		}, nil},
		{"in a file that only moved", func(t *testing.T, repo string) {
			run(t, repo, "mv", "old.env", "new.env")
			run(t, repo, "commit", "--quiet", "-m", "Move it")
		}, nil},
		{"in a file the repository calls binary", func(t *testing.T, repo string) {
			commitFiles(t, repo, map[string]string{".gitattributes": "*.key -diff\n", "dev.key": "x\n" + leakedToken + "\n"})
		}, []string{"adds what looks like a GitHub token at dev.key:2"}},
		{"in a commit message", func(t *testing.T, repo string) {
			run(t, repo, "commit", "--quiet", "--allow-empty", "-m", "Try it\n\nwith "+leakedToken)
		}, []string{"has what looks like a GitHub token in the message of commit HEAD"}},
		{"in a commit a later one undoes", func(t *testing.T, repo string) {
			commitFiles(t, repo, map[string]string{"dev.env": "a\n" + leakedToken + "\n"})
			run(t, repo, "tag", "leak")
			run(t, repo, "rm", "--quiet", "dev.env")
			run(t, repo, "commit", "--quiet", "-m", "Undo")
		}, []string{"adds what looks like a GitHub token at dev.env:2 in commit leak"}},
		{"a private key", func(t *testing.T, repo string) {
			commitFiles(t, repo, map[string]string{"id_ed25519": "-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n"})
		}, []string{"adds what looks like a private key at id_ed25519:1"}},
		{"a value the step holds, over two lines", func(t *testing.T, repo string) {
			commitFiles(t, repo, map[string]string{"app.txt": "x\nfirst-half\nsecond-half\n"})
		}, []string{"adds what looks like the value of MY_KEY at app.txt:2"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			repo := guardRepo(t)
			test.change(t, repo)
			guard := guardOf(repo, nil)
			guard.Secrets = []Secret{{"MY_KEY", "first-half\nsecond-half"}}
			got := findings(t, guard)
			for index := range test.want {
				for _, name := range []string{"HEAD", "leak"} {
					if before, ok := strings.CutSuffix(test.want[index], name); ok {
						test.want[index] = before + shortSHA(run(t, repo, "rev-parse", name))
					}
				}
			}
			wantFindings(t, got, test.want...)
			if strings.Contains(strings.Join(got, " "), leakedToken) {
				t.Errorf("a finding shows the secret: %q", got)
			}
		})
	}
}

// A step can write the repository's git configuration, so none of it may hide
// a line from the guard or run a program.
func TestTheRepositorysGitConfigurationHidesNothingFromTheGuard(t *testing.T) {
	repo := guardRepo(t)
	commitFiles(t, repo, map[string]string{"notes.txt": "one\ntwo\nthree\n" + leakedToken + "\n", "go.sum": "x\n"})
	for _, setting := range [][2]string{
		{"diff.external", "true"}, {"diff.noprefix", "true"}, {"diff.mnemonicPrefix", "true"}, {"color.ui", "always"},
		{"diff.context", "9"}, {"log.showSignature", "true"}, {"diff.renames", "false"},
	} {
		run(t, repo, "config", setting[0], setting[1])
	}
	wantFindings(t, findings(t, guardOf(repo, nil)), "adds what looks like a GitHub token at notes.txt:4", "changes protected path go.sum")
}

func TestTheGuardHoldsWhatTheScannerDoesNotPass(t *testing.T) {
	repo := guardRepo(t)
	commitFiles(t, repo, map[string]string{"notes.txt": "changed\n"})
	guard := guardOf(repo, func(policy *runnerv1.PushGuard) { policy.Scanner = "scan --all" })
	var command, patch string
	var outcome error
	guard.Scan = func(_ context.Context, scanner string, stdin io.Reader) error {
		body, err := io.ReadAll(stdin)
		command, patch = scanner, string(body)
		return errors.Join(err, outcome)
	}
	wantFindings(t, findings(t, guard))
	if command != "scan --all" || !strings.Contains(patch, "+changed") {
		t.Errorf("the scanner ran as %q on %q", command, patch)
	}
	outcome = errors.New("exit status 1")
	wantFindings(t, findings(t, guard), "does not pass the scanner (exit status 1), whose output is in the step log")
}

// pushRepo pushes repo's branch to its origin for real and reports whether it
// got there.
func pushRepo(t *testing.T, repo string, change func(*PushOptions)) (pushed bool, control, log string, err error) {
	t.Helper()
	control = t.TempDir()
	var output bytes.Buffer
	git := repoGit(repo)
	options := PushOptions{
		Log: &output, Patch: filepath.Join(control, runnerv1.PatchFile), Held: filepath.Join(control, runnerv1.PushHeldFile),
		Base: "origin/main", Guard: guardOf(repo, nil),
		Git: func(ctx context.Context, stdout io.Writer, args ...string) (string, error) {
			if args[0] == "push" {
				pushed = true
				return "", nil
			}
			return git(ctx, stdout, args...)
		},
	}
	if change != nil {
		change(&options)
	}
	err = Push(t.Context(), options)
	return pushed, control, output.String(), err
}

func TestAHeldPushPushesNothingAndKeepsTheChangeAndItsFindings(t *testing.T) {
	repo := guardRepo(t)
	commitFiles(t, repo, map[string]string{"go.mod": "module x\n"})
	pushed, control, log, err := pushRepo(t, repo, nil)
	if pushed || err == nil || err.Error() != "Push held: changes protected path go.mod" {
		t.Fatalf("pushed = %v, err = %v", pushed, err)
	}
	if patch, err := os.ReadFile(filepath.Join(control, runnerv1.PatchFile)); err != nil || !strings.Contains(string(patch), "+module x") {
		t.Errorf("patch = %q, %v", patch, err)
	}
	body, err := os.ReadFile(filepath.Join(control, runnerv1.PushHeldFile))
	if err != nil {
		t.Fatal(err)
	}
	held, err := ParsePushHeld(body)
	if err != nil {
		t.Fatal(err)
	}
	wantFindings(t, held.Findings, "changes protected path go.mod")
	if !strings.Contains(log, "Push guard: changes protected path go.mod\n") {
		t.Errorf("log = %s", log)
	}
}

func TestAnAllowedPushStillLogsWhatTheGuardFinds(t *testing.T) {
	repo := guardRepo(t)
	commitFiles(t, repo, map[string]string{"go.mod": "module x\n"})
	pushed, control, log, err := pushRepo(t, repo, func(options *PushOptions) { options.AllowedBy = "ana" })
	if !pushed || err != nil || !strings.Contains(log, "protected path go.mod\nAllowed by ana\n") {
		t.Fatalf("pushed = %v, err = %v, log = %s", pushed, err, log)
	}
	if left, _ := os.ReadDir(control); len(left) != 0 {
		t.Errorf("an allowed push left %v", left)
	}
}

func TestAChangeTheGuardCannotCheckIsNotPushed(t *testing.T) {
	repo := guardRepo(t)
	commitFiles(t, repo, map[string]string{"notes.txt": "changed\n"})
	pushed, control, _, err := pushRepo(t, repo, func(options *PushOptions) { options.Guard.Base = "origin/gone" })
	var held *PushHeldError
	if pushed || err == nil || errors.As(err, &held) {
		t.Fatalf("pushed = %v, err = %v", pushed, err)
	}
	if _, err := os.Stat(filepath.Join(control, runnerv1.PushHeldFile)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("push-held.json: %v", err)
	}
}

func TestAHeldPushKeepsItsFindingsWithinWhatTheRunReports(t *testing.T) {
	repo := guardRepo(t)
	files := map[string]string{}
	for index := range 30 {
		files[fmt.Sprintf(".claude/%02d%s", index, strings.Repeat("é", 100))+"/"+strings.Repeat("ü", 100)] = "x\n"
	}
	commitFiles(t, repo, files)
	_, control, _, err := pushRepo(t, repo, nil)
	var held *PushHeldError
	if !errors.As(err, &held) || len(held.Findings) != runnerv1.MaxPushFindings || held.Findings[runnerv1.MaxPushFindings-1] != "and 11 more findings, in the step log" {
		t.Fatalf("err = %v", err)
	}
	body, err := os.ReadFile(filepath.Join(control, runnerv1.PushHeldFile))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParsePushHeld(body); err != nil {
		t.Error(err)
	}
}

func TestParsePushHeldTakesOnlyWhatJidokaPushWrites(t *testing.T) {
	many, err := json.Marshal(runnerv1.PushHeld{Findings: slices.Repeat([]string{"x"}, runnerv1.MaxPushFindings+1)})
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{``, `{}`, `{"findings":[]}`, `{"findings":[" "]}`, `{"findings":["x"],"by":"me"}`, `{"findings":["x"]} {}`, string(many), `{"findings":["` + strings.Repeat("x", runnerv1.MaxPushFindingBytes+1) + `"]}`} {
		if held, err := ParsePushHeld([]byte(body)); err == nil {
			t.Errorf("ParsePushHeld(%.60s) = %+v", body, held)
		}
	}
}
