package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/LeonBerner/jidoka/internal/forge"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/ship"
	"github.com/LeonBerner/jidoka/internal/traces"
)

const (
	// GitHub refuses a comment over 65536 characters.
	maxPostBytes = 60000
	// deliveryHold is how long a worker keeps the rows it claimed. It outlasts
	// deliveryTimeout and recordMargin, so a page sends at least its first row.
	deliveryHold = 2 * time.Minute
	// deliveryTimeout bounds one send.
	deliveryTimeout = time.Minute
	// recordMargin is what a send leaves of its claim for the write that records it.
	recordMargin = 10 * time.Second
	// deliveryPage is how many rows of a kind one pass takes.
	deliveryPage = 50
	// A failed row is tried again after retryFloor, then after twice as long
	// each time, up to retryCeiling.
	retryFloor   = time.Second
	retryCeiling = time.Hour
)

// retryAfter is how long a row waits for its next attempt after its failures-th failure.
func retryAfter(failures int) time.Duration {
	wait := retryFloor
	for range max(failures-1, 0) {
		if wait *= 2; wait >= retryCeiling {
			return retryCeiling
		}
	}
	return wait
}

// Wake asks the delivery loop to look for due rows now. The jobs store's OnChange hook
// calls it after a commit, so a message or a linked job does not wait for the next tick.
// It never blocks.
func (e *Engine) Wake() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

// runDeliveries is the one loop that delivers the outbox. It runs on the leader. Each tick
// or wake starts a pass for every kind that has none running, so a target that is slow or
// unreachable holds up its own kind and no other: the next tick still reaches the rest.
func (e *Engine) runDeliveries(ctx context.Context) {
	ticker := time.NewTicker(tickInterval)
	defer ticker.Stop()
	var (
		mu     sync.Mutex
		busy   = map[string]bool{}
		passes sync.WaitGroup
	)
	defer passes.Wait()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-e.wake:
		}
		for kind, send := range e.senders() {
			mu.Lock()
			running := busy[kind]
			busy[kind] = true
			mu.Unlock()
			if running {
				continue
			}
			passes.Go(func() {
				err := e.deliverKind(ctx, kind, send)
				mu.Lock()
				delete(busy, kind)
				mu.Unlock()
				if err != nil && ctx.Err() == nil {
					fmt.Fprintf(e.Log, "jidoka: deliver: %v\n", err)
				}
			})
		}
	}
}

// sender delivers one outbox row. A nil error ends the row. An error that
// permanent reports ends it too, with the error kept, and any other error
// tries it again later.
type sender func(ctx context.Context, row jobstore.Delivery) error

// senders are the kinds of row that can be delivered now. A kind with no sender
// waits: a row is claimed only when something can send it.
func (e *Engine) senders() map[string]sender {
	senders := map[string]sender{jobstore.DeliverWebhook: e.sendWebhook}
	if e.Trigger != nil {
		senders[jobstore.DeliverTrigger] = e.sendTrigger
	}
	if e.forges() != nil {
		senders[jobstore.DeliverMessage] = e.sendMessage
		senders[jobstore.DeliverScreenshots] = e.sendScreenshots
	}
	if e.Trackers != nil && len(e.Trackers()) > 0 {
		senders[jobstore.DeliverTracker] = e.sendTracker
	}
	if e.Traces != nil {
		senders[jobstore.DeliverTrace] = e.sendTrace
	}
	return senders
}

