package agentrunner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/rexrunner"
	"github.com/LeonBerner/jidoka/internal/runner"
)

const (
	handoverTimeout = 2 * time.Minute
	fetchTimeout    = 30 * time.Minute
)

type Rex struct {
	connector *rexrunner.Connector
	harnesses []string
}

func NewRex(runnerConfig config.Runner, log io.Writer) (*Rex, error) {
	connector, err := rexrunner.New(*runnerConfig.Rex, runnerConfig.DataDirectory, log)
	if err != nil {
		return nil, err
	}
	return &Rex{connector: connector, harnesses: runnerConfig.Rex.Harnesses}, nil
}

func (r *Rex) Execute(ctx context.Context, request runnerv1.RunRequest) runner.RunResult {
	return r.connector.Execute(ctx, request)
}

func (r *Rex) SweepOrphans(ctx context.Context, log io.Writer) error {
	return r.connector.SweepOrphans(ctx, log)
}

func (r *Rex) ProbeHarnesses(context.Context) ([]string, error) {
	return append([]string{}, r.harnesses...), nil
}

// RexHost executes one run in a tab of a Rex server.
func RexHost(ctx context.Context, configPath, runID string, terminal *os.File, screenOut io.Writer) error {
	// A Rex server that stops hangs up its terminals.
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGHUP)
	defer stop()
	if err := runner.HideFromSteps(); err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	exchange, err := rexrunner.OpenExchange(home, runID)
	if err != nil {
		return err
	}
	if err := exchange.Create(); err != nil {
		return err
	}
	held, err := exchange.Hold()
	if err != nil {
		return err
	}
	defer held.Close()
	rexrunner.SweepExchanges(home, screenOut)

	handover, err := awaitHandover(ctx, terminal, screenOut)
	if err != nil {
		return errors.Join(err, exchange.Remove())
	}
	result := executeOnHost(ctx, configPath, exchange, handover, terminal, screenOut)
	if err := exchange.WriteResult(handover.Key, result); err != nil {
		return err
	}
	if !exchange.AwaitFetched(ctx, fetchTimeout) {
		return errors.New("the runner did not fetch the result")
	}
	return exchange.Remove()
}

func awaitHandover(ctx context.Context, terminal *os.File, screenOut io.Writer) (rexrunner.Handover, error) {
	fmt.Fprintln(screenOut, "jidoka: waiting for the runner")
	restore, err := hideInput(terminal)
	if err != nil {
		return rexrunner.Handover{}, fmt.Errorf("hide the input of the terminal: %w", err)
	}
	defer restore()
	return rexrunner.AwaitHandover(ctx, terminal, handoverTimeout)
}

func executeOnHost(ctx context.Context, configPath string, exchange rexrunner.Exchange, handover rexrunner.Handover, terminal *os.File, screenOut io.Writer) runner.RunResult {
	failure := func(err error) runner.RunResult {
		return runner.RunResult{State: runner.EndedState(ctx), Error: err.Error()}
	}
	request, err := exchange.Request(handover)
	if err != nil {
		return failure(err)
	}
	devices, err := terminalDevices(terminal)
	if err != nil {
		return failure(err)
	}
	local, err := newRexHostRunner(configPath, exchange.DataDirectory(), slices.Concat(handover.Sockets, devices), screenOut)
	if err != nil {
		return failure(err)
	}
	defer local.Close()
	screen := rexrunner.NewScreen(screenOut, request)
	stopFollow := exchange.Follow(screen)
	heard, stopListening := exchange.WhileHeard(ctx, handover.Silence)
	result := local.Execute(heard, request)
	if cause := context.Cause(heard); cause != nil && ctx.Err() == nil {
		result.Error = cause.Error()
	}
	stopListening()
	stopFollow()
	screen.Ended(result)
	return result
}

func newRexHostRunner(configPath, dataDirectory string, protect []string, log io.Writer) (*Local, error) {
	hostConfig, err := config.LoadRunner(configPath)
	if err != nil {
		return nil, err
	}
	// A step without the sandbox reaches the socket of Rex, and with it each session of this user.
	if !hostConfig.Local() || !hostConfig.Sandbox.Enabled {
		return nil, fmt.Errorf("%s must be a local runner with sandbox.enabled: true to take runs through Rex", configPath)
	}
	hostConfig.DataDirectory = dataDirectory
	hostConfig.WarmWorkspaces = false
	// The runner that gave this run asks the control plane for it, so this host needs no token.
	hostConfig.ControlPlane = ""
	hostConfig.Protect = protect
	return NewLocal(hostConfig, log)
}
