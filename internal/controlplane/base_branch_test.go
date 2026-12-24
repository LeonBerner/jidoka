package controlplane_test

import (
	"slices"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
)

func TestCreateJobBaseBranchValidationAndPersistence(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})

	defaultJob := p.StartJob(t, planetest.NewJob("default-base"))
	if defaultJob.BaseBranch != "" {
		t.Fatalf("defaultJob.BaseBranch = %q, want empty", defaultJob.BaseBranch)
	}

	request := planetest.NewJob("custom-base")
	request.BaseBranch = "release/1.2"
	customJob := p.StartJob(t, request)
	if customJob.BaseBranch != "release/1.2" {
		t.Fatalf("customJob.BaseBranch = %q, want release/1.2", customJob.BaseBranch)
	}
	if got := p.Job(t, customJob.Id).Job; got.BaseBranch != "release/1.2" {
		t.Fatalf("GetJob base_branch = %q", got.BaseBranch)
	}
	listed := planetest.Must(t, p.Operator.Jobs.ListJobs, &jidokav1.ListJobsRequest{})
	if !slices.ContainsFunc(listed.Jobs, func(job *jidokav1.Job) bool { return job.Id == customJob.Id && job.BaseBranch == "release/1.2" }) {
		t.Fatalf("list = %v", listed)
	}

	// Cancel defaultJob so customJob is claimed first.
	planetest.Must(t, p.Operator.Jobs.CancelJob, &jidokav1.CancelJobRequest{JobId: defaultJob.Id})
	assigned := p.NewRunner(t, "runner-1").Next(t)
	if assigned.JobID != customJob.Id || assigned.BaseBranch != "release/1.2" {
		t.Fatalf("assigned = {JobID:%q BaseBranch:%q}, want {%q %q}", assigned.JobID, assigned.BaseBranch, customJob.Id, "release/1.2")
	}

	for _, bad := range []string{"-bad", "a..b", "has space", " leading", "ctrl\nchar", "foo.lock", "HEAD", "@"} {
		request := planetest.NewJob("bad-" + bad)
		request.BaseBranch = bad
		if _, err := planetest.Call(t, p.Operator.Jobs.CreateJob, request); planetest.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("base_branch %q: err = %v, want INVALID_ARGUMENT", bad, err)
		}
	}
}

func TestAutomationsAPIBaseBranch(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	spec := func(prompt, base string) *jidokav1.AutomationSpec {
		return &jidokav1.AutomationSpec{Repository: planetest.Repository, Pipeline: "default", Prompt: prompt, BaseBranch: base}
	}
	automations := p.Operator.Automations

	if _, err := planetest.Call(t, automations.CreateAutomation, &jidokav1.CreateAutomationRequest{Name: "bad-auto", Spec: spec("Run check", "-invalid")}); planetest.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("create invalid base_branch: err = %v, want INVALID_ARGUMENT", err)
	}
	created := planetest.Must(t, automations.CreateAutomation, &jidokav1.CreateAutomationRequest{Name: "staging-audit", Spec: spec("Audit staging", "staging")})
	if created.Automation.Spec.BaseBranch != "staging" {
		t.Fatalf("create automation = %v", created)
	}
	updated := planetest.Must(t, automations.UpdateAutomation, &jidokav1.UpdateAutomationRequest{Name: "staging-audit", Spec: spec("Audit release", "release/2.0")})
	if updated.Automation.Spec.BaseBranch != "release/2.0" {
		t.Fatalf("update automation = %v", updated)
	}
	if listed := planetest.Must(t, automations.ListAutomations, &jidokav1.ListAutomationsRequest{}).Automations; len(listed) != 1 || listed[0].Spec.BaseBranch != "release/2.0" {
		t.Fatalf("list automations = %v", listed)
	}

	first := planetest.Must(t, automations.RunAutomation, &jidokav1.RunAutomationRequest{Name: "staging-audit"})
	if !first.Created || first.Job.BaseBranch != "release/2.0" {
		t.Fatalf("run automation = %v", first)
	}
	planetest.Must(t, p.Operator.Jobs.CancelJob, &jidokav1.CancelJobRequest{JobId: first.Job.Id})

	if _, err := planetest.Call(t, automations.RunAutomation, &jidokav1.RunAutomationRequest{Name: "staging-audit", BaseBranch: new("a..b")}); planetest.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("invalid override: err = %v, want INVALID_ARGUMENT", err)
	}
	override := planetest.Must(t, automations.RunAutomation, &jidokav1.RunAutomationRequest{Name: "staging-audit", BaseBranch: new("develop")})
	if !override.Created || override.Job.BaseBranch != "develop" {
		t.Fatalf("override run = %v", override)
	}
}
