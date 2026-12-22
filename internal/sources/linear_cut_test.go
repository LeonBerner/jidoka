package sources

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/tracker"
	"github.com/LeonBerner/jidoka/internal/tracker/trackertest"
)

// ninePages gives the app one issue more than eight pages hold, and a ninth
// page of them.
func ninePages(p *polling, times []time.Time) []string {
	var want []string
	for i, updated := range times {
		id := fmt.Sprintf("issue-%03d", i)
		p.linear.assign(id, "eng", "user-a", updated)
		want = append(want, id)
	}
	return want
}

func TestLinearAssignmentsPastEightPagesComeInTheNextPoll(t *testing.T) {
	p := newPolling(t)
	limit := maxLinearPages * linearPage
	want := ninePages(p, trackertest.UpdateTimes(p.now, 9*linearPage, limit))
	polls := trackertest.ReadsEveryAssignmentOnce(t, func(since time.Time) ([]tracker.Assignment, error) {
		return p.poller.Tracker.Assignments(t.Context(), since)
	}, p.now, want)
	if polls[0] != limit-2 {
		t.Fatalf("polls = %d, want the first to stop before the issues that share the time at the limit", polls)
	}
}

func TestLinearAssignmentsFailWhenEveryIssueReadHasOneUpdateTime(t *testing.T) {
	p := newPolling(t)
	times := make([]time.Time, 9*linearPage)
	for i := range times {
		times[i] = p.now.Add(time.Second)
	}
	ninePages(p, times)
	if assignments, err := p.poller.Tracker.Assignments(t.Context(), p.now); !errors.Is(err, tracker.ErrCutInOneTime) {
		t.Fatalf("%d assignments, err = %v, want ErrCutInOneTime", len(assignments), err)
	}
}

func TestLinearAssignmentsFailWhenALongListIsNotFromTheOldestIssue(t *testing.T) {
	p := newPolling(t)
	p.linear.oldestIssuesFirst = true
	ninePages(p, trackertest.UpdateTimes(p.now, 9*linearPage, 0))
	assignments, err := p.poller.Tracker.Assignments(t.Context(), p.now)
	if err == nil || !strings.Contains(err.Error(), "did not list it from the oldest issue") {
		t.Fatalf("%d assignments, err = %v, want a failure: the issues left out are older than those read", len(assignments), err)
	}
}
