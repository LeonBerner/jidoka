package controlplane_test

import (
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/runs"
)

type sentOptions struct{ harness, model, effort, advisor *string }

type gotOptions struct{ harness, model, effort, advisor string }

func (o sentOptions) message() *jidokav1.AgentOptions {
	return &jidokav1.AgentOptions{Harness: o.harness, Model: o.model, Effort: o.effort, Advisor: o.advisor}
}

func (o gotOptions) message() *jidokav1.AgentOptions {
	return sentOptions{&o.harness, &o.model, &o.effort, &o.advisor}.message()
}

func got(options *jidokav1.AgentOptions) gotOptions {
	return gotOptions{options.GetHarness(), options.GetModel(), options.GetEffort(), options.GetAdvisor()}
}

func savedWith(options gotOptions) *jidokav1.AutomationSpec {
	spec := onDefault("Audit.")
	spec.Options = options.message()
	return spec
}

func runWith(name string, options sentOptions) *jidokav1.RunAutomationRequest {
	return &jidokav1.RunAutomationRequest{Name: name, Options: options.message()}
}

func forkWith(key, job string, options gotOptions) *jidokav1.ForkJobRequest {
	return &jidokav1.ForkJobRequest{Key: key, JobId: job, Options: options.message()}
}

func jobWith(key string, options gotOptions) *jidokav1.CreateJobRequest {
	request := planetest.NewJob(key)
	request.Options = options.message()
	return request
}

func optionsOf(job *jidokav1.Job) gotOptions { return got(job.GetOptions()) }

func savedOptions(spec *jidokav1.AutomationSpec) gotOptions { return got(spec.GetOptions()) }

func TestARunOfAnAutomationChangesOnlyTheOptionsThatItSends(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	saved := gotOptions{"claude", "sonnet", "high", "opus"}
	if _, err := createAutomation(t, p, "audit", savedWith(saved)); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name string
		sent sentOptions
		want gotOptions
	}{
		{"nothing", sentOptions{}, saved},
		{"another model", sentOptions{model: new("haiku")}, gotOptions{"claude", "haiku", "high", "opus"}},
		{"another effort", sentOptions{effort: new("low")}, gotOptions{"claude", "sonnet", "low", "opus"}},
		{"another advisor", sentOptions{advisor: new("fable")}, gotOptions{"claude", "sonnet", "high", "fable"}},
		{"no model", sentOptions{model: new("")}, gotOptions{"claude", "", "high", "opus"}},
		{"no effort", sentOptions{effort: new("")}, gotOptions{"claude", "sonnet", "", "opus"}},
		{"no advisor", sentOptions{advisor: new("")}, gotOptions{"claude", "sonnet", "high", ""}},
		{"an effort of spaces", sentOptions{effort: new("  ")}, gotOptions{"claude", "sonnet", "", "opus"}},
		{"the saved harness", sentOptions{harness: new("claude")}, saved},
		{"the saved harness with spaces", sentOptions{harness: new(" claude ")}, saved},
		{"the saved harness and another effort", sentOptions{harness: new("claude"), effort: new("low")}, gotOptions{"claude", "sonnet", "low", "opus"}},
		{"another harness", sentOptions{harness: new("codex")}, gotOptions{harness: "codex"}},
		{"another harness and an effort", sentOptions{harness: new("codex"), effort: new("ultra")}, gotOptions{harness: "codex", effort: "ultra"}},
		{"another harness and no model", sentOptions{harness: new("codex"), model: new("")}, gotOptions{harness: "codex"}},
		{"no harness", sentOptions{harness: new("")}, gotOptions{}},
		{"no harness and a model", sentOptions{harness: new(""), model: new("haiku")}, gotOptions{model: "haiku"}},
	} {
		started, err := runAutomation(t, p, runWith("audit", test.sent))
		if err != nil || !started.Created {
			t.Fatalf("%s: created = %v, err = %v", test.name, started.GetCreated(), err)
		}
		if got := optionsOf(started.Job); got != test.want {
			t.Errorf("%s: options = %+v, want %+v", test.name, got, test.want)
		}
		if _, err := cancel(t, p, started.Job.Id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := runAutomation(t, p, runWith("audit", sentOptions{harness: new("codex"), advisor: new("opus")})); planetest.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("an advisor on codex: err = %v", err)
	}
	if got := savedOptions(automationsOf(t, p)[0].Spec); got != saved {
		t.Errorf("the saved options changed to %+v", got)
	}
}

func TestAForkKeepsTheOptionsThatItDoesNotName(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	saved := gotOptions{"claude", "sonnet", "high", "opus"}
	runner := p.NewRunner(t, "runner")
	first := p.StartJob(t, jobWith("first", saved)).Id
	run := runner.Next(t)
	if step := run.Steps[0]; (gotOptions{step.Harness, step.Model, step.Effort, step.Advisor}) != saved {
		t.Errorf("the runner got the step %+v, want the options of the job", step)
	}
	runner.Complete(t, run.RunID, runnerv1.Completion{
		State: string(runs.Succeeded), Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Done."}, Change: &runnerv1.Change{BaseSHA: forkBase},
	})
	p.WaitForState(t, first, jidokav1.JobState_JOB_STATE_DONE)
	for _, test := range []struct {
		name       string
		sent, want gotOptions
	}{
		{"nothing", gotOptions{}, saved},
		{"another model", gotOptions{model: "haiku"}, gotOptions{"claude", "haiku", "high", "opus"}},
		{"another effort", gotOptions{effort: " low "}, gotOptions{"claude", "sonnet", "low", "opus"}},
		{"another advisor", gotOptions{advisor: "fable"}, gotOptions{"claude", "sonnet", "high", "fable"}},
		{"the same harness", gotOptions{harness: "claude"}, saved},
		{"another harness and an effort", gotOptions{harness: "codex", effort: "ultra"}, gotOptions{harness: "codex", effort: "ultra"}},
	} {
		forked, err := fork(t, p, forkWith(test.name, first, test.sent))
		if err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}
		if got := optionsOf(forked.Job); got != test.want {
			t.Errorf("%s: options = %+v, want %+v", test.name, got, test.want)
		}
	}
}
