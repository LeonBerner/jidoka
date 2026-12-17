package engine

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/orchestrator"
	"github.com/LeonBerner/jidoka/internal/runs"
	"github.com/LeonBerner/jidoka/internal/ship"
)

// fakeAccess lets everyone write until a test sets answer, and keeps what it
// was asked.
type fakeAccess struct {
	answer error
	asked  []access.Request
	// credits are how the forge names people, and creditErr why it does not say.
	credits   map[jobs.ActsFor]forge.Identity
	creditErr error
	// reads, when set, are the only other repositories anyone may read.
	reads []string
}

func (f *fakeAccess) ReadFor(_ context.Context, _ jobs.ActsFor, repos []string) ([]string, error) {
	if f.reads == nil {
		return repos, nil
	}
	var may []string
	for _, repo := range repos {
		if slices.Contains(f.reads, repo) {
			may = append(may, repo)
		}
	}
	return may, nil
}

func (f *fakeAccess) Credit(_ context.Context, actsFor jobs.ActsFor, _ string) (forge.Identity, error) {
	return f.credits[actsFor], f.creditErr
}

func (f *fakeAccess) Check(_ context.Context, request access.Request) error {
	f.asked = append(f.asked, request)
	return f.answer
}

var (
	mayNotWrite = &access.Refusal{Request: access.Request{Action: "go on with a job", Repo: "owner/repo"}, Reason: "alice may only read it"}
	noAnswer    = &access.Refusal{Request: access.Request{Action: "go on with a job", Repo: "owner/repo"}, Reason: "GitHub did not say", Transient: true}
)

var alice = jobs.ActsForUser("u-alice")

// guarded gives e an Access, and a job that acts for alice.
func guarded(t *testing.T, e *Engine) (*fakeAccess, jobstore.Job) {
	t.Helper()
	may := &fakeAccess{}
	e.Access = may
	return may, newJob(t, e, jobstore.NewJob{ActsFor: alice})
}

// A signal is recorded only when whoever sends it may write, and it is they the
// forge is asked about, not whoever started the job.
func TestASignalIsRefusedForWhoMayNotWrite(t *testing.T) {
	bob := jobs.ActsForUser("u-bob")
	for _, signal := range []orchestrator.Signal{
		orchestrator.ApproveGate{By: "bob", ActsFor: bob},
		orchestrator.DenyGate{By: "bob", ActsFor: bob},
		orchestrator.Rerun{By: "bob", ActsFor: bob},
		orchestrator.Rerun{By: "bob", ActsFor: bob, FromStep: "work"},
		orchestrator.Rerun{By: "bob", ActsFor: bob, FromStep: "work", AllowHeldPush: true},
		orchestrator.Reply{By: "bob", ActsFor: bob, Comments: []jobs.Comment{{Body: "again"}}},
	} {
		for _, refusal := range []error{mayNotWrite, noAnswer} {
			e := newEngine(t)
			may, job := guarded(t, e)
			may.answer = refusal
			if _, err := e.Signal(t.Context(), job.ID, signal); !errors.Is(err, refusal) {
				t.Errorf("%T: err = %v, want %v", signal, err, refusal)
			}
			if len(may.asked) != 1 || may.asked[0].ActsFor != bob || may.asked[0].Repo != "owner/repo" || may.asked[0].Target != job.ID {
				t.Errorf("%T asked %+v, want about bob", signal, may.asked)
			}
			if events, err := e.Store.Events(t.Context(), job.ID); err != nil || len(events) != 1 {
				t.Errorf("%T: events = %+v, %v; want only the job's start", signal, events, err)
			}
		}
	}
}

// A job whose starter lost write access while it waited starts no run. Neither
// does one the forge gives no answer about.
func TestARunDoesNotStartForWhoMayNoLongerWrite(t *testing.T) {
	for _, refusal := range []*access.Refusal{mayNotWrite, noAnswer} {
		e := newEngine(t)
		may, job := guarded(t, e)
		queueRuns(t, e)
		may.answer = refusal
		if run := assign(t, e); run != nil {
			t.Fatalf("a runner was given %+v though %s", run, refusal.Reason)
		}
		if got := state(t, e, job.ID); got != jobs.Failed {
			t.Fatalf("job = %s, want failed", got)
		}
		if said := lastMessage(t, e, job.ID); !strings.Contains(said, refusal.Reason) {
			t.Fatalf("the job says %q, want why", said)
		}
	}
}

