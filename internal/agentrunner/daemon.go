package agentrunner

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"time"

	"github.com/LeonBerner/jidoka/api/runner/sdk"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/runner"
)

// Daemon is this machine's runner: it says what it can run, and takes runs
// from the control plane with the runner SDK, one run per slot.
type Daemon struct {
	config   config.Runner
	token    string
	executor Executor
	log      io.Writer
	// installed is the harnesses a local runner found on PATH at start, or
	// nil when it did not look.
	installed []string
	// heartbeatInterval and eventInterval are zero, the SDK's defaults,
	// outside tests.
	heartbeatInterval time.Duration
	eventInterval     time.Duration
}

type harnessProber interface {
	ProbeHarnesses(ctx context.Context) ([]string, error)
}

type orphanSweeper interface {
	SweepOrphans(ctx context.Context, log io.Writer) error
}

// lostRunRecoverer is an executor whose runs can outlive the runner. Lock
// keeps every other runner off its data directory, and RecoverLost reports and
// cleans up the runs an earlier runner left there.
type lostRunRecoverer interface {
	Lock() (io.Closer, error)
	RecoverLost(ctx context.Context, report func(context.Context, runnerv1.Completion) error, log io.Writer)
}

// warmKeeper is an executor that can keep warm workspaces.
type warmKeeper interface {
	WarmStore() *runner.WarmStore
}

// warmStore is where executor keeps its warm workspaces, or nil when it
// keeps none.
func warmStore(executor Executor) *runner.WarmStore {
	if keeper, ok := executor.(warmKeeper); ok {
		return keeper.WarmStore()
	}
	return nil
}

func NewDaemon(runnerConfig config.Runner, executor Executor, log io.Writer) (*Daemon, error) {
	token, err := runnerConfig.Token()
	if err != nil {
		return nil, err
	}
	if log == nil {
		log = io.Discard
	}
	if runnerConfig.Local() && !runnerConfig.Sandbox.Enabled && len(runnerConfig.StepUsers) == 0 {
		fmt.Fprintln(log, "jidoka: warning: steps run as this runner's own user without a sandbox, so a step can read the runner's credentials from its files and its process; turn on sandbox.enabled, or set step_users (SECURITY.md, \"What a step holds\")")
	}
	daemon := &Daemon{config: runnerConfig, token: token, executor: executor, log: log}
	// Steps on a local runner run the harnesses found on this PATH, and the
	// programs in acp found there. A Docker runner uses configured
	// docker.harnesses or probes its image. A Kubernetes runner's steps run in
	// its cluster image, which it cannot see.
	switch {
	case runnerConfig.Local():
		daemon.installed = harness.Installed(exec.LookPath)
		for _, program := range runnerConfig.ACP {
			if _, err := exec.LookPath(program); err != nil {
				fmt.Fprintf(log, "jidoka: warning: acp: %s is not on PATH, so this runner takes no agent that runs it\n", program)
				continue
			}
			daemon.installed = append(daemon.installed, harness.ACPHarness(program))
		}
	case runnerConfig.Docker != nil && len(runnerConfig.Docker.Harnesses) > 0:
		daemon.installed = append([]string(nil), runnerConfig.Docker.Harnesses...)
	default:
		if prober, ok := executor.(harnessProber); ok {
			found, probeErr := prober.ProbeHarnesses(context.Background())
			if probeErr != nil {
				fmt.Fprintf(log, "jidoka: warning: could not probe harnesses: %v\n", probeErr)
			} else {
				daemon.installed = found
			}
		}
	}
	return daemon, nil
}

// InstalledHarnesses returns the harnesses discovered at startup and whether
// discovery ran. It returns (nil, false) for runners such as Kubernetes that
// cannot inspect their step environment.
func (d *Daemon) InstalledHarnesses() ([]string, bool) {
	if d.installed == nil {
		return nil, false
	}
	return append([]string(nil), d.installed...), true
}

// Run deals with what a crashed daemon left behind, then serves every slot
// until ctx ends.
func (d *Daemon) Run(ctx context.Context) error {
	var recoverLost func(context.Context, func(context.Context, runnerv1.Completion) error)
	if recoverer, ok := d.executor.(lostRunRecoverer); ok {
		lock, err := recoverer.Lock()
		if err != nil {
			return err
		}
		defer lock.Close()
		recoverLost = func(ctx context.Context, report func(context.Context, runnerv1.Completion) error) {
			recoverer.RecoverLost(ctx, report, d.log)
		}
	}
	if ctx.Err() == nil {
		if sweeper, ok := d.executor.(orphanSweeper); ok {
			if err := sweeper.SweepOrphans(ctx, d.log); err != nil && ctx.Err() == nil {
				fmt.Fprintf(d.log, "jidoka: warning: could not sweep what a crashed runner left: %v\n", err)
			}
		}
	}
	return sdk.Run(ctx, sdk.Config{
		ControlPlane:      d.config.ControlPlane,
		Token:             d.token,
		Hello:             d.hello(),
		DataDirectory:     d.config.DataDirectory,
		Log:               d.log,
		HeartbeatInterval: d.heartbeatInterval,
		EventInterval:     d.eventInterval,
		Recover:           recoverLost,
	}, reporter{d.executor})
}

// hello says what this runner is and what it can run.
func (d *Daemon) hello() runnerv1.Hello {
	return runnerv1.Hello{
		Harnesses: append(d.config.Harnesses(), d.installed...),
		Labels:    d.config.Labels,
		Isolation: d.config.Isolation(),
		Probed:    d.installed != nil,
		Kind:      d.config.Kind(),
		Slots:     d.config.Slots,
		// The control plane sends a setup only to a runner that keeps the
		// warm workspace it builds.
		WarmWorkspaces: warmStore(d.executor) != nil,
	}
}

// reporter runs an Executor for the SDK, and reports its result.
type reporter struct{ executor Executor }

func (r reporter) Execute(ctx context.Context, request runnerv1.RunRequest) runnerv1.Completion {
	return completion(r.executor.Execute(ctx, request))
}

// completion is what the control plane is told of a run that ended with
// result.
func completion(result runner.RunResult) runnerv1.Completion {
	completion := runnerv1.Completion{
		State:        string(result.State),
		Report:       result.Report,
		Error:        result.Error,
		Stages:       result.Stages,
		Patch:        result.Patch,
		Ship:         result.Ship,
		FailedStep:   result.FailedStep,
		GateStep:     result.GateStep,
		GateDetails:  result.GateDetails,
		Checkpoint:   result.Checkpoint,
		Triggers:     result.Triggers,
		Change:       result.Change,
		LessonGroups: result.LessonGroups,
		Route:        result.Route,
		Holdout:      result.Holdout,
		PushHeld:     result.PushHeld,
		Warm:         result.Warm,
	}
	completion.Tokens, completion.Cost = runnerv1.Totals(result.Stages)
	return completion
}
