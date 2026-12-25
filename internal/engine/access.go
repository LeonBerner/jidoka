package engine

import (
	"context"
	"fmt"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

const heartbeatCheck = 10 * time.Second

const creditCheck = 10 * time.Second

type Access interface {
	Check(ctx context.Context, request access.Request) error
	ReadFor(ctx context.Context, actsFor jobs.ActsFor, repos []string) ([]string, error)
	Credit(ctx context.Context, actsFor jobs.ActsFor, repo string) (forge.Identity, error)
}

// startedBy is nil when nobody can say now, because a run never waits for
// that. An eval job names nobody, since a review must not tell it from another.
func (e *Engine) startedBy(ctx context.Context, job jobstore.Job) *runnerv1.StartedBy {
	if e.Access == nil || job.Eval {
		return nil
	}
	starter, err := e.Store.StartedBy(ctx, job.ID)
	if err != nil {
		fmt.Fprintf(e.Log, "jidoka: job %s: read who started it: %v\n", job.ID, err)
		return nil
	}
	asking, done := context.WithTimeout(ctx, creditCheck)
	defer done()
	credit, err := e.Access.Credit(asking, starter, job.Repo)
	if err != nil {
		fmt.Fprintf(e.Log, "jidoka: job %s: its pull request will not name who started it: %v\n", job.ID, err)
		return nil
	}
	if credit == (forge.Identity{}) {
		return nil
	}
	return &runnerv1.StartedBy{Login: credit.Name, Email: credit.Email, From: job.StartedFrom()}
}

func (e *Engine) mayAct(ctx context.Context, request access.Request) error {
	if e.Access == nil {
		return nil
	}
	return e.Access.Check(ctx, request)
}

func (e *Engine) mayStart(ctx context.Context, job jobstore.NewJob) error {
	repeats := job.Origin == jobstore.OriginSchedule || job.Origin == jobstore.OriginTrigger
	if err := e.mayAct(ctx, access.Request{ActsFor: job.ActsFor, Repo: job.Repo, Action: "start a job", Target: job.SourceKey, Repeats: repeats}); err != nil {
		return err
	}
	if job.ReplayOf != "" {
		// What an eval job reads follows from the job it replays: see homeForRun.
		return nil
	}
	home, err := e.homeOf(ctx, job.Repo)
	if err != nil || home == "" {
		return err
	}
	return e.mayReadHome(ctx, job.ActsFor, home, "start a job", job.SourceKey, repeats)
}

func (e *Engine) maySignal(ctx context.Context, jobID string, actsFor jobs.ActsFor, action string) error {
	if e.Access == nil {
		return nil
	}
	job, err := e.Store.Job(ctx, jobID)
	if err != nil {
		return err
	}
	return e.mayAct(ctx, access.Request{ActsFor: actsFor, Repo: job.Repo, Action: action, Target: jobID})
}

// A job can outlive its access. So the engine asks mayShip again as a run
// starts, before each step token, at each heartbeat and before it merges.
func (e *Engine) mayShip(ctx context.Context, job jobstore.Job) error {
	return e.mayAct(ctx, access.Request{ActsFor: job.ActsFor, Repo: job.Repo, Action: "go on with a job", Target: job.ID, Repeats: true})
}

func (e *Engine) headOnForge(ctx context.Context, jobID string) (string, error) {
	forges := e.forges()
	if forges == nil {
		return "", nil
	}
	job, err := e.Store.Job(ctx, jobID)
	if err != nil {
		return "", err
	}
	host, repo, err := forges.Resolve(job.Repo)
	if err != nil {
		return "", err
	}
	head, _, err := host.Blobs(ctx, repo, job.Branch(), nil)
	if forge.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", &BranchUnreadError{Branch: job.Branch(), Err: err}
	}
	return head, nil
}

type BranchUnreadError struct {
	Branch string
	Err    error
}

func (e *BranchUnreadError) Error() string {
	return fmt.Sprintf("the forge did not say which commit %s has, so try again: %v", e.Branch, e.Err)
}

func (e *BranchUnreadError) Unwrap() error { return e.Err }

func (e *Engine) startRefusal(ctx context.Context, job jobstore.Job) string {
	if err := e.mayShip(ctx, job); err != nil {
		return jobs.Sentence(err.Error())
	}
	approved, ok := job.ApprovedHead()
	if !ok {
		return ""
	}
	head, err := e.headOnForge(ctx, job.ID)
	if err != nil {
		return jobs.Sentence("Jidoka could not check the approval of the gate: " + err.Error())
	}
	if head != approved {
		return fmt.Sprintf("Commits were pushed to %s after its gate was approved, so the approval no longer counts. Run the job again to have the new commits approved.", job.Branch())
	}
	return ""
}

// In stopIfRefused, no answer from the forge stops nothing: the next heartbeat
// asks again.
func (e *Engine) stopIfRefused(ctx context.Context, runID string) (bool, error) {
	if e.Access == nil {
		return false, nil
	}
	run, err := e.Store.Run(ctx, runID)
	if err != nil {
		return false, err
	}
	job, err := e.Store.Job(ctx, run.JobID)
	if err != nil {
		return false, err
	}
	asking, done := context.WithTimeout(ctx, heartbeatCheck)
	defer done()
	refusal := e.mayGoOn(asking, job, run)
	if !access.Permanent(refusal) {
		return false, nil
	}
	return true, e.refuse(ctx, runID, jobs.Sentence(refusal.Error()))
}
