package ship

import (
	"errors"
	"slices"
	"testing"

	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
)

var change = forge.PRChange{Head: "jidoka/j_1", Base: "release", Title: "Use Postgres", Body: "## Summary\n\nUses Postgres."}

func TestOpenPRCreatesThePullRequest(t *testing.T) {
	host := &forgetest.Step{NextNumber: 7}
	url, err := OpenPR(t.Context(), host, testRepo, change)
	if err != nil {
		t.Fatal(err)
	}
	if url != "https://github.com/o/r/pull/7" {
		t.Fatalf("url = %q", url)
	}
	if !slices.Equal(host.Created, []forge.PRChange{change}) || len(host.Edited) != 0 {
		t.Fatalf("created = %+v, edited = %+v", host.Created, host.Edited)
	}
}

func TestOpenPRUpdatesTheOpenPullRequestInsteadOfOpeningAnother(t *testing.T) {
	host := &forgetest.Step{NextNumber: 7}
	if _, err := OpenPR(t.Context(), host, testRepo, change); err != nil {
		t.Fatal(err)
	}
	again := change
	again.Title, again.Body = "Use Postgres 17", "Now with the right version."
	url, err := OpenPR(t.Context(), host, testRepo, again)
	if err != nil {
		t.Fatal(err)
	}
	if url != "https://github.com/o/r/pull/7" {
		t.Fatalf("url = %q", url)
	}
	if len(host.Created) != 1 || !slices.Equal(host.Edited, []forge.PRChange{again}) {
		t.Fatalf("created = %+v, edited = %+v", host.Created, host.Edited)
	}
	if want := []string{"find jidoka/j_1", "create jidoka/j_1", "find jidoka/j_1", "edit 7"}; !slices.Equal(host.Calls, want) {
		t.Fatalf("calls = %q, want %q", host.Calls, want)
	}
}

// A branch whose pull request was closed or merged gets a new one: there is
// nothing open to update.
func TestOpenPROpensANewPullRequestWhenTheOldOneIsSettled(t *testing.T) {
	for _, state := range []forge.PRState{forge.PRClosed, forge.PRMerged} {
		t.Run(string(state), func(t *testing.T) {
			host := stepForge(state, "")
			host.NextNumber = 8
			url, err := OpenPR(t.Context(), host, testRepo, change)
			if err != nil || url != "https://github.com/o/r/pull/8" || len(host.Edited) != 0 {
				t.Fatalf("url = %q, err = %v, edited = %+v", url, err, host.Edited)
			}
		})
	}
}

func TestOpenPRSaysWhatTheForgeRefused(t *testing.T) {
	refusal := errors.New("No commits between main and jidoka/j_1")
	host := &forgetest.Step{CreateErr: refusal}
	_, err := OpenPR(t.Context(), host, testRepo, change)
	if !errors.Is(err, refusal) || err.Error() != refusal.Error() {
		t.Fatalf("err = %v, want the forge's answer", err)
	}
}

func TestOpenPRNeedsABranchAndATitle(t *testing.T) {
	for _, bad := range []forge.PRChange{{Title: "x"}, {Head: "jidoka/j_1"}} {
		host := &forgetest.Step{}
		if _, err := OpenPR(t.Context(), host, testRepo, bad); err == nil || len(host.Calls) != 0 {
			t.Fatalf("OpenPR(%+v) = %v, calls = %q", bad, err, host.Calls)
		}
	}
}
