// Package tracker is the Tracker port. It depends on nothing else in Jidoka, so
// an adapter can implement it without reaching into the intake that drives it.
package tracker

import (
	"context"
	"errors"
	"time"
)

// The poller asks again for a shorter span of time.
var ErrTooManyReplies = errors.New("too many replies to read at once")

type Assignment struct {
	// Key is stable for the issue, such as linear:<issue id>. One issue starts
	// one job, ever.
	Key        string
	Issue      string
	Identifier string
	Title      string
	Body       string
	URL        string
	Team       string
	Project    string
	ProjectID  string
	Repo       string
	// A pipeline:<name> label put on by someone who may start jobs overrides
	// the source's configured default pipeline.
	Labels []Label
	// Actor is who made the assignment. An assignment by nobody known is ignored.
	Actor  User
	Author User
	Text   Text
	// GivenAt is when the issue was last handed to Jidoka. It is zero when
	// that could not be found.
	GivenAt   time.Time
	UpdatedAt time.Time
}

// User is who did something in a tracker. The zero value is nobody known.
type User struct {
	// ID is the tracker's ID for the user, never a login or name, which can
	// change hands.
	ID  string
	App bool
}

type Text int

const (
	TextUnknown Text = iota
	TextSame
	// TextChanged means they changed, or that they changed so close to the
	// handover that which came first is not certain.
	TextChanged
)

type Label struct {
	Name string
	By   User
}

type Reply struct {
	Key string
	// One comment is added once.
	ID        string
	Issue     string
	Author    User
	Body      string
	CreatedAt time.Time
}

type IssueState struct {
	Assigned bool
	Active   bool
}

// Tracker is one place work comes from, such as Linear. Jidoka, not the
// agent, writes to it. The agent reads issue text that anyone in the tracker
// can write, so it never gets a way to change the tracker.
//
// Each write takes a key, which is the same on every attempt of the same write.
// A tracker that lets a client choose a comment's ID derives it from the key. So
// an attempt that repeats an already created comment finds it and counts as
// done. A tracker that does not ignores the key, and a repeated write comments
// twice. Moving an issue to a state is idempotent by itself. A key is empty for
// a write that is never repeated.
type Tracker interface {
	Name() string
	// Scope tells apart trackers that share a Name, such as one per Forgejo
	// host. Each keeps its own cursors and reports only on jobs whose issue
	// starts with Scope and a slash. It is empty for a tracker that is the
	// only one of its name.
	Scope() string
	Unrouted(reason string) string
	// Assignments returns oldest first.
	Assignments(ctx context.Context, since time.Time) ([]Assignment, error)
	// Start moves an issue to In Progress and says Jidoka is on it. Where the
	// tracker can show who has an issue, Start also claims it for Jidoka. A
	// claim the tracker cannot take is logged, never an error. A rerun after a
	// reply starts again, so Start leaves alone an issue that is already further
	// on.
	Start(ctx context.Context, issue, key string) error
	// Replies returns every comment that people, not Jidoka, left on issues
	// assigned to Jidoka, oldest first. It returns those created after since
	// and, unless until is zero, no later than until. It fails with
	// ErrTooManyReplies rather than return part of them.
	Replies(ctx context.Context, since, until time.Time) ([]Reply, error)
	// Return moves an issue back out of In Progress with a comment. The job
	// ended with no pull request, so the next move is a person's.
	Return(ctx context.Context, issue, comment, key string) error
	Review(ctx context.Context, issue, comment, key string) error
	Comment(ctx context.Context, issue, body, key string) error
	Fail(ctx context.Context, issue, reason, key string) error
	Finish(ctx context.Context, issue, key string) error
	// An issue missing from the answer is gone.
	States(ctx context.Context, issues []string) (map[string]IssueState, error)
}

// Some trackers, such as Forgejo, show each label in their history by its
// current name. With LabelNames, such a tracker can tell a label put on before
// a rename from one put on under the name it has now.
type LabelNames interface {
	// SeeLabels records the names labels have now, by label ID, for a tracker
	// scope, and returns when each took the name it has. The time is zero for
	// a label that has had its name since the scope first saw it.
	SeeLabels(ctx context.Context, scope string, names map[string]string, now time.Time) (map[string]time.Time, error)
}
