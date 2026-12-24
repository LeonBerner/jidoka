package ship

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// movedBranch makes a job's workspace with one commit that is not on origin. It
// also makes the clone of a person who works on the same branch.
func movedBranch(t *testing.T) (repo, person string) {
	t.Helper()
	root := movedTemplate.copy(t, func(root string) { buildMovedBranch(t, root) })
	return filepath.Join(root, "work"), filepath.Join(root, "person")
}

var movedTemplate repoTemplate

func buildMovedBranch(t *testing.T, root string) {
	t.Helper()
	origin := filepath.Join(root, "origin.git")
	run(t, root, "init", "--quiet", "--bare", origin)
	seed := filepath.Join(root, "seed")
	run(t, root, "clone", "--quiet", origin, seed)
	commitFiles(t, seed, map[string]string{"notes.txt": "one\n"})
	run(t, seed, "push", "--quiet", "origin", "HEAD:main", "HEAD:jidoka/j_1")
	repo, person := filepath.Join(root, "work"), filepath.Join(root, "person")
	for _, clone := range []string{repo, person} {
		run(t, root, "clone", "--quiet", origin, clone)
		run(t, clone, "switch", "--quiet", "jidoka/j_1")
	}
	commitFiles(t, repo, map[string]string{"job.txt": "the job\n"})
}

func personPushes(t *testing.T, person string, files map[string]string) string {
	t.Helper()
	commitFiles(t, person, files)
	run(t, person, "push", "--quiet", "origin", "HEAD")
	return run(t, person, "rev-parse", "HEAD")
}

type movedPush struct {
	calls      []string
	log, patch string
	err        error
}

func (p movedPush) count(command string) int {
	count := 0
	for _, call := range p.calls {
		if slices.Contains(strings.Fields(call), command) {
			count++
		}
	}
	return count
}

func pushMoved(t *testing.T, repo string, change func(*PushOptions)) movedPush {
	t.Helper()
	var result movedPush
	var log bytes.Buffer
	patch := filepath.Join(t.TempDir(), "change.patch")
	options := PushOptions{Git: realGit(repo), Log: &log, Patch: patch, Base: "origin/main", Committer: "job@example.com"}
	if change != nil {
		change(&options)
	}
	git := options.Git
	options.Git = func(ctx context.Context, stdout io.Writer, args ...string) (string, error) {
		result.calls = append(result.calls, strings.Join(args, " "))
		return git(ctx, stdout, args...)
	}
	result.err = Push(t.Context(), options)
	body, err := os.ReadFile(patch)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	result.log, result.patch = log.String(), string(body)
	return result
}

func wantRejected(t *testing.T, push movedPush, reason string) {
	t.Helper()
	var rejected *PushRejectedError
	if !errors.As(push.err, &rejected) || !strings.Contains(rejected.Reason, reason) {
		t.Fatalf("err = %v, want a rejection with %q\n%s", push.err, reason, push.log)
	}
}

func TestPushRebasesOnceWhenTheBranchMoved(t *testing.T) {
	repo, person := movedBranch(t)
	theirs := personPushes(t, person, map[string]string{"person.txt": "a person\n"})
	push := pushMoved(t, repo, nil)
	if push.err != nil || push.patch != "" || push.count("push") != 2 || push.count("rebase") != 1 {
		t.Fatalf("err = %v, calls = %v\n%s", push.err, push.calls, push.log)
	}
	head := run(t, repo, "rev-parse", "HEAD")
	if on := run(t, repo, "ls-remote", "origin", "refs/heads/jidoka/j_1"); !strings.HasPrefix(on, head) {
		t.Fatalf("origin has %q, want %s", on, head)
	}
	if parent := run(t, repo, "rev-parse", "HEAD^"); parent != theirs {
		t.Errorf("parent = %s, want the person's commit %s", parent, theirs)
	}
	if by := run(t, repo, "log", "-1", "--format=%cn %ce", "HEAD"); by != "Job job@example.com" {
		t.Errorf("committer = %s", by)
	}
	if on := run(t, repo, "symbolic-ref", "HEAD"); on != "refs/heads/jidoka/j_1" {
		t.Errorf("HEAD is on %s", on)
	}
	for _, said := range []string{"[rejected]", "Fetch the branch", "Rebase the job's work", "Rebased 1 commit onto " + shortSHA(theirs)} {
		if !strings.Contains(push.log, said) {
			t.Errorf("the log does not say %q:\n%s", said, push.log)
		}
	}
}

