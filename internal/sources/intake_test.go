package sources

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/engine/enginetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/factory/live"
	"github.com/LeonBerner/jidoka/internal/factory/live/livetest"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/forge"
	githubforge "github.com/LeonBerner/jidoka/internal/forge/github"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/record"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

func connected(settings live.Settings, repos ...string) *livetest.Settings {
	settings.Projects = factory.ListedProjects(repos, nil)
	return livetest.New(settings)
}

func (i *Intake) change(change func(*live.Settings)) { i.Live.(*livetest.Settings).Change(change) }

func (i *Intake) connect(repos ...string) {
	i.change(func(s *live.Settings) { s.Projects = factory.ListedProjects(repos, nil) })
}

func (i *Intake) load(pipelines map[string]factory.Pipeline) {
	i.change(func(s *live.Settings) { s.Factory = &factory.Factory{Pipelines: pipelines} })
}

func newIntake(t *testing.T) (*Intake, *fakegh.GitHub) {
	t.Helper()
	github := fakegh.Install(t, "jidoka-bot")
	db := databasetest.OpenSQLite(t)
	store := jobstore.New(db)
	return &Intake{Orchestrator: enginetest.New(t, engine.Options{Store: store}), Store: store, FactoryStore: factory.NewStore(db, store), Live: connected(live.Settings{DefaultPipeline: "default", Forges: forge.Forges{forge.GitHubHost: githubforge.New(nil)}}, "owner/repo")}, github
}