// Deliver sends every due row of the outbox once and waits for all of it. Each kind goes
// on its own, so a slow forge does not hold up a linked job. A failed row waits for its
// next attempt and does not hold up the rest. It returns what it could not record. The
// delivery loop does not call it: it would wait for the slowest kind.
func (e *Engine) Deliver(ctx context.Context) error {
	senders := e.senders()
	failures := make([]error, 0, len(senders))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for kind, send := range senders {
		wg.Go(func() {
			if err := e.deliverKind(ctx, kind, send); err != nil {
				mu.Lock()
				failures = append(failures, err)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return errors.Join(failures...)
}

// deliverKind sends the due rows of a kind, and claims again while every row of the last
// page was settled: a kind that is sent in order makes the next row of a job due only once
// its earlier row is delivered. A page with a failed row ends the pass, because a target
// that failed once will likely fail the rest, and the next tick asks it again.
func (e *Engine) deliverKind(ctx context.Context, kind string, send sender) error {
	for {
		rows, err := e.Store.ClaimDeliveries(ctx, kind, e.now(), deliveryHold, deliveryPage)
		if err != nil {
			return fmt.Errorf("claim %s rows: %w", kind, err)
		}
		if len(rows) == 0 {
			return nil
		}
		if clean, err := e.deliverRows(ctx, kind, send, rows); err != nil || !clean {
			return err
		}
	}
}

// deliverRows sends claimed rows. It reports false when a row is to be tried again or
// it stopped early: because ctx ended, or because the claim has too little time left.
func (e *Engine) deliverRows(ctx context.Context, kind string, send sender, rows []jobstore.Delivery) (bool, error) {
	clean := true
	for _, row := range rows {
		if ctx.Err() != nil {
			// The claim lapses and the row is sent again by whoever runs next.
			return false, nil
		}
		if row.NextAttemptAt.Sub(e.now()) <= deliveryTimeout+recordMargin {
			// NextAttemptAt is when the claim runs out. A send and its record that could outlast
			// it would let another worker take the row while this one still sends it, so the rest
			// of the page waits for the next claim.
			return false, nil
		}
		sendCtx, cancel := context.WithTimeout(ctx, deliveryTimeout)
		err := send(sendCtx, row)
		cancel()
		switch {
		case err == nil:
			if err := e.Store.MarkDelivered(ctx, row); err != nil {
				return false, fmt.Errorf("mark %s row %d delivered: %w", kind, row.ID, err)
			}
		case ctx.Err() != nil:
			return false, nil
		case permanent(err):
			fmt.Fprintf(e.Log, "jidoka: drop %s %s for job %s: %v\n", kind, row.Key, row.JobID, err)
			if err := e.Store.DropDelivery(ctx, row, err.Error()); err != nil {
				return false, fmt.Errorf("drop %s row %d: %w", kind, row.ID, err)
			}
		default:
			clean = false
			fmt.Fprintf(e.Log, "jidoka: deliver %s %s for job %s (attempt %d): %v\n", kind, row.Key, row.JobID, row.Attempts+1, err)
			if err := e.Store.RetryDelivery(ctx, row, err.Error(), e.now().Add(retryAfter(row.Attempts+1))); err != nil {
				return false, fmt.Errorf("retry %s row %d: %w", kind, row.ID, err)
			}
		}
	}
	return clean, nil
}

// permanent reports an error that no later attempt can fix.
func permanent(err error) bool {
	return errors.Is(err, ErrPermanentTrigger) || errors.Is(err, traces.ErrPermanent) || forge.IsPermanent(err)
}

// sendTrigger starts a linked job and wakes its workflow. Its key is the linked
// job's source key, so intake gives a second delivery of the same trigger the
// job the first made. Every delivery wakes the job, so one that made it and
// failed before its workflow started is repaired when the row is sent again.
func (e *Engine) sendTrigger(ctx context.Context, row jobstore.Delivery) error {
	var trigger jobstore.Trigger
	if err := row.Decode(&trigger); err != nil {
		return fmt.Errorf("%w: %w", ErrPermanentTrigger, err)
	}
	linked, _, err := e.Trigger(ctx, TriggerRequest{
		Key:         trigger.SourceKey,
		Pipeline:    trigger.Pipeline,
		Repo:        trigger.Repo,
		Prompt:      trigger.Prompt,
		Vars:        trigger.Vars,
		ParentJobID: trigger.ParentJobID,
		MergeSHA:    trigger.MergeSHA,
		SourceURL:   trigger.SourceURL,
		By:          trigger.CreatedBy,
	})
	if err != nil {
		return err
	}
	e.changed(linked.ID)
	return nil
}

// sendMessage comments on a job's issue. GitHub and Forgejo take no idempotency key
// on a comment, so a crash between the post and its record posts it twice.
func (e *Engine) sendMessage(ctx context.Context, row jobstore.Delivery) error {
	var message jobstore.IssueMessage
	if err := row.Decode(&message); err != nil {
		return forge.Classify(forge.Permanent, err)
	}
	body := message.Body
	if len(body) > maxPostBytes {
		body = strings.ToValidUTF8(body[:maxPostBytes], "") + "\n[truncated]"
	}
	return postComment(ctx, e.forges(), message.Repo, message.Number, body)
}

// sendScreenshots deletes the branch that holds a job's screenshots. The row's job names the
// branch, so a row deletes no other. Most jobs never pushed one, and a forge counts a branch that
// is not there as deleted, so the usual delete finds nothing and a row sent twice converges.
func (e *Engine) sendScreenshots(ctx context.Context, row jobstore.Delivery) error {
	var message jobstore.ScreenshotsMessage
	if err := row.Decode(&message); err != nil {
		return forge.Classify(forge.Permanent, err)
	}
	host, repo, err := e.forges().Resolve(message.Repo)
	if err != nil {
		return forge.Classify(forge.Permanent, err)
	}
	return host.DeleteBranch(ctx, repo, ship.ScreenshotsBranch(row.JobID))
}

// postComment comments on an issue or pull request. A repository no forge serves
// can never be posted to, so that failure is permanent.
func postComment(ctx context.Context, forges forge.Forges, repository string, number int, body string) error {
	host, repo, err := forges.Resolve(repository)
	if err != nil {
		return forge.Classify(forge.Permanent, err)
	}
	return host.Comment(ctx, repo, number, body)
}