// A runner asks for a token before each step, and gets an answer only while
// whoever the job acts for may write. A refusal ends the run, and no answer
// leaves it for the runner to ask again.
func TestARunTokenIsRefusedForWhoMayNoLongerWrite(t *testing.T) {
	for _, test := range []struct {
		refusal *access.Refusal
		want    jobs.State
	}{{mayNotWrite, jobs.Failed}, {noAnswer, jobs.Working}} {
		e := newEngine(t)
		may, job := guarded(t, e)
		run := assignRun(t, e)
		may.answer = test.refusal
		if token, err := e.RunToken(t.Context(), run.RunID); token.Token != "" || !errors.Is(err, test.refusal) {
			t.Fatalf("token = %q, err = %v, want %v", token, err, test.refusal)
		}
		if got := state(t, e, job.ID); got != test.want {
			t.Fatalf("job = %s after %q, want %s", got, test.refusal.Reason, test.want)
		}
	}
	// Without a GitHub App there is no token to give, and the check comes first.
	e := newEngine(t)
	may, _ := guarded(t, e)
	run := assignRun(t, e)
	if _, err := e.RunToken(t.Context(), run.RunID); !errors.Is(err, ErrNoGitHubApp) {
		t.Fatalf("err = %v, want no GitHub App", err)
	}
	may.answer = mayNotWrite
	if _, err := e.RunToken(t.Context(), run.RunID); !errors.Is(err, mayNotWrite) {
		t.Fatalf("err = %v, want the refusal", err)
	}
}

// A heartbeat stops a run whose job acts for someone who may no longer write,
// whatever its runner asks for. No answer from the forge stops nothing.
func TestAHeartbeatStopsARunOfWhoMayNoLongerWrite(t *testing.T) {
	e := newEngine(t)
	may, job := guarded(t, e)
	run := assignRun(t, e)
	for _, test := range []struct {
		answer error
		stop   bool
		want   jobs.State
	}{{nil, false, jobs.Working}, {noAnswer, false, jobs.Working}, {mayNotWrite, true, jobs.Failed}} {
		may.answer = test.answer
		stop, err := e.Heartbeat(t.Context(), run.RunID)
		if err != nil || stop != test.stop || state(t, e, job.ID) != test.want {
			t.Fatalf("heartbeat with %v = %v, %v, job %s; want %v, job %s", test.answer, stop, err, state(t, e, job.ID), test.stop, test.want)
		}
	}
}

// Jidoka merges a pull request it was handed only while whoever the job acts
// for may write. It asks again when the forge gives no answer, and leaves the
// pull request open when the answer is no.
func TestJidokaMergesOnlyForWhoMayStillWrite(t *testing.T) {
	for _, test := range []struct {
		name            string
		answer, advance error
		merged          bool
		said            string
	}{
		{"may write", nil, nil, true, ""},
		{"may not", mayNotWrite, nil, false, "alice may only read it"},
		{"no answer", noAnswer, noAnswer, false, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := newMergingEngine(t)
			e.AutoMerges = autoMerging(true)
			pull := judgedPull(e)
			may, job := guarded(t, e)
			opened(t, e, assignRun(t, e))
			gate := assignRun(t, e)
			completion := succeed(runnerv1.OutcomeNoChange, "Merges once its checks pass.")
			completion.Ship = &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha1"}
			complete(t, e, gate.RunID, completion)
			may.answer = test.answer
			if _, err := e.Advance(t.Context(), job.ID); !errors.Is(err, test.advance) {
				t.Fatalf("advance: %v, want %v", err, test.advance)
			}
			if merged := len(pull.Merged) == 1; merged != test.merged {
				t.Fatalf("merged = %v", pull.Merged)
			}
			if said := lastMessage(t, e, job.ID); !strings.Contains(said, test.said) {
				t.Fatalf("the job says %q, want %q", said, test.said)
			}
			if test.answer == noAnswer {
				if got := jobOf(t, e, job.ID); got.Shipping == "" {
					t.Fatalf("job = %+v, want it still waiting to merge", got)
				}
				may.answer = nil
				e.now = func() time.Time { return time.Now().Add(time.Hour) }
				advance(t, e, job.ID)
				if len(pull.Merged) != 1 {
					t.Fatal("the pull request did not merge once the forge answered")
				}
			}
		})
	}
}

