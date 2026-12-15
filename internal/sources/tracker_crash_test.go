package sources

import (
	"context"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/factory"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/tracker"
)

// A worker that dies after it told a tracker something and before it marked the row leaves the row
// claimed. These tests end the pass's context from inside the tracker's answer: the tracker took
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

// Linear takes the comment's ID from the row's key, so the second create is refused as a duplicate
// and counts as sent: one comment, and the row ends delivered.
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

// keyless is a tracker that takes no key, as GitHub's and Forgejo's issues do, so each start
// comments again. The calls this test does not make go to the nil Tracker it embeds.
type keyless struct {
	tracker.Tracker
	given []tracker.Assignment
	// starts counts the start comments. died is called after each, before the tracker answers.
	starts int
	died   func()
}

func (k *keyless) Name() string  { return "keyless" }
func (k *keyless) Scope() string { return "" }
func (k *keyless) Assignments(context.Context, time.Time) ([]tracker.Assignment, error) {
	return k.given, nil
}
func (k *keyless) Replies(context.Context, time.Time, time.Time) ([]tracker.Reply, error) {
	return nil, nil
}
func (k *keyless) Start(context.Context, string, string) error {
	k.starts++
	if k.died != nil {
		k.died()
	}
	return nil
}

// A tracker that takes no key comments again when a crash lands between its comment and the mark,
// so the start is said twice, and no more.
func TestACrashAfterAKeylessTrackerCommentedSaysItAtMostTwice(t *testing.T) {
	intake, _ := newIntake(t)
	intake.Pipelines = func(name string) (factory.Pipeline, bool) { return factory.Pipeline{Name: name}, name == "default" }
	now := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	intake.Store.SetClock(clock)
	issues := &keyless{}
	poller := &Poller{Tracker: issues, Rules: TrackerRules{AllowedUsers: []string{"alice"}, DefaultPipeline: "default", Repositories: []string{"owner/repo"}},
		Intake: intake, Store: intake.Store, MaxJobsPerHour: 10, now: clock}
	if err := poller.Poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	issues.given = []tracker.Assignment{{Key: "keyless:owner/repo#10", Issue: "owner/repo#10", Title: "Ship feature", Repo: "owner/repo", Actor: "alice", UpdatedAt: now}}
	if err := poller.Poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	job, err := intake.Store.JobBySourceKey(t.Context(), "keyless:owner/repo#10")
	if err != nil {
		t.Fatal(err)
	}
	deliverer := newDeliverer(intake.Store, clock, issues)

	crashed, die := context.WithCancel(t.Context())
	defer die()
	issues.died = die
	_ = deliverer.Deliver(crashed)
	issues.died = nil
	if row := trackerRows(t, intake.Store, job.ID)[0]; row.DeliveredAt != nil || issues.starts != 1 {
		t.Fatalf("the row of the pass that died is %+v after %d starts", row, issues.starts)
	}

	for range 3 {
		now = now.Add(afterTheClaim)
		if err := deliverer.Deliver(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if row := trackerRows(t, intake.Store, job.ID)[0]; row.DeliveredAt == nil || issues.starts != 2 {
		t.Fatalf("row = %+v after %d starts, want delivered after exactly two", row, issues.starts)
	}
}
