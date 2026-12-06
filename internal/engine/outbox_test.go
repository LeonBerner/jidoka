package engine

import (
	"bytes"
	"context"
	"errors"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

type post struct {
	repo   string
	number int
	body   string
}

func recordPosts(e *Engine) *[]post {
	posts := &[]post{}
	fakeForge(e).CommentFunc = func(_ context.Context, repo forge.RepoRef, number int, body string) error {
		*posts = append(*posts, post{repo.String(), number, body})
		return nil
	}
	return posts
}

func TestDeliverPostsOnceOnTheIssue(t *testing.T) {
	e := newEngine(t)
	posts := recordPosts(e)
	ticket := newIssueTicket(t, e)
	for range 2 {
		if err := e.Deliver(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if len(*posts) != 1 || (*posts)[0] != (post{"owner/repo", 3, "Working on this as ticket " + ticket.ID + "."}) {
		t.Fatalf("posts = %+v", *posts)
	}
	entries, _ := e.Store.Entries(t.Context(), ticket.ID)
	if entries[1].PostedAt == nil {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestDeliverDoesNotPostToPRWhenThereIsNoIssue(t *testing.T) {
	e := newEngine(t)
	withPR(e)
	posts := recordPosts(e)
	ticket := newTicket(t, e, "run")
	request := assignRun(t, e)
	if err := e.Complete(t.Context(), request.RunID, runnerv1.Completion{State: string(runs.Failed), Error: "exit 1"}); err != nil {
		t.Fatal(err)
	}
	if err := e.Deliver(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(*posts) != 0 {
		t.Fatalf("posts = %+v, want none for non-issue job", *posts)
	}
	if message := lastMessage(t, e, ticket.ID); message != "The run ended without a report: exit 1" {
		t.Fatalf("message = %q", message)
	}
	if got, _ := e.Store.Ticket(t.Context(), ticket.ID); got.PRNumber != 42 {
		t.Fatalf("ticket = %+v", got)
	}
}

func TestDeliverKeepsMessagesWithNoDestinationInJidoka(t *testing.T) {
	e := newEngine(t)
	posts := recordPosts(e)
	ticket := newTicket(t, e, "api")
	request := assignRun(t, e)
	if err := e.Complete(t.Context(), request.RunID, succeed("failed", "Stuck")); err != nil {
		t.Fatal(err)
	}
	if message := lastMessage(t, e, ticket.ID); message != "Stuck" {
		t.Fatalf("message = %q", message)
	}
	if err := e.Deliver(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(*posts) != 0 {
		t.Fatalf("posts = %+v", *posts)
	}
}

func TestDeliverContinuesPastAFailure(t *testing.T) {
	e := newEngine(t)
	first := newIssueTicket(t, e)
	second, _, err := e.Store.CreateTicket(t.Context(), jobstore.NewTicket{Source: "github", Repo: "owner/repo", IssueNumber: 4, Title: "T", Body: "B", Agent: "default", CreatedBy: "alice", SourceKey: "github:comment:2"})
	if err != nil {
		t.Fatal(err)
	}
	posted := []int{}
	fakeForge(e).CommentFunc = func(_ context.Context, _ forge.RepoRef, number int, _ string) error {
		if number == 3 {
			return errors.New("issue is locked")
		}
		posted = append(posted, number)
		return nil
	}
	if err := e.Deliver(t.Context()); err == nil || !strings.Contains(err.Error(), "issue is locked") {
		t.Fatalf("error = %v", err)
	}
	if len(posted) != 1 || posted[0] != 4 {
		t.Fatalf("posted = %v", posted)
	}
	failedEntries, _ := e.Store.Entries(t.Context(), first.ID)
	sentEntries, _ := e.Store.Entries(t.Context(), second.ID)
	if failedEntries[1].PostedAt != nil || sentEntries[1].PostedAt == nil {
		t.Fatalf("failed = %+v, sent = %+v", failedEntries[1], sentEntries[1])
	}
}

func TestDeliverBacksOffAfterAFailure(t *testing.T) {
	e := newEngine(t)
	newIssueTicket(t, e)
	attempts := 0
	fakeForge(e).CommentFunc = func(context.Context, forge.RepoRef, int, string) error {
		attempts++
		return errors.New("down")
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	e.now = func() time.Time { return now }
	e.deliverDue(t.Context())
	e.deliverDue(t.Context())
	if attempts != 1 {
		t.Fatalf("attempts = %d", attempts)
	}
	now = now.Add(deliverBackoff)
	e.deliverDue(t.Context())
	if attempts != 2 {
		t.Fatalf("attempts = %d", attempts)
	}
}

func TestDeliverTruncatesLongMessages(t *testing.T) {
	e := newEngine(t)
	posts := recordPosts(e)
	ticket := newIssueTicket(t, e)
	if _, _, err := e.Store.Apply(t.Context(), ticket.ID, jobs.CannotRun{Reason: strings.Repeat("é", maxPostBytes)}); err != nil {
		t.Fatal(err)
	}
	if err := e.Deliver(t.Context()); err != nil {
		t.Fatal(err)
	}
	body := (*posts)[1].body
	if len(body) > maxPostBytes+20 || !strings.HasSuffix(body, "[truncated]") || !strings.HasPrefix(body, "é") {
		t.Fatalf("length = %d", len(body))
	}
}

func TestDeliverDropsPermanent4xxErrorsAfterLoggingOnce(t *testing.T) {
	for name, postErr := range map[string]error{
		"400 bad request": forge.Classify(forge.Permanent, errors.New("gh: Bad Request (HTTP 400)")),
		"403 forbidden":   forge.Classify(forge.Permanent, errors.New("gh: Issue is locked (HTTP 403)")),
		"404 not found":   forge.Classify(forge.NotFound, errors.New("gh: Not Found (HTTP 404)")),
		"410 gone":        forge.Classify(forge.Permanent, errors.New("gh: Gone (HTTP 410)")),
		"422 validation":  forge.Classify(forge.Permanent, errors.New("gh: Validation Failed (HTTP 422)")),
	} {
		t.Run(name, func(t *testing.T) {
			e := newEngine(t)
			var log bytes.Buffer
			e.Log = &log
			ticket := newIssueTicket(t, e)
			attempts := 0
			fakeForge(e).CommentFunc = func(context.Context, forge.RepoRef, int, string) error {
				attempts++
				return postErr
			}
			if err := e.Deliver(t.Context()); err != nil {
				t.Fatalf("first Deliver error = %v, want nil for dropped permanent 4xx", err)
			}
			if err := e.Deliver(t.Context()); err != nil {
				t.Fatalf("second Deliver error = %v", err)
			}
			if attempts != 1 {
				t.Fatalf("attempts = %d, want 1 (must not retry permanent 4xx)", attempts)
			}
			entries, _ := e.Store.Entries(t.Context(), ticket.ID)
			if entries[1].PostedAt == nil {
				t.Fatalf("entry was not marked handled: %+v", entries[1])
			}
			if !strings.Contains(log.String(), "owner/repo#3") || strings.Count(log.String(), "owner/repo#3") != 1 {
				t.Fatalf("log = %q, want one log line for owner/repo#3", log.String())
			}
		})
	}
}

func TestDeliverStillRetriesTransientAndRateLimitErrors(t *testing.T) {
	for name, postErr := range map[string]error{
		"429 too many requests": forge.Classify(forge.RateLimited, errors.New("gh: Too Many Requests (HTTP 429)")),
		"403 rate limit":        forge.Classify(forge.RateLimited, errors.New("gh: API rate limit exceeded (HTTP 403)")),
		"408 request timeout":   forge.Classify(forge.Transient, errors.New("gh: Request Timeout (HTTP 408)")),
		"401 auth error":        forge.Classify(forge.Transient, errors.New("gh: Bad credentials (HTTP 401)")),
		"502 bad gateway":       forge.Classify(forge.Transient, errors.New("gh: Bad Gateway (HTTP 502)")),
	} {
		t.Run(name, func(t *testing.T) {
			e := newEngine(t)
			ticket := newIssueTicket(t, e)
			attempts := 0
			fakeForge(e).CommentFunc = func(context.Context, forge.RepoRef, int, string) error {
				attempts++
				return postErr
			}
			if err := e.Deliver(t.Context()); err == nil {
				t.Fatalf("expected transient error to be returned for retry")
			}
			if err := e.Deliver(t.Context()); err == nil {
				t.Fatalf("expected second Deliver to retry")
			}
			if attempts != 2 {
				t.Fatalf("attempts = %d, want 2", attempts)
			}
			entries, _ := e.Store.Entries(t.Context(), ticket.ID)
			if entries[1].PostedAt != nil {
				t.Fatalf("transient failure was wrongly marked handled: %+v", entries[1])
			}
		})
	}
}

func TestDeliverDropsMessagesForARepositoryNoForgeServes(t *testing.T) {
	e := newEngine(t)
	var log bytes.Buffer
	e.Log = &log
	posts := recordPosts(e)
	ticket, _, err := e.Store.CreateTicket(t.Context(), jobstore.NewTicket{Source: "github", Repo: "codeberg.org/owner/repo", IssueNumber: 3, Title: "Title", Body: "THE REQUEST", Agent: "default", CreatedBy: "alice", SourceKey: "github:comment:codeberg"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Deliver(t.Context()); err != nil {
		t.Fatalf("Deliver = %v, want the unpostable message dropped", err)
	}
	if len(*posts) != 0 || !strings.Contains(log.String(), "codeberg.org/owner/repo#3") {
		t.Fatalf("posts = %+v, log = %q", *posts, log.String())
	}
	if entries, _ := e.Store.Entries(t.Context(), ticket.ID); entries[1].PostedAt == nil {
		t.Fatalf("entry was not marked handled: %+v", entries[1])
	}
}
