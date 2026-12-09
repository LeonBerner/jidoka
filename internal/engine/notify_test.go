package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/ship"
)

type recordedPost struct {
	ContentType string
	Key         string
	Raw         string
	Payload     Notification
	Fields      map[string]any
}

type webhookSpy struct {
	server *httptest.Server
	mu     sync.Mutex
	posts  []recordedPost
	status int
	// onPost, when set, runs after a post is recorded and before the server answers.
	onPost func()
}

func (s *webhookSpy) setOnPost(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onPost = f
}

func newWebhookSpy(t *testing.T, status int) *webhookSpy {
	t.Helper()
	spy := &webhookSpy{status: status}
	spy.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload Notification
		var fields map[string]any
		_ = json.Unmarshal(body, &payload)
		_ = json.Unmarshal(body, &fields)
		spy.mu.Lock()
		spy.posts = append(spy.posts, recordedPost{
			ContentType: r.Header.Get("Content-Type"),
			Key:         r.Header.Get("Idempotency-Key"),
			Raw:         string(body),
			Payload:     payload,
			Fields:      fields,
		})
		code, onPost := spy.status, spy.onPost
		spy.mu.Unlock()
		if onPost != nil {
			onPost()
		}
		w.WriteHeader(code)
	}))
	t.Cleanup(spy.server.Close)
	return spy
}

func (s *webhookSpy) snapshot() []recordedPost {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]recordedPost, len(s.posts))
	copy(out, s.posts)
	return out
}

// deliver runs one pass of the outbox worker.
func deliver(t *testing.T, e *Engine) {
	t.Helper()
	deliverOn(t, e, t.Context())
}

// deliverOn runs one pass of the outbox worker on ctx.
func deliverOn(t *testing.T, e *Engine, ctx context.Context) {
	t.Helper()
	if err := e.Deliver(ctx); err != nil && ctx.Err() == nil {
		t.Fatal(err)
	}
}

