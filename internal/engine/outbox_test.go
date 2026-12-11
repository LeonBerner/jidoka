package engine

import (
	"bytes"
	"context"
	"errors"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"
	"slices"
	"strings"
	"sync/atomic"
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
	job := newIssueJob(t, e)
	for range 2 {
		if err := e.Deliver(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if len(*posts) != 1 || (*posts)[0] != (post{"owner/repo", 3, "Working on this as job " + job.ID + "."}) {
		t.Fatalf("posts = %+v", *posts)
	}
	if rows := messageRows(t, e, job.ID); len(rows) != 1 || rows[0].DeliveredAt == nil || rows[0].Attempts != 0 {
		t.Fatalf("rows = %+v", rows)
	}
}

// messageRows are the messages on a job's issue its outbox holds, oldest first.
func messageRows(t *testing.T, e *Engine, jobID string) []jobstore.Delivery {
	t.Helper()
	rows, err := e.Store.Deliveries(t.Context(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	var messages []jobstore.Delivery
	for _, row := range rows {
		if row.Kind == jobstore.DeliverMessage {
			messages = append(messages, row)
		}
	}
	return messages
}

func TestDeliverDoesNotPostToPRWhenThereIsNoIssue(t *testing.T) {
	e := newEngine(t)
	withPR(e)
	posts := recordPosts(e)
	job := newJob(t, e, "run")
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
	if message := lastMessage(t, e, job.ID); message != "The run ended without a report: exit 1" {
		t.Fatalf("message = %q", message)
	}
	if got, _ := e.Store.Job(t.Context(), job.ID); got.PRNumber != 42 {
		t.Fatalf("job = %+v", got)
	}
}

func TestDeliverKeepsMessagesWithNoDestinationInJidoka(t *testing.T) {
	e := newEngine(t)
	posts := recordPosts(e)
	job := newJob(t, e, "api")
	request := assignRun(t, e)
	if err := e.Complete(t.Context(), request.RunID, succeed("failed", "Stuck")); err != nil {
		t.Fatal(err)
	}
	if message := lastMessage(t, e, job.ID); message != "Stuck" {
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
	first := newIssueJob(t, e)
	second, _, err := e.Store.CreateJob(t.Context(), jobstore.NewJob{Source: "github", Repo: "owner/repo", IssueNumber: 4, Title: "T", Body: "B", Agent: "default", CreatedBy: "alice", SourceKey: "github:comment:2"})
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
	deliver(t, e)
	if len(posted) != 1 || posted[0] != 4 {
		t.Fatalf("posted = %v", posted)
	}
	failed, sent := messageRows(t, e, first.ID)[0], messageRows(t, e, second.ID)[0]
	if failed.DeliveredAt != nil || failed.Attempts != 1 || !strings.Contains(failed.LastError, "issue is locked") || sent.DeliveredAt == nil {
		t.Fatalf("failed = %+v, sent = %+v", failed, sent)
	}
}

// A worker sends a row only while its claim outlasts the send, so no second worker can claim
// the row while the first still sends it. The rest of the page waits for the next claim.
func TestARowIsSentOnlyWhileItsClaimOutlastsTheSend(t *testing.T) {
	e := newEngine(t)
	newIssueJob(t, e)
	waiting, _, err := e.Store.CreateJob(t.Context(), jobstore.NewJob{Source: "github", Repo: "owner/repo", IssueNumber: 4, Title: "T", Body: "B", Agent: "default", CreatedBy: "alice", SourceKey: "github:comment:2"})
	if err != nil {
		t.Fatal(err)
	}
	claimed := time.Now().Add(time.Minute)
	// Every kind's worker reads the clock while the message send moves it.
	var now atomic.Pointer[time.Time]
	now.Store(&claimed)
	e.now = func() time.Time { return *now.Load() }
	var posted []int
	fakeForge(e).CommentFunc = func(_ context.Context, _ forge.RepoRef, number int, _ string) error {
		posted = append(posted, number)
		if len(posted) == 1 {
			// The first send runs for its whole timeout and fails.
			later := now.Load().Add(deliveryTimeout)
			now.Store(&later)
			return errors.New("timed out")
		}
		return nil
	}

	deliver(t, e)
	if !slices.Equal(posted, []int{3}) {
		t.Fatalf("posted to issues %v, want only 3: the claim on issue 4's row runs out before its send would", posted)
	}
	if row := messageRows(t, e, waiting.ID)[0]; row.DeliveredAt != nil || row.Attempts != 0 {
		t.Fatalf("row = %+v, want it untouched", row)
	}

	expired := claimed.Add(deliveryHold)
	now.Store(&expired)
	deliver(t, e)
	if !slices.Equal(posted, []int{3, 3, 4}) {
		t.Fatalf("posted to issues %v, want 3 again and then 4 once the claim ran out", posted)
	}
	if row := messageRows(t, e, waiting.ID)[0]; row.DeliveredAt == nil {
		t.Fatalf("row = %+v, want it delivered", row)
	}
}

func TestADeliveryThatFailsTwiceIsDeliveredOnTheThirdAttempt(t *testing.T) {
	e := newEngine(t)
	job := newIssueJob(t, e)
	var attempts []time.Time
	failures := []error{errors.New("down"), errors.New("still down"), nil}
	now := time.Now().Add(time.Minute)
	e.now = func() time.Time { return now }
	fakeForge(e).CommentFunc = func(context.Context, forge.RepoRef, int, string) error {
		attempts = append(attempts, now)
		failure := failures[len(attempts)-1]
		return failure
	}

	deliver(t, e)
	row := messageRows(t, e, job.ID)[0]
	if row.Attempts != 1 || row.LastError != "down" || !row.NextAttemptAt.Equal(now.Add(retryAfter(1))) || row.DeliveredAt != nil {
		t.Fatalf("after the first failure: %+v", row)
	}
	deliver(t, e)
	if len(attempts) != 1 {
		t.Fatalf("attempts = %d, want 1: the retry is not due", len(attempts))
	}

	now = row.NextAttemptAt
	deliver(t, e)
	row = messageRows(t, e, job.ID)[0]
	if row.Attempts != 2 || row.LastError != "still down" || !row.NextAttemptAt.Equal(now.Add(retryAfter(2))) || row.DeliveredAt != nil {
		t.Fatalf("after the second failure: %+v", row)
	}
	if retryAfter(2) != 2*retryAfter(1) {
		t.Fatalf("backoff did not double: %v then %v", retryAfter(1), retryAfter(2))
	}

	now = row.NextAttemptAt
	deliver(t, e)
	row = messageRows(t, e, job.ID)[0]
	if len(attempts) != 3 || row.DeliveredAt == nil || row.Attempts != 2 || row.LastError != "" {
		t.Fatalf("after the third attempt: attempts = %d, row = %+v", len(attempts), row)
	}
	now = now.Add(24 * time.Hour)
	deliver(t, e)
	if len(attempts) != 3 {
		t.Fatalf("a delivered row was sent again: %d attempts", len(attempts))
	}
}

func TestTheRetryBackoffDoublesFromASecondToAnHour(t *testing.T) {
	want := map[int]time.Duration{1: time.Second, 2: 2 * time.Second, 3: 4 * time.Second, 11: 1024 * time.Second, 12: 2048 * time.Second, 13: time.Hour, 40: time.Hour}
	for failures, wait := range want {
		if got := retryAfter(failures); got != wait {
			t.Errorf("retryAfter(%d) = %v, want %v", failures, got, wait)
		}
	}
}

func TestDeliverTruncatesLongMessages(t *testing.T) {
	e := newEngine(t)
	posts := recordPosts(e)
	job := newIssueJob(t, e)
	if _, _, err := e.Store.Apply(t.Context(), job.ID, jobs.CannotRun{Reason: strings.Repeat("é", maxPostBytes)}); err != nil {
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
			job := newIssueJob(t, e)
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
			row := messageRows(t, e, job.ID)[0]
			if row.DeliveredAt == nil || row.LastError != postErr.Error() {
				t.Fatalf("row = %+v, want it dropped with %q kept", row, postErr)
			}
			if strings.Count(log.String(), "drop message") != 1 || !strings.Contains(log.String(), job.ID) {
				t.Fatalf("log = %q, want one line that drops the message of %s", log.String(), job.ID)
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
			job := newIssueJob(t, e)
			attempts := 0
			now := time.Now()
			e.now = func() time.Time { return now }
			fakeForge(e).CommentFunc = func(context.Context, forge.RepoRef, int, string) error {
				attempts++
				return postErr
			}
			deliver(t, e)
			now = now.Add(retryAfter(1))
			deliver(t, e)
			if attempts != 2 {
				t.Fatalf("attempts = %d, want 2", attempts)
			}
			if row := messageRows(t, e, job.ID)[0]; row.DeliveredAt != nil || row.Attempts != 2 {
				t.Fatalf("transient failure was wrongly ended: %+v", row)
			}
		})
	}
}

func TestDeliverDropsMessagesForARepositoryNoForgeServes(t *testing.T) {
	e := newEngine(t)
	var log bytes.Buffer
	e.Log = &log
	posts := recordPosts(e)
	job, _, err := e.Store.CreateJob(t.Context(), jobstore.NewJob{Source: "github", Repo: "codeberg.org/owner/repo", IssueNumber: 3, Title: "Title", Body: "THE REQUEST", Agent: "default", CreatedBy: "alice", SourceKey: "github:comment:codeberg"})
	if err != nil {
		t.Fatal(err)
	}
	deliver(t, e)
	if len(*posts) != 0 || !strings.Contains(log.String(), "codeberg.org/owner/repo") {
		t.Fatalf("posts = %+v, log = %q", *posts, log.String())
	}
	if row := messageRows(t, e, job.ID)[0]; row.DeliveredAt == nil || !strings.Contains(row.LastError, "codeberg.org/owner/repo") {
		t.Fatalf("row = %+v, want it dropped", row)
	}
}
