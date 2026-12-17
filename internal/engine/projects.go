package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// projectsForRun is what a run in a home repository may read of the projects
// that name it as their home, and the projects left out: those whoever the job
// acts for may not read on the forge, and those Jidoka got no token for. A
// project is never a reason for the run not to start, since a job in the home
// may need none of them. The steps clone the ones they ask for, each at the tip
// of its default branch then, so no commit is picked here.
//
// A merge gate run reads none, as it reads no home. Neither does an eval job:
// the projects have gone on since the job it replays, and may hold the very
// change that job planned.
func (e *Engine) projectsForRun(ctx context.Context, job jobstore.Job, run runstore.Run) (read []runnerv1.ReadRepository, unreadable []string, err error) {
	if run.Head != "" || job.Eval || e.Projects == nil {
		return nil, nil, nil
	}
	projects, err := e.Projects(ctx, job.Repo)
	if err != nil || len(projects) == 0 {
		return nil, nil, err
	}
	may := projects
	if e.Access != nil {
		if may, err = e.Access.ReadFor(ctx, job.ActsFor, projects); err != nil {
			fmt.Fprintf(e.Log, "jidoka: run %s reads none of the projects of %s: %v\n", run.ID, job.Repo, err)
			may = nil
		}
	}
	found := e.readTokens(ctx, run.ID, may)
	for _, project := range projects {
		if each, ok := found[project]; ok {
			read = append(read, each)
		} else {
			unreadable = append(unreadable, project)
		}
	}
	return read, unreadable, nil
}

// readProjects is projectsForRun for a run a runner waits for.
func (e *Engine) readProjects(ctx context.Context, job jobstore.Job, run runstore.Run) ([]runnerv1.ReadRepository, []string, error) {
	ctx, done := context.WithTimeout(ctx, homeReadTimeout)
	defer done()
	return e.projectsForRun(ctx, job, run)
}

// readTokens is how a run reads each of repos that it can, by its name, with one
// token for each owner where the forge narrows tokens: a home with 20 projects
// of one owner then costs each run one token, not 20. A repository of an owner
// whose token cannot be had is asked for alone, so one the forge's app is not
// installed on does not take the others with it.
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

// freshProjectTokens are new tokens for the projects a run in their home may
// read now, by repository. A project that was taken from the home, or that
// whoever the job acts for may no longer read, gets none, and the token the run
// has for it runs out.
func (e *Engine) freshProjectTokens(ctx context.Context, job jobstore.Job, run runstore.Run) map[string]string {
	read, _, err := e.projectsForRun(ctx, job, run)
	if err != nil {
		fmt.Fprintf(e.Log, "jidoka: run %s gets no new tokens for the projects of %s: %v\n", run.ID, job.Repo, err)
		return nil
	}
	fresh := map[string]string{}
	for _, each := range read {
		if each.Token != "" {
			fresh[each.Repository] = each.Token
		}
	}
	return fresh
}