// An approval covers the commit the job's branch had when it was given. A push
// after it cancels it, and so does a forge that cannot say there was none.
func TestAnApprovalCoversOnlyTheHeadItWasGivenFor(t *testing.T) {
	const branch = "before"
	for _, test := range []struct {
		name  string
		after func(*forgetest.Forge, string)
		said  string
	}{
		{"nothing pushed", func(*forgetest.Forge, string) {}, ""},
		{"a push", func(f *forgetest.Forge, name string) {
			f.SetCommit("owner/repo", "after", nil)
			f.SetBranch("owner/repo", name, "after")
		}, "Commits were pushed to"},
		{"no answer", func(f *forgetest.Forge, _ string) {
			f.BlobsFunc = func(context.Context, forge.RepoRef, string, []string) (string, map[string]string, error) {
				return "", nil, forge.Classify(forge.Transient, errors.New("HTTP 502"))
			}
		}, "could not check the approval of the gate"},
	} {
		t.Run(test.name, func(t *testing.T) {
			e, job := waitingForApproval(t)
			fake := fakeForge(e)
			fake.SetCommit("owner/repo", branch, nil)
			fake.SetBranch("owner/repo", job.Branch(), branch)
			if _, err := e.Signal(t.Context(), job.ID, orchestrator.ApproveGate{By: "bob", ActsFor: jobs.ActsForUser("u-bob"), NextStep: "implement"}); err != nil {
				t.Fatal(err)
			}
			queueRuns(t, e)
			test.after(fake, job.Branch())
			run := assign(t, e)
			if test.said == "" {
				if run == nil || run.ResumeFromStep != "implement" {
					t.Fatalf("run = %+v, want it to go on from implement", run)
				}
				return
			}
			if run != nil || state(t, e, job.ID) != jobs.Failed || !strings.Contains(lastMessage(t, e, job.ID), test.said) {
				t.Fatalf("run = %+v, job %s says %q, want it refused with %q", run, state(t, e, job.ID), lastMessage(t, e, job.ID), test.said)
			}
		})
	}
}

// A gate is not approved while the forge cannot say what the approval covers.
func TestAGateIsNotApprovedForAHeadNobodyCanRead(t *testing.T) {
	e, job := waitingForApproval(t)
	fakeForge(e).BlobsFunc = func(context.Context, forge.RepoRef, string, []string) (string, map[string]string, error) {
		return "", nil, forge.Classify(forge.Transient, errors.New("HTTP 502"))
	}
	_, err := e.Signal(t.Context(), job.ID, orchestrator.ApproveGate{By: "bob", NextStep: "implement"})
	var unread *BranchUnreadError
	if !errors.As(err, &unread) || state(t, e, job.ID) != jobs.Waiting {
		t.Fatalf("err = %v, job %s, want it still waiting", err, state(t, e, job.ID))
	}
}

// waitingForApproval is a job waiting at the gate approve-spec, before implement.
func waitingForApproval(t *testing.T) (*Engine, jobstore.Job) {
	t.Helper()
	e := newEngine(t)
	withPR(e)
	e.Factory.Pipelines["default"] = factory.Pipeline{Name: "default", Timeout: time.Hour, Steps: []runnerv1.Step{
		{Name: "checkout", Run: "true"},
		{Name: "approve-spec", Gate: &runnerv1.Gate{Message: "Build this?", TimeoutMillis: time.Hour.Milliseconds()}},
		{Name: "implement", Run: "true"},
	}}
	job := newJob(t, e, jobstore.NewJob{ActsFor: alice})
	run := assignRun(t, e)
	complete(t, e, run.RunID, runnerv1.Completion{
		State: string(runs.Waiting), GateStep: "approve-spec",
		Checkpoint: &runnerv1.Checkpoint{FailedStep: "approve-spec", HeadSHA: strings.Repeat("2", 40), BaseRef: "origin/HEAD", BaseSHA: strings.Repeat("1", 40)},
	})
	if got := state(t, e, job.ID); got != jobs.Waiting {
		t.Fatalf("job = %s, want it waiting", got)
	}
	return e, job
}

