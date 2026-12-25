package engine_test

import (
	"context"
	"maps"
	"testing"

	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

type startedJobs map[string][]jobstore.Job

func (s startedJobs) ChildJobs(_ context.Context, parentID string) ([]jobstore.Job, error) {
	return s[parentID], nil
}

func (startedJobs) RequestKey(context.Context, string) (string, error) { return "", nil }

func (startedJobs) OwesTriggers(context.Context, string) (bool, error) { return false, nil }

func TestLinkedJobsAskOnceAboutEachRepository(t *testing.T) {
	then := func(repos ...string) jobstore.Later {
		var later jobstore.Later
		for _, repo := range repos {
			later.OnMerge = append(later.OnMerge, jobstore.Trigger{Repo: repo})
		}
		return later
	}
	started := startedJobs{
		"plan":  {{ID: "first", ParentJobID: "plan", Repo: "acme/api", Later: then("acme/web", "acme/secret", "acme/api")}, {ID: "second", ParentJobID: "plan", Repo: "acme/api", Later: then("acme/web", "acme/secret")}},
		"first": {{ID: "third", ParentJobID: "first", Repo: "acme/api"}, {ID: "fourth", ParentJobID: "first", Repo: "acme/home"}},
	}
	asked := map[string]int{}
	linked, err := engine.LinkedJobs{Jobs: started}.Below(t.Context(), "plan", func(_ context.Context, repos []string) (jobs.Repos, error) {
		for _, repo := range repos {
			asked[repo]++
		}
		return jobs.OnlyRepos("acme/api", "acme/web", "acme/home"), nil
	})
	if err != nil || len(linked) != 4 || len(linked[0].LaterJobs) != 2 || len(linked[3].LaterJobs) != 1 {
		t.Fatalf("Below = %+v, %v; want four jobs, with the secret later jobs left out", linked, err)
	}
	if want := map[string]int{"acme/api": 1, "acme/web": 1, "acme/home": 1, "acme/secret": 1}; !maps.Equal(asked, want) {
		t.Fatalf("asked %v, want %v", asked, want)
	}
}
