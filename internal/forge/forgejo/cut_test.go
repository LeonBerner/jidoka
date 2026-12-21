package forgejo

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/fakeforgejo"
	"github.com/LeonBerner/jidoka/internal/tracker"
	"github.com/LeonBerner/jidoka/internal/tracker/trackertest"
)

// Forgejo lists the issues that were created last first. The issues here were
// not updated in the order of their creation, so the pages past maxIssuePages
// hold issues older and newer than those before them.
func TestForgejoIssuesPastEightPagesAreAllRead(t *testing.T) {
	p := newTracking(t)
	p.server.Update(func() { p.server.MaxResponseItems = 2 })
	count := 2*maxIssuePages + 9
	times := trackertest.UpdateTimes(p.start, count, 2*maxIssuePages)
	var want []string
	for i := range count {
		_, reference := p.labelled("Issue "+strconv.Itoa(i), "alice", 0)
		want = append(want, reference)
	}
	p.server.Update(func() {
		for number, issue := range p.app.Issues {
			issue.UpdatedAt = times[number*7%count]
		}
	})
	polls := trackertest.ReadsEveryAssignmentOnce(t, func(since time.Time) ([]tracker.Assignment, error) {
		return p.tracker.Assignments(t.Context(), since)
	}, p.start, want)
	if !slices.Equal(polls, []int{count}) {
		t.Fatalf("polls = %d, want one poll with all %d issues", polls, count)
	}
}

func TestForgejoIssuesReadARepliedIssueThatTheListLeftOut(t *testing.T) {
	p := newTracking(t)
	p.server.Update(func() { p.server.MaxResponseItems = 2 })
	first, reference := p.labelled("The oldest issue", "alice", -60)
	unlabelled := &fakeforgejo.Issue{Title: "Not Jidoka's", UpdatedAt: p.at(-60)}
	p.server.AddIssue(p.app, unlabelled)
	for i := range 2*maxIssuePages + 4 {
		p.labelled("Issue "+strconv.Itoa(i), "alice", -60)
	}
	p.server.Comment(first, "alice", "On an issue past the list.", p.at(1))
	p.server.Comment(unlabelled, "alice", "On an issue with no label.", p.at(2))
	replies, err := p.tracker.Replies(t.Context(), p.start, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(replies) != 1 || replies[0].Issue != reference || replies[0].Body != "On an issue past the list." {
		t.Fatalf("replies = %+v, want the one on %s", replies, reference)
	}
}
