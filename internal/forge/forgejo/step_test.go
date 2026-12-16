package forgejo

import (
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/fakeforgejo"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
)

// newRemote is a bare repository with one commit on main and one on
// jidoka/j_1.
func newRemote(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	remote := filepath.Join(root, "origin.git")
	forgetest.Git(t, root, "init", "--quiet", "--bare", "--initial-branch=main", remote)
	seed := filepath.Join(root, "seed")
	forgetest.Git(t, root, "init", "--quiet", "--initial-branch=main", seed)
	forgetest.Git(t, seed, "commit", "--quiet", "--allow-empty", "-m", "init")
	forgetest.Git(t, seed, "push", "--quiet", remote, "main")
	forgetest.Git(t, seed, "switch", "--quiet", "-c", "jidoka/j_1")
	forgetest.Git(t, seed, "commit", "--quiet", "--allow-empty", "-m", "change")
	forgetest.Git(t, seed, "push", "--quiet", remote, "jidoka/j_1")
	return remote
}

func TestStepCloneFailsWithGitsAnswer(t *testing.T) {
	server, app := newServer(t)
	server.Update(func() { app.Remote = filepath.Join(t.TempDir(), "missing.git") })
	err := NewStep(server.APIURL(), token, http.DefaultTransport).Clone(t.Context(), repo, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "missing.git") {
		t.Fatalf("err = %v", err)
	}
}

func TestStepOpensAndFindsAPullRequest(t *testing.T) {
	server, app := newServer(t)
	server.Update(func() { app.Remote, app.DefaultBranch = newRemote(t), "main" })
	step := NewStep(server.APIURL(), token, http.DefaultTransport)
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
	want := forge.BranchPR{Number: 1, URL: url, State: forge.PROpen, HeadSHA: forgetest.Git(t, app.Remote, "rev-parse", "jidoka/j_1"), Comments: []forge.PRComment{{Body: "first"}}, Labels: []string{"jidoka"}}
	if err != nil || found == nil || found.Number != want.Number || found.URL != want.URL || found.State != want.State || found.HeadSHA != want.HeadSHA || !slices.Equal(found.Comments, want.Comments) || !slices.Equal(found.Labels, want.Labels) {
		t.Fatalf("BranchPR = %+v, %v\nwant %+v", found, err, want)
	}
}

func TestStepCreatePROnAnotherBaseAndRefusal(t *testing.T) {
	server, app := newServer(t)
	step := NewStep(server.APIURL(), token, http.DefaultTransport)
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
