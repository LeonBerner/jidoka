// Package trackertest holds the checks of the Tracker port that every adapter
// runs on itself.
package trackertest

import (
	"slices"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/tracker"
)

// UpdateTimes returns count update times, each a second after the one before.
// The four times around index cut are the same, so a read that stops at cut
// stops inside a group of issues that have one update time.
func UpdateTimes(since time.Time, count, cut int) []time.Time {
	times := make([]time.Time, count)
	for i := range times {
		second := i
		if i >= cut-2 && i < cut+2 {
			second = cut - 2
		}
		times[i] = since.Add(time.Duration(second+1) * time.Second)
	}
	return times
}

// ReadsEveryAssignmentOnce checks the rule of Tracker.Assignments on a tracker
// that has more issues than it reads at once. It polls as the poller does:
// each poll reads from the last UpdatedAt of the poll before it. The polls must
// return each issue in want once, oldest first, and no other issue. Two polls
// must be enough. It returns the number of issues in each poll.
func ReadsEveryAssignmentOnce(t *testing.T, read func(since time.Time) ([]tracker.Assignment, error), since time.Time, want []string) []int {
	t.Helper()
	var polls []int
	seen := map[string]bool{}
	for {
		assignments, err := read(since)
		if err != nil {
			t.Fatalf("poll %d: %v", len(polls)+1, err)
		}
		if len(assignments) == 0 {
			break
		}
		if polls = append(polls, len(assignments)); len(polls) > 2 {
			t.Fatalf("the polls returned %d issues, and a third poll still returns some", polls)
		}
		for i, assignment := range assignments {
			if !assignment.UpdatedAt.After(since) {
				t.Fatalf("poll %d returned %s, which was not updated after %s", len(polls), assignment.Issue, since)
			}
			if i > 0 && assignment.UpdatedAt.Before(assignments[i-1].UpdatedAt) {
				t.Fatalf("poll %d is not oldest first at %s", len(polls), assignment.Issue)
			}
			if seen[assignment.Issue] {
				t.Fatalf("poll %d returned %s again", len(polls), assignment.Issue)
			}
			seen[assignment.Issue] = true
		}
		since = assignments[len(assignments)-1].UpdatedAt
	}
	for _, issue := range want {
		if !seen[issue] {
			t.Errorf("no poll returned %s; the polls returned %d issues of %d", issue, polls, len(want))
		}
	}
	for issue := range seen {
		if !slices.Contains(want, issue) {
			t.Errorf("a poll returned %s, which is not Jidoka's", issue)
		}
	}
	return polls
}