// The forge's "Update branch" merges the base branch into the job's branch.
func TestTheGuardDoesNotTakeTheBaseBranchForTheJobsChange(t *testing.T) {
	repo, person := movedBranch(t)
	run(t, person, "switch", "--quiet", "main")
	commitFiles(t, person, map[string]string{"go.mod": "module x\n"})
	run(t, person, "push", "--quiet", "origin", "main")
	run(t, person, "switch", "--quiet", "jidoka/j_1")
	run(t, person, "merge", "--quiet", "--no-ff", "--no-edit", "main")
	run(t, person, "push", "--quiet", "origin", "HEAD")
	run(t, repo, "remote", "set-head", "origin", "main")
	for _, base := range []string{"origin/main", "origin/HEAD"} {
		t.Run(base, func(t *testing.T) {
			clone := filepath.Join(t.TempDir(), "work")
			if err := os.CopyFS(clone, os.DirFS(repo)); err != nil {
				t.Fatal(err)
			}
			push := pushMoved(t, clone, func(options *PushOptions) {
				options.Base = base
				options.Guard = guardOf(clone, nil)
				options.Guard.Base = base
				git := options.Git
				options.Git = func(ctx context.Context, stdout io.Writer, args ...string) (string, error) {
					if args[0] == "push" {
						args = append([]string{"push", "--dry-run"}, args[1:]...)
					}
					return git(ctx, stdout, args...)
				}
			})
			if push.err != nil || push.count("push") != 2 {
				t.Fatalf("err = %v\n%s", push.err, push.log)
			}
		})
	}
}

func TestAConflictKeepsTheJobsWorkAsItWas(t *testing.T) {
	repo, person := movedBranch(t)
	personPushes(t, person, map[string]string{"job.txt": "a person\n"})
	head := run(t, repo, "rev-parse", "HEAD")
	push := pushMoved(t, repo, nil)
	wantRejected(t, push, "[rejected]")
	if push.count("push") != 1 || push.count("--abort") != 1 || !strings.Contains(push.patch, "+the job") {
		t.Fatalf("calls = %v, patch = %q", push.calls, push.patch)
	}
	if now := run(t, repo, "rev-parse", "HEAD"); now != head {
		t.Errorf("HEAD = %s, want %s", now, head)
	}
	if status := run(t, repo, "status", "--porcelain=v2", "--branch"); !strings.Contains(status, "branch.head jidoka/j_1") || strings.Contains(status, "\nu ") {
		t.Errorf("status = %s", status)
	}
	if !strings.Contains(push.log, "CONFLICT") || !strings.Contains(push.log, "was not rebased") {
		t.Errorf("log = %s", push.log)
	}
}

func TestPushDoesNotRebaseWhatItCannotChange(t *testing.T) {
	for _, test := range []struct {
		name, said string
		change     func(t *testing.T, repo string)
	}{
		{"a merge", "is a merge", func(t *testing.T, repo string) {
			run(t, repo, "switch", "--quiet", "-c", "other", "HEAD^")
			commitFiles(t, repo, map[string]string{"other.txt": "other\n"})
			run(t, repo, "switch", "--quiet", "jidoka/j_1")
			run(t, repo, "merge", "--quiet", "--no-edit", "other")
		}},
		{"a signed commit", "is signed", func(t *testing.T, repo string) {
			headers, message, _ := strings.Cut(run(t, repo, "cat-file", "commit", "HEAD"), "\n\n")
			signed := filepath.Join(t.TempDir(), "commit")
			write(t, signed, headers+"\ngpgsig -----BEGIN SSH SIGNATURE-----\n x\n -----END SSH SIGNATURE-----\n\n"+message+"\n")
			run(t, repo, "update-ref", "HEAD", run(t, repo, "hash-object", "-t", "commit", "-w", "--no-filters", signed))
		}},
		{"a commit by someone else", "someone else made", func(t *testing.T, repo string) {
			run(t, repo, "-c", "user.email=somebody@example.com", "commit", "--quiet", "--allow-empty", "-m", "Theirs")
		}},
		{"a branch the job did not start from", "did not start from", func(t *testing.T, repo string) {
			run(t, repo, "update-ref", "-d", "refs/remotes/origin/jidoka/j_1")
		}},
		{"a pushed commit that the job changed", "is not on top of", func(t *testing.T, repo string) {
			run(t, repo, "reset", "--quiet", "--soft", "HEAD^")
			run(t, repo, "commit", "--quiet", "--amend", "-m", "Start again")
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			repo, person := movedBranch(t)
			test.change(t, repo)
			personPushes(t, person, map[string]string{"person.txt": "a person\n"})
			head := run(t, repo, "rev-parse", "HEAD")
			push := pushMoved(t, repo, nil)
			wantRejected(t, push, "[rejected]")
			if push.count("fetch") != 0 || push.count("rebase") != 0 || push.count("push") != 1 || push.patch == "" {
				t.Errorf("calls = %v, patch = %q", push.calls, push.patch)
			}
			if now := run(t, repo, "rev-parse", "HEAD"); now != head || !strings.Contains(push.log, test.said) {
				t.Errorf("HEAD = %s, want %s\n%s", now, head, push.log)
			}
		})
	}
}

