package controlplane

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func TestCreateJobBaseBranchValidationAndPersistence(t *testing.T) {
	f := newFixture(t)
	f.connect(t)

	// An omitted base_branch keeps the default behavior: the job has none.
	defaultJob := f.run(t, "default-base")
	if defaultJob.BaseBranch != "" {
		t.Fatalf("defaultJob.BaseBranch = %q, want empty", defaultJob.BaseBranch)
	}

	// A custom base_branch is persisted, returned in job APIs, and delivered to runners.
	customReq := promptJob("custom-base")
	customReq.BaseBranch = "release/1.2"
	created, err := f.createJob(t, f.token, customReq)
	if err != nil {
		t.Fatal(err)
	}
	customJob := created.Job
	if customJob.BaseBranch != "release/1.2" {
		t.Fatalf("customJob.BaseBranch = %q, want release/1.2", customJob.BaseBranch)
	}
	if got := f.getJob(t, customJob.Id); got.BaseBranch != "release/1.2" {
		t.Fatalf("GetJob base_branch = %q", got.BaseBranch)
	}
	if listed := f.jobList(t, &jidokav1.ListJobsRequest{}); !slices.ContainsFunc(listed.Jobs, func(job *jidokav1.Job) bool { return job.Id == customJob.Id && job.BaseBranch == "release/1.2" }) {
		t.Fatalf("list = %v", listed)
	}
	stored, err := f.store.Ticket(t.Context(), customJob.Id)
	if err != nil || stored.BaseBranch != "release/1.2" {
		t.Fatalf("stored ticket = %+v, err = %v", stored, err)
	}

	// Runner poll receives BaseBranch on RunRequest.
	if err := f.server.engine.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Cancel defaultJob so customJob is claimed first.
	if _, err := f.cancelJob(t, defaultJob.Id, f.token); err != nil {
		t.Fatalf("cancel default job: %v", err)
	}
	resp, body := f.call(t, http.MethodPost, "/api/v1/runners/poll", f.token, runnerv1.PollRequest{Harnesses: []string{runnerv1.StepsHarness}})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("poll status = %d: %s", resp.StatusCode, body)
	}
	var assigned runnerv1.RunRequest
	if err := json.Unmarshal(body, &assigned); err != nil {
		t.Fatalf("decode RunRequest: %v", err)
	}
	if assigned.TicketID != customJob.Id || assigned.BaseBranch != "release/1.2" {
		t.Fatalf("assigned = {TicketID:%q BaseBranch:%q}, want {%q %q}", assigned.TicketID, assigned.BaseBranch, customJob.Id, "release/1.2")
	}

	// Invalid base_branch values are INVALID_ARGUMENT.
	for _, bad := range []string{"-bad", "a..b", "has space", " leading", "ctrl\nchar", "foo.lock", "HEAD", "@"} {
		req := promptJob("bad-" + bad)
		req.BaseBranch = bad
		if _, err := f.createJob(t, f.token, req); codeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("base_branch %q: err = %v, want INVALID_ARGUMENT", bad, err)
		}
	}
}

func TestAutomationsAPIBaseBranch(t *testing.T) {
	f := newFixture(t)
	f.connect(t)

	// Invalid base_branch rejected on create.
	invalid := automationSpec("Run check")
	invalid.BaseBranch = "-invalid"
	if _, err := f.createAutomation(t, "bad-auto", invalid); codeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("create invalid base_branch: err = %v, want INVALID_ARGUMENT", err)
	}

	// Create DB-backed automation with base_branch.
	staging := automationSpec("Audit staging")
	staging.BaseBranch = "staging"
	created, err := f.createAutomation(t, "staging-audit", staging)
	if err != nil || created.Spec.BaseBranch != "staging" {
		t.Fatalf("create automation = %v, err = %v", created, err)
	}

	// Update automation base_branch.
	release := automationSpec("Audit release")
	release.BaseBranch = "release/2.0"
	updated, err := f.updateAutomation(t, "staging-audit", release)
	if err != nil || updated.Spec.BaseBranch != "release/2.0" {
		t.Fatalf("update automation = %v, err = %v", updated, err)
	}

	// List automations includes base_branch.
	if listed := f.automations(t); len(listed) != 1 || listed[0].Spec.BaseBranch != "release/2.0" {
		t.Fatalf("list automations = %v", listed)
	}

	// Running automation inherits its saved base_branch.
	first, err := f.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "staging-audit"})
	if err != nil || !first.Created || first.Job.BaseBranch != "release/2.0" {
		t.Fatalf("run automation = %v, err = %v", first, err)
	}

	// Cancel active job so we can test per-run base_branch override and validation.
	if _, err := f.cancelJob(t, first.Job.Id, f.token); err != nil {
		t.Fatalf("cancel: %v", err)
	}

	// Invalid override is INVALID_ARGUMENT.
	bad := "a..b"
	if _, err := f.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "staging-audit", BaseBranch: &bad}); codeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("invalid override: err = %v, want INVALID_ARGUMENT", err)
	}

	// Valid override replaces base_branch for this run only.
	develop := "develop"
	override, err := f.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "staging-audit", BaseBranch: &develop})
	if err != nil || !override.Created || override.Job.BaseBranch != "develop" {
		t.Fatalf("override run = %v, err = %v", override, err)
	}
}

func TestMCPRunJobBaseBranchValidationAndResponses(t *testing.T) {
	f := newFixture(t)
	f.connect(t)

	// Invalid base_branch returns MCP tool error.
	for _, bad := range []string{"-flag", "a..b", "space branch", "tab\tbranch"} {
		result := f.mcpTool(t, f.token, "run_job", map[string]any{
			"repo":        "owner/repo",
			"base_branch": bad,
			"prompt":      "Do work",
		})
		if !result.IsError {
			t.Fatalf("base_branch %q: expected MCP tool error, got %+v", bad, result)
		}
	}

	// Valid custom base_branch succeeds and appears in run_job, get_job, and list_jobs.
	result := f.mcpTool(t, f.token, "run_job", map[string]any{
		"repo":        "owner/repo",
		"base_branch": "develop",
		"prompt":      "Ship to develop",
	})
	if result.IsError {
		t.Fatalf("unexpected MCP error: %+v", result)
	}
	created := decodeMCPToolJSON[mcpRunJobResult](t, result)
	if created.BaseBranch != "develop" {
		t.Fatalf("created.BaseBranch = %q, want develop", created.BaseBranch)
	}

	getResult := f.mcpTool(t, f.token, "get_job", map[string]any{"id": created.ID})
	if getResult.IsError || !strings.Contains(getResult.Content[0].Text, `"base_branch":"develop"`) {
		t.Fatalf("get_job result = %+v", getResult)
	}

	listResult := f.mcpTool(t, f.token, "list_jobs", map[string]any{})
	if listResult.IsError || !strings.Contains(listResult.Content[0].Text, `"base_branch":"develop"`) {
		t.Fatalf("list_jobs result = %+v", listResult)
	}
}