// A child job acts for whoever its parent acts for, whom the forge is asked
// about as each child starts. A refusal that will not change is delivered as
// one, and any other is tried again.
func TestAChildJobStartsAsItsParentsStarter(t *testing.T) {
	for _, test := range []struct {
		name     string
		answer   error
		children int
		attempts int
	}{
		{"may write", nil, 1, 1},
		{"may not", mayNotWrite, 0, 1},
		{"no answer", noAnswer, 0, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := newEngine(t)
			e.Factory.Pipelines["default"] = factory.Pipeline{Name: "default", Steps: []runnerv1.Step{
				{Name: "work", Run: "true"}, {Name: "next", Trigger: &runnerv1.Trigger{Pipeline: "default"}},
			}}
			now := time.Now()
			e.now = func() time.Time { return now }
			e.Store.SetClock(e.now)
			may, job := guarded(t, e)
			attempts := 0
			e.Trigger = func(ctx context.Context, request TriggerRequest) (jobstore.Job, bool, error) {
				attempts++
				return e.Start(ctx, jobstore.NewJob{
					Source: jobstore.OriginTrigger, Origin: jobstore.OriginTrigger, Repo: request.Repo, Title: "Child", Body: "B", Agent: "default",
					CreatedBy: "alice", SourceKey: request.Key, ParentJobID: request.ParentJobID, ActsFor: request.ActsFor,
				})
			}
			run := assignRun(t, e)
			completion := succeed(runnerv1.OutcomeNoChange, "Done.")
			completion.Triggers = []runnerv1.TriggerRequest{{Step: "next", Pipeline: "default"}}
			complete(t, e, run.RunID, completion)
			may.answer, may.asked = test.answer, nil
			for range 2 {
				_ = e.Deliver(t.Context())
				now = now.Add(2 * time.Hour)
			}
			children, err := e.Store.ChildJobs(t.Context(), job.ID)
			if err != nil || len(children) != test.children || attempts != test.attempts {
				t.Fatalf("children = %+v after %d attempts, %v; want %d after %d", children, attempts, err, test.children, test.attempts)
			}
			if len(children) == 1 && children[0].ActsFor != alice {
				t.Fatalf("the child acts for %q, want alice", children[0].ActsFor)
			}
			if !slices.ContainsFunc(may.asked, func(r access.Request) bool { return r.ActsFor == alice && r.Action == "start a job" && r.Repeats }) {
				t.Fatalf("asked %+v, want about alice", may.asked)
			}
		})
	}
}

// The run names who started the job, not the reviewer it acts for since, and
// nobody when the forge names nobody or does not answer.
func TestARunNamesWhoStartedItsJob(t *testing.T) {
	bob := jobs.ActsForUser("u-bob")
	credits := map[jobs.ActsFor]forge.Identity{
		alice: {Name: "alice", Email: "1+alice@users.noreply.github.com"},
		bob:   {Name: "bob", Email: "2+bob@users.noreply.github.com"},
	}
	for _, test := range []struct {
		name    string
		credits map[jobs.ActsFor]forge.Identity
		err     error
		want    *runnerv1.StartedBy
	}{
		{"a linked member", credits, nil, &runnerv1.StartedBy{Login: "alice", Email: "1+alice@users.noreply.github.com", From: "from the web app"}},
		{"no linked account", nil, nil, nil},
		{"no answer", credits, errors.New("bad gateway"), nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := newEngine(t)
			e.Access = &fakeAccess{credits: test.credits, creditErr: test.err}
			job := newJob(t, e, jobstore.NewJob{ActsFor: alice, Origin: jobstore.OriginWeb})
			first := assignRun(t, e)
			if got := first.StartedBy; (got == nil) != (test.want == nil) || got != nil && *got != *test.want {
				t.Fatalf("started by = %+v, want %+v", got, test.want)
			}
			complete(t, e, first.RunID, succeed(runnerv1.OutcomeNoChange, "Done."))
			if _, err := e.Signal(t.Context(), job.ID, orchestrator.Reply{By: "bob", ActsFor: bob, Comments: []jobs.Comment{{Body: "again"}}}); err != nil {
				t.Fatal(err)
			}
			if got := assignRun(t, e).StartedBy; (got == nil) != (test.want == nil) || got != nil && *got != *test.want {
				t.Fatalf("after bob's reply, started by = %+v, want %+v", got, test.want)
			}
		})
	}
}
