package engine

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

const maxLinkedJobs = 200

type LinkedJobs struct {
	Jobs interface {
		ChildJobs(ctx context.Context, parentID string) ([]jobstore.Job, error)
		RequestKey(ctx context.Context, jobID string) (string, error)
		OwesTriggers(ctx context.Context, jobID string) (bool, error)
	}
}

type LinkedJob struct {
	jobstore.Job
	// Trigger is the step that started the job, or "on_pr" or "on_merge".
	Trigger   string
	LaterJobs []LaterJob
}

type LaterJob struct {
	Repo, Title, When string
	// WillNotStart is empty while the job can still start.
	WillNotStart string
}

// Below gives the linked jobs under a job, each parent before its children. It
// leaves out each job, started or not, whose repository readable does not let
// through.
func (l LinkedJobs) Below(ctx context.Context, parentID string, readable func(ctx context.Context, repos []string) (jobs.Repos, error)) ([]LinkedJob, error) {
	may := readableRepos{ask: readable, answers: map[string]bool{}}
	children, err := l.tree(ctx, parentID, may)
	if err != nil {
		return nil, err
	}
	startedKeys := map[string]bool{}
	linked := make([]LinkedJob, len(children))
	for index, child := range children {
		key, err := l.Jobs.RequestKey(ctx, child.ID)
		if err != nil {
			return nil, err
		}
		startedKeys[key] = true
		linked[index] = LinkedJob{Job: child, Trigger: triggerOf(child, key)}
	}
	var laterRepos []string
	for index, child := range children {
		if linked[index].LaterJobs, err = l.later(ctx, child, startedKeys); err != nil {
			return nil, err
		}
		for _, later := range linked[index].LaterJobs {
			laterRepos = append(laterRepos, later.Repo)
		}
	}
	if err := may.learn(ctx, laterRepos); err != nil {
		return nil, err
	}
	for index := range linked {
		linked[index].LaterJobs = slices.DeleteFunc(linked[index].LaterJobs, func(later LaterJob) bool { return !may.answers[later.Repo] })
	}
	return linked, nil
}

type readableRepos struct {
	ask     func(ctx context.Context, repos []string) (jobs.Repos, error)
	answers map[string]bool
}

// Each repository is asked about once, because each question goes to the forge.
func (r readableRepos) learn(ctx context.Context, repos []string) error {
	var unknown []string
	for _, repo := range repos {
		if _, known := r.answers[repo]; !known && !slices.Contains(unknown, repo) {
			unknown = append(unknown, repo)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	may, err := r.ask(ctx, unknown)
	if err != nil {
		return err
	}
	for _, repo := range unknown {
		r.answers[repo] = may.Has(repo)
	}
	return nil
}

func (l LinkedJobs) tree(ctx context.Context, parentID string, may readableRepos) ([]jobstore.Job, error) {
	var found []jobstore.Job
	parents := []string{parentID}
	for len(parents) > 0 && len(found) < maxLinkedJobs {
		var level []jobstore.Job
		for _, parent := range parents {
			children, err := l.Jobs.ChildJobs(ctx, parent)
			if err != nil {
				return nil, err
			}
			level = append(level, children...)
		}
		repos := make([]string, 0, len(level))
		for _, child := range level {
			repos = append(repos, child.Repo)
		}
		if err := may.learn(ctx, repos); err != nil {
			return nil, err
		}
		parents = parents[:0]
		for _, child := range level {
			if may.answers[child.Repo] && len(found) < maxLinkedJobs {
				found = append(found, child)
				parents = append(parents, child.ID)
			}
		}
	}
	ordered := make([]jobstore.Job, 0, len(found))
	var add func(parent string)
	add = func(parent string) {
		for _, child := range found {
			if child.ParentJobID == parent {
				ordered = append(ordered, child)
				add(child.ID)
			}
		}
	}
	add(parentID)
	return ordered, nil
}

func triggerOf(child jobstore.Job, requestKey string) string {
	if rest, ok := strings.CutPrefix(requestKey, "trigger:"); ok {
		if _, step, ok := strings.Cut(rest, ":"); ok && step != "" {
			return step
		}
	}
	if strings.HasPrefix(requestKey, "on_pr:") {
		return "on_pr"
	}
	if strings.HasPrefix(requestKey, "on_merge:") || child.MergeSHA != "" {
		return "on_merge"
	}
	return ""
}

func (l LinkedJobs) later(ctx context.Context, child jobstore.Job, startedKeys map[string]bool) ([]LaterJob, error) {
	if child.Later.IsZero() {
		return nil, nil
	}
	owes, err := l.Jobs.OwesTriggers(ctx, child.ID)
	if err != nil {
		return nil, err
	}
	var later []LaterJob
	for _, when := range []string{"on_pr", "on_merge"} {
		entries := child.Later.OnPR
		if when == "on_merge" {
			entries = child.Later.OnMerge
		}
		for index, entry := range entries {
			if startedKeys[fmt.Sprintf("%s:%s:later:%d", when, child.ID, index)] {
				continue
			}
			later = append(later, LaterJob{Repo: entry.Repo, Title: entry.Title, When: when, WillNotStart: willNotStart(child, when, owes)})
		}
	}
	return later, nil
}

func willNotStart(child jobstore.Job, when string, owes bool) string {
	opened := child.PRNumber > 0
	ended := child.State == jobs.Done || child.State == jobs.Failed || child.State == jobs.Cancelled
	switch {
	case owes:
		return ""
	case when == "on_pr" && opened:
		return "Jidoka did not start it when the pull request opened: its repository or pipeline is no longer allowed"
	case when == "on_merge" && child.MergedAt != nil:
		return "Jidoka did not start it when the pull request merged: its repository or pipeline is no longer allowed"
	case when == "on_merge" && child.State == jobs.Cancelled:
		return "The job before it was cancelled"
	case when == "on_merge" && child.PRState == jobs.PRClosed:
		return "The pull request before it closed without merging"
	case ended && !opened:
		return "The job before it ended without a pull request"
	}
	return ""
}
