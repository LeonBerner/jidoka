package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/forge"
)

const (
	// GitHub refuses a comment over 65536 characters.
	maxPostBytes = 60000
	// deliverBackoff keeps a GitHub outage to a few failed calls a minute.
	deliverBackoff = 30 * time.Second
)

func (e *Engine) runDeliveries(ctx context.Context) {
	ticker := time.NewTicker(tickInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			e.deliverDue(ctx)
		}
	}
}

func (e *Engine) deliverDue(ctx context.Context) {
	if e.now().Before(e.deliverNext) {
		return
	}
	if err := e.Deliver(ctx); err != nil && ctx.Err() == nil {
		e.deliverNext = e.now().Add(deliverBackoff)
		fmt.Fprintf(e.Log, "jidoka: post messages: %v\n", err)
	}
}

// Deliver posts every waiting message. One failure does not hold up the rest. A
// crash between posting and recording can post a message twice.
func (e *Engine) Deliver(ctx context.Context) error {
	forges := e.forges()
	if forges == nil {
		return nil
	}
	messages, err := e.Store.UnpostedMessages(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, message := range messages {
		body := message.Body
		if len(body) > maxPostBytes {
			body = strings.ToValidUTF8(body[:maxPostBytes], "") + "\n[truncated]"
		}
		if err := postComment(ctx, forges, message.Repo, message.Number, body); err != nil {
			if forge.IsPermanent(err) {
				fmt.Fprintf(e.Log, "jidoka: drop unpostable message for %s#%d: %v\n", message.Repo, message.Number, err)
				if markErr := e.Store.MarkPosted(ctx, message.EntryID); markErr != nil {
					failures = append(failures, markErr)
				}
				continue
			}
			failures = append(failures, fmt.Errorf("%s#%d: %w", message.Repo, message.Number, err))
			continue
		}
		if err := e.Store.MarkPosted(ctx, message.EntryID); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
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
