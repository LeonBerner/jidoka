package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

const maxLinkedDepth = 32

var errLinkedTooDeep = errors.New("the chain of parent jobs is too long")

func (e *Engine) planner(ctx context.Context, job jobstore.Job) (jobstore.Job, error) {
	for range maxLinkedDepth {
		if job.ParentJobID == "" {
			return job, nil
		}
		parent, err := e.Store.Job(ctx, job.ParentJobID)
		if err != nil {
			return jobstore.Job{}, fmt.Errorf("read parent job %s: %w", job.ParentJobID, err)
		}
		job = parent
	}
	return jobstore.Job{}, errLinkedTooDeep
}

func plansLinkedJobs(pipeline factory.Pipeline) bool {
	for _, step := range pipeline.Steps {
		if step.Trigger != nil && step.Trigger.From != "" {
			return true
		}
	}
	return false
}

// Work across repositories is done when its last pull request merges, so
// issueLinks lets none of its pull requests close the issue. A pull request in
// a public project never names the issue of a home that is not public.
func (e *Engine) issueLinks(ctx context.Context, job jobstore.Job, pipeline factory.Pipeline) (issue, partOf string, err error) {
	if job.ParentJobID == "" {
		issue, err = e.Store.IssueRef(ctx, job)
		if err != nil || issue == "" || !plansLinkedJobs(pipeline) {
			return issue, "", err
		}
		return "", issue, nil
	}
	planner, err := e.planner(ctx, job)
	if err != nil {
		return "", "", err
	}
	partOf, err = e.Store.IssueRefIn(ctx, planner, job.Repo)
	if err != nil || partOf == "" {
		return "", "", err
	}
	if strings.EqualFold(planner.Repo, job.Repo) {
		return "", partOf, nil
	}
	if hidden, why := e.hidesIssueOf(ctx, job.Repo, planner.Repo); hidden {
		fmt.Fprintf(e.Log, "jidoka: job %s's pull request leaves out %s: %s\n", job.ID, partOf, why)
		return "", "", nil
	}
	return "", partOf, nil
}

// When hidesIssueOf cannot tell, the pull request names no issue.
func (e *Engine) hidesIssueOf(ctx context.Context, project, home string) (bool, string) {
	projectPrivate, err := e.private(ctx, project)
	if err != nil {
		return true, fmt.Sprintf("Jidoka could not tell whether %s is public: %v", project, err)
	}
	if projectPrivate {
		return false, ""
	}
	homePrivate, err := e.private(ctx, home)
	if err != nil {
		return true, fmt.Sprintf("Jidoka could not tell whether %s is public: %v", home, err)
	}
	if homePrivate {
		return true, fmt.Sprintf("%s is public and %s is not", project, home)
	}
	return false, ""
}

func (e *Engine) private(ctx context.Context, repo string) (bool, error) {
	ctx, done := context.WithTimeout(ctx, homeReadTimeout)
	defer done()
	forges := e.forges()
	if forges == nil {
		return false, forge.ErrNoForge
	}
	host, ref, err := forges.Resolve(repo)
	if err != nil {
		return false, err
	}
	found, err := host.Access(ctx, ref)
	if err != nil {
		return false, err
	}
	return found.Private, nil
}

func (e *Engine) withLinks(ctx context.Context, request *runnerv1.RunRequest, job jobstore.Job, pipeline factory.Pipeline) error {
	issue, partOf, err := e.issueLinks(ctx, job, pipeline)
	if err != nil {
		return err
	}
	request.Issue, request.PartOf = issue, partOf
	if job.ReplayOf == "" {
		request.JobURL = e.JobURL(job.ID)
	}
	if job.ParentJobID != "" {
		request.ParentJobURL = e.JobURL(job.ParentJobID)
	}
	return nil
}

func (e *Engine) workJobs(ctx context.Context, planner jobstore.Job) ([]jobstore.Job, error) {
	work := []jobstore.Job{planner}
	for index := 0; index < len(work); index++ {
		if len(work) > maxWorkJobs {
			return nil, fmt.Errorf("the work of job %s has more than %d jobs", planner.ID, maxWorkJobs)
		}
		children, err := e.Store.ChildJobs(ctx, work[index].ID)
		if err != nil {
			return nil, err
		}
		work = append(work, children...)
	}
	return work, nil
}

const maxWorkJobs = 500

// sendWork's key is the planner's, so the comment is owed once, no matter how
// many merges see the work done.
func (e *Engine) sendWork(ctx context.Context, row jobstore.Delivery) error {
	var message jobstore.WorkMerged
	if err := row.Decode(&message); err != nil {
		return forge.Classify(forge.Permanent, err)
	}
	merged, err := e.Store.Job(ctx, message.Job)
	if err != nil {
		return err
	}
	planner, err := e.planner(ctx, merged)
	if errors.Is(err, errLinkedTooDeep) {
		return forge.Classify(forge.Permanent, err)
	}
	if err != nil {
		return err
	}
	repo, number, ok, err := e.Store.ForgeIssue(ctx, planner)
	if err != nil || !ok {
		return err
	}
	work, err := e.workJobs(ctx, planner)
	if err != nil {
		return err
	}
	for _, job := range work {
		if job.MergedAt == nil && (job.State != jobs.Done || job.PRNumber != 0) {
			return nil
		}
		owes, err := e.Store.OwesTriggers(ctx, job.ID)
		if err != nil || owes {
			return err
		}
	}
	// A linked job that started after the work was read was owed then, and
	// delivered since: it did not merge yet.
	if again, err := e.workJobs(ctx, planner); err != nil || len(again) != len(work) {
		return err
	}
	body, err := e.workDone(ctx, repo, work)
	if err != nil {
		return err
	}
	return e.Store.OweComment(ctx, planner.ID, jobstore.DeliverWork+":"+planner.ID+":done", jobstore.IssueMessage{Repo: repo, Number: number, Body: body})
}

// A public issue does not name a pull request in a repository that is not
// public: workDone only counts them.
func (e *Engine) workDone(ctx context.Context, repo string, work []jobstore.Job) (string, error) {
	issuePrivate, err := e.private(ctx, repo)
	if err != nil {
		return "", err
	}
	forges := e.forges()
	var lines []string
	merged, unnamed := 0, 0
	for _, job := range work {
		if job.MergedAt == nil || job.PRNumber == 0 {
			continue
		}
		merged++
		if !issuePrivate && !strings.EqualFold(job.Repo, repo) {
			if private, err := e.private(ctx, job.Repo); err != nil || private {
				unnamed++
				continue
			}
		}
		reference := fmt.Sprintf("%s#%d", job.Repo, job.PRNumber)
		if url := forges.PRURL(job.Repo, job.PRNumber); url != "" {
			reference = "[" + reference + "](" + url + ")"
		}
		lines = append(lines, "- "+reference+": "+contract.OneLine(job.Title))
	}
	if unnamed > 0 {
		lines = append(lines, fmt.Sprintf("- %d in repositories that are not public", unnamed))
	}
	noun := "pull requests"
	if merged == 1 {
		noun = "pull request"
	}
	return fmt.Sprintf("All %d %s of this work have merged:\n\n%s\n\nJidoka leaves this issue open: close it when nothing is missing.\n", merged, noun, strings.Join(lines, "\n")), nil
}
