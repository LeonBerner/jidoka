package forgejo

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/fakeforgejo"
	"github.com/LeonBerner/jidoka/internal/forge"
)

func git(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = directory
	command.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=F", "GIT_AUTHOR_EMAIL=f@example.test", "GIT_COMMITTER_NAME=F", "GIT_COMMITTER_EMAIL=f@example.test")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

// newRemote is a bare repository with one commit on main and one on
// jidoka/j_1.
func newRemote(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	remote := filepath.Join(root, "origin.git")
	git(t, root, "init", "--quiet", "--bare", "--initial-branch=main", remote)
	seed := filepath.Join(root, "seed")
	git(t, root, "init", "--quiet", "--initial-branch=main", seed)
	git(t, seed, "commit", "--quiet", "--allow-empty", "-m", "init")
	git(t, seed, "push", "--quiet", remote, "main")
	git(t, seed, "switch", "--quiet", "-c", "jidoka/j_1")
	git(t, seed, "commit", "--quiet", "--allow-empty", "-m", "change")
	git(t, seed, "push", "--quiet", remote, "jidoka/j_1")
	return remote
}

func TestStepClonesFromTheRepositorysCloneURL(t *testing.T) {
	server, app := newServer(t)
	remote := newRemote(t)
	server.Update(func() { app.Remote = remote })
	directory := t.TempDir()
	if err := NewStep(server.APIURL(), token).Clone(t.Context(), repo, directory); err != nil {
		t.Fatal(err)
	}
	if head := git(t, directory, "rev-parse", "HEAD"); head != git(t, remote, "rev-parse", "main") {
		t.Fatalf("cloned HEAD = %s", head)
	}
	if _, err := os.Stat(filepath.Join(directory, ".git")); err != nil {
		t.Fatal("the clone is not in the directory itself")
	}
}

func TestStepCloneFailsWithGitsAnswer(t *testing.T) {
	server, app := newServer(t)
	server.Update(func() { app.Remote = filepath.Join(t.TempDir(), "missing.git") })
	err := NewStep(server.APIURL(), token).Clone(t.Context(), repo, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "missing.git") {
		t.Fatalf("err = %v", err)
	}
}

func TestStepOpensAndFindsAPullRequest(t *testing.T) {
	server, app := newServer(t)
	server.Update(func() { app.Remote, app.DefaultBranch = newRemote(t), "main" })
	step := NewStep(server.APIURL(), token)
	if found, err := step.BranchPR(t.Context(), repo, "jidoka/j_1"); err != nil || found != nil {
		t.Fatalf("BranchPR before opening = %+v, %v", found, err)
	}
	url, err := step.CreatePR(t.Context(), repo, forge.PRChange{Head: "jidoka/j_1", Title: "Use Postgres", Body: "## Summary"})
	if err != nil || url != "https://forgejo.test/owner/app/pulls/1" {
		t.Fatalf("CreatePR = %q, %v", url, err)
	}
	server.Read(func() {
		pull := app.Pulls[0]
		if pull.Base != "main" || pull.Title != "Use Postgres" || pull.Body != "## Summary" {
			t.Fatalf("pull = %+v", pull)
		}
	})
	server.Update(func() {
		app.Pulls[0].Comments = []string{"first"}
		app.Labels = []fakeforgejo.Label{{ID: 1, Name: "jidoka", Color: "0e8a16"}}
		app.Pulls[0].Labels = []string{"jidoka"}
	})
	found, err := step.BranchPR(t.Context(), repo, "jidoka/j_1")
	want := forge.BranchPR{Number: 1, URL: url, State: forge.PROpen, HeadSHA: git(t, app.Remote, "rev-parse", "jidoka/j_1"), Comments: []forge.PRComment{{Body: "first"}}, Labels: []string{"jidoka"}}
	if err != nil || found == nil || found.Number != want.Number || found.URL != want.URL || found.State != want.State || found.HeadSHA != want.HeadSHA || !slices.Equal(found.Comments, want.Comments) || !slices.Equal(found.Labels, want.Labels) {
		t.Fatalf("BranchPR = %+v, %v\nwant %+v", found, err, want)
	}
}

func TestStepCreatePROnAnotherBaseAndRefusal(t *testing.T) {
	server, app := newServer(t)
	step := NewStep(server.APIURL(), token)
	if _, err := step.CreatePR(t.Context(), repo, forge.PRChange{Head: "jidoka/j_1", Base: "release", Title: "T", Body: "B"}); err != nil {
		t.Fatal(err)
	}
	server.Read(func() {
		if app.Pulls[0].Base != "release" {
			t.Fatalf("base = %q", app.Pulls[0].Base)
		}
	})
	_, err := step.CreatePR(t.Context(), repo, forge.PRChange{Head: "jidoka/j_1", Base: "release", Title: "T", Body: "B"})
	if err == nil || err.Error() != "pull request already exists for these targets [id: 1]" || !forge.IsPermanent(err) {
		t.Fatalf("err = %v", err)
	}
}

func TestStepEditsAPullRequest(t *testing.T) {
	server, app := newServer(t)
	pull := server.AddPull(app, "jidoka/j_1", "main")
	step := NewStep(server.APIURL(), token)
	if err := step.EditPR(t.Context(), repo, pull.Number, forge.PRChange{Title: "New title", Body: "New body"}); err != nil {
		t.Fatal(err)
	}
	server.Read(func() {
		if pull.Title != "New title" || pull.Body != "New body" || pull.Base != "main" {
			t.Fatalf("pull = %+v", pull)
		}
	})
	if err := step.EditPR(t.Context(), repo, pull.Number, forge.PRChange{Base: "release", Title: "New title", Body: "New body"}); err != nil {
		t.Fatal(err)
	}
	server.Read(func() {
		if pull.Base != "release" {
			t.Fatalf("base = %q", pull.Base)
		}
	})
}

func TestStepEnsuresALabelOnce(t *testing.T) {
	server, app := newServer(t)
	pull := server.AddPull(app, "jidoka/j_1", "main")
	step := NewStep(server.APIURL(), token)
	gate := forge.Label{Name: "jidoka: merge-gate", Color: "0e8a16", Description: "Jidoka's merge gate"}
	for range 2 {
		if err := step.EnsureLabel(t.Context(), repo, gate); err != nil {
			t.Fatal(err)
		}
	}
	if err := step.AddLabel(t.Context(), repo, pull.Number, gate.Name); err != nil {
		t.Fatal(err)
	}
	if err := step.Comment(t.Context(), repo, pull.Number, "Approved."); err != nil {
		t.Fatal(err)
	}
	server.Read(func() {
		if len(app.Labels) != 1 || app.Labels[0] != (fakeforgejo.Label{ID: 1, Name: gate.Name, Color: gate.Color, Description: gate.Description}) {
			t.Fatalf("labels = %+v", app.Labels)
		}
		if !slices.Equal(pull.Labels, []string{gate.Name}) || !slices.Equal(pull.Comments, []string{"Approved."}) {
			t.Fatalf("pull = %+v", pull)
		}
	})
	if err := step.RemoveLabel(t.Context(), repo, pull.Number, gate.Name); err != nil {
		t.Fatal(err)
	}
	if url := step.PRURL(repo, pull.Number); url != "https://forgejo.test/owner/app/pulls/1" {
		t.Fatalf("PRURL = %q", url)
	}
}

func TestStepReadsTheDefaultBranch(t *testing.T) {
	server, app := newServer(t)
	server.Update(func() { app.DefaultBranch = "trunk" })
	branch, err := NewStep(server.APIURL(), token).DefaultBranch(t.Context(), repo)
	if err != nil || branch != "trunk" {
		t.Fatalf("DefaultBranch = %q, %v", branch, err)
	}
}
