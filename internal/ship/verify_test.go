package ship

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const outboxSource = `package engine

func claim() int { return 1 }

func send() int { return 2 }

type Store struct{}

func (s *Store) mark() int { return 3 }
`

// stateCommand is the command of the check verifyRepo commits: it passes
// while engine/state.txt says safe.
const stateCommand = "grep -qx safe engine/state.txt"

// writeCheck writes the formal check name in repo, covering covers.
func writeCheck(t *testing.T, repo, name, command, syncCommit string, covers ...string) {
	t.Helper()
	folder := filepath.Join(repo, VerifyDir, name)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(folder, "SKILL.md"), "---\nname: "+name+"\ndescription: Use when changing how rows are claimed.\ntool: grep\ncommand: "+command+
		"\ncovers:\n  - "+strings.Join(covers, "\n  - ")+"\nsync_commit: "+syncCommit+"\n---\nProperty: the state stays safe.\n")
}

// verifyRepo makes a repository whose main branch has engine/outbox.go,
// engine/state.txt, and the formal check outbox-delivery, which covers claim
// in the one and all of the other and was in sync at the commit before it. It
// lets base add to main, then checks out the job branch and lets change shape
// it. It returns the repository and the check's sync commit.
func verifyRepo(t *testing.T, base, change func(repo string)) (string, string) {
	t.Helper()
	repo := t.TempDir()
	run(t, repo, "init", "--quiet")
	if err := os.MkdirAll(filepath.Join(repo, "engine"), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(repo, "engine", "outbox.go"), outboxSource)
	write(t, filepath.Join(repo, "engine", "state.txt"), "safe\n")
	run(t, repo, "add", ".")
	run(t, repo, "commit", "--quiet", "-m", "Start")
	synced := run(t, repo, "rev-parse", "HEAD")
	writeCheck(t, repo, "outbox-delivery", stateCommand, synced, "engine/outbox.go#claim", "engine/state.txt")
	if base != nil {
		base(repo)
	}
	run(t, repo, "add", "--all")
	run(t, repo, "commit", "--quiet", "--allow-empty", "-m", "Check")
	run(t, repo, "checkout", "--quiet", "-b", "jidoka/j_1")
	if change != nil {
		change(repo)
	}
	run(t, repo, "add", "--all")
	run(t, repo, "commit", "--quiet", "--allow-empty", "-m", "Change")
	return repo, synced
}

// verifyIn runs Verify in repo against main with a shell that runs each
// command there, and returns what it found and the commands it ran. It fails
// the test when verify.json says something else.
func verifyIn(t *testing.T, repo string) (Verification, []string) {
	t.Helper()
	control := t.TempDir()
	var ran []string
	shell := func(ctx context.Context, command string) error {
		ran = append(ran, command)
		shell := exec.CommandContext(ctx, "sh", "-c", command)
		shell.Dir = repo
		return shell.Run()
	}
	verification, err := Verify(t.Context(), VerifyOptions{Git: repoGit(repo), Shell: shell, Base: "main", Control: control})
	if err != nil {
		t.Fatal(err)
	}
	written, err := ReadVerification(control)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(written, verification) {
		t.Fatalf("verify.json = %+v, want what Verify returned, %+v", written, verification)
	}
	if head := run(t, repo, "rev-parse", "HEAD"); verification.Head != head {
		t.Fatalf("verify.json names head %q, want %q", verification.Head, head)
	}
	return verification, ran
}

func edit(t *testing.T, repo, file, from, to string) {
	t.Helper()
	path := filepath.Join(repo, file)
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), from) {
		t.Fatalf("%s has no %q", file, from)
	}
	write(t, path, strings.Replace(string(body), from, to, 1))
}