// notices are the webhook messages a job's outbox holds, delivered or not, oldest first.
func notices(t *testing.T, e *Engine, jobID string) []jobstore.Notice {
	t.Helper()
	rows, err := e.Store.Deliveries(t.Context(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	var notices []jobstore.Notice
	for _, row := range rows {
		if row.Kind != jobstore.DeliverWebhook {
			continue
		}
		var notice jobstore.Notice
		if err := row.Decode(&notice); err != nil {
			t.Fatal(err)
		}
		notices = append(notices, notice)
	}
	return notices
}

func newPrivateJob(t *testing.T, e *Engine, title string) jobstore.Job {
	t.Helper()
	job, _, err := e.Store.CreateJob(t.Context(), jobstore.NewJob{
		Source:    "api",
		Repo:      "owner/repo",
		Title:     title,
		Body:      "SECRET_PROMPT_QUESTION_TEXT private_code_snippet()",
		Agent:     "default",
		CreatedBy: "alice",
		SourceKey: "key:" + t.Name() + ":" + title,
	})
	if err != nil {
		t.Fatal(err)
	}
	return job
}

func TestWebhookNotifiesOnPRReadyAndFailedWithoutPrivateOutput(t *testing.T) {
	tests := []struct {
		name       string
		pr         *forge.PR
		completion runnerv1.Completion
		wantState  jobs.State
		wantAction string
	}{
		{
			name:       "pr_ready waiting for a person",
			pr:         &forge.PR{Number: 42},
			completion: succeed(runnerv1.OutcomePRReady, "PRIVATE_AGENT_OUTPUT_SECRET"),
			wantState:  jobs.PRReady,
			wantAction: "PR ready",
		},
		{
			name:       "no_change with open PR waiting for a person",
			pr:         &forge.PR{Number: 42},
			completion: succeed(runnerv1.OutcomeNoChange, "PRIVATE_AGENT_OUTPUT_SECRET"),
			wantState:  jobs.PRReady,
			wantAction: "PR ready",
		},
		{
			name:       "failed run",
			pr:         nil,
			completion: runnerv1.Completion{State: string(runs.Failed), Error: "PRIVATE_STDERR_SECRET", Report: &runnerv1.Report{Outcome: runnerv1.OutcomeFailed, Summary: "PRIVATE_AGENT_OUTPUT_SECRET"}},
			wantState:  jobs.Failed,
			wantAction: "failed",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			spy := newWebhookSpy(t, http.StatusOK)
			e := newEngine(t)
			e.NotifyWebhook, e.PublicURL = spy.server.URL, "https://jidoka.example.com/"
			fakeForge(e).FindPRFunc = func(context.Context, forge.RepoRef, string) (*forge.PR, error) { return tc.pr, nil }

			job := newPrivateJob(t, e, "Fix flaky test")
			run := assignRun(t, e)
			if err := e.Complete(t.Context(), run.RunID, tc.completion); err != nil {
				t.Fatal(err)
			}
			deliver(t, e)

			posts := spy.snapshot()
			if len(posts) != 1 {
				t.Fatalf("posts = %d, want 1", len(posts))
			}
			post := posts[0]
			if !strings.HasPrefix(post.ContentType, "application/json") {
				t.Fatalf("Content-Type = %q", post.ContentType)
			}
			wantURL := "https://jidoka.example.com/#/jobs/" + job.ID
			got := post.Payload
			if got.JobID != job.ID || got.Title != "Fix flaky test" || got.Repo != "owner/repo" || got.State != string(tc.wantState) || got.CreatedBy != "alice" || got.URL != wantURL {
				t.Fatalf("payload = %+v", got)
			}
			for _, want := range []string{"owner/repo", tc.wantAction, "Fix flaky test", job.ID, "alice", wantURL} {
				if !strings.Contains(got.Text, want) {
					t.Fatalf("text = %q, missing %q", got.Text, want)
				}
			}
			for _, secret := range []string{"SECRET_PROMPT_QUESTION_TEXT", "private_code_snippet", "PRIVATE_AGENT_OUTPUT_SECRET", "PRIVATE_STDERR_SECRET"} {
				if strings.Contains(post.Raw, secret) {
					t.Fatalf("webhook payload leaked private text %q: %s", secret, post.Raw)
				}
			}
		})
	}
}

func TestWebhookTextEscapesSlackControlCharacters(t *testing.T) {
	spy := newWebhookSpy(t, http.StatusOK)
	e := newEngine(t)
	e.NotifyWebhook = spy.server.URL
	fakeForge(e).FindPRFunc = func(context.Context, forge.RepoRef, string) (*forge.PR, error) { return nil, nil }

	title := "<!channel> fix <https://example.com|docs> & ship"
	newPrivateJob(t, e, title)
	run := assignRun(t, e)
	if err := e.Complete(t.Context(), run.RunID, runnerv1.Completion{State: string(runs.Failed), Report: &runnerv1.Report{Outcome: runnerv1.OutcomeFailed}}); err != nil {
		t.Fatal(err)
	}
	deliver(t, e)

	posts := spy.snapshot()
	if len(posts) != 1 {
		t.Fatalf("posts = %d, want 1", len(posts))
	}
	got := posts[0].Payload
	if want := "&lt;!channel&gt; fix &lt;https://example.com|docs&gt; &amp; ship"; !strings.Contains(got.Text, want) {
		t.Fatalf("text = %q, want it to hold %q", got.Text, want)
	}
	if strings.ContainsAny(got.Text, "<>") {
		t.Fatalf("text = %q, want no unescaped < or >", got.Text)
	}
	if got.Title != title {
		t.Fatalf("title = %q, want the job's title unchanged, %q", got.Title, title)
	}
}

func TestWebhookOmitsLinkWithoutPublicURL(t *testing.T) {
	spy := newWebhookSpy(t, http.StatusOK)
	e := newEngine(t)
	e.NotifyWebhook, e.PublicURL = spy.server.URL, ""
	fakeForge(e).FindPRFunc = func(context.Context, forge.RepoRef, string) (*forge.PR, error) { return &forge.PR{Number: 42}, nil }

	job := newPrivateJob(t, e, "Add webhook")
	run := assignRun(t, e)
	if err := e.Complete(t.Context(), run.RunID, succeed(runnerv1.OutcomePRReady, "Opened")); err != nil {
		t.Fatal(err)
	}
	deliver(t, e)

	posts := spy.snapshot()
	if len(posts) != 1 {
		t.Fatalf("posts = %d, want 1", len(posts))
	}
	if _, hasURL := posts[0].Fields["url"]; hasURL {
		t.Fatalf("expected url field to be omitted without public_url, got %s", posts[0].Raw)
	}
	if strings.Contains(posts[0].Payload.Text, "http://") || strings.Contains(posts[0].Payload.Text, "https://") || strings.Contains(posts[0].Payload.Text, "#/jobs/") {
		t.Fatalf("expected no link in text without public_url, got %q", posts[0].Payload.Text)
	}
	if posts[0].Payload.JobID != job.ID || posts[0].Payload.State != string(jobs.PRReady) {
		t.Fatalf("payload = %+v", posts[0].Payload)
	}
}

func TestWebhookDoesNotNotifyForNonWaitingStates(t *testing.T) {
	t.Run("done without PR", func(t *testing.T) {
		spy := newWebhookSpy(t, http.StatusOK)
		e := newEngine(t)
		e.NotifyWebhook, e.PublicURL = spy.server.URL, "https://jidoka.example.com"
		newPrivateJob(t, e, "Nothing to change")
		run := assignRun(t, e)
		if err := e.Complete(t.Context(), run.RunID, succeed(runnerv1.OutcomeNoChange, "Nothing to do")); err != nil {
			t.Fatal(err)
		}
		deliver(t, e)
		if posts := spy.snapshot(); len(posts) != 0 {
			t.Fatalf("expected no notification for done job, got %+v", posts)
		}
	})

	t.Run("done with already-merged PR", func(t *testing.T) {
		spy := newWebhookSpy(t, http.StatusOK)
		e := newEngine(t)
		e.NotifyWebhook, e.PublicURL = spy.server.URL, "https://jidoka.example.com"
		fakeForge(e).FindPRFunc = func(context.Context, forge.RepoRef, string) (*forge.PR, error) {
			return &forge.PR{Number: 42, Merged: true}, nil
		}
		newPrivateJob(t, e, "Merged directly")
		run := assignRun(t, e)
		if err := e.Complete(t.Context(), run.RunID, succeed(runnerv1.OutcomeNoChange, "Merged")); err != nil {
			t.Fatal(err)
		}
		deliver(t, e)
		if posts := spy.snapshot(); len(posts) != 0 {
			t.Fatalf("expected no notification for merged job, got %+v", posts)
		}
	})

	t.Run("working after runner interruption", func(t *testing.T) {
		spy := newWebhookSpy(t, http.StatusOK)
		e := newEngine(t)
		e.NotifyWebhook, e.PublicURL = spy.server.URL, "https://jidoka.example.com"
		newPrivateJob(t, e, "Interrupted")
		run := assignRun(t, e)
		if err := e.Complete(t.Context(), run.RunID, runnerv1.Completion{State: string(runs.Cancelled)}); err != nil {
			t.Fatal(err)
		}
		deliver(t, e)
		if posts := spy.snapshot(); len(posts) != 0 {
			t.Fatalf("expected no notification for interrupted run, got %+v", posts)
		}
	})

	t.Run("cancelled job", func(t *testing.T) {
		spy := newWebhookSpy(t, http.StatusOK)
		e := newEngine(t)
		e.NotifyWebhook, e.PublicURL = spy.server.URL, "https://jidoka.example.com"
		job := newPrivateJob(t, e, "Cancelled")
		run := assignRun(t, e)
		if _, err := e.Store.Cancel(t.Context(), job.ID, "alice"); err != nil {
			t.Fatal(err)
		}
		if err := e.Complete(t.Context(), run.RunID, runnerv1.Completion{State: string(runs.Failed), Error: "stopped"}); err != nil {
			t.Fatal(err)
		}
		deliver(t, e)
		if posts := spy.snapshot(); len(posts) != 0 {
			t.Fatalf("expected no notification for cancelled job, got %+v", posts)
		}
	})

	t.Run("pr_ready flipped back to working by new input", func(t *testing.T) {
		spy := newWebhookSpy(t, http.StatusOK)
		e := newEngine(t)
		e.NotifyWebhook, e.PublicURL = spy.server.URL, "https://jidoka.example.com"
		fakeForge(e).FindPRFunc = func(context.Context, forge.RepoRef, string) (*forge.PR, error) { return &forge.PR{Number: 42}, nil }
		job := newPrivateJob(t, e, "Follow-up arrived")
		run := assignRun(t, e)
		if _, _, err := e.Store.AddInput(t.Context(), job.ID, jobstore.Input{Kind: jobstore.EntryComment, Author: "alice", Body: "One more thing"}); err != nil {
			t.Fatal(err)
		}
		if err := e.Complete(t.Context(), run.RunID, succeed(runnerv1.OutcomePRReady, "Opened")); err != nil {
			t.Fatal(err)
		}
		deliver(t, e)
		if posts := spy.snapshot(); len(posts) != 0 {
			t.Fatalf("expected no notification when new input returned job to working, got %+v", posts)
		}
	})
}

func TestWebhookForHandedOverPullRequest(t *testing.T) {
	t.Run("auto-merged PR never notifies", func(t *testing.T) {
		spy := newWebhookSpy(t, http.StatusOK)
		e, pull, _ := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted})
		e.NotifyWebhook, e.PublicURL = spy.server.URL, "https://jidoka.example.com"

		// Pending check: no notification.
		checkPRs(t, e)
		deliver(t, e)
		if posts := spy.snapshot(); len(posts) != 0 {
			t.Fatalf("notified while check pending: %+v", posts)
		}

		// Passing check merges automatically: no notification.
		pull.Checks = []forge.Check{{Name: "test", State: forge.CheckPass}}
		checkPRs(t, e)
		deliver(t, e)
		if posts := spy.snapshot(); len(posts) != 0 {
			t.Fatalf("notified after auto-merge: %+v", posts)
		}
	})

	t.Run("left open for a person notifies once as pr_ready", func(t *testing.T) {
		spy := newWebhookSpy(t, http.StatusOK)
		e := newEngine(t)
		e.NotifyWebhook, e.PublicURL = spy.server.URL, "https://jidoka.example.com"
		e.AutoMerge = false
		withPR(e)
		pull := &forgetest.Pull{
			PR:     forge.PullRequest{Number: 42, URL: "https://github.com/owner/repo/pull/42", State: forge.PROpen, MergeState: forge.MergeReady, HeadSHA: "sha1"},
			Checks: []forge.Check{{Name: "test", State: forge.CheckPending}},
		}
		fakeForge(e).SetPull("owner/repo", pull)
		job := newPrivateJob(t, e, "Review me")
		run := assignRun(t, e)
		completion := succeed(runnerv1.OutcomeNoChange, "Waiting on checks")
		completion.Ship = &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha1"}
		if err := e.Complete(t.Context(), run.RunID, completion); err != nil {
			t.Fatal(err)
		}
		deliver(t, e)
		if posts := spy.snapshot(); len(posts) != 0 {
			t.Fatalf("notified before checks finished: %+v", posts)
		}

		pull.Checks = []forge.Check{{Name: "test", State: forge.CheckPass}}
		checkPRs(t, e)
		deliver(t, e)
		posts := spy.snapshot()
		if len(posts) != 1 || posts[0].Payload.JobID != job.ID || posts[0].Payload.State != string(jobs.PRReady) {
			t.Fatalf("posts = %+v", posts)
		}

		// Subsequent PR checks do not notify again.
		checkPRs(t, e)
		deliver(t, e)
		if len(spy.snapshot()) != 1 {
			t.Fatalf("notified more than once: %d", len(spy.snapshot()))
		}
	})

	t.Run("failed check notifies once as failed", func(t *testing.T) {
		spy := newWebhookSpy(t, http.StatusOK)
		e, pull, job := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted})
		e.NotifyWebhook, e.PublicURL = spy.server.URL, "https://jidoka.example.com"

		pull.Checks = []forge.Check{{Name: "test", State: forge.CheckFail, Link: "https://ci.example.test/secret"}}
		checkPRs(t, e)
		deliver(t, e)
		posts := spy.snapshot()
		if len(posts) != 1 || posts[0].Payload.JobID != job.ID || posts[0].Payload.State != string(jobs.Failed) {
			t.Fatalf("posts = %+v", posts)
		}
		if strings.Contains(posts[0].Raw, "ci.example.test/secret") {
			t.Fatalf("leaked check failure message: %s", posts[0].Raw)
		}
	})
}

