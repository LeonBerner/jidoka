package ship

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
)

var change = forge.PRChange{Head: "jidoka/j_1", Base: "release", Title: "Use Postgres", Body: "## Summary\n\nUses Postgres."}

func TestOpenPRCreatesThePullRequest(t *testing.T) {
	host := &forgetest.Step{NextNumber: 7}
	url, err := OpenPR(t.Context(), host, testRepo, change, Starter{}, io.Discard)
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
	if _, err := OpenPR(t.Context(), host, testRepo, change, Starter{}, io.Discard); err != nil {
		t.Fatal(err)
	}
	again := change
	again.Title, again.Body = "Use Postgres 17", "Now with the right version."
	url, err := OpenPR(t.Context(), host, testRepo, again, Starter{}, io.Discard)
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

func TestOpenPROpensANewPullRequestWhenTheOldOneIsSettled(t *testing.T) {
	for _, state := range []forge.PRState{forge.PRClosed, forge.PRMerged} {
		t.Run(string(state), func(t *testing.T) {
			host := stepForge(state, "")
			host.NextNumber = 8
			url, err := OpenPR(t.Context(), host, testRepo, change, Starter{}, io.Discard)
			if err != nil || url != "https://github.com/o/r/pull/8" || len(host.Edited) != 0 {
				t.Fatalf("url = %q, err = %v, edited = %+v", url, err, host.Edited)
			}
		})
	}
}

func TestOpenPRSaysWhatTheForgeRefused(t *testing.T) {
	refusal := errors.New("No commits between main and jidoka/j_1")
	host := &forgetest.Step{CreateErr: refusal}
	_, err := OpenPR(t.Context(), host, testRepo, change, Starter{}, io.Discard)
	if !errors.Is(err, refusal) || err.Error() != refusal.Error() {
		t.Fatalf("err = %v, want the forge's answer", err)
	}
}

func TestOpenPRNeedsABranchAndATitle(t *testing.T) {
	for _, bad := range []forge.PRChange{{Title: "x"}, {Head: "jidoka/j_1"}} {
		host := &forgetest.Step{}
		if _, err := OpenPR(t.Context(), host, testRepo, bad, Starter{}, io.Discard); err == nil || len(host.Calls) != 0 {
			t.Fatalf("OpenPR(%+v) = %v, calls = %q", bad, err, host.Calls)
		}
	}
}

// The person who started a job gets its pull request when it opens, and not again
// later, since they may have taken themselves off it.
func TestOpenPRAssignsWhoStartedTheJobOnce(t *testing.T) {
	ana := Starter{Login: "ana", Email: "5+ana@users.noreply.github.com"}
	host := &forgetest.Step{NextNumber: 7}
	for range 2 {
		if _, err := OpenPR(t.Context(), host, testRepo, change, ana, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{"find jidoka/j_1", "create jidoka/j_1", "find jidoka/j_1", "assign 7 ana", "find jidoka/j_1", "edit 7"}; !slices.Equal(host.Calls, want) {
		t.Fatalf("calls = %q, want %q", host.Calls, want)
	}

	var log bytes.Buffer
	refusing := &forgetest.Step{NextNumber: 7, AssignErr: errors.New("ana cannot be assigned")}
	if url, err := OpenPR(t.Context(), refusing, testRepo, change, ana, &log); err != nil || url != "https://github.com/o/r/pull/7" {
		t.Fatalf("OpenPR = %q, %v; want the pull request open all the same", url, err)
	}
	if want := "jidoka: the pull request is not assigned to ana: ana cannot be assigned\n"; log.String() != want {
		t.Fatalf("log = %q, want %q", log.String(), want)
	}
}