func TestVerifyRunsTheChecksAChangeTouches(t *testing.T) {
	drifted := func(covers string) func(string) []CheckReport {
		return func(synced string) []CheckReport {
			return []CheckReport{{Name: "outbox-delivery", Result: CheckDrift, Detail: covers + " changed since its sync_commit " + synced + ", and this change does not update the check"}}
		}
	}
	for _, test := range []struct {
		name   string
		change func(t *testing.T, repo string)
		want   func(synced string) []CheckReport
		ran    []string
	}{
		{
			name:   "a change that breaks the property fails",
			change: func(t *testing.T, repo string) { write(t, filepath.Join(repo, "engine", "state.txt"), "unsafe\n") },
			want: func(string) []CheckReport {
				return []CheckReport{{Name: "outbox-delivery", Result: CheckFail, Detail: stateCommand + " failed: exit status 1"}}
			},
			ran: []string{stateCommand},
		},
		{
			name:   "covered code changed without the check drifts",
			change: func(t *testing.T, repo string) { edit(t, repo, "engine/outbox.go", "return 1", "return 10") },
			want:   drifted("engine/outbox.go#claim"),
			ran:    []string{stateCommand},
		},
		{
			name: "covered code changed with the check passes",
			change: func(t *testing.T, repo string) {
				edit(t, repo, "engine/outbox.go", "return 1", "return 10")
				edit(t, repo, VerifyDir+"/outbox-delivery/SKILL.md", "Property", "Checked again. Property")
			},
			want: func(string) []CheckReport { return []CheckReport{{Name: "outbox-delivery", Result: CheckPass}} },
			ran:  []string{stateCommand},
		},
		{
			name: "another declaration in a covered file is not covered",
			change: func(t *testing.T, repo string) {
				edit(t, repo, "engine/outbox.go", "return 2", "return 20")
				write(t, filepath.Join(repo, "engine", "other.txt"), "unsafe\n")
			},
			want: func(string) []CheckReport { return []CheckReport{} },
		},
		{
			name: "a covered file deleted drifts",
			change: func(t *testing.T, repo string) {
				if err := os.Remove(filepath.Join(repo, "engine", "outbox.go")); err != nil {
					t.Fatal(err)
				}
			},
			want: drifted("engine/outbox.go#claim"),
			ran:  []string{stateCommand},
		},
		{
			name: "a Go file that no longer parses counts as a change to every declaration in it",
			change: func(t *testing.T, repo string) {
				edit(t, repo, "engine/outbox.go", "func send() int { return 2 }", "func send() int {")
			},
			want: drifted("engine/outbox.go#claim"),
			ran:  []string{stateCommand},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			repo, synced := verifyRepo(t, nil, func(repo string) { test.change(t, repo) })
			verification, ran := verifyIn(t, repo)
			if want := test.want(synced); !reflect.DeepEqual(verification.Checks, want) {
				t.Fatalf("checks = %+v, want %+v", verification.Checks, want)
			}
			if !reflect.DeepEqual(ran, test.ran) {
				t.Fatalf("ran %q, want %q", ran, test.ran)
			}
		})
	}
}

// A change cannot remove a check meant to run on it, or add one that runs in
// its place: the checks come from the base branch.
func TestVerifyTakesTheChecksFromTheBaseBranch(t *testing.T) {
	repo, _ := verifyRepo(t, nil, func(repo string) {
		write(t, filepath.Join(repo, "engine", "state.txt"), "unsafe\n")
		if err := os.RemoveAll(filepath.Join(repo, VerifyDir, "outbox-delivery")); err != nil {
			t.Fatal(err)
		}
		writeCheck(t, repo, "added", "true", "4f2c9e1", "engine/state.txt")
	})
	verification, ran := verifyIn(t, repo)
	want := []CheckReport{{Name: "outbox-delivery", Result: CheckFail, Detail: stateCommand + " failed: exit status 1"}}
	if !reflect.DeepEqual(verification.Checks, want) || !reflect.DeepEqual(ran, []string{stateCommand}) {
		t.Fatalf("checks = %+v, ran %q", verification.Checks, ran)
	}
}

