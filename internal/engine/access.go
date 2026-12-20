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

// heartbeatCheck bounds asking the forge while a heartbeat waits for its answer.
const heartbeatCheck = 10 * time.Second

// creditCheck bounds asking the forge what it calls someone, while a runner waits
// for its run.
const creditCheck = 10 * time.Second

// Access says whether the forge lets whoever a job acts for write to its
// repository. Its one implementation outside tests is access.Checker.
type Access interface {
	Check(ctx context.Context, request access.Request) error
	// ReadFor is which of repos a job that acts for actsFor may read besides its
	// own, in their order.
	ReadFor(ctx context.Context, actsFor jobs.ActsFor, repos []string) ([]string, error)
	// Credit is how the forge names the person actsFor is, or empty when it is
	// no person or they have no linked account there.
	Credit(ctx context.Context, actsFor jobs.ActsFor, repo string) (forge.Identity, error)
}

// startedBy is the person a job's commits and pull request name. It is nil when
// no person started it, or when they have no linked account on its forge. It is
// also nil when nobody can say now, as a run never waits for that. An eval job
// names nobody, since a review must not tell it from another.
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

// mayStart reports whether whoever a new job acts for may start it. A schedule
// and a child job are asked for until they start, so their refusal is said once
// an hour.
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

// mayShip reports whether whoever a job acts for may still have Jidoka push to
// its branch, open its pull request and merge it. The engine asks it again at
// these times, since a job can outlive the access it started with:
//   - as a run starts
//   - before each step of a runner that asks for a token then
//   - at each heartbeat
//   - before Jidoka merges
func (e *Engine) mayShip(ctx context.Context, job jobstore.Job) error {
	return e.mayAct(ctx, access.Request{ActsFor: job.ActsFor, Repo: job.Repo, Action: "go on with a job", Target: job.ID, Repeats: true})
}

// headOnForge is the commit the job's branch has on the forge, or empty when the
// branch is not there.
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

// BranchUnreadError means the forge did not say which commit a job's branch has,
// so nobody can say what an approval of its gate would cover.
type BranchUnreadError struct {
	Branch string
	Err    error
}

func (e *BranchUnreadError) Error() string {
	return fmt.Sprintf("the forge did not say which commit %s has, so try again: %v", e.Branch, e.Err)
}

func (e *BranchUnreadError) Unwrap() error { return e.Err }

// startRefusal is why a run that a runner just claimed must not start, or
// empty. The forge no longer lets whoever its job acts for write, or someone
// pushed commits after the gate's approval that starts it.
func (e *Engine) startRefusal(ctx context.Context, job jobstore.Job) string {
	if err := e.mayShip(ctx, job); err != nil {
		return sentence(err.Error())
	}
	approved, ok := job.ApprovedHead()
	if !ok {
		return ""
	}
	head, err := e.headOnForge(ctx, job.ID)
	if err != nil {
		return sentence("Jidoka could not check the approval of the gate: " + err.Error())
	}
	if head != approved {
		return fmt.Sprintf("Commits were pushed to %s after its gate was approved, so the approval no longer counts. Run the job again to have the new commits approved.", job.Branch())
	}
	return ""
}

// stopIfRefused ends a running run whose job acts for someone who may no longer
// write, or no longer read the home repository the run got. It reports whether
// it did. No answer from the forge stops nothing: the next heartbeat asks again.
func (e *Engine) stopIfRefused(ctx context.Context, runID string) (bool, error) {
	if e.Access == nil {
		return false, nil
	}
	run, err := e.Runs.Get(ctx, runID)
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
	return true, e.refuse(ctx, runID, sentence(refusal.Error()))
}
