package engine

import (
	"context"
	"errors"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/forge"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

func newIssueJob(t *testing.T, e *Engine) jobstore.Job {
	t.Helper()
	job, _, err := e.Store.CreateJob(t.Context(), jobstore.NewJob{Source: "github", Repo: "owner/repo", IssueNumber: 3, Title: "Title", Body: "THE REQUEST", Agent: "default", CreatedBy: "alice", SourceKey: "github:comment:1"})
	if err != nil {
		t.Fatal(err)
	}
	return job
}

func withPR(e *Engine) {
	fakeForge(e).FindPRFunc = func(context.Context, forge.RepoRef, string) (*forge.PR, error) { return &forge.PR{Number: 42}, nil }
}

// prReady runs a job to pr_ready.
func prReady(t *testing.T, e *Engine, job jobstore.Job) {
	t.Helper()
	request := assignRun(t, e)
	if err := e.Complete(t.Context(), request.RunID, succeed("pr_ready", "Opened")); err != nil {
		t.Fatal(err)
	}
	if got := state(t, e, job.ID); got != jobs.PRReady {
		t.Fatalf("state = %s", got)
	}
}

func messages(t *testing.T, e *Engine, id string) []string {
	t.Helper()
	entries, err := e.Store.Entries(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	bodies := []string{}
	for _, entry := range entries {
		if entry.Kind == jobstore.EntryMessage {
			bodies = append(bodies, entry.Body)
		}
	}
	return bodies
}

func TestFirstPRPostsTheLinkOnce(t *testing.T) {
	e := newEngine(t)
	withPR(e)
	job := newIssueJob(t, e)
	prReady(t, e, job)
	if _, _, err := e.Store.AddInput(t.Context(), job.ID, jobstore.Input{Kind: jobstore.EntryComment, Author: "alice", Body: "Change it", SourceKey: "c2"}); err != nil {
		t.Fatal(err)
	}
	prReady(t, e, job)
	all := messages(t, e, job.ID)
	if len(all) != 2 || all[1] != "Opened a PR: https://github.com/owner/repo/pull/42" {
		t.Fatalf("messages = %q", all)
	}
}

func TestFirstPRWithNoIssuePostsNoLink(t *testing.T) {
	e := newEngine(t)
	withPR(e)
	job := newJob(t, e, "api")
	prReady(t, e, job)
	if all := messages(t, e, job.ID); len(all) != 0 {
		t.Fatalf("messages = %q", all)
	}
}

func TestInputDuringRunStartsTheNextRunAtOnce(t *testing.T) {
	e := newEngine(t)
	withPR(e)
	job := newJob(t, e, "api")
	request := assignRun(t, e)
	if _, _, err := e.Store.AddInput(t.Context(), job.ID, jobstore.Input{Kind: jobstore.EntryComment, Author: "alice", Body: "Also this", SourceKey: "c"}); err != nil {
		t.Fatal(err)
	}
	if err := e.Complete(t.Context(), request.RunID, succeed("pr_ready", "Opened")); err != nil {
		t.Fatal(err)
	}
	if got := state(t, e, job.ID); got != jobs.Working {
		t.Fatalf("state = %s", got)
	}
	if next := assignRun(t, e); !strings.Contains(prompt(t, next), "Also this") {
		t.Fatalf("prompt = %s", prompt(t, next))
	}
}

func TestCancelFromEveryActiveStateStopsWorkAndKeepsThePR(t *testing.T) {
	for name, setup := range map[string]func(*testing.T, *Engine, jobstore.Job) string{
		"working": func(t *testing.T, e *Engine, _ jobstore.Job) string { return assignRun(t, e).RunID },
		"pr ready": func(t *testing.T, e *Engine, job jobstore.Job) string {
			prReady(t, e, job)
			return ""
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEngine(t)
			withPR(e)
			job := newJob(t, e, "api")
			running := setup(t, e, job)
			if _, err := e.Store.Cancel(t.Context(), job.ID, "alice"); err != nil {
				t.Fatal(err)
			}
			got, _ := e.Store.Job(t.Context(), job.ID)
			if got.State != jobs.Cancelled || lastMessage(t, e, job.ID) != "Cancelled by alice" {
				t.Fatalf("ticket = %+v, message = %q", got, lastMessage(t, e, job.ID))
			}
			if running != "" {
				if cancel, err := e.Heartbeat(t.Context(), running); err != nil || !cancel {
					t.Fatalf("cancel = %v, err = %v", cancel, err)
				}
			}
			if _, err := e.Store.Cancel(t.Context(), job.ID, "alice"); !errors.Is(err, jobs.ErrEnded) {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestEndedJobIgnoresEveryEvent(t *testing.T) {
	e := newEngine(t)
	withPR(e)
	job := newJob(t, e, "api")
	prReady(t, e, job)
	if _, err := e.Store.Cancel(t.Context(), job.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	before := len(messages(t, e, job.ID))
	if _, added, err := e.Store.AddInput(t.Context(), job.ID, jobstore.Input{Kind: jobstore.EntryComment, Author: "alice", Body: "Hello"}); err != nil || added {
		t.Fatalf("added = %v, err = %v", added, err)
	}
	got, _ := e.Store.Job(t.Context(), job.ID)
	if got.State != jobs.Cancelled || got.MergedAt != nil || len(messages(t, e, job.ID)) != before {
		t.Fatalf("ticket = %+v", got)
	}
}
