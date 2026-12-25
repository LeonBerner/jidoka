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
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

type Daemon struct {
	config            config.Runner
	token             string
	executor          Executor
	log               io.Writer
	installed         []string
	heartbeatInterval time.Duration
	eventInterval     time.Duration
}

type harnessProber interface {
	ProbeHarnesses(ctx context.Context) ([]string, error)
}

type orphanSweeper interface {
	SweepOrphans(ctx context.Context, log io.Writer) error
}

type lostRunRecoverer interface {
	Lock() (io.Closer, error)
	RecoverLost(ctx context.Context, report func(context.Context, runnerv1.Completion) error, log io.Writer)
}

type warmKeeper interface {
	KeepsWarmWorkspaces() bool
}

func keepsWarmWorkspaces(executor Executor) bool {
	keeper, ok := executor.(warmKeeper)
	return ok && keeper.KeepsWarmWorkspaces()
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
		fmt.Fprintln(log, "jidoka: warning: steps run as this runner's own user without a sandbox, so a step can read the runner's credentials from its files and its process; turn on sandbox.enabled, or set step_users (https://leonberner.github.io/jidoka/docs/security/#what-a-step-holds)")
	}
	daemon := &Daemon{config: runnerConfig, token: token, executor: executor, log: log}
	switch {
	case runnerConfig.Local():
		daemon.installed = harness.Installed(exec.LookPath)
		for _, program := range runnerConfig.ACP {
			if _, err := exec.LookPath(program); err != nil {
				fmt.Fprintf(log, "jidoka: warning: acp: %s is not on PATH, so this runner takes no agent that runs it\n", program)
				continue
			}
			daemon.installed = append(daemon.installed, contract.ACPHarness(program))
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

func (d *Daemon) InstalledHarnesses() ([]string, bool) {
	if d.installed == nil {
		return nil, false
	}
	return append([]string(nil), d.installed...), true
}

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

func (d *Daemon) hello() runnerv1.Hello {
	return runnerv1.Hello{
		Harnesses:      append(d.config.Harnesses(), d.installed...),
		Labels:         d.config.Labels,
		Isolation:      d.config.Isolation(),
		Probed:         d.installed != nil,
		Kind:           d.config.Kind(),
		Slots:          d.config.Slots,
		WarmWorkspaces: keepsWarmWorkspaces(d.executor),
	}
}

type reporter struct{ executor Executor }

func (r reporter) Execute(ctx context.Context, request runnerv1.RunRequest) runnerv1.Completion {
	return completion(r.executor.Execute(ctx, request))
}

func completion(result runner.RunResult) runnerv1.Completion {
	completion := runnerv1.Completion{
		State:       string(result.State),
		Report:      result.Report,
		Error:       result.Error,
		Stages:      result.Stages,
		Patch:       result.Patch,
		Ship:        result.Ship,
		FailedStep:  result.FailedStep,
		GateStep:    result.GateStep,
		GateDetails: result.GateDetails,
		Checkpoint:  result.Checkpoint,
		Triggers:    result.Triggers,
		Change:      result.Change,
		Route:       result.Route,
		CheckCause:  result.CheckCause,
		Reviews:     result.Reviews,
		Holdout:     result.Holdout,
		PushHeld:    result.PushHeld,
		UsageLimit:  result.UsageLimit,
		Warm:        result.Warm,
		OverBudget:  result.OverBudget,
	}
	completion.Tokens, completion.Cost = totals(result.Stages)
	return completion
}

// totals adds up the tokens and cost the stages reported. It returns nil for
// each that no stage reported.
func totals(stages []runnerv1.StageResult) (*int64, *float64) {
	var tokens *int64
	var cost *float64
	for _, stage := range stages {
		if stage.Tokens != nil {
			if tokens == nil {
				tokens = new(int64)
			}
			*tokens += *stage.Tokens
		}
		if stage.Cost != nil {
			if cost == nil {
				cost = new(float64)
			}
			*cost += *stage.Cost
		}
	}
	return tokens, cost
}