func TestWebhookNotifiesOnEngineFailurePaths(t *testing.T) {
	t.Run("missing pipeline when its run is queued", func(t *testing.T) {
		spy := newWebhookSpy(t, http.StatusOK)
		e := newEngine(t)
		e.NotifyWebhook, e.PublicURL = spy.server.URL, ""
		job := newPrivateJob(t, e, "Missing pipeline")
		delete(e.Factory.Pipelines, "default")
		queueRuns(t, e)
		deliver(t, e)
		posts := spy.snapshot()
		if len(posts) != 1 || posts[0].Payload.JobID != job.ID || posts[0].Payload.State != string(jobs.Failed) {
			t.Fatalf("posts = %+v", posts)
		}
	})

	t.Run("lost runner retries used up", func(t *testing.T) {
		spy := newWebhookSpy(t, http.StatusOK)
		e := newEngine(t)
		e.NotifyWebhook, e.PublicURL = spy.server.URL, ""
		job := newPrivateJob(t, e, "Lost runner")
		for range 2 {
			loseRunner(t, e, assignRun(t, e))
			later(e, time.Minute)
		}
		deliver(t, e)
		if len(spy.snapshot()) != 0 {
			t.Fatalf("notified before the retries were used up")
		}
		loseRunner(t, e, assignRun(t, e))
		deliver(t, e)
		posts := spy.snapshot()
		if len(posts) != 1 || posts[0].Payload.JobID != job.ID || posts[0].Payload.State != string(jobs.Failed) {
			t.Fatalf("posts = %+v", posts)
		}
	})

	t.Run("GitHub token error in Assign", func(t *testing.T) {
		spy := newWebhookSpy(t, http.StatusOK)
		e := newEngine(t)
		e.NotifyWebhook, e.PublicURL = spy.server.URL, ""
		fakeForge(e).StepTokenFunc = func(context.Context, forge.RepoRef) (string, error) {
			return "", errors.New("app not installed")
		}
		job := newPrivateJob(t, e, "Token failure")
		queueRuns(t, e)
		if run, err := e.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{"steps"}}); err != nil || run != nil {
			t.Fatalf("run = %v, err = %v", run, err)
		}
		deliver(t, e)
		posts := spy.snapshot()
		if len(posts) != 1 || posts[0].Payload.JobID != job.ID || posts[0].Payload.State != string(jobs.Failed) {
			t.Fatalf("posts = %+v", posts)
		}
	})
}

