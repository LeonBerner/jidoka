package sources

import (
	"context"
	"slices"
	"testing"
	"time"

	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// A worker that dies after it told a tracker something and before it marked the row leaves the row
// claimed. These tests end the pass's context from inside the tracker's answer. The tracker took
// the message, and the mark that would follow fails, as when the process is gone. A worker that
// starts after the claim runs out sends the row again.

// afterTheClaim is past the time a worker holds the rows it claimed.
const afterTheClaim = 10 * time.Minute

func trackerRows(t *testing.T, store *jobstore.Store, jobID string) []jobstore.Delivery {
	t.Helper()
	rows, err := store.Deliveries(t.Context(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	var kept []jobstore.Delivery
	for _, row := range rows {
		if row.Kind == jobstore.DeliverTracker {
			kept = append(kept, row)
		}
	}
	return kept
}

func (f *fakeLinear) commentsOn(issue string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.comments[issue]...)
}

// Linear takes the comment's ID from the row's key, so Linear refuses the second create as a
// duplicate. The refusal counts as sent: one comment, and the row ends delivered.
func TestACrashAfterLinearCreatedACommentLeavesOneComment(t *testing.T) {
	for name, crashAt := range map[string]func(p *polling){
		"the start": func(*polling) {},
		"the pull request": func(p *polling) {
			if _, _, err := p.store.Apply(t.Context(), p.jobs(t)[0].ID, prOpened(7)); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPolling(t)
			if name != "the start" {
				p.started(t)
			} else {
				p.poll(t)
				p.now = p.now.Add(time.Minute)
				p.linear.assign("a1", "ENG", "octo", p.now)
				if err := p.poller.Poll(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			crashAt(p)
			before := len(p.linear.commentsOn("a1"))

			crashed, die := context.WithCancel(t.Context())
			defer die()
			p.linear.mu.Lock()
			p.linear.created = die
			p.linear.mu.Unlock()
			_ = p.engine.Deliver(crashed)
			p.linear.mu.Lock()
			p.linear.created = nil
			p.linear.mu.Unlock()

			job := p.jobs(t)[0]
			rows := trackerRows(t, p.store, job.ID)
			if last := rows[len(rows)-1]; last.DeliveredAt != nil {
				t.Fatalf("the row of the pass that died is delivered: %+v", last)
			}
			if got := len(p.linear.commentsOn("a1")); got != before+1 {
				t.Fatalf("comments = %d, want the one the dead worker made", got-before)
			}

			p.now = p.now.Add(afterTheClaim)
			p.deliver(t)
			rows = trackerRows(t, p.store, job.ID)
			if last := rows[len(rows)-1]; last.DeliveredAt == nil || last.LastError != "" {
				t.Fatalf("row = %+v, want it delivered after the duplicate create was refused", last)
			}
			if got := len(p.linear.commentsOn("a1")); got != before+1 {
				t.Fatalf("comments = %v, want one more than before the crash", p.linear.commentsOn("a1"))
			}
			p.now = p.now.Add(afterTheClaim)
			p.deliver(t)
			if got := len(p.linear.commentsOn("a1")); got != before+1 {
				t.Fatalf("a delivered row sent again: %v", p.linear.commentsOn("a1"))
			}
		})
	}
}

// dying is the in-memory tracker, which takes no key as GitHub's and Forgejo's issues do, so each
// start comments again. died is called after a start, before the tracker answers.
type dying struct {
	*fakeTracker
	died func()
}

func (d *dying) Start(ctx context.Context, issue, key string) error {
	err := d.fakeTracker.Start(ctx, issue, key)
	if d.died != nil {
		d.died()
	}
	return err
}

// A tracker that takes no key comments again when a crash lands between its comment and the mark.
// So it says the start twice, and no more.
func TestACrashAfterAKeylessTrackerCommentedSaysItAtMostTwice(t *testing.T) {
	issues := &dying{fakeTracker: newFakeTracker("")}
	p := pollingWith(t, issues)
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	issues.assign("a1", "ENG", "octo", p.now)
	if err := p.poller.Poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	job := p.jobs(t)[0]

	crashed, die := context.WithCancel(t.Context())
	defer die()
	issues.died = die
	_ = p.engine.Deliver(crashed)
	issues.died = nil
	if row := trackerRows(t, p.store, job.ID)[0]; row.DeliveredAt != nil || !slices.Equal(issues.told["a1"], []string{"start"}) {
		t.Fatalf("the row of the pass that died is %+v after %q", row, issues.told["a1"])
	}

	for range 3 {
		p.now = p.now.Add(afterTheClaim)
		p.deliver(t)
	}
	if row := trackerRows(t, p.store, job.ID)[0]; row.DeliveredAt == nil || !slices.Equal(issues.told["a1"], []string{"start", "start"}) {
		t.Fatalf("row = %+v after %q, want delivered after exactly two starts", row, issues.told["a1"])
	}
}
