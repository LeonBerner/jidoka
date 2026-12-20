package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// runProjects are the projects of a home repository that a run may read. It
// also holds the job in that home whose work the run's job is a linked job of.
type runProjects struct {
	read []runnerv1.ReadRepository
	// unreadable are the projects left out: those whoever the job acts for may
	// not read on the forge, and those Jidoka got no token for.
	unreadable []string
	// planner is the job in the home that planned the work, for a linked job of
	// it, and nil for any other job.
	planner *jobstore.Job
}

// projectsForRun is what a run may read of the projects of a home repository. A
// run in the home reads the projects that name it. So does a linked job of work
// that a job in the home planned, in the home or in one of them, except its
// own. A project is never a reason for the run not to start, since the job may
// need none of them. The steps clone the ones they ask for, each at the tip of
// its default branch then, so no commit is picked here.
//
// A merge gate run reads none, as it reads no home. Neither does an eval job:
// the projects went on since the job it replays, and may hold the very change
// that job planned.
func (e *Engine) projectsForRun(ctx context.Context, job jobstore.Job, run runstore.Run) (runProjects, error) {
	if run.Head != "" || job.Eval || e.Projects == nil {
		return runProjects{}, nil
	}
	projects, planner, err := e.readableProjects(ctx, job)
	if err != nil || len(projects) == 0 {
		return runProjects{planner: planner}, err
	}
	may := projects
	if e.Access != nil {
		if may, err = e.Access.ReadFor(ctx, job.ActsFor, projects); err != nil {
			fmt.Fprintf(e.Log, "jidoka: run %s reads none of the projects of %s: %v\n", run.ID, job.Repo, err)
			may = nil
		}
	}
	found := e.readTokens(ctx, run.ID, may)
	reach := runProjects{planner: planner}
	for _, project := range projects {
		if each, ok := found[project]; ok {
			reach.read = append(reach.read, each)
		} else {
			reach.unreadable = append(reach.unreadable, project)
		}
	}
	return reach, nil
}

