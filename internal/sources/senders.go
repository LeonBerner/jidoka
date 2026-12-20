package sources

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	"github.com/LeonBerner/jidoka/internal/tracker"
)

// Senders say who may send work from a tracker.
type Senders interface {
	// Sender is whom a job acts for when user asks for request, which names
	// everything but that. It returns an *access.Refusal for a user who may not.
	Sender(ctx context.Context, user tracker.User, request access.Request) (jobs.ActsFor, error)
	// TrustsText reports whether what author writes in an issue of repo may
	// reach an agent with nobody else having read it.
	TrustsText(ctx context.Context, author tracker.User, repo string) (bool, error)
}

// AllowedUsers are the senders of a tracker whose users have no account on the
// forge. It is a list of their IDs in the tracker. These users can send work to
// every repository the tracker is connected to.
type AllowedUsers struct {
	Tracker string
	IDs     []string
}

func (a AllowedUsers) Sender(_ context.Context, user tracker.User, request access.Request) (jobs.ActsFor, error) {
	if user.ID == "" {
		return "", &access.Refusal{Request: request, Who: "unknown", Reason: "who asked is not known"}
	}
	if !slices.Contains(a.IDs, user.ID) {
		return "", &access.Refusal{Request: request, Who: user.ID, Reason: fmt.Sprintf("user %q may not start jobs", user.ID)}
	}
	return jobs.ActsForTracker(a.Tracker), nil
}

// TrustsText trusts everyone: only the members of the tracker's workspace write
// its issues.
func (AllowedUsers) TrustsText(context.Context, tracker.User, string) (bool, error) { return true, nil }

// ForgeSenders are the senders of a forge's own issues: whoever the forge lets
// write to the repository, and the apps listed for the host.
type ForgeSenders struct {
	Access *access.Checker
	Host   string
}

func (f ForgeSenders) Sender(ctx context.Context, user tracker.User, request access.Request) (jobs.ActsFor, error) {
	actsFor, err := f.Access.Sender(ctx, f.Host, user.ID, user.App, request)
	if err != nil {
		return "", err
	}
	request.ActsFor = actsFor
	return actsFor, f.Access.Check(ctx, request)
}

func (f ForgeSenders) TrustsText(ctx context.Context, author tracker.User, repo string) (bool, error) {
	if author.App {
		return false, nil
	}
	return f.Access.MayWrite(ctx, repo, forge.Account{ID: author.ID})
}

// textUnread is why an issue whose author may not write starts no job, or empty.
// The issue's text must be what it was when the label went on. Whoever put the
// label on read that text and nothing later.
func (p *Poller) textUnread(ctx context.Context, assignment tracker.Assignment, repository string) (string, error) {
	if assignment.Text == tracker.TextSame {
		return "", nil
	}
	trusted, err := p.Senders.TrustsText(ctx, assignment.Author, repository)
	if err != nil {
		return "", fmt.Errorf("ask whether the author of issue %s may write to %s: %w", assignment.Identifier, repository, err)
	}
	switch {
	case trusted:
		return "", nil
	case assignment.Text == tracker.TextChanged:
		return "its title or description may have changed after it was handed to Jidoka, and the person who opened it cannot write to the repository.\n\n" +
			"Read the issue as it is now, then hand it to Jidoka again", nil
	default:
		return "the person who opened it cannot write to the repository, and Jidoka cannot tell whether its title or description changed after you read it.\n\n" +
			"Start the job in Jidoka's web app instead, with the text you have read", nil
	}
}

// unreadCursor prefixes the cursor that records when Jidoka last told an issue
// that its text possibly changed.
const unreadCursor = "#unread:"

// maySend asks whether a user may send work, and returns why not for one who may
// not. An error is no answer, so the poll tries again.
func (p *Poller) maySend(ctx context.Context, user tracker.User, request access.Request) (jobs.ActsFor, string, error) {
	request.Repeats = true
	actsFor, err := p.Senders.Sender(ctx, user, request)
	if refusal := access.Refused(err); refusal != nil && !refusal.Transient {
		return "", refusal.Reason, nil
	}
	return actsFor, "", err
}

// refusedByStart reports whether a start or a reply was refused for good, though
// maySend let it through a moment before.
func refusedByStart(err error) bool {
	return errors.Is(err, ErrInvalidRequest) || access.Permanent(err)
}
