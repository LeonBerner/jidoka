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
	url, err := OpenPR(t.Context(), host, testRepo, change, 0, Starter{}, io.Discard)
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
	if _, err := OpenPR(t.Context(), host, testRepo, change, 0, Starter{}, io.Discard); err != nil {
		t.Fatal(err)
	}
	again := change
	again.Title, again.Body = "Use Postgres 17", "Now with the right version."
	url, err := OpenPR(t.Context(), host, testRepo, again, 0, Starter{}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if url != "https://github.com/o/r/pull/7" {
		t.Fatalf("url = %q", url)
	}
	if len(host.Created) != 1 || !slices.Equal(host.Edited, []forge.PRChange{again}) {
		t.Fatalf("created = %+v, edited = %+v", host.Created, host.Edited)
	}
	if want := []string{"find jidoka/j_1 into release", "create jidoka/j_1", "find jidoka/j_1 into release", "edit 7"}; !slices.Equal(host.Calls, want) {
		t.Fatalf("calls = %q, want %q", host.Calls, want)
	}
}

func TestOpenPROpensANewPullRequestWhenTheOldOneIsSettled(t *testing.T) {
	for _, state := range []forge.PRState{forge.PRClosed, forge.PRMerged} {
		t.Run(string(state), func(t *testing.T) {
			host := stepForge(state, "")
			host.Base, host.NextNumber = change.Base, 8
			url, err := OpenPR(t.Context(), host, testRepo, change, 0, Starter{}, io.Discard)
			if err != nil || url != "https://github.com/o/r/pull/8" || len(host.Edited) != 0 {
				t.Fatalf("url = %q, err = %v, edited = %+v", url, err, host.Edited)
			}
		})
	}
}

func TestOpenPRSaysWhatTheForgeRefused(t *testing.T) {
	refusal := errors.New("No commits between main and jidoka/j_1")
	host := &forgetest.Step{CreateErr: refusal}
	_, err := OpenPR(t.Context(), host, testRepo, change, 0, Starter{}, io.Discard)
	if !errors.Is(err, refusal) || err.Error() != refusal.Error() {
		t.Fatalf("err = %v, want the forge's answer", err)
	}
}

func TestOpenPRNeedsABranchAndATitle(t *testing.T) {
	for _, bad := range []forge.PRChange{{Title: "x"}, {Head: "jidoka/j_1"}} {
		host := &forgetest.Step{}
		if _, err := OpenPR(t.Context(), host, testRepo, bad, 0, Starter{}, io.Discard); err == nil || len(host.Calls) != 0 {
			t.Fatalf("OpenPR(%+v) = %v, calls = %q", bad, err, host.Calls)
		}
	}
}

func TestOpenPRAssignsWhoStartedTheJobOnce(t *testing.T) {
	ana := Starter{Login: "ana", Email: "5+ana@users.noreply.github.com"}
	host := &forgetest.Step{NextNumber: 7}
	for range 2 {
		if _, err := OpenPR(t.Context(), host, testRepo, change, 0, ana, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{"find jidoka/j_1 into release", "create jidoka/j_1", "find jidoka/j_1 into release", "assign 7 ana", "find jidoka/j_1 into release", "edit 7"}; !slices.Equal(host.Calls, want) {
		t.Fatalf("calls = %q, want %q", host.Calls, want)
	}

	var log bytes.Buffer
	refusing := &forgetest.Step{NextNumber: 7, AssignErr: errors.New("ana cannot be assigned")}
	if url, err := OpenPR(t.Context(), refusing, testRepo, change, 0, ana, &log); err != nil || url != "https://github.com/o/r/pull/7" {
		t.Fatalf("OpenPR = %q, %v; want the pull request open all the same", url, err)
	}
	if want := "jidoka: the pull request is not assigned to ana: ana cannot be assigned\n"; log.String() != want {
		t.Fatalf("log = %q, want %q", log.String(), want)
	}
}

// A person can open a pull request from the job's branch into another base.
func TestOpenPRLeavesAPullRequestIntoAnotherBaseAlone(t *testing.T) {
	theirs := &forge.BranchPR{Number: 9, Head: change.Head, URL: "https://github.com/o/r/pull/9", State: forge.PROpen}
	host := &forgetest.Step{PR: theirs, Base: "release-2", NextNumber: 10}
	url, err := OpenPR(t.Context(), host, testRepo, change, 0, Starter{}, io.Discard)
	if err != nil || url != "https://github.com/o/r/pull/10" {
		t.Fatalf("OpenPR = %q, %v; want a pull request of the job's own", url, err)
	}
	if !slices.Equal(host.Created, []forge.PRChange{change}) || len(host.Edited) != 0 {
		t.Fatalf("created = %+v, edited = %+v; want the other pull request left as it is", host.Created, host.Edited)
	}
}

func TestOpenPRKeepsTheRecordedPullRequestWhoseBaseAPersonChanged(t *testing.T) {
	recorded := &forge.BranchPR{Number: 7, Head: change.Head, URL: "https://github.com/o/r/pull/7", State: forge.PROpen}
	host := &forgetest.Step{PR: recorded, Base: "release-2"}
	url, err := OpenPR(t.Context(), host, testRepo, change, 7, Starter{}, io.Discard)
	if err != nil || url != recorded.URL {
		t.Fatalf("OpenPR = %q, %v; want the recorded pull request", url, err)
	}
	if want := []string{"read 7", "edit 7"}; !slices.Equal(host.Calls, want) || len(host.Created) != 0 || host.Base != change.Base {
		t.Fatalf("calls = %q, created = %+v, base = %q; want %q and the base of the job", host.Calls, host.Created, host.Base, want)
	}
}

func TestJobPRTakesTheRecordedPullRequestOnlyWithTheJobsBranch(t *testing.T) {
	const branch = "jidoka/j_1"
	pull := func(number int, head string, state forge.PRState) *forge.BranchPR {
		return &forge.BranchPR{Number: number, Head: head, State: state}
	}
	for name, tc := range map[string]struct {
		host *forgetest.Step
		want int
	}{
		"the recorded one is open, into another base": {&forgetest.Step{PR: pull(7, branch, forge.PROpen), Base: "release-2"}, 7},
		"the recorded one has another head":           {&forgetest.Step{Others: []*forge.BranchPR{pull(7, "feature", forge.PROpen)}}, 0},
		"the recorded one is a fork's":                {&forgetest.Step{Others: []*forge.BranchPR{pull(7, "", forge.PROpen)}}, 0},
		"the forge does not have the recorded one":    {&forgetest.Step{PR: pull(8, branch, forge.PROpen)}, 8},
		"a later run opened another":                  {&forgetest.Step{PR: pull(8, branch, forge.PROpen), Others: []*forge.BranchPR{pull(7, branch, forge.PRClosed)}}, 8},
		"the recorded one merged into another base":   {&forgetest.Step{Others: []*forge.BranchPR{pull(7, branch, forge.PRMerged)}}, 7},
		"the recorded one merged after an older one":  {&forgetest.Step{PR: pull(5, branch, forge.PRClosed), Others: []*forge.BranchPR{pull(7, branch, forge.PRMerged)}}, 7},
	} {
		t.Run(name, func(t *testing.T) {
			found, err := jobPR(t.Context(), tc.host, testRepo, branch, "", 7)
			if err != nil || (found == nil) != (tc.want == 0) || found != nil && found.Number != tc.want {
				t.Fatalf("jobPR = %+v, %v; want #%d", found, err, tc.want)
			}
		})
	}
}