// readableProjects are the projects job's runs may read. When job is a linked
// job, it also holds the job in their home that planned job's work. A job in a
// home reads the projects that name it. A linked job of work planned in a home,
// in the home or in one of its projects, reads them too, all but its own.
func (e *Engine) readableProjects(ctx context.Context, job jobstore.Job) ([]string, *jobstore.Job, error) {
	own, err := e.Projects(ctx, job.Repo)
	if err != nil || job.ParentJobID == "" {
		return own, nil, err
	}
	planner, err := e.planner(ctx, job)
	if errors.Is(err, errLinkedTooDeep) {
		fmt.Fprintf(e.Log, "jidoka: job %s reads no sibling: %v\n", job.ID, err)
		return own, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if strings.EqualFold(planner.Repo, job.Repo) {
		if len(own) == 0 {
			return nil, nil, nil
		}
		return own, &planner, nil
	}
	home, err := e.Projects(ctx, planner.Repo)
	if err != nil || !slices.ContainsFunc(home, func(project string) bool { return strings.EqualFold(project, job.Repo) }) {
		return own, nil, err
	}
	others := slices.DeleteFunc(slices.Clone(home), func(project string) bool { return strings.EqualFold(project, job.Repo) })
	return others, &planner, nil
}

// readProjects is projectsForRun for a run a runner waits for.
func (e *Engine) readProjects(ctx context.Context, job jobstore.Job, run runstore.Run) (runProjects, error) {
	ctx, done := context.WithTimeout(ctx, homeReadTimeout)
	defer done()
	return e.projectsForRun(ctx, job, run)
}

// siblingsForRun are the other jobs of the work planner planned, without the
// planner itself. They are in the repositories the run may read: its own, and
// those of read. Each has its branch while its pull request is open. They are
// read as the run starts, so a fix run or a rerun sees branches the first run
// did not.
func (e *Engine) siblingsForRun(ctx context.Context, job jobstore.Job, planner *jobstore.Job, read []runnerv1.ReadRepository) ([]runnerv1.Sibling, error) {
	if planner == nil {
		return nil, nil
	}
	work, err := e.workJobs(ctx, *planner)
	if err != nil {
		return nil, err
	}
	readable := func(repo string) bool {
		return strings.EqualFold(repo, job.Repo) || slices.ContainsFunc(read, func(each runnerv1.ReadRepository) bool { return strings.EqualFold(each.Repository, repo) })
	}
	var siblings []runnerv1.Sibling
	for _, other := range work[1:] {
		if other.ID == job.ID || !readable(other.Repo) {
			continue
		}
		sibling := runnerv1.Sibling{
			JobID:            other.ID,
			Repository:       other.Repo,
			Title:            other.Title,
			State:            string(other.State),
			PullRequest:      other.PRNumber,
			PullRequestState: string(other.PRState),
		}
		if other.PRNumber > 0 && other.MergedAt == nil && other.PRState != jobs.PRClosed && other.PRState != jobs.PRMerged {
			sibling.Branch = other.Branch()
		}
		siblings = append(siblings, sibling)
	}
	return siblings, nil
}

// readTokens is how a run reads each of repos that it can, by its name. Where
// the forge narrows tokens, it uses one token for each owner. A home with 20
// projects of one owner then costs each run one token, not 20. If the token of
// an owner cannot be had, readTokens asks for each repository of that owner
// alone. So a repository that the forge's app is not installed on does not take
// the others with it.
func (e *Engine) readTokens(ctx context.Context, runID string, repos []string) map[string]runnerv1.ReadRepository {
	found := map[string]runnerv1.ReadRepository{}
	forges := e.forges()
	if forges == nil {
		return found
	}
	type owner struct {
		host  forge.Forge
		refs  []forge.RepoRef
		names []string
	}
	var owners []*owner
	byKey := map[string]*owner{}
	for _, repo := range repos {
		host, ref, err := forges.Resolve(repo)
		if err != nil {
			fmt.Fprintf(e.Log, "jidoka: run %s cannot read %s: %v\n", runID, repo, err)
			continue
		}
		key := ref.Host + "/" + strings.ToLower(ref.Owner)
		group := byKey[key]
		if group == nil {
			group = &owner{host: host}
			byKey[key] = group
			owners = append(owners, group)
		}
		group.refs, group.names = append(group.refs, ref), append(group.names, repo)
	}
	for _, group := range owners {
		endpoint := group.host.Endpoint()
		keep := func(index int, token string) {
			found[group.names[index]] = runnerv1.ReadRepository{Repository: group.refs[index].String(), ForgeKind: endpoint.Kind, ForgeAPIURL: endpoint.APIURL, Token: token}
		}
		token, err := group.host.ReadToken(ctx, group.refs)
		if err == nil || errors.Is(err, forge.ErrNoStepToken) {
			// Without a token, the runner reads with its own.
			for index := range group.refs {
				keep(index, token)
			}
			continue
		}
		for index, ref := range group.refs {
			if len(group.refs) > 1 {
				token, err = group.host.ReadToken(ctx, []forge.RepoRef{ref})
			}
			if err != nil {
				fmt.Fprintf(e.Log, "jidoka: run %s cannot read %s: %v\n", runID, ref, err)
				continue
			}
			keep(index, token)
		}
	}
	return found
}

// freshProjectTokens are new tokens for the projects a run may read now, by
// repository. Some projects get none: a project that was taken from the home,
// or that whoever the job acts for may no longer read. The token that the run
// has for such a project runs out.
func (e *Engine) freshProjectTokens(ctx context.Context, job jobstore.Job, run runstore.Run) map[string]string {
	reach, err := e.projectsForRun(ctx, job, run)
	if err != nil {
		fmt.Fprintf(e.Log, "jidoka: run %s gets no new tokens for the projects of %s: %v\n", run.ID, job.Repo, err)
		return nil
	}
	fresh := map[string]string{}
	for _, each := range reach.read {
		if each.Token != "" {
			fresh[each.Repository] = each.Token
		}
	}
	return fresh
}
