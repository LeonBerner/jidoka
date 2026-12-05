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
	resp, body := f.call(t, http.MethodPost, "/api/v1/automations", f.token, map[string]any{
		"name":        "bad-auto",
		"repo":        "owner/repo",
		"base_branch": "-invalid",
		"pipeline":    "default",
		"prompt":      "Run check",
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("create invalid base_branch status = %d, want 400: %s", resp.StatusCode, body)
	}

	// Create DB-backed automation with base_branch.
	resp, body = f.call(t, http.MethodPost, "/api/v1/automations", f.token, map[string]any{
		"name":        "staging-audit",
		"repo":        "owner/repo",
		"base_branch": "staging",
		"pipeline":    "default",
		"prompt":      "Audit staging",
	})
	if resp.StatusCode != http.StatusCreated || !strings.Contains(string(body), `"base_branch":"staging"`) {
		t.Fatalf("create automation status = %d: %s", resp.StatusCode, body)
	}

	// Update automation base_branch.
	resp, body = f.call(t, http.MethodPut, "/api/v1/automations/staging-audit", f.token, map[string]any{
		"repo":        "owner/repo",
		"base_branch": "release/2.0",
		"pipeline":    "default",
		"prompt":      "Audit release",
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"base_branch":"release/2.0"`) {
		t.Fatalf("update automation status = %d: %s", resp.StatusCode, body)
	}

	// List automations includes base_branch.
	resp, body = f.call(t, http.MethodGet, "/api/v1/automations", f.token, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"base_branch":"release/2.0"`) {
		t.Fatalf("list automations status = %d: %s", resp.StatusCode, body)
	}

	// Running automation inherits its saved base_branch.
	resp, body = f.call(t, http.MethodPost, "/api/v1/automations/staging-audit/run", f.token, nil)
	if resp.StatusCode != http.StatusCreated || !strings.Contains(string(body), `"base_branch":"release/2.0"`) {
		t.Fatalf("run automation status = %d: %s", resp.StatusCode, body)
	}

	// Cancel active ticket so we can test per-run base_branch override and validation.
	var firstTicket struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &firstTicket); err != nil {
		t.Fatal(err)
	}
	if _, err := f.cancelJob(t, firstTicket.ID, f.token); err != nil {
		t.Fatalf("cancel: %v", err)
	}

	// Invalid override rejected with 400.
	resp, body = f.call(t, http.MethodPost, "/api/v1/automations/staging-audit/run", f.token, map[string]any{
		"base_branch": "a..b",
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid override status = %d, want 400: %s", resp.StatusCode, body)
	}

	// Valid override replaces base_branch for this run only.
	resp, body = f.call(t, http.MethodPost, "/api/v1/automations/staging-audit/run", f.token, map[string]any{
		"base_branch": "develop",
	})
	if resp.StatusCode != http.StatusCreated || !strings.Contains(string(body), `"base_branch":"develop"`) {
		t.Fatalf("override run status = %d: %s", resp.StatusCode, body)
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
