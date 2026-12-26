package runner

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/step/contract"
)

// effects lists what a run does to the world around it, in order: each event of
// its log, each hook and each program it starts.
type effects struct {
	t       *testing.T
	control string
	events  string
	read    int
	list    []string
}

func (e *effects) add(effect string) {
	e.readEvents()
	if len(e.list) == 0 || e.list[len(e.list)-1] != effect {
		e.list = append(e.list, effect)
	}
}

// addWithFiles names the files that a step left for the runner and that the
// runner has not yet removed.
func (e *effects) addWithFiles(effect string) {
	for _, name := range []string{contract.PushHeldFile, contract.RetryAtFile, contract.UsageFile} {
		if _, err := os.Stat(filepath.Join(e.control, name)); err == nil {
			effect += ", " + name + " is there"
		}
	}
	e.add(effect)
}

func (e *effects) readEvents() {
	body, err := os.ReadFile(e.events)
	if err != nil {
		return
	}
	for line := range strings.Lines(string(body[e.read:])) {
		var event Event
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			e.t.Errorf("event %q: %v", line, err)
		}
		if !strings.HasPrefix(event.Type, "run.") && event.Type != "process.started" {
			output, _ := base64.StdEncoding.DecodeString(event.Data)
			e.list = append(e.list, strings.TrimSpace(event.Type+" "+event.Message+string(output)))
		}
	}
	e.read = len(body)
}

func (e *effects) Wrap(command []string) []string {
	program := "run the step"
	if filepath.Base(command[0]) == "git" {
		program = "run git"
	}
	e.add(program)
	return command
}

func (e *effects) Watch() func(bool) string { return func(bool) string { return "" } }

type effectsTest struct {
	request runnerv1.RunRequest
	// refuse is the answer to each request for a fresh token.
	refuse error
	// cancelled cancels the run when its first step ended.
	cancelled bool
	want      string
}

