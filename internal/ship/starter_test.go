package ship

import (
	"bytes"
	"context"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var ana = Starter{Login: "ana", Email: "5+ana@users.noreply.github.com", From: "from the web app"}

const anasTrailer = "Co-authored-by: ana <5+ana@users.noreply.github.com>"

func TestAddStarterEndsTheBodyWithWhoStartedTheJob(t *testing.T) {
	if got, want := AddStarter("## Summary\n", ana, "j_1"), "## Summary\n\nStarted by @ana from the web app · Job j_1\n"; got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
	for _, nobody := range []Starter{{}, {Login: "ana"}, {Login: "ana", Email: "a@b>\nInjected: yes"}, {Login: "ana\nInjected: yes", Email: "a@b"}} {
		if got := AddStarter("Body", nobody, "j_1"); got != "Body" {
			t.Errorf("body for %+v = %q, want it unchanged", nobody, got)
		}
	}
}

func TestAddTrailerKeepsTheTrailersAMessageHas(t *testing.T) {
	for message, want := range map[string]string{
		"Fix it\n":                               "Fix it\n\n" + anasTrailer + "\n",
		"fix: it\n":                              "fix: it\n\n" + anasTrailer + "\n",
		"":                                       "\n\n" + anasTrailer + "\n",
		"Fix it\n\nBecause: it broke.\nBadly.\n": "Fix it\n\nBecause: it broke.\nBadly.\n\n" + anasTrailer + "\n",
		"Fix it\n\nPiece: T1\n":                  "Fix it\n\nPiece: T1\n" + anasTrailer + "\n",
		"Fix it\n\nPiece: T1,\n  T2\n":           "Fix it\n\nPiece: T1,\n  T2\n" + anasTrailer + "\n",
		"Fix it\n\n" + anasTrailer + "\n":        "Fix it\n\n" + anasTrailer + "\n",
		"Fix\n\nCO-" + anasTrailer[3:] + "\nA: b\n": "Fix\n\nCO-" + anasTrailer[3:] + "\nA: b\n",
	} {
		if got := addTrailer(message, anasTrailer); got != want {
			t.Errorf("addTrailer(%q) = %q, want %q", message, got, want)
		}
	}
}

// branchToPush is a clone whose branch has a commit on origin, and then one of
// the job's, one somebody else made and a merge.
func branchToPush(t *testing.T) (repo, pushed string) {
	t.Helper()
	root := t.TempDir()
	origin := filepath.Join(root, "origin.git")
	repo = filepath.Join(root, "work")
	run(t, root, "init", "--quiet", "--bare", origin)
	run(t, root, "clone", "--quiet", origin, repo)
	commit := func(name, message string, args ...string) {
		write(t, filepath.Join(repo, name), name+"\n")
		run(t, repo, "add", ".")
		run(t, repo, append(args, "commit", "--quiet", "-m", message)...)
	}
	commit("start", "Start")
	run(t, repo, "push", "--quiet", "origin", "HEAD:main")
	run(t, repo, "switch", "--quiet", "-c", "jidoka/j_1")
	commit("first", "First")
	run(t, repo, "push", "--quiet", "origin", "HEAD")
	pushed = run(t, repo, "rev-parse", "HEAD")
	commit("second", "Second\n\nPiece: T2")
	run(t, repo, "switch", "--quiet", "-c", "theirs", pushed)
	commit("third", "Third", "-c", "user.email=somebody@example.com")
	run(t, repo, "switch", "--quiet", "jidoka/j_1")
	run(t, repo, "merge", "--quiet", "--no-edit", "theirs")
	commit("fourth", "Fourth")
	return repo, pushed
}

func realGit(dir string) Git {
	return func(ctx context.Context, stdout io.Writer, args ...string) (string, error) {
		var stderr bytes.Buffer
		command := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
		command.Stdout, command.Stderr = stdout, &stderr
		err := command.Run()
		return stderr.String(), err
	}
}

func pushAs(t *testing.T, repo string, starter Starter) string {
	t.Helper()
	var log bytes.Buffer
	if err := Push(t.Context(), PushOptions{Git: realGit(repo), Log: &log, Base: "origin/main", Starter: starter, Committer: "job@example.com"}); err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	return log.String()
}

// Only the job's own commits that the forge does not have yet name the starter.
// What they change, who made them and when stay the same.
func TestPushCreditsWhoStartedTheJob(t *testing.T) {
	repo, pushed := branchToPush(t)
	facts := func() string {
		return run(t, repo, "log", "--topo-order", "--format=%T %an %ae %aI %cn %ce %cI %s", "HEAD")
	}
	before, others := facts(), run(t, repo, "rev-parse", "theirs")
	log := pushAs(t, repo, ana)
	if after := facts(); after != before {
		t.Fatalf("commits changed from\n%s\nto\n%s", before, after)
	}
	for subject, want := range map[string]string{
		"First":  "First",
		"Second": "Second\n\nPiece: T2\n" + anasTrailer,
		"Third":  "Third",
		"Merge":  "Merge branch 'theirs' into jidoka/j_1",
		"Fourth": "Fourth\n\n" + anasTrailer,
	} {
		if got := run(t, repo, "log", "--format=%B", "--grep=^"+subject, "HEAD"); got != want {
			t.Errorf("message = %q, want %q", got, want)
		}
	}
	for _, kept := range []string{pushed, others} {
		run(t, repo, "merge-base", "--is-ancestor", kept, "HEAD")
	}
	head := run(t, repo, "rev-parse", "HEAD")
	if on := run(t, repo, "ls-remote", "origin", "refs/heads/jidoka/j_1"); !strings.HasPrefix(on, head) {
		t.Fatalf("origin has %q, want %s", on, head)
	}
	if status := run(t, repo, "status", "--porcelain"); status != "" || !strings.Contains(log, "Credited ana on ") {
		t.Fatalf("status = %q, log = %q", status, log)
	}

	pushAs(t, repo, ana)
	if again := run(t, repo, "rev-parse", "HEAD"); again != head {
		t.Fatalf("a second push moved HEAD from %s to %s", head, again)
	}
}

func TestPushLeavesCommitsAloneWhenNobodyKnownStartedTheJob(t *testing.T) {
	repo, _ := branchToPush(t)
	head := run(t, repo, "rev-parse", "HEAD")
	pushAs(t, repo, Starter{})
	if now := run(t, repo, "rev-parse", "HEAD"); now != head {
		t.Fatalf("HEAD moved from %s to %s", head, now)
	}
}

// A changed commit would lose its signature, so a signed one is pushed as it is.
func TestPushKeepsASignedCommit(t *testing.T) {
	repo, _ := branchToPush(t)
	object := run(t, repo, "cat-file", "commit", "HEAD")
	headers, message, _ := strings.Cut(object, "\n\n")
	signed := filepath.Join(t.TempDir(), "commit")
	write(t, signed, headers+"\ngpgsig -----BEGIN SSH SIGNATURE-----\n x\n -----END SSH SIGNATURE-----\n\n"+message+"\n")
	head := run(t, repo, "hash-object", "-t", "commit", "-w", "--no-filters", signed)
	run(t, repo, "update-ref", "HEAD", head)
	log := pushAs(t, repo, ana)
	if now := run(t, repo, "rev-parse", "HEAD"); now != head || !strings.Contains(log, "it is signed") {
		t.Fatalf("HEAD = %s, want %s\n%s", now, head, log)
	}
}
