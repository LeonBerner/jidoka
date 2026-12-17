// Package tracker is the Tracker port: what Jidoka needs from an issue tracker
// that starts jobs and hears back about them, such as Linear, GitHub Issues or
// a Forgejo's issues. It depends on nothing else in Jidoka, so an adapter can
// implement it without reaching into the intake that drives it.
package tracker

import (
	"context"
	"errors"
	"time"
)

// ErrTooManyReplies means more replies arrived than one read returns. The
// poller asks again for a shorter span of time.
var ErrTooManyReplies = errors.New("too many replies to read at once")

// Assignment is an issue that was handed to Jidoka in a tracker.
type Assignment struct {
	// Key is stable for the issue, such as linear:<issue id>. One issue starts
	// one job, ever.
	Key string
	// Issue is the tracker's ID for the issue, used to comment on it.
	Issue      string
	Identifier string
	Title      string
	Body       string
	// URL links to the issue in the tracker. The job page links back to it.
	URL  string
	Team string
	// Project and ProjectID name the issue's project. Both are empty when it
	// has none.
	Project   string
	ProjectID string
	// Repo names the repository directly (owner/name) for trackers that live
	// inside a repository, such as GitHub Issues.
	Repo string
	// Labels are the issue's labels. A pipeline:<name> label put on by someone
	// who may start jobs overrides the source's configured default pipeline.
	Labels []Label
	// Actor is who made the assignment. An assignment by nobody known is ignored.
	Actor User
	// Author is who wrote the issue, when the tracker says.
	Author User
	// Text says whether Title and Body are what they were at GivenAt.
	Text Text
	// GivenAt is when the issue was last handed to Jidoka. It is zero when
	// that could not be found.
	GivenAt   time.Time
	UpdatedAt time.Time
}

// User is who did something in a tracker. The zero value is nobody known.
type User struct {
	// ID is the tracker's ID for the user, never a login or name, which can
	// change hands.
	ID string
	// App says it is an app or a bot, not a person.
	App bool
}

// Text is what a tracker knows of an issue's title and body since the issue was
// handed over.
type Text int

const (
	// TextUnknown means the tracker cannot say whether they changed.
	TextUnknown Text = iota
	// TextSame means they are what they were.
	TextSame
	// TextChanged means they changed, or that they changed so close to the
	// handover that which came first is not certain.
	TextChanged
)

// Label is a label on an issue, and who put it there.
type Label struct {
	Name string
	// By is who last put the label on.
	By User
}

// Reply is a comment a person left on an issue that Jidoka has a job for.
type Reply struct {
	// Key is the issue's assignment key, such as linear:<issue id>.
	Key string
	// ID is the tracker's ID for the comment. One comment is added once.
	ID    string
	Issue string
	// Author is who wrote the comment.
	Author    User
	Body      string
	CreatedAt time.Time
}

// IssueState is what Jidoka needs to know about an issue with a job going.
type IssueState struct {
	// Assigned is whether the issue is still assigned to Jidoka.
	Assigned bool
	// Active is whether the issue is still in a started state, such as In
	// Progress.
	Active bool
}

// Tracker is one place work comes from, such as Linear. Jidoka, not the
// agent, writes to it: the agent reads issue text that anyone in the tracker
// may have written, so it never gets a way to change the tracker.
//
// Each write takes a key, which is the same on every attempt of the same write.
// A tracker that lets a client choose a comment's ID derives it from the key, so
// an attempt that repeats a comment that was already created finds it and counts
// as done. A tracker that does not ignores the key, and a repeated write comments
// twice. Moving an issue to a state is idempotent by itself. A key is empty for
// a write that is never repeated.
type Tracker interface {
	// Name is the tracker's job source, such as linear.
	Name() string
	// Scope tells apart trackers that share a Name, such as one per Forgejo
	// host. Each keeps its own cursors and reports only on jobs whose issue
	// starts with Scope and a slash. It is empty for a tracker that is the
	// only one of its name.
	Scope() string
	// Unrouted is the comment for an issue that maps to no repository, for
	// reason. It says how to connect one in Jidoka's config.
	Unrouted(reason string) string
	// Assignments returns issues assigned to Jidoka and updated after
	// since, oldest first.
	Assignments(ctx context.Context, since time.Time) ([]Assignment, error)
	// Start moves an issue to In Progress, claims it for Jidoka where the
	// tracker can show who has an issue, and says Jidoka is on it. A claim the
	// tracker cannot take is logged, never an error. A rerun after a reply
	// starts again, so Start leaves alone an issue that is already further on.
	Start(ctx context.Context, issue, key string) error
	// Replies returns every comment left by people, not Jidoka, on issues
	// assigned to Jidoka, created after since and, unless until is zero,
	// no later than until, oldest first. It fails with ErrTooManyReplies
	// rather than return part of them.
	Replies(ctx context.Context, since, until time.Time) ([]Reply, error)
	// Return moves an issue back out of In Progress with a comment, because
	// the job ended with no pull request and the next move is a person's.
	Return(ctx context.Context, issue, comment, key string) error
	// Review moves an issue to In Review where the tracker has such a state,
	// with a comment, because Jidoka opened a pull request for it.
	Review(ctx context.Context, issue, comment, key string) error
	// Comment posts body on an issue.
	Comment(ctx context.Context, issue, body, key string) error
	// Fail moves an issue back out of In Progress and says why.
	Fail(ctx context.Context, issue, reason, key string) error
	// Finish moves an issue to Done, because its pull request merged.
	Finish(ctx context.Context, issue, key string) error
	// States reads issues by ID. An issue missing from the answer is gone.
	States(ctx context.Context, issues []string) (map[string]IssueState, error)
}

// LabelNames remembers the name each of a tracker's labels had when the
// tracker last saw it, and since when, so a tracker whose history shows each
// label by its current name can tell a label put on before a rename from one
// put on under the name it has now. Forgejo's timeline does that.
type LabelNames interface {
	// SeeLabels records the names labels have now, by label ID, for a tracker
	// scope, and returns when each took the name it has. The time is zero for
	// a label that has had its name since the scope first saw it.
	SeeLabels(ctx context.Context, scope string, names map[string]string, now time.Time) (map[string]time.Time, error)
}
