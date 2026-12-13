package github

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/forge"
)

func TestStepOpensAPullRequestWithItsOwnToken(t *testing.T) {
	github := fakegh.Install(t, "jidoka-bot")
	t.Setenv("GH_TOKEN", "the-runners-token")
	step := NewStep("the-step-token")
	url, err := step.CreatePR(t.Context(), repo, forge.PRChange{Head: "jidoka/j_1", Base: "release", Title: "Use Postgres", Body: "## Summary\n\nUses Postgres."})
	if err != nil {
		t.Fatal(err)
	}
	if url != "https://github.com/owner/repo/pull/7" {
		t.Fatalf("url = %q", url)
	}
	if calls := github.Calls(); len(calls) != 1 || calls[0] != "pr create --repo owner/repo --head jidoka/j_1 --title Use Postgres --body-file - --base release" {
		t.Fatalf("calls = %q", calls)
	}
	// The body goes on stdin, never in the process list.
	if body := github.PRBody(7); body != "## Summary\n\nUses Postgres." {
		t.Fatalf("body = %q", body)
	}
	if tokens := github.Tokens(); !slices.Equal(tokens, []string{"the-step-token"}) {
		t.Fatalf("tokens = %q", tokens)
	}
	found, err := step.BranchPR(t.Context(), repo, "jidoka/j_1")
	if err != nil || found == nil || found.Number != 7 || found.State != forge.PROpen || found.URL != url {
		t.Fatalf("BranchPR = %+v, %v", found, err)
	}
}

func TestStepCreatesAPullRequestOnTheDefaultBranchWithoutABase(t *testing.T) {
	github := fakegh.Install(t, "jidoka-bot")
	if _, err := NewStep("token").CreatePR(t.Context(), repo, forge.PRChange{Head: "jidoka/j_1", Title: "T", Body: "B"}); err != nil {
		t.Fatal(err)
	}
	if calls := github.Calls(); len(calls) != 1 || strings.Contains(calls[0], "--base") {
		t.Fatalf("calls = %q", calls)
	}
}

func TestStepEditsAPullRequest(t *testing.T) {
	github := fakegh.Install(t, "jidoka-bot")
	if err := NewStep("token").EditPR(t.Context(), repo, 7, forge.PRChange{Title: "New title", Body: "New body"}); err != nil {
		t.Fatal(err)
	}
	if calls := github.Calls(); len(calls) != 1 || calls[0] != "pr edit 7 --repo owner/repo --title New title --body-file -" {
		t.Fatalf("calls = %q", calls)
	}
	if title, body := github.PRTitle(7), github.PRBody(7); title != "New title" || body != "New body" {
		t.Fatalf("title = %q, body = %q", title, body)
	}
}

// A refusal reads as GitHub's answer, not as how gh was run.
func TestStepSaysWhatGitHubRefused(t *testing.T) {
	github := fakegh.Install(t, "jidoka-bot")
	github.FailOn("pr create", "pull request create failed: GraphQL: No commits between main and jidoka/j_1 (createPullRequest)")
	_, err := NewStep("token").CreatePR(t.Context(), repo, forge.PRChange{Head: "jidoka/j_1", Title: "T", Body: "B"})
	if err == nil || err.Error() != "pull request create failed: GraphQL: No commits between main and jidoka/j_1 (createPullRequest)" {
		t.Fatalf("err = %v", err)
	}
}

func TestStepFindsNoPullRequestOnABranchWithout(t *testing.T) {
	fakegh.Install(t, "jidoka-bot")
	found, err := NewStep("token").BranchPR(t.Context(), repo, "jidoka/j_1")
	if err != nil || found != nil {
		t.Fatalf("BranchPR = %+v, %v", found, err)
	}
}

func TestStepPostsCommentsAndLabels(t *testing.T) {
	github := fakegh.Install(t, "jidoka-bot")
	step := NewStep("token")
	if err := step.Comment(t.Context(), repo, 7, "Approved"); err != nil {
		t.Fatal(err)
	}
	if err := step.EnsureLabel(t.Context(), repo, forge.Label{Name: "merge-gate:observe", Color: "1d76db", Description: "Observed"}); err != nil {
		t.Fatal(err)
	}
	if err := step.AddLabel(t.Context(), repo, 7, "merge-gate:observe"); err != nil {
		t.Fatal(err)
	}
	if err := step.RemoveLabel(t.Context(), repo, 7, "merge-gate:auto-merge"); err != nil {
		t.Fatal(err)
	}
	if posted := github.Posted(); len(posted) != 1 || posted[0] != (fakegh.Post{Number: 7, Body: "Approved"}) {
		t.Fatalf("posted = %+v", posted)
	}
	want := []string{
		"api --method POST repos/owner/repo/issues/7/comments --input -",
		"api --method POST repos/owner/repo/labels --input -",
		"api --method POST repos/owner/repo/issues/7/labels --input -",
		"api --method DELETE repos/owner/repo/issues/7/labels/merge-gate:auto-merge",
	}
	if calls := github.Calls(); !slices.Equal(calls, want) {
		t.Fatalf("calls = %q, want %q", calls, want)
	}
}

// A label that already exists is what EnsureLabel wants.
func TestStepEnsureLabelAcceptsAnExistingLabel(t *testing.T) {
	github := fakegh.Install(t, "jidoka-bot")
	github.FailOn("repos/owner/repo/labels", `{"message":"Validation Failed","errors":[{"resource":"Label","code":"already_exists","field":"name"}]}`+"\ngh: Validation Failed (HTTP 422)")
	if err := NewStep("token").EnsureLabel(t.Context(), repo, forge.Label{Name: "x", Color: "000000"}); err != nil {
		t.Fatal(err)
	}
	github.FailOn("repos/owner/repo/labels", "gh: Validation Failed (HTTP 422)")
	if err := NewStep("token").EnsureLabel(t.Context(), repo, forge.Label{Name: "x", Color: "bad"}); err == nil {
		t.Fatal("an invalid label was accepted")
	}
}

func TestStepClonesTheRepository(t *testing.T) {
	github := fakegh.Install(t, "jidoka-bot")
	remote := filepath.Join(t.TempDir(), "origin.git")
	for _, args := range [][]string{{"init", "--quiet", "--bare", "--initial-branch=main", remote}} {
		if output, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}
	github.SetRemote(remote)
	directory := t.TempDir()
	if err := NewStep("token").Clone(t.Context(), repo, directory); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(directory, ".git")); err != nil {
		t.Fatalf("no clone: %v", err)
	}
	if calls := github.Calls(); len(calls) != 1 || calls[0] != "repo clone owner/repo "+directory+" -- --quiet" {
		t.Fatalf("calls = %q", calls)
	}
}

func TestStepReadsTheDefaultBranch(t *testing.T) {
	github := fakegh.Install(t, "jidoka-bot")
	github.SetRepository(map[string]any{"default_branch": "trunk"})
	branch, err := NewStep("token").DefaultBranch(t.Context(), repo)
	if err != nil || branch != "trunk" {
		t.Fatalf("DefaultBranch = %q, %v", branch, err)
	}
	if calls := github.Calls(); len(calls) != 1 || calls[0] != "api --method GET repos/owner/repo" {
		t.Fatalf("calls = %q", calls)
	}
}