// A check the base branch has but nothing can read fails on every change,
// since nothing says what it covers.
func TestVerifyFailsACheckTheBaseBranchCannotRead(t *testing.T) {
	repo, _ := verifyRepo(t, func(repo string) {
		folder := filepath.Join(repo, VerifyDir, "broken")
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(folder, "SKILL.md"), "Property: none.\n")
		folder = filepath.Join(repo, VerifyDir, "empty")
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(folder, "model.tla"), "---- MODULE model ----\n")
	}, func(repo string) {
		write(t, filepath.Join(repo, "README.md"), "Hello.\n")
	})
	verification, ran := verifyIn(t, repo)
	want := []CheckReport{
		{Name: "broken", Result: CheckFail, Detail: VerifyDir + "/broken/SKILL.md has no front matter: open it with a --- line, then name, description, tool, command, covers and sync_commit, then a --- line"},
		{Name: "empty", Result: CheckFail, Detail: "the base branch has no " + VerifyDir + "/empty/SKILL.md"},
	}
	if !reflect.DeepEqual(verification.Checks, want) || len(ran) != 0 {
		t.Fatalf("checks = %+v, ran %q", verification.Checks, ran)
	}
}

func TestVerifyReportsDriftWhenTheSyncCommitIsNotInTheRepository(t *testing.T) {
	repo, _ := verifyRepo(t, func(repo string) {
		writeCheck(t, repo, "outbox-delivery", stateCommand, "4f2c9e1", "engine/state.txt")
	}, func(repo string) {
		edit(t, repo, "engine/state.txt", "safe", "safe\n")
	})
	verification, _ := verifyIn(t, repo)
	want := []CheckReport{{Name: "outbox-delivery", Result: CheckDrift, Detail: "its sync_commit 4f2c9e1 is not a commit in the repository"}}
	if !reflect.DeepEqual(verification.Checks, want) {
		t.Fatalf("checks = %+v, want %+v", verification.Checks, want)
	}
}

// A method is covered as Type.Method, and a change to another method or
// function in its file leaves it alone.
func TestVerifyCoversAMethodByItsType(t *testing.T) {
	for change, wantRan := range map[string]bool{"return 3": true, "return 2": false} {
		t.Run(change, func(t *testing.T) {
			repo, _ := verifyRepo(t, func(repo string) {
				synced := run(t, repo, "rev-parse", "HEAD")
				writeCheck(t, repo, "outbox-delivery", "true", synced, "engine/outbox.go#Store.mark")
			}, func(repo string) {
				edit(t, repo, "engine/outbox.go", change, change+"0")
			})
			verification, ran := verifyIn(t, repo)
			if got := len(ran) == 1 && len(verification.Checks) == 1; got != wantRan {
				t.Fatalf("checks = %+v, ran %q, want it run: %v", verification.Checks, ran, wantRan)
			}
		})
	}
}

// With no formal checks, the step writes a verify.json that lets the change
// merge.
func TestVerifyWithNoChecksWritesAnEmptyVerification(t *testing.T) {
	repo, _ := verifyRepo(t, func(repo string) {
		if err := os.RemoveAll(filepath.Join(repo, ".jidoka")); err != nil {
			t.Fatal(err)
		}
	}, func(repo string) {
		write(t, filepath.Join(repo, "engine", "state.txt"), "unsafe\n")
	})
	verification, ran := verifyIn(t, repo)
	if len(verification.Checks) != 0 || len(ran) != 0 || verifyBlocker(verification, verification.Head) != "" {
		t.Fatalf("checks = %+v, ran %q", verification.Checks, ran)
	}
}

func TestReadVerificationRejectsWhatItCannotTrust(t *testing.T) {
	for name, body := range map[string]string{
		"not JSON":       `{"head":`,
		"an extra field": `{"head":"sha1","checks":[],"passed":true}`,
		"two objects":    `{"head":"sha1","checks":[]}{}`,
		"no head":        `{"checks":[]}`,
		"no name":        `{"head":"sha1","checks":[{"result":"pass"}]}`,
		"another result": `{"head":"sha1","checks":[{"name":"x","result":"skipped"}]}`,
		"too big":        `{"head":"sha1","checks":[],"x":"` + strings.Repeat("a", 64<<10) + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			directory := t.TempDir()
			write(t, filepath.Join(directory, VerifyFile), body)
			if _, err := ReadVerification(directory); err == nil {
				t.Fatal("ReadVerification() took it")
			}
		})
	}
}
