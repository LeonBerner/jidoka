package jobstore

import (
	"context"
	"errors"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
)

// TicketsWithOpenPRs lists the jobs whose pull request was open when
// Jidoka last looked, including failed and cancelled jobs whose pull
// request has not yet merged or closed. Once it merges or closes, the job
// leaves this list.
func (s *Store) TicketsWithOpenPRs(ctx context.Context) ([]Ticket, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT `+ticketColumns+` FROM tickets WHERE state IN (?,?,?) AND COALESCE(pr_number,0)>0 AND COALESCE(pr_state,'') IN ('',?) ORDER BY created_at`,
		jobs.PRReady, jobs.Failed, jobs.Cancelled, jobs.PROpen)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var found []Ticket
	for rows.Next() {
		ticket, err := scanTicket(rows)
		if err != nil {
			return nil, err
		}
		found = append(found, ticket)
	}
	return found, rows.Err()
}

// PRUpdate is what GitHub says about a job's pull request.
type PRUpdate struct {
	Number int
	State  jobs.PRState
	// At is when the pull request merged or closed, or now while it is open.
	At time.Time
	// OpenedAt is when the pull request was opened. Zero means GitHub did not say.
	OpenedAt time.Time
	// Reviews, when set, are the people's reviews. Jidoka reads them once,
	// when the pull request merges.
	Reviews *jobs.Reviews
	// Triggers, when set on a jobs.PRMerged update for a non-cancelled ticket, are
	// persisted in the same transaction for durable child-job creation.
	Triggers []PendingTrigger
}

// SetPRState records what GitHub says about a job's pull request. listed is
// the job as TicketsWithOpenPRs returned it. For a pr_ready job, a merged or
// closed pull request ends the job as done. For a failed job, a merged pull
// request transitions the job to done, while a closed pull request keeps it
// failed and marks pr_state closed. For a cancelled job, a merged or closed
// pull request updates pr_state (and merged_at/reviews if merged) while
// keeping the job cancelled. A job that has changed since it was listed, such
// as one cancelled or run again meanwhile, is left alone: every new pull
// request result sets pr_state_at, so it marks the generation.
//
// It returns the job as it now stands, and false when the job had changed,
// so the caller acts on nothing it listed. The job returned carries any new
// pr_state_at, so a later SetShipping matches it.
func (s *Store) SetPRState(ctx context.Context, listed Ticket, update PRUpdate) (Ticket, bool, error) {
	event := jobs.PRSeen{
		Listed: listed.Generation(), Number: update.Number, State: update.State, At: update.At, OpenedAt: update.OpenedAt,
		Reviews: update.Reviews, MergeTriggers: len(update.Triggers) > 0,
	}
	return s.watch(ctx, listed.ID, event, linked{onMerge: update.Triggers}, true)
}

// watch records what jobs.Decide makes of an event from the pull request
// watcher. It returns the job as it now stands, and false when the job could
// not take the event, as when it changed since it was listed. With
// unchanged, an event that changes nothing still counts as taken.
func (s *Store) watch(ctx context.Context, ticketID string, event jobs.Event, with linked, unchanged bool) (Ticket, bool, error) {
	var current Ticket
	var taken bool
	err := s.inTx(ctx, func(tx transaction) error {
		ticket, err := s.loadTicketForUpdate(ctx, tx, ticketID)
		if err != nil {
			return err
		}
		current, err = s.decide(ctx, tx, ticket, event, with, s.now())
		var illegal *jobs.IllegalError
		if errors.As(err, &illegal) {
			current, taken = ticket, unchanged && errors.Is(err, jobs.ErrNoChange)
			return nil
		}
		taken = err == nil
		return err
	})
	if err != nil {
		return Ticket{}, false, err
	}
	return current, taken, nil
}

// Shipped is what one look at a job's waiting pull request changed.
type Shipped struct {
	// Shipping is what to keep for the next look, or empty when the wait is
	// over.
	Shipping string
	// Merged ends the job done, with its pull request merged at At.
	Merged bool
	// Failed ends the job failed, because a check failed.
	Failed bool
	At     time.Time
	// Message, when set, tells the person what happened.
	Message string
	// Reviews, when set, are the people's reviews of a pull request that merged.
	Reviews *jobs.Reviews
	// Triggers, when set on a Merged update, are persisted in the same
	// transaction for durable child-job creation.
	Triggers []PendingTrigger
}

// SetShipping records a look at the pull request of a job that waits for its
// checks. listed is the job as TicketsWithOpenPRs returned it. A job that has
// changed since, such as one that ran again meanwhile, is left alone, as in
// SetPRState. It returns the updated ticket and true if the ticket changed.
func (s *Store) SetShipping(ctx context.Context, listed Ticket, shipped Shipped) (Ticket, bool, error) {
	event := jobs.ChecksSeen{
		Listed: listed.Generation(), Watch: shipped.Shipping, Merged: shipped.Merged, Failed: shipped.Failed, At: shipped.At,
		Message: shipped.Message, Reviews: shipped.Reviews, MergeTriggers: len(shipped.Triggers) > 0,
	}
	return s.watch(ctx, listed.ID, event, linked{onMerge: shipped.Triggers}, false)
}

// StewardRequeueRequest describes an automatic PR Steward requeue after a
// failing CI check or merge conflict.
type StewardRequeueRequest struct {
	// MaxRetries is the configured automatic steward retry cap.
	MaxRetries int
	// Prompt is the system timeline and follow-up instructions entry added as
	// EntryCI so the next run sees what failed and how to fix it.
	Prompt string
}

// StewardRequeue clears a waiting pull request's shipping watch, increments
// its persisted steward_retries count, appends the steward timeline/prompt
// entry, and returns the ticket to working on the same branch without
// recording a human touch (jobs.TouchRerun). It returns false without modifying the
// ticket when the ticket has changed since listed, already has an active run,
// has reached request.MaxRetries, or another ticket for the same schedule is
// currently working.
func (s *Store) StewardRequeue(ctx context.Context, listed Ticket, request StewardRequeueRequest) (Ticket, bool, error) {
	var current Ticket
	var requeued bool
	err := s.inTx(ctx, func(tx transaction) error {
		ticket, err := s.loadTicketForUpdate(ctx, tx, listed.ID)
		if err != nil {
			return err
		}
		event := jobs.StewardRequeue{Listed: listed.Generation(), MaxRetries: request.MaxRetries, Prompt: request.Prompt}
		if event.Busy, err = s.busy(ctx, tx, ticket); err != nil {
			return err
		}
		current, err = s.decide(ctx, tx, ticket, event, linked{}, s.now())
		var illegal *jobs.IllegalError
		if errors.As(err, &illegal) {
			current = ticket
			return nil
		}
		requeued = err == nil
		return err
	})
	if err != nil {
		if isScheduleActiveUniqueViolation(err) {
			current, loadErr := s.Ticket(ctx, listed.ID)
			if loadErr != nil {
				return Ticket{}, false, nil
			}
			return current, false, nil
		}
		return Ticket{}, false, err
	}
	return current, requeued, nil
}

// StillShipping reports whether listed is still waiting to ship on the same
// pull request generation. It lets the control plane re-check right before a
// GitHub merge or branch update, so a job cancelled or rerun while checks were
// fetched is not mutated on GitHub.
func (s *Store) StillShipping(ctx context.Context, listed Ticket) (bool, error) {
	var ok bool
	err := s.inTx(ctx, func(tx transaction) error {
		ticket, err := loadTicket(ctx, tx, listed.ID)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				return nil
			}
			return err
		}
		ok = ticket.State == jobs.PRReady && ticket.Shipping != "" && sameTime(ticket.PRStateAt, listed.PRStateAt)
		return nil
	})
	return ok, err
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}
