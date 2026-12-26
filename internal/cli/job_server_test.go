package cli

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/factory"
	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/forge/forgetest"
	"github.com/LeonBerner/tsune/internal/identity"
	"github.com/LeonBerner/tsune/internal/runs"
)

const hiddenRepository = "owner/hidden-name"

func realPlane(t *testing.T) (*planetest.Plane, *forgetest.Forge) {
	t.Helper()
	github := forgetest.New()
	return planetest.Start(t, planetest.Options{
		Config: func(settings *config.Config) {
			settings.GitHub.Repositories = []string{planetest.Repository, hiddenRepository}
		},
		Factory: planetest.Pipelines(factory.Pipeline{Name: "default", Steps: []runnerv1.Step{
			{Name: "work", Run: "true"}, {Name: "approve", Gate: &runnerv1.Gate{Message: "Is it good?"}}, {Name: "publish", Run: "true"},
		}}),
		Forges: github.Forges(),
	}), github
}

func startIn(t *testing.T, plane *planetest.Plane, repository string) *tsunev1.Job {
	t.Helper()
	request := planetest.NewJob("in " + repository)
	request.Repository = repository
	return plane.StartJob(t, request)
}

func runAs(t *testing.T, plane *planetest.Plane, client *planetest.Client, args ...string) commandRun {
	t.Helper()
	return runCommand(t, append(append([]string{"job"}, args...), "--url", plane.URL, "--token", client.Token)...)
}

func pausesWith(t *testing.T, runner *planetest.Runner, checkpoint runnerv1.Checkpoint, events ...json.RawMessage) *runnerv1.RunRequest {
	t.Helper()
	run := runner.Next(t)
	if ack := runner.SendEvents(t, run.RunID, events...); ack.Error != "" {
		t.Fatal(ack.Error)
	}
	checkpoint.FailedStep = "approve"
	runner.Complete(t, run.RunID, runnerv1.Completion{State: string(runs.Waiting), GateStep: "approve", Checkpoint: &checkpoint})
	return run
}

func TestAJobThatAPersonCannotReadIsLikeOneThatDoesNotExist(t *testing.T) {
	plane, github := realPlane(t)
	github.SetPermission(planetest.Repository, "2", forge.PermissionRead)
	open, hidden := startIn(t, plane, planetest.Repository), startIn(t, plane, hiddenRepository)
	member := plane.TokenOf(t, plane.NewTeam(t).Member, identity.ScopeRun)

	list := runAs(t, plane, member, "list")
	if list.code != 0 || !strings.Contains(list.stdout, open.Id) || strings.Contains(list.stdout+list.stderr, hidden.Id) || strings.Contains(list.stdout+list.stderr, hiddenRepository) {
		t.Errorf("the list is %+v, want only the job that the person can read", list)
	}
	const missing = "j_0000000000000000"
	for _, command := range namesAJob {
		for name, cut := range map[string]func(id string) string{
			"the ID": func(id string) string { return id }, "the start of it": func(id string) string { return id[:12] }, "the branch": func(id string) string { return "tsune/" + id },
		} {
			for _, form := range textAndJSON {
				t.Run(command+" "+name+strings.Join(form, ""), func(t *testing.T) {
					ask := func(id string) commandRun {
						got := runAs(t, plane, member, append([]string{command, cut(id)}, form...)...)
						got.stderr = strings.ReplaceAll(got.stderr, strings.TrimPrefix(cut(id), "tsune/"), "<name>")
						return got
					}
					secret, none := ask(hidden.Id), ask(missing)
					if secret != none || none.code != 3 || none.stdout != "" {
						t.Errorf("a hidden job gives %+v and a missing one %+v, want the same, and exit code 3", secret, none)
					}
				})
			}
		}
	}
}

func TestAForgeThatDoesNotAnswerIsNotAMissingJob(t *testing.T) {
	plane := planetest.Start(t, planetest.Options{})
	member := plane.TokenOf(t, plane.NewTeam(t).Member, identity.ScopeRun)
	job := startIn(t, plane, planetest.Repository)
	plane.GitHub.FailOn("permission", "gh: Server Error (HTTP 502)")
	for _, name := range []string{job.Id, job.Id[:12]} {
		requireError(t, runAs(t, plane, member, "show", name, "--json"), 5, "unavailable")
	}
}

func runnerEvent(sequence int64, event runnerv1.RunEvent) json.RawMessage {
	event.Sequence, event.Time = sequence, "2026-12-01T10:00:00Z"
	raw, _ := json.Marshal(event)
	return raw
}

func TestTheCommandsReadARealControlPlane(t *testing.T) {
	plane, _ := realPlane(t)
	job := startIn(t, plane, planetest.Repository)
	pausesWith(t, plane.NewRunner(t, "runner-1"), runnerv1.Checkpoint{},
		runnerEvent(1, runnerv1.RunEvent{Type: "step.started", Message: "name=work"}),
		runnerEvent(2, runnerv1.RunEvent{Type: "process.output", Stream: "stdout", Encoding: "base64", Data: base64.StdEncoding.EncodeToString([]byte("caf\xe9\n"))}))
	plane.WaitForState(t, job.Id, tsunev1.JobState_JOB_STATE_WAITING)
	short := job.Id[:8]
	for command, want := range map[string]string{"list": job.Id, "show": "Is it good?", "log": "== step work ==\ncaf\ufffd\n"} {
		args := []string{command}
		if command != "list" {
			args = append(args, short)
		}
		if got := runAs(t, plane, plane.Operator, args...); got.code != 0 || !strings.Contains(got.stdout, want) {
			t.Errorf("job %s gives %+v, want %q", command, got, want)
		}
	}
}