func TestAFailingWebhookIsLoggedAndRetriedAndNeverFailsTheJob(t *testing.T) {
	t.Run("a non-2xx status is logged, kept and tried again", func(t *testing.T) {
		spy := newWebhookSpy(t, http.StatusInternalServerError)
		var log bytes.Buffer
		e := newEngine(t)
		e.NotifyWebhook, e.PublicURL, e.Log = spy.server.URL+"/services/T000/SECRET_TOKEN", "https://jidoka.example.com", &log
		clock := time.Now().Add(time.Minute)
		e.now = func() time.Time { return clock }
		job := newPrivateJob(t, e, "Failing webhook")
		run := assignRun(t, e)
		if err := e.Complete(t.Context(), run.RunID, runnerv1.Completion{State: string(runs.Failed), Error: "exit 1"}); err != nil {
			t.Fatalf("Complete failed because of webhook: %v", err)
		}
		deliver(t, e)
		if got := state(t, e, job.ID); got != jobs.Failed {
			t.Fatalf("state = %s, want failed", got)
		}
		if posts := spy.snapshot(); len(posts) != 1 {
			t.Fatalf("posts = %d, want 1", len(posts))
		}
		logged := log.String()
		if !strings.Contains(logged, job.ID) || !strings.Contains(logged, "500") {
			t.Fatalf("log = %q", logged)
		}
		row := webhookRow(t, e, job.ID)
		if row.Attempts != 1 || !strings.Contains(row.LastError, "500") || row.DeliveredAt != nil {
			t.Fatalf("row = %+v", row)
		}

		// Not due yet, so another pass posts nothing. Once due, it posts again.
		deliver(t, e)
		if posts := spy.snapshot(); len(posts) != 1 {
			t.Fatalf("posts = %d before the retry is due, want 1", len(posts))
		}
		clock = clock.Add(retryAfter(1))
		deliver(t, e)
		if posts := spy.snapshot(); len(posts) != 2 || posts[0].Key != posts[1].Key || posts[0].Key != row.Key {
			t.Fatalf("posts = %+v, want the same Idempotency-Key %q twice", posts, row.Key)
		}
		if strings.Contains(logged+log.String()+webhookRow(t, e, job.ID).LastError, "SECRET_TOKEN") {
			t.Fatalf("webhook secret leaked: %q", log.String())
		}
	})

	t.Run("an unreachable webhook is logged and kept with a redacted URL and does not fail the job", func(t *testing.T) {
		closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		webhookURL := closed.URL + "/services/T000/SECRET_TOKEN"
		closed.Close()

		var log bytes.Buffer
		e := newEngine(t)
		e.NotifyWebhook, e.Log = webhookURL, &log
		fakeForge(e).FindPRFunc = func(context.Context, forge.RepoRef, string) (*forge.PR, error) { return &forge.PR{Number: 9}, nil }
		job := newPrivateJob(t, e, "Unreachable webhook")
		run := assignRun(t, e)
		if err := e.Complete(t.Context(), run.RunID, succeed(runnerv1.OutcomePRReady, "Opened")); err != nil {
			t.Fatalf("Complete failed because of unreachable webhook: %v", err)
		}
		deliver(t, e)
		if got := state(t, e, job.ID); got != jobs.PRReady {
			t.Fatalf("state = %s, want pr_ready", got)
		}
		logged := log.String()
		if !strings.Contains(logged, job.ID) {
			t.Fatalf("log = %q", logged)
		}
		if row := webhookRow(t, e, job.ID); row.LastError == "" || strings.Contains(row.LastError, "SECRET_TOKEN") {
			t.Fatalf("row = %+v", row)
		}
		if strings.Contains(logged, "SECRET_TOKEN") {
			t.Fatalf("log leaked webhook secret: %q", logged)
		}
	})

	t.Run("a slow webhook never blocks Complete", func(t *testing.T) {
		release := make(chan struct{})
		var releaseOnce sync.Once
		unblock := func() { releaseOnce.Do(func() { close(release) }) }
		var received atomic.Int32
		slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			received.Add(1)
			<-release
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(func() {
			unblock()
			slow.Close()
		})

		e := newEngine(t)
		e.NotifyWebhook = slow.URL
		newPrivateJob(t, e, "Slow webhook")
		run := assignRun(t, e)

		done := make(chan error, 1)
		go func() {
			done <- e.Complete(t.Context(), run.RunID, runnerv1.Completion{State: string(runs.Failed), Error: "exit 1"})
		}()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Complete blocked on slow webhook")
		}
		if received.Load() != 0 {
			t.Fatalf("Complete posted %d messages itself", received.Load())
		}
		unblock()
		deliver(t, e)
		if received.Load() != 1 {
			t.Fatalf("received = %d, want 1", received.Load())
		}
	})
}