func TestARebaseThatCannotStartLeavesTheWorkspaceAlone(t *testing.T) {
	for name, file := range map[string]string{"a changed file": "notes.txt", "an untracked file in the way": "person.txt"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			repo, person := movedBranch(t)
			personPushes(t, person, map[string]string{"person.txt": "a person\n"})
			write(t, filepath.Join(repo, file), "not committed\n")
			head := run(t, repo, "rev-parse", "HEAD")
			push := pushMoved(t, repo, nil)
			wantRejected(t, push, "[rejected]")
			if now := run(t, repo, "rev-parse", "HEAD"); now != head || run(t, repo, "symbolic-ref", "HEAD") != "refs/heads/jidoka/j_1" {
				t.Errorf("HEAD = %s, want %s on the job's branch", now, head)
			}
			if body, err := os.ReadFile(filepath.Join(repo, file)); err != nil || string(body) != "not committed\n" {
				t.Errorf("%s = %q, %v", file, body, err)
			}
			if !strings.Contains(push.patch, "+the job") {
				t.Errorf("patch = %q", push.patch)
			}
		})
	}
}

func TestOnlyAMovedBranchIsFetched(t *testing.T) {
	for _, answer := range []string{
		" ! [remote rejected] HEAD -> jidoka/j_1 (pre-receive hook declined)\n",
		" ! [rejected]        HEAD -> jidoka/j_1 (stale info)\n",
		"remote: ! [rejected] HEAD -> jidoka/j_1 (fetch first)\n ! [remote rejected] HEAD -> jidoka/j_1 (no)\n",
		"fatal: unable to access 'https://github.com/o/r.git/'\n",
	} {
		repo, _ := movedBranch(t)
		push := pushMoved(t, repo, func(options *PushOptions) { options.Git = answerPushes(options.Git, answer) })
		wantRejected(t, push, "")
		if push.count("fetch") != 0 || push.count("rebase") != 0 || push.count("push") != 1 {
			t.Errorf("%q: calls = %v", answer, push.calls)
		}
	}
}

// answerPushes rejects each push with the next answer, and the last one again.
func answerPushes(git Git, answers ...string) Git {
	return func(ctx context.Context, stdout io.Writer, args ...string) (string, error) {
		if args[0] != "push" {
			return git(ctx, stdout, args...)
		}
		answer := answers[0]
		if len(answers) > 1 {
			answers = answers[1:]
		}
		return answer, errors.New("exit status 1")
	}
}

func TestPushTriesNoThirdTime(t *testing.T) {
	repo, person := movedBranch(t)
	personPushes(t, person, map[string]string{"person.txt": "a person\n"})
	first := " ! [rejected]        HEAD -> jidoka/j_1 (fetch first)\n"
	second := " ! [rejected]        HEAD -> jidoka/j_1 (non-fast-forward)\n"
	push := pushMoved(t, repo, func(options *PushOptions) { options.Git = answerPushes(options.Git, first, second) })
	wantRejected(t, push, "(non-fast-forward)")
	if push.count("push") != 2 || push.count("fetch") != 1 || push.count("rebase") != 1 {
		t.Errorf("calls = %v", push.calls)
	}
	if !strings.Contains(push.log, first) || !strings.Contains(push.log, second) || !strings.Contains(push.patch, "+the job") {
		t.Errorf("patch = %q, log = %s", push.patch, push.log)
	}
}

func TestTheGuardHoldsTheRebasedChange(t *testing.T) {
	repo, person := movedBranch(t)
	personPushes(t, person, map[string]string{"go.mod": "module x\n"})
	push := pushMoved(t, repo, func(options *PushOptions) { options.Guard = guardOf(repo, nil) })
	var held *PushHeldError
	if !errors.As(push.err, &held) || push.count("push") != 1 || push.count("rebase") != 1 || push.patch == "" {
		t.Fatalf("err = %v, calls = %v\n%s", push.err, push.calls, push.log)
	}
}
