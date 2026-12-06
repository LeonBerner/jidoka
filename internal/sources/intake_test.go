package sources

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/forge"
	githubforge "github.com/LeonBerner/jidoka/internal/forge/github"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

func newIntake(t *testing.T) (*Intake, *fakegh.GitHub) {
	t.Helper()
	github := fakegh.Install(t, "jidoka-bot")
	db := databasetest.OpenSQLite(t)
	runs := runstore.New(db)
	store := jobstore.New(db, runs)
	return &Intake{Forges: forge.Forges{forge.GitHubHost: githubforge.New(nil)}, Store: store, FactoryStore: factory.NewStore(db, runs), DefaultPreset: "default", Repositories: []string{"owner/repo"}}, github
}

func TestAssignFromIssueReadsIt(t *testing.T) {
	intake, github := newIntake(t)
	github.SetIssue(5, "Broken login", "Login fails on Safari")
	ticket, created, err := intake.Assign(t.Context(), AssignRequest{Key: "r1", Repo: "OWNER/repo", IssueNumber: 5}, "alice")
	if err != nil || !created || ticket.IssueNumber != 5 || ticket.Title != "Broken login" || ticket.Repo != "owner/repo" {
		t.Fatalf("ticket = %+v, created = %v, err = %v", ticket, created, err)
	}
	if ticket.Origin != jobstore.OriginAPI || ticket.SourceURL != "https://github.com/owner/repo/issues/5" {
		t.Fatalf("source = %q, link = %q", ticket.Origin, ticket.SourceURL)
	}
	entries, _ := intake.Store.Entries(t.Context(), ticket.ID)
	if !strings.Contains(entries[0].Body, "Login fails on Safari") || entries[1].Kind != jobstore.EntryMessage {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestRetriedAssignReturnsTheSameTicketWithoutGitHub(t *testing.T) {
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

// A repository added in the web app takes jobs like one in config.yaml, and
// stops once it is removed.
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
	if ticket, created, err := intake.Assign(ctx, request, "alice"); err != nil || !created || ticket.Repo != "owner/added" {
		t.Fatalf("ticket = %+v, created = %v, err = %v", ticket, created, err)
	}
	if _, err := intake.FactoryStore.RemoveProject(ctx, "owner/added"); err != nil {
		t.Fatal(err)
	}
	request.Key = "r2"
	if _, _, err := intake.Assign(ctx, request, "alice"); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("after removing, err = %v", err)
	}
}

// withPipelines gives an intake a default pipeline and a "deploy" pipeline with
// a required input.
func withPipelines(intake *Intake) {
	deploy := factory.Preset{Name: "deploy", Inputs: map[string]factory.Input{"environment": {Description: "Target"}}}
	intake.Presets = func(name string) (factory.Preset, bool) {
		switch name {
		case "default":
			return factory.Preset{Name: name}, true
		case "deploy":
			return deploy, true
		}
		return factory.Preset{}, false
	}
}

func TestRunFromTextHasNoIssue(t *testing.T) {
	intake, forgeCalls := newIntake(t)
	withPipelines(intake)
	ticket, created, err := intake.Run(t.Context(), RunRequest{Key: "r1", Vars: map[string]string{"repo": "owner/repo"}, Title: "Add a thing", Prompt: "All the detail"}, "alice")
	if err != nil || !created {
		t.Fatalf("created = %v, err = %v", created, err)
	}
	if ticket.Source != "run" || ticket.Origin != jobstore.OriginAPI || ticket.SourceURL != "" || ticket.IssueNumber != 0 || ticket.Title != "Add a thing" || ticket.CreatedBy != "alice" || ticket.Agent != "default" {
		t.Fatalf("ticket = %+v", ticket)
	}
	entries, err := intake.Store.Entries(t.Context(), ticket.ID)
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
	for _, ticket := range []jobstore.Ticket{run, assigned} {
		if ticket.Title != title(given) || utf8.RuneCountInString(ticket.Title) != maxTitleRunes {
			t.Errorf("title = %q, want the first line cut to %d runes", ticket.Title, maxTitleRunes)
		}
	}
}

func TestRetriedTextRunAfterTheTicketEndedReturnsIt(t *testing.T) {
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
		Harness: " codex ", Model: " gpt-5-codex ", RunsOn: []string{" GPU ", "linux", "gpu"},
	}
	ticket, created, err := intake.Assign(t.Context(), request, "alice")
	if err != nil || !created {
		t.Fatalf("created = %v, err = %v", created, err)
	}
	if ticket.Title != "Fix login" || ticket.Agent != "deploy" || ticket.BaseBranch != "release/1" || ticket.Harness != "codex" || ticket.Model != "gpt-5-codex" ||
		strings.Join(ticket.RunsOn, ",") != "gpu,linux" || ticket.Vars["environment"] != "staging" || ticket.IssueNumber != 5 {
		t.Fatalf("ticket = %+v", ticket)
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
