package labeltracker

import (
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	trackerport "github.com/LeonBerner/jidoka/internal/tracker"
	"github.com/LeonBerner/jidoka/internal/tracker/trackertest"
)

const lib = "code.test/owner/lib"

func (h *memHost) given(name string, number int, updated time.Time) *memIssue {
	issue := h.add(name, number, "Issue "+strconv.Itoa(number), updated)
	h.label(issue, "alice", trigger, true, start)
	return issue
}

func issuesOf(assignments []trackerport.Assignment) []string {
	var issues []string
	for _, assignment := range assignments {
		issues = append(issues, assignment.Issue)
	}
	return issues
}

func TestAssignmentsPastTheHostsLimitComeInTheNextPoll(t *testing.T) {
	host := newMemHost()
	host.limit = 40
	var want []string
	for i, updated := range trackertest.UpdateTimes(start, 45, host.limit) {
		host.given(repo, i+1, updated)
		want = append(want, repo+"#"+strconv.Itoa(i+1))
	}
	tracker, _ := newTracker(t, host, nil)
	polls := trackertest.ReadsEveryAssignmentOnce(t, func(since time.Time) ([]trackerport.Assignment, error) {
		return tracker.Assignments(t.Context(), since)
	}, start, want)
	if !slices.Equal(polls, []int{38, 7}) {
		t.Fatalf("polls = %d, want the first to stop before the issues that share the time at the limit", polls)
	}
}

func TestAssignmentsStopAtTheFirstIssueAnyRepositoryLeftOut(t *testing.T) {
	host := newMemHost()
	host.limit = 3
	for number, second := range []int{1, 2, 5, 6} {
		host.given(repo, number+1, at(second))
	}
	host.given(lib, 1, at(3))
	host.given(lib, 2, at(7))
	tracker, _ := newTracker(t, host, nil)
	first, err := tracker.Assignments(t.Context(), start)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{repo + "#1", repo + "#2", lib + "#1"}; !slices.Equal(issuesOf(first), want) {
		t.Fatalf("the first poll = %q, want %q: the first issue left out is from second 5", issuesOf(first), want)
	}
	second, err := tracker.Assignments(t.Context(), at(3))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{repo + "#3", repo + "#4", lib + "#2"}; !slices.Equal(issuesOf(second), want) {
		t.Fatalf("the second poll = %q, want %q", issuesOf(second), want)
	}
}

func TestAssignmentsReadPastAFullListOfPullRequests(t *testing.T) {
	host := newMemHost()
	host.limit = 3
	for number := 1; number <= 7; number++ {
		host.given(repo, number, at(number)).PR = true
	}
	host.given(repo, 8, at(8))
	tracker, _ := newTracker(t, host, nil)
	assignments, err := tracker.Assignments(t.Context(), start)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{repo + "#8"}; !slices.Equal(issuesOf(assignments), want) {
		t.Fatalf("assignments = %q, want %q", issuesOf(assignments), want)
	}
}

func TestAssignmentsFailWhenEveryIssueReadHasOneUpdateTime(t *testing.T) {
	host := newMemHost()
	host.limit = 3
	for number := 1; number <= 4; number++ {
		host.given(repo, number, at(1))
	}
	tracker, _ := newTracker(t, host, nil)
	if assignments, err := tracker.Assignments(t.Context(), start); !errors.Is(err, trackerport.ErrCutInOneTime) {
		t.Fatalf("assignments = %q, err = %v, want ErrCutInOneTime", issuesOf(assignments), err)
	}
}

func TestRepliesComeFromAnIssueTheHostsListLeftOut(t *testing.T) {
	host := newMemHost()
	host.limit = 2
	for number := 1; number <= 3; number++ {
		host.comment(host.given(repo, number, at(number)), "alice", "Reply "+strconv.Itoa(number)+".", at(10+number))
	}
	closed := host.given(repo, 4, at(4))
	closed.Open = false
	host.comment(closed, "alice", "On a closed issue.", at(14))
	host.comment(closed, "alice", "On a closed issue again.", at(15))
	host.comment(host.add(repo, 5, "Unlabelled", at(5)), "alice", "On an issue that is not Jidoka's.", at(15))
	gone := host.given(repo, 6, at(6))
	host.comment(gone, "alice", "On an issue that is gone.", at(16))
	gone.comments[0].IssueURL = "https://code.test/owner/app/issues/99"

	tracker, _ := newTracker(t, host, func(options *Options) { options.Repositories = []string{repo} })
	replies, err := tracker.Replies(t.Context(), at(9), time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, reply := range replies {
		got = append(got, reply.Issue+": "+reply.Body)
	}
	if want := []string{repo + "#1: Reply 1.", repo + "#2: Reply 2.", repo + "#3: Reply 3."}; !slices.Equal(got, want) {
		t.Fatalf("replies = %q, want %q", got, want)
	}
	var read []string
	for _, call := range host.calls {
		if len(call) > 6 && call[:6] == "issue " {
			read = append(read, call[6:])
		}
	}
	if want := []string{repo + "#3", repo + "#4", repo + "#5", repo + "#99"}; !slices.Equal(read, want) {
		t.Fatalf("read the issues %q, want %q: each issue that the list left out, once", read, want)
	}
}
