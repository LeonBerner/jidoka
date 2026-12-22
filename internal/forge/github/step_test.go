package github

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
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
	found, err := step.BranchPR(t.Context(), repo, "jidoka/j_1", "release")
	if err != nil || found == nil || found.Number != 7 || found.Head != "jidoka/j_1" || found.State != forge.PROpen || found.URL != url {
		t.Fatalf("BranchPR = %+v, %v", found, err)
	}
	if found, err := step.BranchPR(t.Context(), repo, "jidoka/j_1", ""); err != nil || found != nil {
		t.Fatalf("BranchPR into the default branch = %+v, %v; want none", found, err)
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
	found, err := NewStep("token").BranchPR(t.Context(), repo, "jidoka/j_1", "")
	if err != nil || found != nil {
		t.Fatalf("BranchPR = %+v, %v", found, err)
	}
}

func TestStepCommandsNameTheRepository(t *testing.T) {
	github := fakegh.Install(t, "jidoka-bot")
	remote := filepath.Join(t.TempDir(), "origin.git")
	forgetest.Git(t, t.TempDir(), "init", "--quiet", "--bare", remote)
	github.SetRemote(remote)
	step, directory := NewStep("token"), t.TempDir()
	for _, err := range []error{
		step.EditPR(t.Context(), repo, 7, forge.PRChange{Title: "New title", Body: "New body"}),
		step.Comment(t.Context(), repo, 7, "Approved"),
		step.EnsureLabel(t.Context(), repo, forge.Label{Name: "jidoka: merge gate", Color: "1d76db"}),
		step.AddLabel(t.Context(), repo, 7, "jidoka: merge gate"),
		step.RemoveLabel(t.Context(), repo, 7, "jidoka: merge gate"),
		step.Clone(t.Context(), repo, directory),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	want := []string{
		"pr edit 7 --repo owner/repo --title New title --body-file -",
		"api --method POST repos/owner/repo/issues/7/comments --input -",
		"api --method POST repos/owner/repo/labels --input -",
		"api --method POST repos/owner/repo/issues/7/labels --input -",
		"api --method DELETE repos/owner/repo/issues/7/labels/jidoka:%20merge%20gate",
		"repo clone owner/repo " + directory + " -- --quiet",
	}
	if calls := github.Calls(); !slices.Equal(calls, want) {
		t.Fatalf("calls = %q\nwant %q", calls, want)
	}
}

func TestAnEditOfTheBaseMovesThePullRequestToThatBase(t *testing.T) {
	fakegh.Install(t, "jidoka-bot")
	step := NewStep("token")
	if _, err := step.CreatePR(t.Context(), repo, forge.PRChange{Head: "jidoka/j_1", Base: "release/1.2", Title: "T", Body: "B"}); err != nil {
		t.Fatal(err)
	}
	if err := step.EditPR(t.Context(), repo, 7, forge.PRChange{Base: "main", Title: "T", Body: "B"}); err != nil {
		t.Fatal(err)
	}
	if found, err := step.BranchPR(t.Context(), repo, "jidoka/j_1", ""); err != nil || found == nil || found.Number != 7 {
		t.Fatalf("BranchPR into the default branch = %+v, %v; want #7", found, err)
	}
	if found, err := step.BranchPR(t.Context(), repo, "jidoka/j_1", "release/1.2"); err != nil || found != nil {
		t.Fatalf("BranchPR into the old base = %+v, %v; want none", found, err)
	}
}