// webhookRow is a job's only webhook row of the outbox.
func webhookRow(t *testing.T, e *Engine, jobID string) jobstore.Delivery {
	t.Helper()
	rows, err := e.Store.Deliveries(t.Context(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	var found []jobstore.Delivery
	for _, row := range rows {
		if row.Kind == jobstore.DeliverWebhook {
			found = append(found, row)
		}
	}
	if len(found) != 1 {
		t.Fatalf("webhook rows = %+v", found)
	}
	return found[0]
}

func TestWithoutAWebhookTheRowIsDeliveredAsANoOp(t *testing.T) {
	e := newEngine(t)
	fakeForge(e).FindPRFunc = func(context.Context, forge.RepoRef, string) (*forge.PR, error) { return &forge.PR{Number: 12}, nil }

	prJob := newPrivateJob(t, e, "PR without webhook")
	run := assignRun(t, e)
	if err := e.Complete(t.Context(), run.RunID, succeed(runnerv1.OutcomePRReady, "Opened")); err != nil {
		t.Fatal(err)
	}
	if got := state(t, e, prJob.ID); got != jobs.PRReady {
		t.Fatalf("state = %s, want pr_ready", got)
	}

	failJob := newPrivateJob(t, e, "Fail without webhook")
	run = assignRun(t, e)
	if err := e.Complete(t.Context(), run.RunID, runnerv1.Completion{State: string(runs.Failed), Error: "exit 1"}); err != nil {
		t.Fatal(err)
	}
	if got := state(t, e, failJob.ID); got != jobs.Failed {
		t.Fatalf("state = %s, want failed", got)
	}
	deliver(t, e)
	for _, id := range []string{prJob.ID, failJob.ID} {
		if row := webhookRow(t, e, id); row.DeliveredAt == nil || row.Attempts != 0 || row.LastError != "" {
			t.Fatalf("row = %+v, want delivered with no attempt failed", row)
		}
	}
}

func TestWebhookNotifiesOnWaitingGateWithoutDetails(t *testing.T) {
	gateFactory := func() *factory.Factory {
		return &factory.Factory{
			Pipelines: map[string]factory.Pipeline{
				"default": {
					Name: "default",
					Steps: []runnerv1.Step{
						{Name: "checkout", Run: "true"},
						{Name: "smoke", Run: "true"},
						{Name: "approve-prod", Gate: &runnerv1.Gate{Message: "Promote to production?", Details: "smoke.md"}},
						{Name: "deploy", Run: "true"},
					},
				},
			},
			Files: map[string]string{},
		}
	}

	t.Run("waiting gate notifies with static message and URL, never gate details", func(t *testing.T) {
		spy := newWebhookSpy(t, http.StatusOK)
		e := newEngine(t)
		e.Factory = gateFactory()
		e.NotifyWebhook, e.PublicURL = spy.server.URL, "https://jidoka.example.com/"

		job := newPrivateJob(t, e, "Deploy release v2")
		run := assignRun(t, e)
		err := e.Complete(t.Context(), run.RunID, runnerv1.Completion{
			State:       string(runs.Waiting),
			GateStep:    "approve-prod",
			GateDetails: "PRIVATE_SMOKE_TEST_OUTPUT_DO_NOT_LEAK\ntoken=ghs_secret123",
			Checkpoint:  &runnerv1.Checkpoint{FailedStep: "approve-prod", HeadSHA: "abc", Patch: []byte("p")},
		})
		if err != nil {
			t.Fatal(err)
		}
		deliver(t, e)

		posts := spy.snapshot()
		if len(posts) != 1 {
			t.Fatalf("posts = %d, want 1", len(posts))
		}
		post := posts[0]
		wantURL := "https://jidoka.example.com/#/jobs/" + job.ID
		got := post.Payload
		if got.JobID != job.ID || got.Title != "Deploy release v2" || got.Repo != "owner/repo" || got.State != string(jobs.Waiting) || got.CreatedBy != "alice" || got.URL != wantURL {
			t.Fatalf("payload = %+v", got)
		}
		for _, want := range []string{"owner/repo", "waiting for approval", "Deploy release v2", "Promote to production?", job.ID, "alice", wantURL} {
			if !strings.Contains(got.Text, want) {
				t.Fatalf("text = %q, missing %q", got.Text, want)
			}
		}
		for _, secret := range []string{"PRIVATE_SMOKE_TEST_OUTPUT_DO_NOT_LEAK", "ghs_secret123", "SECRET_PROMPT_QUESTION_TEXT", "private_code_snippet"} {
			if strings.Contains(post.Raw, secret) {
				t.Fatalf("webhook payload leaked private text %q: %s", secret, post.Raw)
			}
		}

		// Approving and finishing done does not send another webhook notification.
		if _, err := e.Store.ApproveGate(t.Context(), job.ID, "alice", "ship it", "deploy"); err != nil {
			t.Fatal(err)
		}
		run2 := assignRun(t, e)
		if err := e.Complete(t.Context(), run2.RunID, succeed(runnerv1.OutcomeNoChange, "Deployed")); err != nil {
			t.Fatal(err)
		}
		deliver(t, e)
		if len(spy.snapshot()) != 1 {
			t.Fatalf("expected still 1 notification after approve+done, got %d", len(spy.snapshot()))
		}
	})

	t.Run("waiting gate without public_url omits link but keeps static message and omits details", func(t *testing.T) {
		spy := newWebhookSpy(t, http.StatusOK)
		e := newEngine(t)
		e.Factory = gateFactory()
		e.NotifyWebhook, e.PublicURL = spy.server.URL, ""

		job := newPrivateJob(t, e, "Deploy staging")
		run := assignRun(t, e)
		err := e.Complete(t.Context(), run.RunID, runnerv1.Completion{
			State:       string(runs.Waiting),
			GateStep:    "approve-prod",
			GateDetails: "SECRET_STAGING_DETAILS",
			Checkpoint:  &runnerv1.Checkpoint{FailedStep: "approve-prod", HeadSHA: "abc", Patch: []byte("p")},
		})
		if err != nil {
			t.Fatal(err)
		}
		deliver(t, e)

		posts := spy.snapshot()
		if len(posts) != 1 {
			t.Fatalf("posts = %d, want 1", len(posts))
		}
		if _, hasURL := posts[0].Fields["url"]; hasURL {
			t.Fatalf("expected url omitted without public_url: %s", posts[0].Raw)
		}
		if !strings.Contains(posts[0].Payload.Text, "Promote to production?") {
			t.Fatalf("text = %q, missing static gate message", posts[0].Payload.Text)
		}
		if strings.Contains(posts[0].Payload.Text, "#/jobs/") || strings.Contains(posts[0].Raw, "SECRET_STAGING_DETAILS") {
			t.Fatalf("unexpected url or leaked details in %s", posts[0].Raw)
		}
		if posts[0].Payload.JobID != job.ID || posts[0].Payload.State != string(jobs.Waiting) {
			t.Fatalf("payload = %+v", posts[0].Payload)
		}
	})
}