func (test effectsTest) run(t *testing.T) (runnerv1.Completion, string) {
	t.Helper()
	root, data := t.TempDir(), t.TempDir()
	workspace, err := PrepareWorkspace(WorkspaceOptions{
		Request: test.request, Root: root, Home: filepath.Join(root, "home"),
		GitHubToken: "token", ReadTokens: slices.Repeat([]string{"token"}, len(test.request.Read)),
		Environment: []string{"PATH=" + os.Getenv("PATH")}, Tsune: tsuneHandingOver(t, `{"verdict":"accepted"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	seen := &effects{t: t, control: workspace.Control, events: EventsPath(data, test.request.RunID)}
	workspace.Warm = "Warm workspace"
	workspace.Sandbox = seen
	workspace.RefreshToken = func(context.Context) error { seen.addWithFiles("refresh the token"); return test.refuse }
	workspace.Protect = func([]string) Sandbox {
		seen.addWithFiles("protect the clones")
		if test.cancelled {
			cancel()
		}
		return seen
	}
	workspace.EndStrays = func() error { seen.add("end strays"); return nil }
	workspace.Secrets = func() []string { seen.add("read the secrets"); return nil }
	result := RunSteps(ctx, test.request, workspace, data)
	ended := result.State + ":"
	for _, stage := range result.Stages {
		ended += " " + stage.State
	}
	if result.Error != "" {
		ended += "; " + result.Error
	}
	seen.add(ended)
	return result, strings.Join(seen.list, "\n")
}

func TestTheEffectsOfARunKeepTheirOrder(t *testing.T) {
	bare := initBareRemote(t)
	checkout := runnerv1.Step{Name: "checkout", Run: "(" + checkoutScript(bare) + `) >/dev/null 2>&1; mkdir -p "$TSUNE_DIR/repositories/owner/docs"`}
	held := runnerv1.Step{Name: "publish", Run: `echo '{"findings":["a token"]}' > "$TSUNE_DIR/push-held.json"; exit 1`}
	deploy := runnerv1.Step{Name: "deploy", Trigger: &runnerv1.Trigger{Pipeline: "deploy", Vars: map[string]string{"b": "2", "a": "1"}}}
	approve := runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Go on?"}}
	never := runnerv1.Step{Name: "never", Run: "exit 99"}
	reading := func(steps ...runnerv1.Step) runnerv1.RunRequest {
		request := stepsRequest(steps...)
		request.Read = []runnerv1.ReadRepository{{Repository: "owner/docs"}}
		return request
	}
	failed, _ := effectsTest{request: reading(checkout, held)}.run(t)
	resumed := reading(checkout, never, runnerv1.Step{Name: "publish", Run: "true"}, runnerv1.Step{Name: "report", Run: "true"})
	resumed.ResumeFromStep, resumed.Checkpoint = "publish", failed.Checkpoint
	noRepository := reading(runnerv1.Step{Name: "checkout", Run: `mkdir -p "$TSUNE_DIR/repositories/owner/docs"`}, never, held)
	noRepository.ResumeFromStep, noRepository.Checkpoint = "publish", failed.Checkpoint
	noCheckout := reading(never, held)
	noCheckout.ResumeFromStep, noCheckout.Checkpoint = "publish", failed.Checkpoint
	overBudget := reading(checkout, runnerv1.Step{Name: "build", Run: spend(600, "0.1")}, never)
	overBudget.Budget = tokensBudget(500)

	const start = "read the secrets\n"
	const first = "\nprocess.output Warm workspace"
	// A checkpoint and the end of a run both read the work with git and then the
	// secrets that it must not hold.
	const readTheWork = "run git\nread the secrets\n"
	ran := func(name, started, left string) string {
		return "refresh the token\nstep.started name=" + name + started + "\nread the secrets\nrun the step\nprotect the clones" + left + "\n"
	}
	withoutRepository := start + ran("checkout", first, "")
	checkedOut := withoutRepository + "run git\n"

	for name, test := range map[string]effectsTest{
		"each kind of step": {
			request: reading(
				checkout,
				runnerv1.Step{Name: "build", Run: `cd "$TSUNE_DIR"; echo x > push-held.json; echo x > retry-at; echo '{"tokens":7}' > usage.json`},
				deploy,
				runnerv1.Step{Name: "merge", Run: "tsune merge"},
				approve,
				never,
			),
			want: checkedOut +
				ran("build", "", ", push-held.json is there, retry-at is there, usage.json is there") +
				"step.started name=deploy\nprocess.output Trigger pipeline deploy (a=1, b=2)\nstep.trigger Trigger pipeline deploy (a=1, b=2)\n" +
				ran("merge", "\nend strays", "") +
				"step.started name=approve\n" + readTheWork + readTheWork +
				"waiting: succeeded succeeded succeeded succeeded waiting skipped",
		},
		"a step that fails": {
			request: reading(checkout, held, never),
			want: checkedOut + ran("publish", "", ", push-held.json is there") + readTheWork + readTheWork +
				"failed: succeeded failed skipped; step publish: command exited with status 1",
		},
		"a step that takes too long": {
			request: reading(checkout, runnerv1.Step{Name: "build", Run: "exec sleep 30", TimeoutMillis: 500}, never),
			want: checkedOut + ran("build", "", "") + readTheWork + readTheWork +
				"timed_out: succeeded timed_out skipped; step build: command exceeded timeout 500ms",
		},
		"a step past the budget": {
			request: overBudget,
			want: checkedOut + ran("build", "", ", usage.json is there") + readTheWork + readTheWork +
				"failed: succeeded failed skipped; step build: over budget: spent 600 tokens of 500 tokens, what the job's budget had left for this run",
		},
		"a step that gets no token": {
			request: reading(checkout, never),
			refuse:  errors.New("the control plane is gone"),
			want:    start + "refresh the token\n" + readTheWork + "failed: failed skipped; step checkout: the control plane is gone",
		},
		"a trigger that fails": {
			request: reading(checkout, runnerv1.Step{Name: "start", Trigger: &runnerv1.Trigger{From: "jobs.json"}}, never),
			want:    checkedOut + "step.started name=start\n" + readTheWork + "failed: succeeded failed skipped; step start: no step wrote jobs.json, the jobs this step starts; write [] to start none",
		},
		"a gate that cannot pause": {
			request: reading(checkout, runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Details: "../x"}}, never),
			want:    checkedOut + "step.started name=approve\n" + readTheWork + `failed: succeeded failed skipped; step approve: invalid gate details filename "../x"`,
		},
		"a run that resumes": {
			request: resumed,
			want: checkedOut + "checkpoint.restored commits=false worktree=false files=0\n" +
				ran("publish", "", "") + ran("report", "", "") + readTheWork +
				"succeeded: succeeded skipped succeeded succeeded",
		},
		"a run that cannot resume after its checkout": {
			request: noRepository,
			want:    withoutRepository + readTheWork + "failed: succeeded skipped skipped; restore checkpoint: workspace is not a git repository",
		},
		"a run that cannot resume and has no checkout": {
			request: noCheckout,
			want:    start + readTheWork + "failed: skipped skipped; restore checkpoint: workspace is not a git repository",
		},
		"a check that failed for a reason": {
			request: fixRun(writeCause(`{"cause":"flaky","evidence":"x"}`), never),
			want: start + "refresh the token\nstep.started name=implement" + first + "\nread the secrets\nrun the step\n" + readTheWork +
				"succeeded: succeeded skipped",
		},
		"a run cancelled before a step": {
			request:   reading(checkout, never),
			cancelled: true,
			want:      checkedOut + ran("never", "", "") + readTheWork + "cancelled: succeeded cancelled; step never: run cancelled",
		},
		"a run cancelled before a trigger": {
			request:   reading(checkout, deploy, never),
			cancelled: true,
			want:      withoutRepository + readTheWork + "cancelled: succeeded cancelled skipped; step deploy: run cancelled",
		},
		"a run cancelled before a gate": {
			request:   reading(checkout, approve, never),
			cancelled: true,
			want:      withoutRepository + readTheWork + "cancelled: succeeded cancelled skipped; step approve: run cancelled",
		},
	} {
		t.Run(name, func(t *testing.T) {
			if _, got := test.run(t); got != test.want {
				t.Errorf("effects:\n%s\n\nwant:\n%s", got, test.want)
			}
		})
	}
}
