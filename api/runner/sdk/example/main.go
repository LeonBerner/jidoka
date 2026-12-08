// Command example is a runner built on the runner SDK, as a start for your
// own. It runs each step of a run with sh -c in an empty directory, and
// reports how the run ended.
//
//	go run ./api/runner/sdk/example -control-plane http://127.0.0.1:7331 -token-file runner.token
//
// It passes the runner conformance suite (example_test.go).
package main

import (
	"context"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/LeonBerner/jidoka/api/runner/sdk"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func main() {
	controlPlane := flag.String("control-plane", "http://127.0.0.1:7331", "the control plane's URL")
	tokenFile := flag.String("token-file", "", "a file holding the runner token; JIDOKA_RUNNER_TOKEN holds it otherwise")
	data := flag.String("data", "example-runner", "where runs keep their events and workspaces")
	slots := flag.Int("slots", 1, "how many runs to execute at once")
	flag.Parse()
	token := os.Getenv("JIDOKA_RUNNER_TOKEN")
	if *tokenFile != "" {
		body, err := os.ReadFile(*tokenFile)
		if err != nil {
			log.Fatal(err)
		}
		token = strings.TrimSpace(string(body))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := sdk.Run(ctx, config(*controlPlane, token, *data, *slots), shell{data: *data}); err != nil {
		log.Fatal(err)
	}
}

func config(controlPlane, token, data string, slots int) sdk.Config {
	return sdk.Config{
		ControlPlane:  controlPlane,
		Token:         token,
		Hello:         runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}, Isolation: runnerv1.IsolationNone, Kind: "example", Slots: slots},
		DataDirectory: data,
		Log:           os.Stderr,
	}
}

// shell runs the steps of a run as shell commands.
type shell struct{ data string }

func (s shell) Execute(ctx context.Context, run runnerv1.RunRequest) runnerv1.Completion {
	events, err := sdk.OpenEventLog(s.data, run.RunID)
	if err != nil {
		return runnerv1.Completion{State: "failed", Error: err.Error()}
	}
	defer events.Close()
	workspace := filepath.Join(s.data, "work", run.RunID)
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		return runnerv1.Completion{State: "failed", Error: err.Error()}
	}
	defer os.RemoveAll(workspace)
	if run.TimeoutMillis > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(run.TimeoutMillis)*time.Millisecond)
		defer cancel()
	}

	completion := runnerv1.Completion{State: "succeeded"}
	for _, step := range run.Steps {
		completion.Stages = append(completion.Stages, runnerv1.StageResult{Name: step.Name, Kind: "step", State: runnerv1.StageSkipped})
	}
	for i, step := range run.Steps {
		stage := &completion.Stages[i]
		stage.StartedAt = time.Now().UTC()
		_ = events.Append(runnerv1.RunEvent{Type: "step.started", Message: "name=" + step.Name})
		stage.State, err = runStep(ctx, workspace, run, step, events)
		stage.DurationMillis = time.Since(stage.StartedAt).Milliseconds()
		_ = events.Append(runnerv1.RunEvent{Type: "step.finished", Message: fmt.Sprintf("name=%s state=%s", step.Name, stage.State)})
		if err != nil {
			stage.Error = err.Error()
			completion.State, completion.FailedStep, completion.Error = stage.State, step.Name, fmt.Sprintf("step %s: %v", step.Name, err)
			break
		}
	}
	return completion
}

// runStep runs one step in its own process group, so that stopping it stops
// whatever it started, and returns the stage's state.
func runStep(ctx context.Context, workspace string, run runnerv1.RunRequest, step runnerv1.Step, events *sdk.EventLog) (string, error) {
	if step.Run == "" {
		return "failed", errors.New("this runner runs only shell steps")
	}
	command := exec.CommandContext(ctx, "sh", "-c", step.Run)
	command.Dir = workspace
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + workspace, "JIDOKA_RUN_ID=" + run.RunID, "JIDOKA_REPO=" + run.Repository}
	command.Stdin = strings.NewReader(run.Prompt)
	command.Stdout = output{events, "stdout"}
	command.Stderr = output{events, "stderr"}
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error { return syscall.Kill(-command.Process.Pid, syscall.SIGKILL) }
	command.WaitDelay = time.Second
	err := command.Run()
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "timed_out", ctx.Err()
	case ctx.Err() != nil:
		return "cancelled", ctx.Err()
	case err != nil:
		return "failed", err
	}
	return "succeeded", nil
}

// output records what a step prints as process.output events.
type output struct {
	events *sdk.EventLog
	stream string
}

func (o output) Write(p []byte) (int, error) {
	err := o.events.Append(runnerv1.RunEvent{Type: "process.output", Stream: o.stream, Encoding: "base64", Data: base64.StdEncoding.EncodeToString(p)})
	return len(p), err
}
