package jobstore

import (
	"testing"

	"github.com/LeonBerner/jidoka/internal/jobs"
)

func TestCreateJobRecordsItsSourceAndLink(t *testing.T) {
	store := openStore(t)
	linear := request("linear:abc")
	linear.Source, linear.Origin, linear.SourceURL = "linear", "linear", "https://linear.app/team/issue/ENG-1/fix"
	created, _, err := store.CreateJob(t.Context(), linear)
	if err != nil {
		t.Fatal(err)
	}
	if got := reload(t, store, created.ID); got.Origin != "linear" || got.SourceURL != "https://linear.app/team/issue/ENG-1/fix" {
		t.Fatalf("source = %q, link = %q", got.Origin, got.SourceURL)
	}

	// A link that is not http or https is never stored, so the UI cannot be
	// made to run script.
	bad := request("linear:bad")
	bad.Source, bad.Origin, bad.SourceURL = "linear", "linear", "javascript:alert(1)"
	created, _, err = store.CreateJob(t.Context(), bad)
	if err != nil {
		t.Fatal(err)
	}
	if got := reload(t, store, created.ID); got.SourceURL != "" {
		t.Fatalf("link = %q", got.SourceURL)
	}

	// With no origin given, it is worked out from the intake and the key.
	if got := createJob(t, store, "api:plain"); got.Origin != OriginAPI {
		t.Fatalf("source = %q", got.Origin)
	}
}

func TestListJobsFiltersBySource(t *testing.T) {
	store := openStore(t)
	createJob(t, store, "api:1")
	linear := request("linear:1")
	linear.Source, linear.Origin = "linear", "linear"
	want, _, err := store.CreateJob(t.Context(), linear)
	if err != nil {
		t.Fatal(err)
	}
	listed, err := store.ListJobs(t.Context(), JobFilter{Source: "linear"})
	if err != nil || len(listed) != 1 || listed[0].ID != want.ID {
		t.Fatalf("listed = %+v, err = %v", listed, err)
	}
	if listed, _ := store.ListJobs(t.Context(), JobFilter{Source: "jira"}); len(listed) != 0 {
		t.Fatalf("listed = %+v", listed)
	}
	if listed, _ := store.ListJobs(t.Context(), JobFilter{}); len(listed) != 2 {
		t.Fatalf("listed = %+v", listed)
	}
}

func TestAJobKeepsWhoStartedItAndHow(t *testing.T) {
	for origin, want := range map[string]string{
		OriginWeb: "from the web app", OriginAPI: "through the API", OriginMCP: "through MCP", OriginSchedule: "with an automation",
		OriginTrigger: "through job j_parent", "github": "from an issue", "linear": "from an issue",
	} {
		job := Job{Origin: origin, ParentJobID: "j_parent"}
		if got := job.StartedFrom(); got != want {
			t.Errorf("a job from %s was started %q, want %q", origin, got, want)
		}
	}

	store := openStore(t)
	for _, starter := range []jobs.ActsFor{jobs.ActsForUser("u-ana"), jobs.ActsForOperator, ""} {
		wanted := request("started:" + string(starter))
		wanted.ActsFor = starter
		job, _, err := store.CreateJob(t.Context(), wanted)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := store.StartedBy(t.Context(), job.ID); err != nil || got != starter {
			t.Errorf("started by = %q, %v; want %q", got, err, starter)
		}
	}
}