func TestAssignFromIssueReadsIt(t *testing.T) {
	intake, github := newIntake(t)
	github.SetIssue(5, "Broken login", "Login fails on Safari")
	job, created, err := intake.Assign(t.Context(), AssignRequest{Key: "r1", Repo: "OWNER/repo", IssueNumber: 5}, "alice")
	if err != nil || !created || job.IssueNumber != 5 || job.Title != "Broken login" || job.Repo != "owner/repo" {
		t.Fatalf("job = %+v, created = %v, err = %v", job, created, err)
	}
	if job.Origin != record.OriginAPI || job.SourceURL != "https://github.com/owner/repo/issues/5" {
		t.Fatalf("source = %q, link = %q", job.Origin, job.SourceURL)
	}
	entries, _ := intake.Store.Entries(t.Context(), job.ID)
	if !strings.Contains(entries[0].Body, "Login fails on Safari") || !strings.Contains(entries[0].Body, "Issue #5: https://github.com/owner/repo/issues/5") || entries[1].Kind != record.EntryMessage {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestRetriedAssignReturnsTheSameJobWithoutGitHub(t *testing.T) {
	intake, github := newIntake(t)
	first, _, err := intake.Assign(t.Context(), AssignRequest{Key: "r1", Repo: "owner/repo", IssueNumber: 5}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	calls := len(github.Calls())
	again, created, err := intake.Assign(t.Context(), AssignRequest{Key: "r1", Repo: "owner/repo", IssueNumber: 5}, "alice")
	if err != nil || created || again.ID != first.ID {
		t.Fatalf("again = %+v, created = %v, err = %v", again, created, err)
	}
	other, created, err := intake.Assign(t.Context(), AssignRequest{Key: "r2", Repo: "owner/repo", IssueNumber: 5}, "bob")
	if err != nil || created || other.ID != first.ID {
		t.Fatalf("other = %+v, created = %v, err = %v", other, created, err)
	}
	if len(github.Calls()) != calls {
		t.Fatalf("GitHub was called again: %v", github.Calls()[calls:])
	}
}

func TestAssignRejectsBadRequests(t *testing.T) {
	intake, github := newIntake(t)
	github.SetIssuePR(9)
	github.RemoveIssue(404)
	for name, request := range map[string]AssignRequest{
		"no key":           {Repo: "owner/repo", IssueNumber: 5},
		"long key":         {Key: strings.Repeat("x", maxRequestIDBytes+1), Repo: "owner/repo", IssueNumber: 5},
		"not connected":    {Key: "r", Repo: "other/repo", IssueNumber: 5},
		"no issue":         {Key: "r", Repo: "owner/repo"},
		"negative issue":   {Key: "r", Repo: "owner/repo", IssueNumber: -1},
		"pull request":     {Key: "r", Repo: "owner/repo", IssueNumber: 9},
		"no such an issue": {Key: "r", Repo: "owner/repo", IssueNumber: 404},
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := intake.Assign(t.Context(), request, "alice"); !errors.Is(err, ErrInvalidRequest) {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestAssignReportsGitHubFailureAsNotTheCallersFault(t *testing.T) {
	intake, github := newIntake(t)
	github.Fail("gh: Bad credentials (HTTP 401)")
	_, _, err := intake.Assign(t.Context(), AssignRequest{Key: "r", Repo: "owner/repo", IssueNumber: 5}, "alice")
	if err == nil || errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("error = %v", err)
	}
}

func TestAssignAcceptsARepositoryAddedInTheApp(t *testing.T) {
	intake, github := newIntake(t)
	ctx := t.Context()
	github.SetIssue(5, "Broken login", "Login fails")
	request := AssignRequest{Key: "r1", Repo: "owner/added", IssueNumber: 5}
	if _, _, err := intake.Assign(ctx, request, "alice"); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("before adding, err = %v", err)
	}
	if err := intake.FactoryStore.AddProject(ctx, "owner/added", "alice"); err != nil {
		t.Fatal(err)
	}
	if connected, err := intake.Connected(ctx); err != nil || strings.Join(connected, ",") != "owner/repo,owner/added" {
		t.Fatalf("connected = %v, err = %v", connected, err)
	}
	if job, created, err := intake.Assign(ctx, request, "alice"); err != nil || !created || job.Repo != "owner/added" {
		t.Fatalf("job = %+v, created = %v, err = %v", job, created, err)
	}
	if _, err := intake.FactoryStore.RemoveProject(ctx, "owner/added", func([]factory.Project) error { return nil }); err != nil {
		t.Fatal(err)
	}
	request.Key = "r2"
	if _, _, err := intake.Assign(ctx, request, "alice"); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("after removing, err = %v", err)
	}
}

func withPipelines(intake *Intake) {
	deploy := factory.Pipeline{Name: "deploy", Inputs: map[string]factory.Input{"environment": {Description: "Target"}}}
	intake.load(map[string]factory.Pipeline{"default": {Name: "default"}, "deploy": deploy})

}

func TestRunFromTextHasNoIssue(t *testing.T) {
	intake, forgeCalls := newIntake(t)
	withPipelines(intake)
	job, created, err := intake.Run(t.Context(), RunRequest{Key: "r1", Vars: map[string]string{"repo": "owner/repo"}, Title: "Add a thing", Prompt: "All the detail"}, "alice")
	if err != nil || !created {
		t.Fatalf("created = %v, err = %v", created, err)
	}
	if job.Source != "run" || job.Origin != record.OriginAPI || job.SourceURL != "" || job.IssueNumber != 0 || job.Title != "Add a thing" || job.CreatedBy != "alice" || job.Agent != "default" {
		t.Fatalf("job = %+v", job)
	}
	entries, err := intake.Store.Entries(t.Context(), job.ID)
	if err != nil || len(entries) == 0 || !strings.Contains(entries[0].Body, "All the detail") {
		t.Fatalf("entries = %+v, err = %v", entries, err)
	}
	if len(forgeCalls.Calls()) != 0 {
		t.Fatalf("calls = %v", forgeCalls.Calls())
	}
}

func TestRunTitleDefaultsToThePromptsFirstLine(t *testing.T) {
	intake, _ := newIntake(t)
	withPipelines(intake)
	vars := map[string]string{"repo": "owner/repo"}
	named, _, err := intake.Run(t.Context(), RunRequest{Key: "named", Vars: vars, Title: "  Chosen  ", Prompt: "First line\nmore"}, "alice")
	if err != nil || named.Title != "Chosen" {
		t.Fatalf("named = %+v, err = %v", named, err)
	}
	derived, _, err := intake.Run(t.Context(), RunRequest{Key: "derived", Vars: vars, Prompt: "First line\nmore"}, "alice")
	if err != nil || derived.Title != "First line" {
		t.Fatalf("derived = %+v, err = %v", derived, err)
	}
}

func TestAGivenTitleIsCutToOneShortLine(t *testing.T) {
	intake, forgeCalls := newIntake(t)
	withPipelines(intake)
	forgeCalls.SetIssue(5, "Broken login", "Login fails on Safari")
	given := strings.Repeat("x", 3*maxTitleRunes) + "\nsecond line"

	run, _, err := intake.Run(t.Context(), RunRequest{Key: "run", Vars: map[string]string{"repo": "owner/repo"}, Title: given, Prompt: "B"}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	assigned, _, err := intake.Assign(t.Context(), AssignRequest{Key: "assign", Repo: "owner/repo", IssueNumber: 5, Title: given}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	for _, job := range []record.Job{run, assigned} {
		if job.Title != title(given) || utf8.RuneCountInString(job.Title) != maxTitleRunes {
			t.Errorf("title = %q, want the first line cut to %d runes", job.Title, maxTitleRunes)
		}
	}
}

func TestRetriedTextRunAfterTheJobEndedReturnsIt(t *testing.T) {
	intake, _ := newIntake(t)
	withPipelines(intake)
	request := RunRequest{Key: "r1", Vars: map[string]string{"repo": "owner/repo"}, Title: "T", Prompt: "B"}
	first, _, err := intake.Run(t.Context(), request, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := intake.Store.Cancel(t.Context(), first.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	again, created, err := intake.Run(t.Context(), request, "alice")
	if err != nil || created || again.ID != first.ID || again.State != jobs.Cancelled {
		t.Fatalf("again = %+v, created = %v, err = %v", again, created, err)
	}
}

func TestAssignAppliesPipelineTitleInputsHarnessModelAndRunsOn(t *testing.T) {
	intake, forgeCalls := newIntake(t)
	withPipelines(intake)
	forgeCalls.SetIssue(5, "Broken login", "Login fails on Safari")
	request := AssignRequest{
		Key: "r1", Repo: "owner/repo", IssueNumber: 5, BaseBranch: "release/1", Pipeline: "deploy",
		Title: "  Fix login  ", Inputs: map[string]string{"environment": "staging"},
		AgentOptions: contract.AgentOptions{Harness: " codex ", Model: " gpt-5-codex "}, RunsOn: []string{" GPU ", "linux", "gpu"},
	}
	job, created, err := intake.Assign(t.Context(), request, "alice")
	if err != nil || !created {
		t.Fatalf("created = %v, err = %v", created, err)
	}
	if job.Title != "Fix login" || job.Agent != "deploy" || job.BaseBranch != "release/1" || job.Harness != "codex" || job.Model != "gpt-5-codex" ||
		strings.Join(job.RunsOn, ",") != "gpu,linux" || job.Vars["environment"] != "staging" || job.IssueNumber != 5 {
		t.Fatalf("job = %+v", job)
	}
}

func TestAssignRejectsBadOverridesAndInputs(t *testing.T) {
	intake, forgeCalls := newIntake(t)
	withPipelines(intake)
	forgeCalls.SetIssue(5, "Broken login", "Login fails on Safari")
	for name, change := range map[string]func(*AssignRequest){
		"unknown pipeline":  func(r *AssignRequest) { r.Pipeline = "missing" },
		"unknown harness":   func(r *AssignRequest) { r.Harness = "cursor" },
		"bad runs_on label": func(r *AssignRequest) { r.RunsOn = []string{"bad label"} },
		"missing input":     func(r *AssignRequest) { r.Pipeline = "deploy" },
		"unknown input":     func(r *AssignRequest) { r.Inputs = map[string]string{"bogus": "1"} },
		"bad base branch":   func(r *AssignRequest) { r.BaseBranch = "bad branch" },
	} {
		t.Run(name, func(t *testing.T) {
			request := AssignRequest{Key: "r", Repo: "owner/repo", IssueNumber: 5}
			change(&request)
			if _, _, err := intake.Assign(t.Context(), request, "alice"); !errors.Is(err, ErrInvalidRequest) {
				t.Fatalf("error = %v", err)
			}
		})
	}
}
